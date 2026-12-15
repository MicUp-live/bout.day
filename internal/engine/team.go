package engine

import (
	"errors"
	"slices"
)

type TeamSide uint8

const (
	Home TeamSide = iota + 1
	Away
)

var ErrUnknownTeam = errors.New("scoring command targets neither team in the bout")

type BoutScore struct {
	Home int
	Away int
}

func (g *Game) Score() BoutScore {
	return BoutScore{Home: g.teamPoints[0], Away: g.teamPoints[1]}
}

func (g *Game) TeamJamScore(jam JamID, team TeamSide) (TeamJamScore, bool) {
	score, err := g.scoringTeam(jam, team)
	if err != nil {
		return TeamJamScore{}, false
	}
	return score.clone(), true
}

func (s TeamJamScore) clone() TeamJamScore {
	s.Trips = slices.Clone(s.Trips)
	s.Scored = slices.Clone(s.Scored)
	return s
}
