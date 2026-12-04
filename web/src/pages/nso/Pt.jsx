import { useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';

const codes = [
  ['B', 'Back block'], ['A', 'High block'], ['L', 'Low block'], ['E', 'Leg block'], ['F', 'Forearm'], ['H', 'Head block'],
  ['X', 'Cut'], ['D', 'Direction'], ['M', 'Multiplayer'], ['U', 'Out of play'], ['4.1.5', 'Illegal procedure'],
  ['P', 'Illegal position'], ['C', 'Illegal contact'], ['N', 'Insubordination'], ['I', 'Interference'], ['G', 'Gross misconduct'],
];

// Pt owns penalties: pick the team and skater, then a code from the dialog.
export function Pt({ ctx }) {
  const team = useSignal('home');
  const skater = useSignal(null);
  const dialog = useRef(null);
  const s = ctx.store.state.value;
  const nso = ctx.nso.value;
  if (!s || !nso) return null;
  const roster = nso.teams[team.value].roster ?? [];
  const counts = s.teams?.[team.value]?.penalty_counts ?? {};
  const jam = s.jam > 0 ? { period: s.period, jam: s.jam } : { period: 1, jam: 1 };

  const choose = (sk) => {
    skater.value = sk;
    dialog.current.showModal();
  };
  const record = (code) => {
    ctx.send({ type: 'record_penalty', team: team.value, skater_id: skater.value.id, code, ...jam });
    dialog.current.close();
  };
  const byPeriod = Object.groupBy(nso.penalties.toReversed(), (p) => `Period ${p.period}`);
  const nameOf = (p) => nso.teams[p.team].roster.find((r) => r.id === p.skater_id)?.number ?? '?';

  return (
    <section class="stack" aria-label="penalties">
      <div class="row" role="radiogroup" aria-label="team">
        {['home', 'away'].map((t) => (
          <button key={t} type="button" role="radio" aria-checked={team.value === t} onClick={() => (team.value = t)}>{nso.teams[t].name}</button>
        ))}
      </div>
      <div class="nso-grid skaters">
        {roster.map((sk) => (
          <button key={sk.id} type="button" onClick={() => choose(sk)}>
            <strong>{sk.number}</strong>
            <small>{counts[sk.id] ?? 0} pen</small>
          </button>
        ))}
      </div>
      <dialog ref={dialog} aria-label="penalty code">
        <h2>Penalty for #{skater.value?.number}</h2>
        <div class="nso-grid">
          {codes.map(([c, label]) => (
            <button key={c} type="button" onClick={() => record(c)} title={label}>{c}</button>
          ))}
        </div>
        <button type="button" onClick={() => dialog.current.close()}>Cancel</button>
      </dialog>
      {Object.entries(byPeriod).map(([label, list]) => (
        <details key={label} open>
          <summary>{label} · {list.length} penalties</summary>
          <ul>
            {list.map((p) => (
              <li key={p.penalty_id}>{nso.teams[p.team].name} #{nameOf(p)} {p.code} · jam {p.jam}</li>
            ))}
          </ul>
        </details>
      ))}
    </section>
  );
}
