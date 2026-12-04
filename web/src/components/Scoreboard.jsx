import { useComputed } from '@preact/signals';
import { now } from '../state/clockSync.js';
import { computeDisplayMs, formatClock } from '../state/optimisticReducer.js';

export function ClockText({ state, clock }) {
  const text = useComputed(() => formatClock(computeDisplayMs(state.value?.[clock], now.value)));
  return <span class="clock-num">{text}</span>;
}

const phaseLabel = {
  scheduled: 'Pre-game', jam: 'Jam', lineup: 'Lineup', official_timeout: 'Timeout', after_timeout: 'Lineup',
  between_periods: 'Intermission', regulation_ended: 'Final',
};

function Team({ side, info, team, score }) {
  const jam = team?.jam;
  return (
    <section class={`team-card ${side}`} style={{ '--team': info?.color_hex }} aria-label={`${side} team`}>
      <div class="muted">{info?.name ?? side}</div>
      <div class="score-num" data-testid={`score-${side}`}>{score}</div>
      <div class="row" style={{ justifyContent: 'center' }}>
        {jam?.lead && <span class="badge">Lead</span>}
        {jam?.lost && <span class="badge">Lost</span>}
        {jam?.star_pass_trip > 0 && <span class="badge">Star pass</span>}
        {jam && <span class="badge">Jam {jam.points}</span>}
        <span class="badge">TO {team?.timeouts_left ?? 0}</span>
        <span class="badge">OR {team?.reviews_left ?? 0}</span>
      </div>
      {team?.box?.length > 0 && (
        <div class="row" style={{ justifyContent: 'center' }}>
          {team.box.map((b) => (
            <span key={b.box_trip_id} class="badge">Box {b.role || 'skater'}</span>
          ))}
        </div>
      )}
    </section>
  );
}

// Scoreboard reads a state signal; clocks interpolate locally from server anchors between deltas.
export function Scoreboard({ state, teams }) {
  const s = state.value;
  if (!s) return <p class="muted">Loading…</p>;
  const timeout = s.phase === 'official_timeout';
  return (
    <div class="board-grid">
      <Team side="home" info={teams?.home} team={s.teams?.home} score={s.score?.home ?? 0} />
      <section class="clocks" aria-label="clocks">
        <div class="muted">
          Period {s.period || 1} · Jam {s.jam || 0} · {phaseLabel[s.phase] ?? s.phase}
        </div>
        <ClockText state={state} clock="period_clock" />
        {s.phase === 'jam' && <ClockText state={state} clock="jam_clock" />}
        {(s.phase === 'lineup' || s.phase === 'after_timeout') && <ClockText state={state} clock="lineup_clock" />}
        {timeout && <ClockText state={state} clock="timeout_clock" />}
      </section>
      <Team side="away" info={teams?.away} team={s.teams?.away} score={s.score?.away ?? 0} />
    </div>
  );
}
