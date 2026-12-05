import { useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { pinnedTeam } from './roles.js';

export function lineupTarget(s) {
  if (s.phase === 'scheduled') return { period: 1, jam: 1 };
  if (s.phase === 'jam') return { period: s.period, jam: s.jam };
  if (s.phase === 'between_periods') return { period: s.period + 1, jam: 1 };
  return { period: s.period, jam: s.jam + 1 };
}

const positions = ['jammer', 'pivot', 'blocker'];

// Plt records who is on the track for the upcoming jam (or the running one), plus jam-stopping skater injuries (3-jam sit-out).
export function Plt({ ctx, role }) {
  const pick = useSignal({});
  const position = useSignal('jammer');
  const injuryDialog = useRef(null);
  const s = ctx.store.state.value;
  const nso = ctx.nso.value;
  if (!s || !nso) return null;
  const team = pinnedTeam[role];
  const roster = nso.teams[team].roster ?? [];
  const ineligible = new Set(s.teams?.[team]?.ineligible_skater_ids ?? []);
  const forfeitWarning = !!s.teams?.[team]?.forfeit_warning;
  const target = lineupTarget(s);
  const canRecordInjury = s.jam > 0 && s.phase !== 'scheduled' && s.phase !== 'regulation_ended';

  const assign = (id) => {
    const next = { ...pick.value };
    if (next[id] === position.value) delete next[id];
    else {
      if (position.value !== 'blocker') for (const k of Object.keys(next)) if (next[k] === position.value) delete next[k];
      next[id] = position.value;
    }
    pick.value = next;
  };
  const byRole = (r) => Object.keys(pick.value).filter((k) => pick.value[k] === r);
  const submit = () => {
    ctx.send({
      type: 'set_jam_lineup', team, ...target,
      lineup: { jammer: byRole('jammer')[0] ?? '', pivot: byRole('pivot')[0] ?? '', blockers: byRole('blocker') },
    });
    pick.value = {};
  };

  const recordInjury = (e) => {
    e.preventDefault();
    const skaterId = new FormData(e.currentTarget).get('skater_id');
    if (skaterId) {
      ctx.send({ type: 'record_skater_injury', team, period: s.period, jam: s.jam, skater_id: skaterId, value: true });
    }
    injuryDialog.current?.close();
  };

  return (
    <section class="stack" aria-label="lineup">
      <div class="row" style={{ justifyContent: 'space-between' }}>
        <h2>Lineup for period {target.period}, jam {target.jam}</h2>
        {canRecordInjury && (
          <button type="button" class="btn-compact danger" onClick={() => injuryDialog.current?.showModal()}>Injury (Sit 3)</button>
        )}
      </div>
      {forfeitWarning && (
        <p class="error" role="alert">Forfeit warning: fewer than 6 eligible skaters remaining.</p>
      )}
      <div class="row" role="radiogroup" aria-label="position">
        {positions.map((p) => (
          <button key={p} type="button" role="radio" aria-checked={position.value === p} onClick={() => (position.value = p)}>{p}</button>
        ))}
      </div>
      <div class="nso-grid skaters">
        {roster.map((sk) => (
          <button key={sk.id} type="button" disabled={ineligible.has(sk.id)} aria-pressed={!!pick.value[sk.id]} onClick={() => assign(sk.id)}>
            <strong>{sk.number}</strong>
            <small>{pick.value[sk.id] ?? sk.name}</small>
          </button>
        ))}
      </div>
      <button class="primary" type="button" disabled={byRole('jammer').length === 0} onClick={submit}>Save lineup</button>
      <dialog ref={injuryDialog} aria-label="record skater injury">
        <form class="stack" onSubmit={recordInjury}>
          <h2>Record Injury (3-Jam Sit-Out)</h2>
          <p class="muted">Marks the skater ineligible for the next 3 jams (and stops the jam if currently running).</p>
          <label class="stack">Injured skater
            <select name="skater_id">
              {roster.map((sk) => (
                <option key={sk.id} value={sk.id}>#{sk.number} {sk.name}</option>
              ))}
            </select>
          </label>
          <div class="row">
            <button type="button" onClick={() => injuryDialog.current?.close()}>Cancel</button>
            <button class="danger" type="submit">Record injury</button>
          </div>
        </form>
      </dialog>
    </section>
  );
}
