import wireDefaults from './ruleset-wire-defaults.json' with { type: 'json' };

// Older tabs decode sparse events with these defaults, even if the standard preset changes.
export const STANDARD_RULES = Object.freeze(wireDefaults);

export function rulesOf(state) {
  return { ...STANDARD_RULES, ...state?.ruleset };
}

// maxTripPoints is the highest per-trip score a scorekeeper can enter; zero in the ruleset means uncapped, shown as 0..4.
export function maxTripPoints(rules) {
  return rules.max_points_per_trip > 0 ? rules.max_points_per_trip : STANDARD_RULES.max_points_per_trip;
}

export function lineupMaxMs(state) {
  const rules = rulesOf(state);
  return state?.lineup_clock?.max_ms || (state?.in_overtime ? rules.overtime_lineup_duration_ms : rules.lineup_duration_ms);
}

const minutes = (ms) => `${Math.round((ms / 60_000) * 10) / 10}m`;

export function rulesetSummary(r) {
  const parts = [`${r.periods} × ${minutes(r.period_duration_ms)}`, `${minutes(r.jam_duration_ms)} jams`, `${r.team_timeouts} TO / ${r.official_reviews_per_period} OR`];
  if (r.foul_out_limit !== STANDARD_RULES.foul_out_limit) parts.push(r.foul_out_limit > 0 ? `FO ${r.foul_out_limit}` : 'no foul-out');
  if (r.sudden_scoring) parts.push('sudden scoring');
  return parts.join(' · ');
}

// sameRules compares two rulesets by key so JSON key order can never make equal rulesets look changed.
export function sameRules(a, b) {
  const left = { ...STANDARD_RULES, ...a };
  const right = { ...STANDARD_RULES, ...b };
  const keys = new Set([...Object.keys(left), ...Object.keys(right)]);
  return [...keys].every((k) => left[k] === right[k]);
}
