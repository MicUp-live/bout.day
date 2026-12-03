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
