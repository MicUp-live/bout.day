import { useEffect } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { get } from '../state/api.js';

const mutations = { record_penalty: 'Created', edit_penalty: 'Edited', remove_penalty: 'Deleted' };

function ActivityRow({ entry, numberOf }) {
  const c = entry.command;
  const prev = entry.previous_penalty;
  const penalty = (p) => `${p.team} #${numberOf(p.team, p.skater_id)} ${p.code} (P${p.period} J${p.jam})`;
  return <li class="stack" style={{ overflowWrap: 'anywhere' }}>
    <div>
      <strong>{mutations[entry.type] ?? entry.type.replaceAll('_', ' ')}</strong>
      {entry.penalty_id && ` · penalty ${entry.penalty_id}`}
      {entry.box_trip_id && ` · box trip ${entry.box_trip_id}`}
      {entry.jam > 0 && ` · P${entry.period} J${entry.jam}`}
    </div>
    {mutations[entry.type] ? <span>
      {prev && penalty(prev)}{prev && c.code && ' → '}{c.code && penalty(c)}
    </span> : <details><summary>Command</summary><code>{JSON.stringify(c)}</code></details>}
    <span class="muted">{new Date(entry.created_at_ms).toLocaleString()} · {entry.actor_name} ({entry.actor_role}) {entry.actor_user_id && `#${entry.actor_user_id.slice(-6)}`}</span>
    {entry.exceptions?.length > 0 && <span class="eligibility-warning">{entry.exceptions.join(', ').replaceAll('_', ' ')}</span>}
  </li>;
}

export function BoutActivity({ boutId, token, onBack, numberOf, penaltyHistory, penalties }) {
  const filter = useSignal(penaltyHistory ? 'domain=penalty' : '');
  const cursors = useSignal([0]);
  const page = useSignal(null);
  const error = useSignal('');
  const query = filter.value;
  const history = cursors.value;
  useEffect(() => {
    const controller = new AbortController();
    page.value = null;
    error.value = '';
    get(`/api/bouts/${boutId}/audit?${query}&after=${history[history.length - 1]}`, { token, signal: controller.signal })
      .then((data) => { if (!controller.signal.aborted) page.value = data; })
      .catch((err) => { if (!controller.signal.aborted) error.value = err.message; });
    return () => controller.abort();
  }, [boutId, token, query, history, penalties]);

  return <section class="stack card" aria-label={penaltyHistory ? 'Penalty history' : 'Activity / Audit Log'}>
    <div class="row">
      {onBack && <button type="button" onClick={onBack}>← Crew</button>}
      <h2>{penaltyHistory ? 'Penalty history' : 'Activity / Audit Log'}</h2>
    </div>
    {!penaltyHistory && <form class="row" onSubmit={(e) => {
      e.preventDefault();
      filter.value = new URLSearchParams(new FormData(e.currentTarget)).toString();
      cursors.value = [0];
    }}>
      <label>Domain <select name="domain"><option value="">All</option>
        {['bout', 'clock', 'score', 'lineup', 'box', 'penalty'].map((d) => <option key={d}>{d}</option>)}
      </select></label>
      <label>Actor <input name="actor" placeholder="Name or role" /></label>
      <label>Period <input type="number" name="period" min="1" style={{ width: '5em' }} /></label>
      <label>Jam <input type="number" name="jam" min="1" style={{ width: '5em' }} /></label>
      <label><input type="checkbox" name="exceptions" value="true" /> Exceptions only</label>
      <button type="submit">Apply filters</button>
    </form>}
    {error.value && <p role="alert">{error.value}</p>}
    {page.value?.events.length === 0 && <p>No matching events.</p>}
    <ol class="stack">{page.value?.events.map((entry) => <ActivityRow key={entry.event_id} entry={entry} numberOf={numberOf} />)}</ol>
    <div class="row">
      <button type="button" onClick={() => { cursors.value = [...history]; }}>Refresh activity</button>
      {history.length > 1 && <button type="button" onClick={() => { cursors.value = history.slice(0, -1); }}>Previous page</button>}
      {page.value?.next && <button type="button" onClick={() => { cursors.value = [...history, page.value.next]; }}>Next page</button>}
    </div>
  </section>;
}
