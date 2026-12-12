// Mirrors engine.StandardFlatTrackRules so screens still render sensibly against a snapshot without a ruleset.
export const STANDARD_RULES = Object.freeze({
  periods: 2,
  period_duration_ms: 1_800_000,
  jam_duration_ms: 120_000,
  lineup_duration_ms: 30_000,
  overtime_lineup_duration_ms: 60_000,
  post_timeout_start_limit_ms: 30_000,
  short_period_threshold_ms: 30_000,
  reset_jam_number_each_period: true,
  intermission_duration_ms: 900_000,
  max_points_per_trip: 4,
  late_score_correction_threshold_ms: 120_000,
  sudden_scoring: false,
  sudden_scoring_min_points_difference: 150,
  sudden_scoring_max_trailing_points: 25,
  sudden_scoring_jam_duration_ms: 60_000,
  injury_continuation: false,
  penalty_duration_ms: 30_000,
  penalty_standing_cue_ms: 10_000,
  team_timeouts: 3,
  official_reviews_per_period: 1,
  team_timeout_duration_ms: 60_000,
  foul_out_limit: 7,
  injury_sit_out_jams: 3,
  max_injuries_per_period: 2,
  max_roster_size: 15,
  min_eligible_skaters: 6,
});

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
