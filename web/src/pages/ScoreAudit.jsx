import { useEffect, useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { get, post, randomId } from '../state/api.js';
import { formatClock } from '../state/optimisticReducer.js';
import { roleNames } from './nso/roles.js';
import './ScoreAudit.css';

const action = {
  correct_trip_score: 'Corrected trip',
  set_trip_score: 'Replaced score',
  remove_scoring_trip: 'Removed trip',
};
const jamKey = (entry) => `${entry.period}:${entry.jam}`;
const flagged = (entry) => entry.late || entry.timing_uncertain;
function actor({ actor_name: name, actor_role: role, actor_user_id: id }) {
  const label = roleNames[role] ?? role;
  if (name && name !== label) return `${name} · ${label}`;
  return id ? `${label} · #${id.slice(-6)}` : label;
}
const timestamp = (ms) => ms ? new Date(ms).toISOString().replace('T', ' ').replace('Z', '') : 'Unknown';
const points = (p) => `${p.before_star_pass} + ${p.after_star_pass}`;

function NoteForm({ entry, path, token, busy, onSaved }) {
  const draft = useSignal('');
  const attempt = useRef(null);
  const error = useSignal('');
  const save = async (event) => {
    event.preventDefault();
    const note = draft.value.trim();
    if (!note || busy.value) return;
    // A lost response can hide a committed append. Retry the same text with the same key.
    if (attempt.current?.note !== note) attempt.current = { note, key: randomId() };
    busy.value = 'saving';
    error.value = '';
    try {
      const saved = await post(`${path}/${encodeURIComponent(entry.event_id)}/notes`, { note }, {
        token, headers: { 'Idempotency-Key': attempt.current.key },
      });
      onSaved(saved);
      draft.value = '';
      attempt.current = null;
    } catch (err) {
      error.value = `Could not save note: ${err.message}`;
    } finally {
      busy.value = '';
    }
  };
  return (
    <form class="stack" onSubmit={save}>
      <label class="stack">
        Optional note
        <textarea rows="2" maxLength="500" value={draft.value} disabled={!!busy.value} onInput={(e) => (draft.value = e.currentTarget.value)} />
      </label>
      {error.value && <span class="error" role="alert">{error.value}</span>}
      <button class="btn-compact" type="submit" disabled={!!busy.value || !draft.value.trim()}>Add note</button>
    </form>
  );
}

function Correction({ entry, team }) {
  return (
    <>
      <div class="row">
        <strong>{team} · P{entry.period} J{entry.jam} T{entry.trip}</strong>
        {entry.late && <span class="badge error">Late</span>}
        {entry.timing_uncertain && <span class="badge error">Timing uncertain</span>}
      </div>
      <div>
        {action[entry.type] ?? entry.type} · {actor(entry)}<br />
        Trip (before + after star pass): {points(entry.before_points)} → {entry.type === 'remove_scoring_trip' ? 'removed' : points(entry.after_points)}<br />
        <strong>Team total: {entry.before_total} → {entry.after_total}</strong>
      </div>
      <div class="muted">
        During P{entry.action_period} J{entry.action_jam} · {entry.action_phase.replaceAll('_', ' ')} · Period clock {formatClock(entry.period_clock_ms)}<br />
        Entered (UTC): {timestamp(entry.entered_at_ms)}<br />
        Applied (UTC): {timestamp(entry.applied_at_ms)}<br />
        Received (UTC): {timestamp(entry.received_at_ms)}
      </div>
      {entry.notes.map((note) => (
        <div key={note.event_id}>
          <small>{actor(note)} · {timestamp(note.created_at_ms)} UTC</small>
          <div class="score-audit-note">{note.note}</div>
        </div>
      ))}
    </>
  );
}

export function ScoreAudit({ boutId, token, teams, flaggedOnly = false }) {
  const path = `/api/bouts/${boutId}/score-audit`;
  const entries = useSignal([]);
  const busy = useSignal('loading');
  const error = useSignal('');
  const team = useSignal('');
  const jam = useSignal('');
  const load = async () => {
    busy.value = 'loading';
    error.value = '';
    try {
      const audit = await get(path, { token });
      entries.value = flaggedOnly ? audit.entries.filter(flagged) : audit.entries;
    } catch (err) {
      error.value = `Could not load score corrections: ${err.message}`;
    } finally {
      busy.value = '';
    }
  };
  useEffect(() => { void load(); }, [path, token, flaggedOnly]);
  const append = (note) => {
    entries.value = entries.value.map((entry) => {
      if (entry.event_id !== note.correction_id || entry.notes.some((n) => n.event_id === note.event_id)) return entry;
      return { ...entry, notes: [...entry.notes, note] };
    });
  };
  const matches = (entry) => (!team.value || entry.team === team.value) && (!jam.value || jamKey(entry) === jam.value);
  const hasMatches = entries.value.some(matches);
  const jams = new Map(entries.value.map((entry) => [jamKey(entry), `P${entry.period} J${entry.jam}`]));
  return (
    <section class="stack score-audit" aria-label="Correction timeline">
      <div class="row">
        {flaggedOnly ? <strong>Flagged score corrections</strong> : (
          <>
            <label class="stack">Team
              <select value={team.value} onChange={(e) => (team.value = e.currentTarget.value)}>
                <option value="">Both teams</option>
                <option value="home">{teams.home}</option>
                <option value="away">{teams.away}</option>
              </select>
            </label>
            <label class="stack">Period / jam
              <select value={jam.value} onChange={(e) => (jam.value = e.currentTarget.value)}>
                <option value="">All jams</option>
                {[...jams].map(([key, label]) => <option key={key} value={key}>{label}</option>)}
              </select>
            </label>
          </>
        )}
        <button type="button" class="btn-compact" disabled={!!busy.value} onClick={load}>Refresh</button>
      </div>
      {busy.value === 'loading' && <span role="status">Loading corrections…</span>}
      {error.value && <span class="error" role="alert">{error.value}</span>}
      {!busy.value && !error.value && !hasMatches && (
        <span class="muted">{flaggedOnly ? 'No late or uncertain corrections.' : 'No matching corrections.'}</span>
      )}
      {entries.value.length > 0 && (
        <ol hidden={!hasMatches} class={hasMatches ? 'stack list-reset' : ''}>
          {entries.value.map((entry) => (
            <li key={entry.event_id} hidden={!matches(entry)}>
              <div class="stack">
                <Correction entry={entry} team={teams[entry.team]} />
                {!flaggedOnly && <NoteForm entry={entry} path={path} token={token} busy={busy} onSaved={append} />}
              </div>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}
