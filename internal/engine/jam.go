package engine

import (
	"errors"
	"math"
)

var (
	ErrInvalidTripLimit  = errors.New("maximum points per trip cannot be negative")
	ErrUnknownJam        = errors.New("jam has not started")
	ErrNotCurrentJam     = errors.New("scoring command targets a different jam")
	ErrInvalidTrip       = errors.New("scoring command targets an unavailable trip")
	ErrInvalidTripScore  = errors.New("points are incompatible with the scoring trip")
	ErrScoreOverflow     = errors.New("team score would exceed the maximum representable score")
	ErrStarAlreadyPassed = errors.New("the team has already passed the star in this jam")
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
	StarPassTrip int
	Trips        []TripScore
}

type jamScore struct {
	teams [2]TeamJamScore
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
	if g.state.Phase != PhaseJam {
		return ErrInvalidTransition
	}
	score.Trips = append(score.Trips, TripScore{})
	return nil
}

func (g *Game) RecordStarPass(jam JamID, team TeamSide, trip int) error {
	score, err := g.scoringTeam(jam, team)
	if err != nil {
		return err
	}
	if score.StarPassTrip != 0 {
		if score.StarPassTrip == trip {
			return nil
		}
		return ErrStarAlreadyPassed
	}
	if trip < 1 || trip > len(score.Trips) {
		return ErrInvalidTrip
	}
	score.StarPassTrip = trip
	for next := trip; next < len(score.Trips); next++ {
		score.Trips[next] = TripScore{AfterStarPass: score.Trips[next].BeforeStarPass}
	}
	return nil
}

func (g *Game) SetTripScore(jam JamID, team TeamSide, trip int, points TripScore) error {
	score, err := g.scoringTeam(jam, team)
	if err != nil {
		return err
	}
	if trip < 1 || trip > len(score.Trips) {
		return ErrInvalidTrip
	}
	if points.BeforeStarPass < 0 || points.BeforeStarPass > g.rules.MaxPointsPerTrip ||
		points.AfterStarPass < 0 || points.AfterStarPass > g.rules.MaxPointsPerTrip-points.BeforeStarPass {
		return ErrInvalidTripScore
	}
	if trip == 1 && (points.BeforeStarPass != 0 || points.AfterStarPass != 0) {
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

func (g *Game) scoringTeam(jam JamID, team TeamSide) (*TeamJamScore, error) {
	if jam != g.currentJamID() {
		return nil, ErrNotCurrentJam
	}
	if team != Home && team != Away {
		return nil, ErrUnknownTeam
	}
	score, ok := g.jamScores[jam]
	if !ok {
		return nil, ErrUnknownJam
	}
	return &score.teams[team-Home], nil
}
