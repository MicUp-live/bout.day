package web

import _ "embed"

//go:embed src/state/ruleset-wire-defaults.json
var rulesetWireDefaults string

func RulesetWireDefaults() string { return rulesetWireDefaults }
