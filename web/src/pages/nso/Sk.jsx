import { useSignal } from '@preact/signals';
import { pinnedTeam } from './roles.js';

function TeamScorer({ ctx, s, team, info, compact }) {
  const jam = s.teams?.[team]?.jam;
  if (!jam || s.jam === 0) {
    return (
      <div class={`card scorer-card ${team}`} style={{ '--team': info?.color_hex }}>
        <div class="scorer-head row">
          <h2>{info?.name ?? team}</h2>
          <span class="muted">Waiting for the first jam.</span>
        </div>
      </div>
    );
  }
  const trips = jam.trips ?? [];
  const trip = Math.max(1, trips.length);
  const at = { team, period: s.period, jam: s.jam };
  const send = (type, extra = {}) => ctx.send({ type, ...at, ...extra });
  const afterStar = jam.star_pass_trip > 0 && trip >= jam.star_pass_trip;
  const current = trips[trip - 1] ?? { before_star_pass: 0, after_star_pass: 0 };
  const tripPts = (current.before_star_pass ?? 0) + (current.after_star_pass ?? 0);
  const setPoints = (n) =>
    send('set_trip_score', {
      trip,
      points: afterStar
        ? { before_star_pass: current.before_star_pass, after_star_pass: n }
        : { before_star_pass: n, after_star_pass: current.after_star_pass },
    });
  const toggle = (type, value) => send(type, { value: !value });

  return (
    <div
      role={compact ? 'tabpanel' : undefined}
      aria-labelledby={compact ? `sk-tab-${team}` : undefined}
      class={compact ? `card scorer-card ${team}` : 'stack'}
      style={compact ? { '--team': info?.color_hex } : undefined}
    >
      {compact ? (
        <div class="scorer-head row">
          <h2>{info?.name ?? team}</h2>
          <span class="badge">Trip {trip}{afterStar ? ' ★' : ''}: {tripPts} pts</span>
          <span class="badge jam-pts" aria-label={`${jam.points} points this jam`}>+{jam.points} pts</span>
        </div>
      ) : (
        <h2>Trip {trip}{afterStar ? ' (after star pass)' : ''}: {tripPts} pts</h2>
      )}
      <div class="nso-grid scorer-flags">
        <button type="button" aria-pressed={jam.lead} onClick={() => toggle('set_lead', jam.lead)}>Lead</button>
        <button type="button" aria-pressed={jam.lost} onClick={() => toggle('set_lost', jam.lost)}>Lost</button>
        <button type="button" aria-pressed={jam.calloff} onClick={() => toggle('set_calloff', jam.calloff)}>Call off</button>
        <button type="button" aria-pressed={jam.injury} onClick={() => toggle('set_scoresheet_injury', jam.injury)}>Injury</button>
      </div>
      <div class="nso-grid points">
        {[0, 1, 2, 3, 4].map((n) => (
          <button key={n} type="button" aria-pressed={tripPts === n} onClick={() => setPoints(n)}>{n}</button>
        ))}
      </div>
      <div class="nso-grid scorer-actions">
        <button class="primary" type="button" onClick={() => send('advance_trip', { trip })}>Next trip</button>
        <button class="btn-remove-trip" type="button" onClick={() => send('remove_scoring_trip', { trip })}>Remove trip</button>
        {jam.star_pass_trip > 0
          ? <button type="button" onClick={() => send('clear_star_pass')}>Clear star pass</button>
          : <button type="button" onClick={() => send('record_star_pass', { trip })}>Star pass</button>}
      </div>
      {!compact && <p class="muted">Jam total {jam.points}</p>}
    </div>
  );
}

// Sk handles either a single-team scoresheet (sk1/sk2) or a dual-team quick-score console (sk) for solo scorekeepers.
export function Sk({ ctx, role }) {
  const activeTeam = useSignal('home');
  const s = ctx.store.state.value;
  if (!s) return null;
  const team = pinnedTeam[role];
  if (team) {
    const jam = s.teams?.[team]?.jam;
    if (!jam || s.jam === 0) return <p class="muted">Waiting for the first jam.</p>;
    return (
      <section class="stack" aria-label="scoring">
        <TeamScorer ctx={ctx} s={s} team={team} info={ctx.nso.value?.teams?.[team]} compact={false} />
      </section>
    );
  }
  const teams = ctx.nso.value?.teams;
  const sideOrder = ['home', 'away'];
  const onTabKeyDown = (e) => {
    const idx = sideOrder.indexOf(activeTeam.value);
    let nextIdx = -1;
    if (e.key === 'ArrowRight') nextIdx = (idx + 1) % sideOrder.length;
    else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + sideOrder.length) % sideOrder.length;
    else if (e.key === 'Home') nextIdx = 0;
    else if (e.key === 'End') nextIdx = sideOrder.length - 1;
    if (nextIdx < 0) return;
    e.preventDefault();
    activeTeam.value = sideOrder[nextIdx];
    e.currentTarget.querySelectorAll('[role="tab"]')[nextIdx]?.focus();
  };
  return (
    <section class="dual-scorer" aria-label="scoring" data-active-team={activeTeam.value}>
      <div class="sk-team-tabs" role="tablist" aria-label="scorekeeper team" onKeyDown={onTabKeyDown}>
        {sideOrder.map((t) => (
          <button
            key={t}
            id={`sk-tab-${t}`}
            type="button"
            role="tab"
            class="sk-team-tab"
            style={{ '--team': teams?.[t]?.color_hex }}
            aria-selected={activeTeam.value === t}
            tabIndex={activeTeam.value === t ? 0 : -1}
            onClick={() => {
              activeTeam.value = t;
            }}
          >
            <span>{teams?.[t]?.name ?? t}</span>
            <span class="badge">{s.score?.[t] ?? 0}</span>
          </button>
        ))}
      </div>
      <TeamScorer ctx={ctx} s={s} team="home" info={teams?.home} compact />
      <TeamScorer ctx={ctx} s={s} team="away" info={teams?.away} compact />
    </section>
  );
}
