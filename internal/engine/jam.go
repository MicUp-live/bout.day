package engine

import (
	"errors"
	"math"
	"slices"
)

var (
	ErrInvalidTripLimit             = errors.New("maximum points per trip cannot be negative")
	ErrUnknownJam                   = errors.New("jam has not started")
	ErrNotCurrentJam                = errors.New("scoring command targets a different jam")
	ErrInvalidTrip                  = errors.New("scoring command targets an unavailable trip")
	ErrInvalidTripScore             = errors.New("points are incompatible with the scoring trip")
	ErrScoreOverflow                = errors.New("team score would exceed the maximum representable score")
	ErrStarAlreadyPassed            = errors.New("the team has already passed the star in this jam")
	ErrScoreCorrectionClosed        = errors.New("the score correction window for this jam has closed")
	ErrInvalidScoreCorrectionWindow = errors.New("the late-game score correction window cannot be negative")
	ErrNoLeadInImmediateScoring     = errors.New("no lead jammer is awarded when every trip scores")
	ErrInjuryContinuationDisabled   = errors.New("the ruleset does not allow injury continuation jams")
	ErrNotLeadJammer                = errors.New("only a lead jammer who has not lost lead may call off the jam")
	ErrLeadIneligible               = errors.New("jammer is ineligible for lead jammer")
	ErrBoxStarPassForbidden         = errors.New("star pass is illegal while jammer or pivot is in or queued for the penalty box or no pivot is fielded")
)

type JamID struct {
	Period int
	Number int
}

type TripScore struct {
	BeforeStarPass int `json:",omitempty"`
	AfterStarPass  int `json:",omitempty"`
}

type TeamJamScore struct {
	StarPassTrip int         `json:",omitempty"`
	Trips        []TripScore `json:",omitempty"`
	// A scored zero is indistinguishable from an untouched trip without this snapshot history.
	Scored           []bool `json:",omitempty"`
	FirstTrip        int    `json:",omitempty"`
	ImmediateScoring bool   `json:",omitempty"`
	Lead             bool   `json:",omitempty"`
	Lost             bool   `json:",omitempty"`
	Calloff          bool   `json:",omitempty"`
	Injury           bool   `json:",omitempty"`
}

func (s TeamJamScore) DisplayLead() bool {
	return s.Lead && !s.Lost
}

func (s TeamJamScore) TripScored(trip int) bool {
	// Older snapshots have no flags but nonzero scores are unambiguous.
	return trip > 0 && trip <= len(s.Trips) && (s.Trips[trip-1] != (TripScore{}) || trip <= len(s.Scored) && s.Scored[trip-1])
}

func (g *Game) LateScoreCorrection(jam JamID, atMs int64) bool {
	// CRG TeamJamImpl.possiblyChangeOsOffset and GameImpl.isLastTwoMinutes; only flag, never offset officials' points.
	if jam == g.currentJamID() {
		return false
	}
	lastMinutes := g.state.Period == g.rules.Periods && g.state.PeriodClock.ComputeDisplayMs(atMs) < g.rules.LateScoreCorrectionThresholdMs
	return lastMinutes || g.state.Phase != PhaseJam || jam != g.previousJamID
}

type jamScore struct {
	teams    [2]TeamJamScore
	overtime bool
}

func newJamScore(immediate, overtime bool, continued *jamScore) *jamScore {
	jam := &jamScore{overtime: overtime}
	for i := range jam.teams {
		team := TeamJamScore{FirstTrip: 1, ImmediateScoring: immediate}
		if continued != nil {
			prior := continued.teams[i]
			team.Lead = prior.Lead && !immediate
			team.Lost = prior.Lost && !immediate
			team.StarPassTrip = prior.StarPassTrip
			// Mirrors CRG TeamJam.setupInjuryContinuation: a team past its initial trip resumes on its next trip number.
			if len(prior.Trips) > 1 || prior.ImmediateScoring {
				team.FirstTrip = len(prior.Trips) + 1
			}
		}
		team.Trips = make([]TripScore, team.FirstTrip)
		jam.teams[i] = team
	}
	return jam
}

func (g *Game) SetInjuryContinuationUpcoming(serverNowMs int64, upcoming bool) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	if g.state.Phase == PhaseScheduled || g.state.Phase == PhaseJam || g.jamScores[g.currentJamID()] == nil {
		return ErrInvalidTransition
	}
	if g.state.InjuryContinuationUpcoming == upcoming {
		g.lastCommandMs = serverNowMs
		return nil
	}
	snapshot := g.captureUndo(TransitionSetInjuryContinuation)
	g.state.InjuryContinuationUpcoming = upcoming
	if upcoming {
		g.state.NextJamTimeMs = 0
	}
	g.lastCommandMs = serverNowMs
	g.undo.push(snapshot)
	return nil
}

func (g *Game) SetLead(jam JamID, team TeamSide, lead bool) error {
	score, err := g.scoringTeam(jam, team)
	if err != nil {
		return err
	}
	if lead {
		g.jamScores[jam].teams[otherTeamIndex(team)].Lead = false
	}
	score.Lead = lead
	return nil
}

func (g *Game) SetLost(jam JamID, team TeamSide, lost bool) error {
	score, err := g.scoringTeam(jam, team)
	if err != nil {
		return err
	}
	score.Lost = lost
	return nil
}

func otherTeamIndex(team TeamSide) int {
	if team == Home {
		return 1
	}
	return 0
}

func (g *Game) currentJamID() JamID {
	return JamID{Period: g.state.Period, Number: g.state.Jam}
}

func (g *Game) AdvanceTrip(jam JamID, team TeamSide, trip int) error {
	score, err := g.scoringTeam(jam, team)
	if err != nil {
		return err
	}
	if trip < 1 || trip > len(score.Trips) {
		return ErrInvalidTrip
	}
	if trip < len(score.Trips) {
		return nil
	}
	score.Trips = append(score.Trips, TripScore{})
	if !score.ImmediateScoring && !score.Lead {
		score.Lost = true
	}
	return nil
}

func (g *Game) RecordStarPass(jam JamID, team TeamSide, trip int) error {
	score, err := g.scoringTeam(jam, team)
	if err != nil {
		return err
	}
	if trip < score.FirstTrip || trip > len(score.Trips) {
		return ErrInvalidTrip
	}
	if score.StarPassTrip == trip {
		return nil
	}
	if score.StarPassTrip != 0 {
		for t := max(0, score.StarPassTrip-1); t < len(score.Trips); t++ {
			score.Trips[t] = TripScore{BeforeStarPass: score.Trips[t].BeforeStarPass + score.Trips[t].AfterStarPass}
		}
	}
	score.StarPassTrip = trip
	for next := trip; next < len(score.Trips); next++ {
		score.Trips[next] = TripScore{AfterStarPass: score.Trips[next].BeforeStarPass}
	}
	if !score.ImmediateScoring {
		score.Lost = true
	}
	return nil
}

// Lost stays set, as in CRG Team.setStarPass(false); the scorekeeper clears it with SetLost if the pass never happened.
func (g *Game) ClearStarPass(jam JamID, team TeamSide) error {
	score, err := g.scoringTeam(jam, team)
	if err != nil {
		return err
	}
	if score.StarPassTrip == 0 {
		return nil
	}
	for trip := max(0, score.StarPassTrip-1); trip < len(score.Trips); trip++ {
		score.Trips[trip] = TripScore{BeforeStarPass: score.Trips[trip].BeforeStarPass + score.Trips[trip].AfterStarPass}
	}
	score.StarPassTrip = 0
	return nil
}

func (g *Game) RemoveScoringTrip(jam JamID, team TeamSide, trip int) error {
	score, err := g.scoringTeam(jam, team)
	if err != nil {
		return err
	}
	if trip < score.FirstTrip || trip > len(score.Trips) {
		return ErrInvalidTrip
	}
	removed := score.Trips[trip-1]
	if trip <= len(score.Scored) {
		score.Scored = slices.Delete(score.Scored, trip-1, trip)
	}
	if trip == len(score.Trips) && trip == score.FirstTrip {
		// Mirrors CRG ScoringTrip REMOVE: the only trip of a scorecard stays and is zeroed.
		score.Trips[trip-1] = TripScore{}
	} else {
		score.Trips = append(score.Trips[:trip-1], score.Trips[trip:]...)
		switch {
		case trip < score.StarPassTrip:
			score.StarPassTrip--
		// CRG TeamJamImpl.itemRemoved means to hand the pass to the following trip, but its loop lacks a break and moves the pass to trip 2; JamLine follows the intent.
		case trip == score.StarPassTrip && trip > len(score.Trips):
			score.StarPassTrip = 0
		}
	}
	g.teamPoints[team-Home] -= removed.BeforeStarPass + removed.AfterStarPass
	return nil
}

func (g *Game) SetTripScore(jam JamID, team TeamSide, trip int, points TripScore) error {
	score, err := g.scoringTeam(jam, team)
	if err != nil {
		return err
	}
	return g.setTripScore(score, team, trip, points)
}

func (g *Game) CorrectTripScore(serverNowMs int64, jam JamID, team TeamSide, trip int, points TripScore) error {
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	score, err := g.scoringTeam(jam, team)
	if err != nil {
		return err
	}
	if err := g.setTripScore(score, team, trip, points); err != nil {
		return err
	}
	g.lastCommandMs = serverNowMs
	return nil
}

func (g *Game) setTripScore(score *TeamJamScore, team TeamSide, trip int, points TripScore) error {
	if trip < score.FirstTrip || trip > len(score.Trips) {
		return ErrInvalidTrip
	}
	if points.BeforeStarPass < 0 || points.AfterStarPass < 0 {
		return ErrInvalidTripScore
	}
	if points.BeforeStarPass > math.MaxInt-points.AfterStarPass {
		return ErrScoreOverflow
	}
	previous := score.Trips[trip-1]
	delta := (points.BeforeStarPass + points.AfterStarPass) - (previous.BeforeStarPass + previous.AfterStarPass)
	teamIndex := team - Home
	if delta > math.MaxInt-g.teamPoints[teamIndex] {
		return ErrScoreOverflow
	}
	score.Trips[trip-1] = points
	if trip > len(score.Scored) {
		score.Scored = append(score.Scored, make([]bool, trip-len(score.Scored))...)
	}
	score.Scored[trip-1] = true
	g.teamPoints[teamIndex] += delta
	return nil
}

func (g *Game) scoringTeam(jam JamID, team TeamSide) (*TeamJamScore, error) {
	if team != Home && team != Away {
		return nil, ErrUnknownTeam
	}
	score, ok := g.jamScores[jam]
	if !ok {
		return nil, ErrUnknownJam
	}
	return &score.teams[team-Home], nil
}
