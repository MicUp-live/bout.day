package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"jamline/internal/store"
)

// KeybindingActionIDs must match the ids in web/src/state/keybindings.js; a contract test fails when they drift.
var KeybindingActionIDs = []string{
	"sbo.toggle_jam", "sbo.toggle_official_timeout", "sbo.undo", "sbo.period_plus_1s", "sbo.period_minus_1s",
	"sbo.start_jam", "sbo.end_jam", "sbo.official_timeout", "sbo.end_timeout",
	"sbo.home_timeout", "sbo.away_timeout", "sbo.home_review", "sbo.away_review",
	"sk.home_lead", "sk.home_lost", "sk.home_calloff", "sk.home_star_pass",
	"sk.home_plus_1", "sk.home_minus_1", "sk.home_trip_4", "sk.home_next_trip",
	"sk.away_lead", "sk.away_lost", "sk.away_calloff", "sk.away_star_pass",
	"sk.away_plus_1", "sk.away_minus_1", "sk.away_trip_4", "sk.away_next_trip",
}

// A combo is optional modifiers in Ctrl+Alt+Shift+Meta order followed by one layout-independent KeyboardEvent.code; Escape
// and Tab stay reserved for leaving capture and moving focus. web/src/state/keybindings.js embeds these pieces verbatim.
const (
	KeyModifierPattern = `^(Ctrl[+])?(Alt[+])?(Shift[+])?(Meta[+])?`
	KeyNamedCodes      = "NumpadAdd NumpadSubtract NumpadMultiply NumpadDivide NumpadDecimal NumpadEnter " +
		"ArrowUp ArrowDown ArrowLeft ArrowRight Space Enter Backspace Delete Insert Home End PageUp PageDown " +
		"Minus Equal BracketLeft BracketRight Backslash Semicolon Quote Backquote Comma Period Slash IntlBackslash"
)

var KeyCodePatterns = []string{`^Key[A-Z]$`, `^Digit\d$`, `^F([1-9]|1\d|2[0-4])$`, `^Numpad\d$`}

const MaxKeybindingsBytes = 4 << 10

var (
	ErrInvalidKeybindings = errors.New("invalid keyboard shortcuts")
	keyModifierRe         = regexp.MustCompile(KeyModifierPattern)
	keyCodeRes            = compilePatterns(KeyCodePatterns)
	keyNamedCodes         = strings.Fields(KeyNamedCodes)
)

type KeybindingsView struct {
	Bindings  map[string]string `json:"bindings"`
	UpdatedAt *time.Time        `json:"updated_at"`
}

func compilePatterns(patterns []string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(patterns))
	for i, p := range patterns {
		out[i] = regexp.MustCompile(p)
	}
	return out
}

func validKeyCombo(combo string) bool {
	code := keyModifierRe.ReplaceAllString(combo, "")
	if slices.Contains(keyNamedCodes, code) {
		return true
	}
	return slices.ContainsFunc(keyCodeRes, func(re *regexp.Regexp) bool { return re.MatchString(code) })
}

func ValidateKeybindings(bindings map[string]string) error {
	if bindings == nil {
		return fmt.Errorf("%w: send a JSON object of action id to key combo", ErrInvalidKeybindings)
	}
	owner := make(map[string]string, len(bindings))
	ids := make([]string, 0, len(bindings))
	for id := range bindings {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		combo := bindings[id]
		if !slices.Contains(KeybindingActionIDs, id) {
			return fmt.Errorf("%w: unknown action %q", ErrInvalidKeybindings, id)
		}
		if combo == "" {
			continue
		}
		if !validKeyCombo(combo) {
			return fmt.Errorf("%w: %q is not a key combo like Ctrl+Shift+KeyT or F13", ErrInvalidKeybindings, combo)
		}
		if other, dup := owner[combo]; dup {
			return fmt.Errorf("%w: %s is bound to both %s and %s", ErrInvalidKeybindings, combo, other, id)
		}
		owner[combo] = id
	}
	return nil
}

func (s *Service) Keybindings(ctx context.Context, sess Session) (KeybindingsView, error) {
	out := KeybindingsView{Bindings: map[string]string{}}
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		row, err := tx.UserKeybindings(ctx, sess.UserID)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		bindings := map[string]string{}
		if err := json.Unmarshal([]byte(row.BindingsJSON), &bindings); err != nil {
			return err
		}
		updated := row.UpdatedAt.UTC()
		out = KeybindingsView{Bindings: bindings, UpdatedAt: &updated}
		return nil
	})
	return out, err
}

func (s *Service) SaveKeybindings(ctx context.Context, sess Session, bindings map[string]string) (KeybindingsView, error) {
	if err := ValidateKeybindings(bindings); err != nil {
		return KeybindingsView{}, err
	}
	raw, err := json.Marshal(bindings)
	if err != nil {
		return KeybindingsView{}, err
	}
	if err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.UpsertUserKeybindings(ctx, sess.UserID, string(raw))
	}); err != nil {
		return KeybindingsView{}, err
	}
	return s.Keybindings(ctx, sess)
}
