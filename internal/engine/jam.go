package engine

import (
	"errors"
	"math"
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
)

type JamID struct {
	Period int
	Number int
}

type TripScore struct {
	BeforeStarPass int
	AfterStarPass  int
}

type TeamJamScore struct {
	StarPassTrip     int
	Trips            []TripScore
	FirstTrip        int
	ImmediateScoring bool
	Lead             bool
	Lost             bool
	Calloff          bool
	Injury           bool
}

func (s TeamJamScore) DisplayLead() bool {
	return s.Lead && !s.Lost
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
	if !g.rules.InjuryContinuation {
		return ErrInjuryContinuationDisabled
	}
	if g.state.Phase == PhaseScheduled || g.state.Phase == PhaseJam || g.jamScores[g.currentJamID()] == nil {
		return ErrInvalidTransition
	}
	g.state.InjuryContinuationUpcoming = upcoming
	return nil
}

func (g *Game) SetLead(jam JamID, team TeamSide, lead bool) error {
	score, err := g.currentScoringTeam(jam, team)
	if err != nil {
		return err
	}
	if score.ImmediateScoring {
		if lead {
			return ErrNoLeadInImmediateScoring
		}
		return nil
	}
	score.Lead = lead
	if lead {
		g.jamScores[jam].teams[otherTeamIndex(team)].Lead = false
	}
	return nil
}

func (g *Game) SetLost(jam JamID, team TeamSide, lost bool) error {
	score, err := g.currentScoringTeam(jam, team)
	if err != nil {
		return err
	}
	// JamLine delta: CRG TeamJamImpl silently keeps Lost false in immediate scoring; JamLine refuses it like SetLead.
	if score.ImmediateScoring {
		if lost {
			return ErrNoLeadInImmediateScoring
		}
		return nil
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
	score, err := g.currentScoringTeam(jam, team)
	if err != nil {
		return err
	}
	if trip < 1 || trip > len(score.Trips) {
		return ErrInvalidTrip
	}
	if trip < len(score.Trips) {
		return nil
	}
	if g.state.Phase != PhaseJam {
		return ErrInvalidTransition
	}
	score.Trips = append(score.Trips, TripScore{})
	// Mirrors CRG Team ADD_TRIP: leaving a trip while nobody holds lead ends this jammer's eligibility.
	if !score.ImmediateScoring && !score.Lead && !g.jamScores[jam].teams[otherTeamIndex(team)].Lead {
		score.Lost = true
	}
	return nil
}

func (g *Game) RecordStarPass(jam JamID, team TeamSide, trip int) error {
	score, err := g.currentScoringTeam(jam, team)
	if err != nil {
		return err
	}
	if score.StarPassTrip != 0 {
		if score.StarPassTrip == trip {
			return nil
		}
		return ErrStarAlreadyPassed
	}
	if trip < score.FirstTrip || trip > len(score.Trips) {
		return ErrInvalidTrip
	}
	score.StarPassTrip = trip
	for next := trip; next < len(score.Trips); next++ {
		score.Trips[next] = TripScore{AfterStarPass: score.Trips[next].BeforeStarPass}
	}
	// Mirrors CRG Team STAR_PASS: removing the star loses lead, and on the initial trip it also ends eligibility.
	if !score.ImmediateScoring && (score.Lead || (len(score.Trips) == 1 && !g.jamScores[jam].teams[otherTeamIndex(team)].Lead)) {
		score.Lost = true
	}
	return nil
}

// Lost stays set, as in CRG Team.setStarPass(false); the scorekeeper clears it with SetLost if the pass never happened.
func (g *Game) ClearStarPass(jam JamID, team TeamSide) error {
	score, err := g.currentScoringTeam(jam, team)
	if err != nil {
		return err
	}
	if score.StarPassTrip == 0 {
		return nil
	}
	for trip := score.StarPassTrip - 1; trip < len(score.Trips); trip++ {
		score.Trips[trip] = TripScore{BeforeStarPass: score.Trips[trip].BeforeStarPass + score.Trips[trip].AfterStarPass}
	}
	score.StarPassTrip = 0
	return nil
}

func (g *Game) RemoveScoringTrip(jam JamID, team TeamSide, trip int) error {
	score, err := g.currentScoringTeam(jam, team)
	if err != nil {
		return err
	}
	if trip < score.FirstTrip || trip > len(score.Trips) {
		return ErrInvalidTrip
	}
	removed := score.Trips[trip-1]
	if trip == len(score.Trips) && trip == score.FirstTrip {
		// Mirrors CRG ScoringTrip REMOVE: the only trip of a scorecard stays and is zeroed.
		score.Trips[trip-1] = TripScore{}
	} else {
		// JamLine delta: CRG lets a later trip's points renumber onto the initial trip; JamLine keeps the initial trip scoreless outside immediate scoring.
		if trip == 1 && !score.ImmediateScoring && score.Trips[1] != (TripScore{}) {
			return ErrInvalidTripScore
		}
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
	score, err := g.currentScoringTeam(jam, team)
	if err != nil {
		return err
	}
	return g.setTripScore(score, team, trip, points)
}

func (g *Game) CorrectTripScore(serverNowMs int64, jam JamID, team TeamSide, trip int, points TripScore) error {
	// Use server receipt time so a replay cannot backdate a correction into a closed window.
	if serverNowMs < g.lastCommandMs {
		return ErrStaleTransition
	}
	score, err := g.scoringTeam(jam, team)
	if err != nil {
		return err
	}
	if jam != g.currentJamID() {
		if jam != g.previousJamID || g.state.Phase != PhaseJam || g.state.JamClock.ComputeDisplayMs(serverNowMs) == 0 {
			return ErrScoreCorrectionClosed
		}
		if g.state.Period == g.rules.Periods && g.state.PeriodClock.ComputeDisplayMs(serverNowMs) < g.rules.LateScoreCorrectionThresholdMs {
			return ErrScoreCorrectionClosed
		}
	}
	return g.setTripScore(score, team, trip, points)
}

func (g *Game) setTripScore(score *TeamJamScore, team TeamSide, trip int, points TripScore) error {
	if trip < score.FirstTrip || trip > len(score.Trips) {
		return ErrInvalidTrip
	}
	if points.BeforeStarPass < 0 || points.BeforeStarPass > g.rules.MaxPointsPerTrip ||
		points.AfterStarPass < 0 || points.AfterStarPass > g.rules.MaxPointsPerTrip-points.BeforeStarPass {
		return ErrInvalidTripScore
	}
	if trip == 1 && !score.ImmediateScoring && (points.BeforeStarPass != 0 || points.AfterStarPass != 0) {
		return ErrInvalidTripScore
	}
	if (score.StarPassTrip == 0 || trip < score.StarPassTrip) && points.AfterStarPass != 0 {
		return ErrInvalidTripScore
	}
	if score.StarPassTrip != 0 && trip > score.StarPassTrip && points.BeforeStarPass != 0 {
		return ErrInvalidTripScore
	}
	previous := score.Trips[trip-1]
	delta := (points.BeforeStarPass + points.AfterStarPass) - (previous.BeforeStarPass + previous.AfterStarPass)
	teamIndex := team - Home
	if delta > math.MaxInt-g.teamPoints[teamIndex] {
		return ErrScoreOverflow
	}
	score.Trips[trip-1] = points
	g.teamPoints[teamIndex] += delta
	return nil
}

func (g *Game) currentScoringTeam(jam JamID, team TeamSide) (*TeamJamScore, error) {
	if jam != g.currentJamID() {
		return nil, ErrNotCurrentJam
	}
	return g.scoringTeam(jam, team)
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
