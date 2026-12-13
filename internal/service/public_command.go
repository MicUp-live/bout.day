package service

import (
	"bytes"
	"encoding/json"

	"jamline/web"
)

var publicRulesetDefaults = func() map[string]json.RawMessage {
	var defaults map[string]json.RawMessage
	if err := json.Unmarshal([]byte(web.RulesetWireDefaults()), &defaults); err != nil {
		panic(err)
	}
	return defaults
}()

type publicCommandResult struct{ CommandResult }

func (r CommandResult) public() publicCommandResult {
	r.ActorRole = ""
	return publicCommandResult{r}
}

func (r publicCommandResult) MarshalJSON() ([]byte, error) {
	rules, err := json.Marshal(r.State.Ruleset)
	if err != nil {
		return nil, err
	}
	var overrides map[string]json.RawMessage
	if err := json.Unmarshal(rules, &overrides); err != nil {
		return nil, err
	}
	// A tab may miss a ruleset change, so each event carries every value that differs from its built-in defaults.
	for key, value := range overrides {
		if bytes.Equal(value, publicRulesetDefaults[key]) {
			delete(overrides, key)
		}
	}

	type publicState struct {
		Snapshot
		Ruleset map[string]json.RawMessage `json:"ruleset,omitempty"`
	}
	return json.Marshal(struct {
		CommandResult
		State publicState `json:"state"`
	}{r.CommandResult, publicState{r.State, overrides}})
}
