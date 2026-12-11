import { useComputed } from '@preact/signals';
import { now } from '../state/clockSync.js';
import { computeDisplayMs, formatClock } from '../state/optimisticReducer.js';
import { lineupMaxMs, rulesOf } from '../state/rules.js';

export function ClockText({ state, clock }) {
  const text = useComputed(() => formatClock(computeDisplayMs(state.value?.[clock], now.value)));
  return <span class="clock-num">{text}</span>;
}

function ClockBar({ state, clock, maxMs }) {
  const pct = useComputed(() => {
    const ms = computeDisplayMs(state.value?.[clock], now.value);
    return `${Math.max(0, Math.min(100, (ms / maxMs) * 100)).toFixed(1)}%`;
  });
  return (
    <div class="clock-bar" aria-hidden="true">
      <div class="clock-bar-fill" style={{ '--pct': pct }} />
    </div>
  );
}

const phaseLabel = {
  scheduled: 'Pre-game', jam: 'Jam', lineup: 'Lineup', official_timeout: 'Timeout', after_timeout: 'Lineup',
  between_periods: 'Intermission', regulation_ended: 'Unofficial Final',
};

const timeoutKindLabel = {
  official: 'Official Timeout',
  team: 'Team Timeout',
  official_review: 'Official Review',
  review_as_timeout: 'Official Review (TO)',
};

function formatTimeoutBanner(s, teams) {
  const base = timeoutKindLabel[s.timeout_kind] ?? 'Timeout';
  const teamName = s.timeout_team ? teams?.[s.timeout_team]?.name : '';
  return teamName ? `${base} · ${teamName}` : base;
}

function Pips({ count, total }) {
  return (
    <span class="pips" aria-hidden="true">
      {Array.from({ length: total }, (_, i) => (
        <span key={i} class={i < count ? 'pip filled' : 'pip'} />
      ))}
    </span>
  );
}

function skaterNumber(info, skaterId) {
  if (!skaterId) return '';
  const num = info?.roster?.find((r) => r.id === skaterId)?.number;
  return num ? `#${num} ` : '';
}

function Team({ side, info, team, rules, score, powerJam, callingTimeout }) {
  const jam = team?.jam;
  const toLeft = team?.timeouts_left ?? 0;
  const orLeft = team?.reviews_left ?? 0;
  return (
    <section
      class={`team-card ${side}`}
      data-lead={jam?.lead ? 'true' : undefined}
      data-power-jam={powerJam ? 'true' : undefined}
      data-timeout={callingTimeout ? 'true' : undefined}
      style={{ '--team': info?.color_hex }}
      aria-label={`${side} team`}
    >
      <div class="team-header">
        <div class="team-name">{info?.name ?? side}</div>
      </div>
      <div class="score-num">
        <span data-testid={`score-${side}`}>{score}</span>
        {jam?.points > 0 && (
          <sup class="score-jam-pts" aria-label={`${jam.points} points this jam`}>
            (+{jam.points})
          </sup>
        )}
      </div>
      <div class="row team-meta">
        {jam?.lead && <span class="badge lead">★ Lead</span>}
        {powerJam && <span class="badge power-jam">⚡ Power jam</span>}
        {jam?.lost && <span class="badge">Lost</span>}
        {jam?.star_pass_trip > 0 && <span class="badge star-pass">Star pass</span>}
        <span class="badge to-badge"><Pips count={toLeft} total={Math.max(rules.team_timeouts, toLeft)} /> TO {toLeft}</span>
        <span class="badge or-badge">
          <Pips count={orLeft} total={Math.max(rules.official_reviews_per_period, orLeft)} /> OR {orLeft}{team?.review_retained ? ' ★' : ''}
        </span>
      </div>
      {team?.box?.length > 0 && (
        <div class="row team-box">
          {team.box.map((b) => (
            <span key={b.box_trip_id} class={`badge box-badge${b.role === 'jammer' ? ' box-jammer' : ''}`}>
              Box {skaterNumber(info, b.skater_id)}{b.role || 'skater'}
            </span>
          ))}
        </div>
      )}
    </section>
  );
}

// Scoreboard reads a state signal; clocks interpolate locally from server anchors between deltas.
export function Scoreboard({ state, teams, isFinal = false }) {
  const s = state.value;
  if (!s) return <p class="muted">Loading…</p>;
  const homeScore = s.score?.home ?? 0;
  const awayScore = s.score?.away ?? 0;
  const totalScore = homeScore + awayScore;
  const homePct = totalScore > 0 ? `${((homeScore / totalScore) * 100).toFixed(1)}%` : '50%';
  const timeout = s.phase === 'official_timeout';
  const inJam = s.phase === 'jam';
  const inLineup = s.phase === 'lineup' || s.phase === 'after_timeout';
  const homeJammerInBox = Boolean(s.teams?.home?.box?.some((b) => b.role === 'jammer'));
  const awayJammerInBox = Boolean(s.teams?.away?.box?.some((b) => b.role === 'jammer'));
  const homePowerJam = inJam && awayJammerInBox && !homeJammerInBox;
  const awayPowerJam = inJam && homeJammerInBox && !awayJammerInBox;
  const rules = rulesOf(s);
  const intermission = s.phase === 'between_periods' && (s.intermission_clock?.running || s.intermission_clock?.base_ms > 0);
  const phaseText = s.phase === 'regulation_ended' && isFinal ? 'Official Final' : (phaseLabel[s.phase] ?? s.phase);

  return (
    <div class="board-wrap" data-phase={s.phase}>
      <div class="board-grid" data-phase={s.phase}>
        <Team
          side="home"
          info={teams?.home}
          team={s.teams?.home}
          rules={rules}
          score={homeScore}
          powerJam={homePowerJam}
          callingTimeout={timeout && s.timeout_team === 'home'}
        />
        <section class="clocks" aria-label="clocks">
          <div class="phase-line" aria-live="polite">
            <span class="phase-dot" aria-hidden="true" />
            Period {s.period || 1} · Jam {s.jam || 0} · {phaseText}
          </div>
          {(s.in_overtime || s.in_sudden_scoring || timeout) && (
            <div class="phase-detail row">
              {s.in_overtime && <span class="badge overtime-badge">Overtime</span>}
              {s.in_sudden_scoring && <span class="badge overtime-badge">Sudden scoring</span>}
              {timeout && <span class="badge timeout-detail">{formatTimeoutBanner(s, teams)}</span>}
            </div>
          )}
          <div class="clock-stack">
            <div class="clock-tile period-tile">
              <span class="clock-label">Period</span>
              <ClockText state={state} clock="period_clock" />
            </div>
            {inJam && (
              <div class="clock-tile sub-tile jam-tile">
                <span class="clock-label">Jam</span>
                <ClockText state={state} clock="jam_clock" />
                <ClockBar state={state} clock="jam_clock" maxMs={s.jam_clock?.max_ms || rules.jam_duration_ms} />
              </div>
            )}
            {inLineup && (
              <div class="clock-tile sub-tile lineup-tile">
                <span class="clock-label">Lineup</span>
                <ClockText state={state} clock="lineup_clock" />
                <ClockBar state={state} clock="lineup_clock" maxMs={lineupMaxMs(s)} />
              </div>
            )}
            {intermission && (
              <div class="clock-tile sub-tile intermission-tile">
                <span class="clock-label">Intermission</span>
                <ClockText state={state} clock="intermission_clock" />
              </div>
            )}
            {timeout && (
              <div class="clock-tile sub-tile timeout-tile">
                <span class="clock-label">Timeout</span>
                <ClockText state={state} clock="timeout_clock" />
              </div>
            )}
          </div>
        </section>
        <Team
          side="away"
          info={teams?.away}
          team={s.teams?.away}
          rules={rules}
          score={awayScore}
          powerJam={awayPowerJam}
          callingTimeout={timeout && s.timeout_team === 'away'}
        />
      </div>
      <div
        class="score-bar"
        aria-hidden="true"
        style={{
          '--home-team': teams?.home?.color_hex ?? 'var(--home)',
          '--away-team': teams?.away?.color_hex ?? 'var(--away)',
          '--home-pct': homePct,
        }}
      >
        <span class="score-bar-home" />
        <span class="score-bar-away" />
      </div>
    </div>
  );
}
