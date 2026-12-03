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
	score, ok := g.jamScores[jam]
	if !ok || (team != Home && team != Away) {
		return TeamJamScore{}, false
	}
	teamScore := score.teams[team-Home]
	teamScore.Trips = slices.Clone(teamScore.Trips)
	return teamScore, true
}
