package service

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"jamline/internal/engine"
	"jamline/internal/store"
)

type AuditTrail struct {
	BoutID string     `json:"bout_id"`
	Events []TrailRow `json:"events"`
}

type TrailRow struct {
	AuditActor
	EventID     string          `json:"event_id"`
	CreatedAtMs int64           `json:"created_at_ms"`
	Type        string          `json:"type"`
	Payload     json.RawMessage `json:"payload"`
}

func (s *Service) exportAudit(ctx context.Context, token, id string) (AuditTrail, error) {
	var trail AuditTrail
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		_, private, err := s.auditEvents(ctx, tx, token, id)
		if err != nil {
			return err
		}
		trail = AuditTrail{BoutID: id, Events: []TrailRow{}}
		for _, row := range private {
			payload := json.RawMessage(row.PayloadJSON)
			var actor AuditActor
			if err := json.Unmarshal(payload, &actor); err != nil {
				return err
			}
			trail.Events = append(trail.Events, TrailRow{AuditActor: actor, EventID: row.EventID, CreatedAtMs: row.CreatedAtMs, Type: row.EventType, Payload: payload})
		}
		return walkActivity(ctx, tx, id, 0, func(e ActivityEvent) bool {
			trail.Events = append(trail.Events, TrailRow{AuditActor: e.AuditActor, EventID: e.EventID, CreatedAtMs: e.CreatedAtMs, Type: e.Type, Payload: e.raw})
			return true
		})
	})
	if err != nil {
		return AuditTrail{}, err
	}
	slices.SortFunc(trail.Events, func(a, b TrailRow) int {
		if n := cmp.Compare(a.CreatedAtMs, b.CreatedAtMs); n != 0 {
			return n
		}
		return cmp.Compare(a.EventID, b.EventID)
	})
	return trail, nil
}

func csvText(s string) string {
	if strings.IndexAny(strings.TrimSpace(s), "=+-@") == 0 {
		return "'" + s
	}
	return s
}

func (t AuditTrail) csvBytes() ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{"bout_id", "event_id", "created_at_ms", "type", "actor_role", "actor_name", "actor_user_id", "payload_json"}); err != nil {
		return nil, err
	}
	for _, e := range t.Events {
		if err := w.Write([]string{t.BoutID, e.EventID, strconv.FormatInt(e.CreatedAtMs, 10), e.Type, e.ActorRole, csvText(e.ActorName), e.ActorUserID, string(e.Payload)}); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

type ScoreAudit struct {
	BoutID  string            `json:"bout_id"`
	Entries []ScoreAuditEntry `json:"entries"`
}

type AuditActor struct {
	ActorRole   string `json:"actor_role"`
	ActorName   string `json:"actor_name"`
	ActorUserID string `json:"actor_user_id,omitempty"`
}

func auditActor(c Claims) AuditActor {
	a := AuditActor{ActorRole: c.Role, ActorName: c.OfficialName}
	if c.Role == RoleHNSO {
		a.ActorUserID = strings.TrimPrefix(c.DeviceID, "hnso:")
		if c.AuditHandle != "" {
			a.ActorName = c.AuditHandle
		}
	}
	return a
}

type ScoreAuditEntry struct {
	AuditActor
	EventID         string           `json:"event_id"`
	Type            string           `json:"type"`
	Team            string           `json:"team"`
	Period          int              `json:"period"`
	Jam             int              `json:"jam"`
	Trip            int              `json:"trip"`
	BeforePoints    TripPoints       `json:"before_points"`
	AfterPoints     TripPoints       `json:"after_points"`
	BeforeTotal     int              `json:"before_total"`
	AfterTotal      int              `json:"after_total"`
	ActionPhase     engine.GamePhase `json:"action_phase"`
	ActionPeriod    int              `json:"action_period"`
	ActionJam       int              `json:"action_jam"`
	PeriodClockMs   int64            `json:"period_clock_ms"`
	AppliedAtMs     int64            `json:"applied_at_ms"`
	ReceivedAtMs    int64            `json:"received_at_ms"`
	EnteredAtMs     int64            `json:"entered_at_ms,omitempty"`
	Late            bool             `json:"late"`
	TimingUncertain bool             `json:"timing_uncertain"`
	Notes           []ScoreAuditNote `json:"notes"`
}

type ScoreAuditNote struct {
	AuditActor
	EventID      string `json:"event_id"`
	CorrectionID string `json:"correction_id"`
	CreatedAtMs  int64  `json:"created_at_ms"`
	Note         string `json:"note"`
}

func teamTotal(g *engine.Game, team string) int {
	if team == "away" {
		return g.Score().Away
	}
	return g.Score().Home
}

func isScoreAuditCommand(kind string) bool {
	switch kind {
	case "set_trip_score", "correct_trip_score", "remove_scoring_trip":
		return true
	default:
		return false
	}
}

func (s *Service) scoreAuditBefore(g *engine.Game, cmd Command, in commandTxInput, id string) *ScoreAuditEntry {
	if !isScoreAuditCommand(cmd.Type) {
		return nil
	}
	jam := engine.JamID{Period: cmd.Period, Number: cmd.Jam}
	side, _ := parseTeam(cmd.Team)
	card, ok := g.TeamJamScore(jam, side)
	if !ok || cmd.Trip < 1 || cmd.Trip > len(card.Trips) || cmd.Type == "set_trip_score" && !card.TripScored(cmd.Trip) {
		return nil
	}
	before := TripPoints(card.Trips[cmd.Trip-1])
	after := cmd.Points
	if cmd.Type == "remove_scoring_trip" {
		if cmd.Trip == len(card.Trips) && !card.TripScored(cmd.Trip) {
			return nil
		}
		after = TripPoints{}
	} else if before == after {
		return nil
	}
	st := g.State()
	return &ScoreAuditEntry{
		AuditActor: auditActor(in.claims), EventID: id, Type: cmd.Type, Team: cmd.Team, Period: cmd.Period, Jam: cmd.Jam, Trip: cmd.Trip,
		BeforePoints: before, AfterPoints: after, BeforeTotal: teamTotal(g, cmd.Team),
		ActionPhase: st.Phase, ActionPeriod: st.Period, ActionJam: st.Jam, PeriodClockMs: st.PeriodClock.ComputeDisplayMs(cmd.AtMs),
		AppliedAtMs: cmd.AtMs, ReceivedAtMs: in.receivedAtMs, EnteredAtMs: in.enteredAtMs,
		Late:            g.LateScoreCorrection(jam, cmd.AtMs),
		TimingUncertain: in.enteredAtMs == 0 || s.outsideDrift(in.enteredAtMs, in.receivedAtMs),
		Notes:           []ScoreAuditNote{},
	}
}

func auditRowID(eventID string) string {
	return "audit:" + eventID
}

func insertAuditEvent(ctx context.Context, tx store.Tx, kind, id string, ms int64, claims Claims, data any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return tx.InsertEvent(ctx, store.Event{
		BoutID: claims.BoutID, CreatedAtMs: ms, EventID: id, ActorName: claims.OfficialName,
		ActorRole: claims.Role, EventType: kind, PayloadJSON: string(payload),
	})
}

func (s *Service) auditEvents(ctx context.Context, tx store.Tx, token, boutID string) (Claims, []store.Event, error) {
	claims, _, err := s.authorizeNSO(ctx, tx, token, boutID)
	if err != nil {
		return Claims{}, nil, err
	}
	if claims.Role != RoleHNSO {
		return Claims{}, nil, ErrRoleNotPermitted
	}
	rows, err := tx.ScoreAuditEvents(ctx, boutID)
	return claims, rows, err
}

func (s *Service) ScoreAudit(ctx context.Context, token, boutID string) (ScoreAudit, error) {
	var audit ScoreAudit
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		_, events, err := s.auditEvents(ctx, tx, token, boutID)
		if err != nil {
			return err
		}
		audit = ScoreAudit{BoutID: boutID, Entries: []ScoreAuditEntry{}}
		notes := make(map[string][]ScoreAuditNote)
		for _, event := range events {
			switch event.EventType {
			case store.ScoreAuditEvent:
				var entry ScoreAuditEntry
				if err := json.Unmarshal([]byte(event.PayloadJSON), &entry); err != nil {
					return err
				}
				audit.Entries = append(audit.Entries, entry)
			case store.ScoreAuditNoteEvent:
				var note ScoreAuditNote
				if err := json.Unmarshal([]byte(event.PayloadJSON), &note); err != nil {
					return err
				}
				notes[note.CorrectionID] = append(notes[note.CorrectionID], note)
			}
		}
		for i := range audit.Entries {
			entry := &audit.Entries[i]
			entry.Notes = append(entry.Notes, notes[entry.EventID]...)
		}
		return nil
	})
	return audit, err
}

func scoreAuditNoteTime(events []store.Event, eventID string, ms int64) (int64, error) {
	found := false
	for _, event := range events {
		ms = max(ms, event.CreatedAtMs+1)
		if event.EventType == store.ScoreAuditEvent && event.EventID == auditRowID(eventID) {
			found = true
		}
	}
	if !found {
		return 0, ErrNotFound
	}
	return ms, nil
}

func (s *Service) AddScoreAuditNote(ctx context.Context, token, boutID, eventID, text, key string) (ScoreAuditNote, bool, error) {
	if key == "" || len(key) > 200 {
		return ScoreAuditNote{}, false, ErrIdempotencyKeyRequired
	}
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > 500 {
		return ScoreAuditNote{}, false, ErrInvalidInput
	}
	var note ScoreAuditNote
	var replayed bool
	err := s.repo.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		claims, events, err := s.auditEvents(ctx, tx, token, boutID)
		if err != nil {
			return err
		}
		// Fence deletion like HNSO commands, without closing review at finalization.
		if _, err := tx.LockBoutStatus(ctx, boutID); err != nil {
			return err
		}
		now := s.now()
		ms, err := scoreAuditNoteTime(events, eventID, now.UnixMilli())
		if err != nil {
			return err
		}
		rec := store.IdempotencyRecord{Key: "score-note:" + claims.DeviceID + ":" + key, RequestHash: sha256Hex(eventID + "\x00" + text)}
		replayed, err = checkIdempotency(ctx, tx, boutID, rec.Key, rec.RequestHash, now, &note)
		if err != nil || replayed {
			return err
		}
		note = ScoreAuditNote{AuditActor: auditActor(claims), EventID: newUUIDv7(ms), CorrectionID: eventID, CreatedAtMs: ms, Note: text}
		return insertScoreAuditNote(ctx, tx, claims, note, rec)
	})
	return note, replayed, err
}

func insertScoreAuditNote(ctx context.Context, tx store.Tx, claims Claims, note ScoreAuditNote, rec store.IdempotencyRecord) error {
	if err := insertAuditEvent(ctx, tx, store.ScoreAuditNoteEvent, note.EventID, note.CreatedAtMs, claims, note); err != nil {
		return err
	}
	response, err := json.Marshal(note)
	if err != nil {
		return err
	}
	rec.ResponseJSON = string(response)
	return tx.InsertIdempotency(ctx, claims.BoutID, rec)
}
