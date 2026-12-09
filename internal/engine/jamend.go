package engine

// JamLine delta from CRG ScoreBoard: Calloff and Injury are scoresheet recordings only and never stop the jam clock; SBO/JT owns EndJam.
// Match CRG ScoreBoard: allow recording Calloff even if Lead was not tapped first so NSOs are never blocked mid-jam.
func (g *Game) SetCalloff(serverNowMs int64, jam JamID, team TeamSide, calloff bool) error {
	score, err := g.jamEndScore(serverNowMs, jam, team)
	if err != nil {
		return err
	}
	if !calloff {
		score.Calloff = false
		g.lastCommandMs = serverNowMs
		return nil
	}
	g.setInjury(jam, false)
	score.Calloff = true
	g.lastCommandMs = serverNowMs
	return nil
}

// Injury is one call for the whole jam, so CRG TeamJamImpl mirrors it onto both teams; only the flagging team's call-off is cleared.
func (g *Game) SetInjury(serverNowMs int64, jam JamID, team TeamSide, injury bool) error {
	score, err := g.jamEndScore(serverNowMs, jam, team)
	if err != nil {
		return err
	}
	if injury {
		score.Calloff = false
	}
	return g.recordInjury(serverNowMs, jam, injury)
}

// The scoresheet can show both marks, for example when the lead jammer calls off as officials stop the jam for an injury; CRG TeamJam.INJURY leaves Calloff alone.
func (g *Game) SetScoresheetInjury(serverNowMs int64, jam JamID, team TeamSide, injury bool) error {
	if _, err := g.jamEndScore(serverNowMs, jam, team); err != nil {
		return err
	}
	return g.recordInjury(serverNowMs, jam, injury)
}

func (g *Game) recordInjury(serverNowMs int64, jam JamID, injury bool) error {
	g.setInjury(jam, injury)
	g.lastCommandMs = serverNowMs
	return nil
}

func (g *Game) setInjury(jam JamID, injury bool) {
	for i := range g.jamScores[jam].teams {
		g.jamScores[jam].teams[i].Injury = injury
	}
}

func (g *Game) jamEndScore(serverNowMs int64, jam JamID, team TeamSide) (*TeamJamScore, error) {
	if serverNowMs < g.lastCommandMs {
		return nil, ErrStaleTransition
	}
	return g.scoringTeam(jam, team)
}
