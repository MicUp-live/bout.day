import { rulesOf } from './rules.js';

// computeDisplayMs mirrors engine.ClockAnchor.ComputeDisplayMs so local clocks agree with the Go contract tests.
export function computeDisplayMs(anchor, serverNowMs) {
  if (!anchor) return 0;
  if (!anchor.running) return anchor.base_ms;
  const elapsed = Math.max(0, serverNowMs - anchor.started_at_server_ms);
  if (anchor.count_down) return Math.max(0, anchor.base_ms - elapsed);
  if (anchor.max_ms > 0) return anchor.base_ms + Math.min(elapsed, anchor.max_ms - anchor.base_ms);
  return anchor.base_ms + elapsed;
}

export function formatClock(ms) {
  const total = Math.ceil(ms / 1000);
  const m = Math.floor(total / 60);
  const s = total % 60;
  return `${m}:${String(s).padStart(2, '0')}`;
}

const run = (anchor, at) => ({ ...anchor, running: true, started_at_server_ms: at });
const stop = (anchor, at) => ({ ...anchor, running: false, base_ms: computeDisplayMs(anchor, at) });

function ensureTrips(jam, count) {
  jam.trips ??= [];
  while (jam.trips.length < count) jam.trips.push({ before_star_pass: 0, after_star_pass: 0 });
}

function applyScoreOptimistic(state, cmd) {
  // Scorekeeper taps made offline must build on each other (the next trip, then its points), so the sheet is
  // previewed locally; anything the engine would reject is corrected by the server echo.
  const jam = state.teams?.[cmd.team]?.jam;
  if (!jam || cmd.period !== state.period || cmd.jam !== state.jam) return null;
  if (cmd.type === 'set_lead') jam.lead = cmd.value;
  else if (cmd.type === 'set_lost') jam.lost = cmd.value;
  else if (cmd.type === 'set_calloff') jam.calloff = cmd.value;
  else if (cmd.type === 'advance_trip') {
    ensureTrips(jam, Math.max(1, jam.trips?.length ?? 0));
    if (cmd.trip === jam.trips.length) jam.trips.push({ before_star_pass: 0, after_star_pass: 0 });
  } else if ((cmd.type === 'set_trip_score' || cmd.type === 'correct_trip_score') && cmd.trip >= 1) {
    ensureTrips(jam, cmd.trip);
    jam.trips[cmd.trip - 1] = { ...cmd.points };
    const points = jam.trips.reduce((n, t) => n + (t.before_star_pass ?? 0) + (t.after_star_pass ?? 0), 0);
    state.score[cmd.team] += points - jam.points;
    jam.points = points;
  } else if (cmd.type === 'record_star_pass') {
    const trips = jam.trips ?? [];
    if (cmd.trip < 1 || cmd.trip > trips.length) return null;
    if (jam.star_pass_trip === cmd.trip) return state;
    if (jam.star_pass_trip > 0) {
      for (let t = Math.max(0, jam.star_pass_trip - 1); t < trips.length; t++) {
        trips[t] = { before_star_pass: (trips[t].before_star_pass ?? 0) + (trips[t].after_star_pass ?? 0), after_star_pass: 0 };
      }
    }
    jam.star_pass_trip = cmd.trip;
    for (let next = cmd.trip; next < trips.length; next++) {
      trips[next] = { before_star_pass: 0, after_star_pass: trips[next].before_star_pass ?? 0 };
    }
    if (!state.in_overtime && !state.in_sudden_scoring) {
      jam.lost = true;
      jam.lead = false;
    }
  }
  return state;
}

function previewStart(s, at) {
  const rules = rulesOf(s);
  if (s.phase === 'scheduled' || s.phase === 'between_periods') {
    s.period++;
    if (rules.reset_jam_number_each_period) s.jam = 0;
    s.period_clock = run({ base_ms: rules.period_duration_ms, max_ms: rules.period_duration_ms, count_down: true }, at);
    if (!s.sudden_scoring_override && rules.sudden_scoring && Math.abs(s.score.home - s.score.away) >= rules.sudden_scoring_min_points_difference &&
        Math.min(s.score.home, s.score.away) <= rules.sudden_scoring_max_trailing_points) s.in_sudden_scoring = true;
  } else if (!s.in_overtime && !s.period_clock.running && s.period_clock.base_ms > 0) {
    s.period_clock = run(s.period_clock, at);
  }
  const duration = s.in_sudden_scoring && !s.in_overtime && rules.sudden_scoring_jam_duration_ms > 0 ? rules.sudden_scoring_jam_duration_ms : rules.jam_duration_ms;
  s.injury_reported = false;
  s.no_opposing_jammer = false;
  s.jam++;
  s.phase = 'jam';
  s.jam_clock = run({ base_ms: duration, max_ms: duration, count_down: true }, at);
  s.lineup_clock = stop(s.lineup_clock, at);
  return s;
}

// applyOptimistic previews the SBO's own clock transitions until the server echo replaces the snapshot. Only the
// transitions whose outcome is certain are previewed; anything rules-dependent waits for the authoritative state.
export function applyOptimistic(state, cmd, at) {
  if (!state) return state;
  const s = structuredClone(state);
  switch (cmd.type) {
    case 'set_sudden_scoring':
      s.in_sudden_scoring = cmd.value;
      s.sudden_scoring_override = true;
      return s;
    case 'start_jam':
      if (!['lineup', 'scheduled', 'between_periods', 'after_timeout'].includes(s.phase)) return state;
      return previewStart(s, at);
    case 'end_jam':
      if (s.phase !== 'jam') return state;
      s.phase = 'lineup';
      s.jam_clock = stop(s.jam_clock, at);
      s.lineup_clock = run({ base_ms: 0, max_ms: rulesOf(s).lineup_duration_ms, count_down: false }, at);
      return s;
    case 'set_period_clock':
      if (s.period_clock.running) return state;
      s.period_clock.base_ms = cmd.remaining_ms;
      s.period_clock.max_ms = Math.max(s.period_clock.max_ms ?? 0, cmd.remaining_ms);
      return s;
    case 'start_official_timeout':
    case 'start_team_timeout':
    case 'start_official_review':
      s.phase = 'official_timeout';
      s.period_clock = stop(s.period_clock, at);
      return s;
    case 'set_lead':
    case 'set_lost':
    case 'set_calloff':
    case 'advance_trip':
    case 'set_trip_score':
    case 'correct_trip_score':
    case 'record_star_pass':
      return applyScoreOptimistic(s, cmd) ?? state;
    default:
      return state;
  }
}
