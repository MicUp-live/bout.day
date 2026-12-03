package engine

type ClockAnchor struct {
	Running           bool  `json:"running"`
	BaseMs            int64 `json:"base_ms"`
	StartedAtServerMs int64 `json:"started_at_server_ms"`
	MaxMs             int64 `json:"max_ms"`
	CountDown         bool  `json:"count_down"`
}

func (c ClockAnchor) ComputeDisplayMs(serverNowMs int64) int64 {
	if !c.Running {
		return c.BaseMs
	}
	elapsed := max(0, serverNowMs-c.StartedAtServerMs)
	if c.CountDown {
		return max(0, c.BaseMs-elapsed)
	}
	if c.MaxMs > 0 {
		return c.BaseMs + min(elapsed, c.MaxMs-c.BaseMs)
	}
	return c.BaseMs + elapsed
}

func (c ClockAnchor) StartAt(serverNowMs int64) ClockAnchor {
	if !c.Running {
		c.Running = true
		c.StartedAtServerMs = serverNowMs
	}
	return c
}

func (c ClockAnchor) StopAt(serverNowMs int64) ClockAnchor {
	if c.Running {
		c.BaseMs = c.ComputeDisplayMs(serverNowMs)
		c.StartedAtServerMs = 0
		c.Running = false
	}
	return c
}
