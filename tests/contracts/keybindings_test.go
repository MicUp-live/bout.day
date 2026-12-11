package contracts

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"jamline/internal/service"
	"jamline/internal/store/sqlite"
)

const keybindingsPath = "/api/auth/keybindings"

type keybindingsBody struct {
	Bindings  map[string]string `json:"bindings"`
	UpdatedAt *time.Time        `json:"updated_at"`
}

func (o *owner) keybindings(t *testing.T) keybindingsBody {
	t.Helper()
	var out keybindingsBody
	o.into(o.get(keybindingsPath), &out)
	return out
}

func (o *owner) putKeybindings(body any) response {
	return o.do(http.MethodPut, keybindingsPath, nil, body)
}

// Story: shortcuts follow a Head NSO account, so a browser without a session cookie can neither read nor save them, and a
// cross-site page cannot overwrite them with the HNSO's cookie.
func TestKeybindingsRequireASignedInHeadNSO(t *testing.T) {
	b := newBackend(t)
	volunteer := b.browser(t)
	if r := volunteer.get(keybindingsPath); r.status != http.StatusUnauthorized || r.code() != "UNAUTHORIZED" {
		t.Fatalf("anonymous GET must 401 UNAUTHORIZED, got %d %s", r.status, r.raw)
	}
	if r := volunteer.do(http.MethodPut, keybindingsPath, nil, map[string]string{"sbo.toggle_jam": "F13"}); r.status != http.StatusUnauthorized || r.code() != "UNAUTHORIZED" {
		t.Fatalf("anonymous PUT must 401 UNAUTHORIZED, got %d %s", r.status, r.raw)
	}
	hnso := b.newOwner(t)
	csrf := map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}
	if r := hnso.do(http.MethodPut, keybindingsPath, csrf, map[string]string{"sbo.toggle_jam": "F13"}); r.status != http.StatusForbidden || r.code() != "CSRF_REJECTED" {
		t.Fatalf("cross-site PUT must 403 CSRF_REJECTED, got %d %s", r.status, r.raw)
	}
	if got := hnso.keybindings(t); len(got.Bindings) != 0 || got.UpdatedAt != nil {
		t.Fatalf("rejected writes must not save anything, got %+v", got)
	}
}

// Story: a Head NSO with no saved shortcuts gets an empty map and a null updated_at, which tells the browser to keep its
// local defaults. Saving replaces the whole map, survives later requests, and never leaks into another account.
func TestKeybindingsPersistPerHeadNSOAndPutReplacesTheMap(t *testing.T) {
	b := newBackend(t)
	alice := b.newOwner(t)
	bob := b.newOwner(t)

	if r := alice.get(keybindingsPath); r.status != http.StatusOK || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("GET must 200 with Cache-Control: no-store, got %d %q", r.status, r.header.Get("Cache-Control"))
	}
	if got := alice.keybindings(t); got.Bindings == nil || len(got.Bindings) != 0 || got.UpdatedAt != nil {
		t.Fatalf("no saved row must read as {bindings: {}, updated_at: null}, got %+v", got)
	}

	rig := map[string]string{"sbo.toggle_jam": "F13", "sbo.undo": "Ctrl+Shift+KeyZ", "sbo.period_plus_1s": "", "sk.home_lead": "KeyQ"}
	r := alice.putKeybindings(rig)
	var saved keybindingsBody
	alice.into(r, &saved)
	if !maps.Equal(saved.Bindings, rig) || saved.UpdatedAt == nil {
		t.Fatalf("PUT must echo the saved map with updated_at, got %+v", saved)
	}
	if got := alice.keybindings(t); !maps.Equal(got.Bindings, rig) || got.UpdatedAt == nil {
		t.Fatalf("saved shortcuts must survive a later request, got %+v", got)
	}

	replacement := map[string]string{"sbo.toggle_jam": "Space"}
	alice.into(alice.putKeybindings(replacement), &saved)
	if got := alice.keybindings(t); !maps.Equal(got.Bindings, replacement) {
		t.Fatalf("PUT replaces the whole map rather than merging, got %+v", got.Bindings)
	}
	alice.into(alice.putKeybindings(map[string]string{}), &saved)
	if got := alice.keybindings(t); len(got.Bindings) != 0 || got.UpdatedAt == nil {
		t.Fatalf("an empty map is a saved reset to defaults, got %+v", got)
	}

	if got := bob.keybindings(t); len(got.Bindings) != 0 || got.UpdatedAt != nil {
		t.Fatalf("another HNSO must not see Alice's shortcuts, got %+v", got)
	}
}

// Story: the server refuses shortcut maps the stations could not use: unknown actions, combos that are not one
// layout-independent key with ordered modifiers, one combo on two actions, non-string values, and bodies over 4 KiB.
// A refused PUT leaves the saved map untouched.
func TestKeybindingsRejectMapsTheStationsCannotUse(t *testing.T) {
	b := newBackend(t)
	hnso := b.newOwner(t)
	kept := map[string]string{"sbo.toggle_jam": "F13"}
	var saved keybindingsBody
	hnso.into(hnso.putKeybindings(kept), &saved)

	oversized := map[string]string{"sbo.toggle_jam": "F13", "padding": strings.Repeat("x", service.MaxKeybindingsBytes)}
	cases := []struct {
		name string
		body any
		code string
	}{
		{"unknown action", map[string]string{"sbo.self_destruct": "KeyX"}, "INVALID_KEYBINDINGS"},
		{"key value instead of code", map[string]string{"sbo.undo": "z"}, "INVALID_KEYBINDINGS"},
		{"modifier out of order", map[string]string{"sbo.undo": "Shift+Ctrl+KeyZ"}, "INVALID_KEYBINDINGS"},
		{"repeated modifier", map[string]string{"sbo.undo": "Ctrl+Ctrl+KeyZ"}, "INVALID_KEYBINDINGS"},
		{"modifier alone", map[string]string{"sbo.undo": "ShiftLeft"}, "INVALID_KEYBINDINGS"},
		{"escape is reserved", map[string]string{"sbo.undo": "Escape"}, "INVALID_KEYBINDINGS"},
		{"duplicate combo", map[string]string{"sbo.toggle_jam": "F13", "sk.home_lead": "F13"}, "INVALID_KEYBINDINGS"},
		{"null body", json.RawMessage("null"), "INVALID_KEYBINDINGS"},
		{"array body", []string{"F13"}, "INVALID_REQUEST"},
		{"non-string combo", map[string]any{"sbo.toggle_jam": 13}, "INVALID_REQUEST"},
		{"over 4 KiB", oversized, "INVALID_REQUEST"},
	}
	for _, c := range cases {
		r := hnso.putKeybindings(c.body)
		if r.status != http.StatusBadRequest || r.code() != c.code {
			t.Fatalf("%s: want 400 %s, got %d %s", c.name, c.code, r.status, r.raw)
		}
		if msg, _ := r.body["message"].(string); msg == "" {
			t.Fatalf("%s: refusal must explain itself in message, got %s", c.name, r.raw)
		}
	}
	if got := hnso.keybindings(t); !maps.Equal(got.Bindings, kept) {
		t.Fatalf("refused PUTs must leave the saved map alone, got %+v", got.Bindings)
	}
	full := map[string]string{}
	for i, id := range service.KeybindingActionIDs {
		code := "Key" + string(rune('A'+i%26))
		if i >= 26 {
			code = "F" + strconv.Itoa(13+i-26)
		}
		full[id] = "Ctrl+Alt+Shift+Meta+" + code
	}
	if r := hnso.putKeybindings(full); r.status != http.StatusOK {
		t.Fatalf("every action bound with all four modifiers must fit under 4 KiB, got %d %s", r.status, r.raw)
	}
}

// Story: the Go allowlist and the web registry are one list. Adding an action to the stations without the server (or the
// reverse) fails here instead of silently refusing an HNSO's saved shortcuts, and both sides share one combo grammar.
func TestKeybindingRegistryMatchesTheWebStations(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "state", "keybindings.js"))
	must(t, err)
	src := string(raw)
	var web []string
	for _, m := range regexp.MustCompile(`\bid: '([a-z0-9_.]+)'`).FindAllStringSubmatch(src, -1) {
		web = append(web, m[1])
	}
	goIDs := slices.Clone(service.KeybindingActionIDs)
	slices.Sort(goIDs)
	slices.Sort(web)
	if !slices.Equal(goIDs, web) {
		t.Fatalf("action ids drifted:\n go: %v\nweb: %v", goIDs, web)
	}
	for _, pattern := range append([]string{service.KeyModifierPattern}, service.KeyCodePatterns...) {
		if !strings.Contains(src, "/"+pattern+"/") {
			t.Fatalf("web/src/state/keybindings.js must embed the key combo pattern %s verbatim", pattern)
		}
	}
	if !strings.Contains(src, "'"+service.KeyNamedCodes+"'") {
		t.Fatal("web/src/state/keybindings.js must embed service.KeyNamedCodes verbatim")
	}
}

// Story: an offline jamline.db keeps an HNSO's shortcuts across restarts, and right-to-forget erases them with the account.
func TestLocalSQLiteKeepsKeybindingsAndErasesThemWithTheAccount(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "jamline.db")
	open := func() (*sqlite.Repository, *service.Service) {
		repo, err := sqlite.Open(ctx, dbPath)
		must(t, err)
		svc, err := service.New(service.Config{Repo: repo, Broadcaster: &recordingBroadcaster{}, TokenKey: []byte("0123456789abcdef0123456789abcdef")})
		must(t, err)
		return repo, svc
	}
	repo, svc := open()
	user, err := svc.Register(ctx, "keys-hnso", "super-secret-pass")
	must(t, err)
	sess := service.Session{UserID: user.ID}
	rig := map[string]string{"sbo.toggle_jam": "F13"}
	_, err = svc.SaveKeybindings(ctx, sess, rig)
	must(t, err)
	must(t, repo.Close())

	repo, svc = open()
	defer func() { _ = repo.Close() }()
	got, err := svc.Keybindings(ctx, sess)
	must(t, err)
	if !maps.Equal(got.Bindings, rig) || got.UpdatedAt == nil {
		t.Fatalf("shortcuts must survive a restart, got %+v", got)
	}
	must(t, svc.DeleteAccount(ctx, sess, "keys-hnso"))
	got, err = svc.Keybindings(ctx, sess)
	must(t, err)
	if len(got.Bindings) != 0 || got.UpdatedAt != nil {
		t.Fatalf("account deletion must erase saved shortcuts, got %+v", got)
	}
}
