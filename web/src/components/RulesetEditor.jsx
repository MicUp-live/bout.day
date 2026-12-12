import { useId } from 'preact/hooks';
import { STANDARD_RULES, rulesetSummary } from '../state/rules.js';

export const STANDARD_PRESET_ID = 'standard-flat-track';

// Each field edits one ruleset key in human units; ms values are shown in minutes or seconds. min/max mirror
// engine.Ruleset.Validate; maxFrom caps a field at another ruleset key's current value.
const groups = [
  {
    title: 'Periods & clocks',
    fields: [
      { key: 'periods', label: 'Periods', min: 1, max: 9 },
      { key: 'period_duration_ms', label: 'Period length', unit: 'min', min: 1, max: 180 },
      { key: 'jam_duration_ms', label: 'Jam length', unit: 'sec', min: 1, max: 3600 },
      { key: 'lineup_duration_ms', label: 'Lineup', unit: 'sec', min: 1, max: 3600 },
      { key: 'overtime_lineup_duration_ms', label: 'Overtime lineup', unit: 'sec', min: 1, max: 3600 },
      { key: 'short_period_threshold_ms', label: 'Short-period threshold', unit: 'sec', min: 1, max: 3600, hint: 'No new jam with less on the period clock' },
      { key: 'intermission_duration_ms', label: 'Intermission', unit: 'min', min: 0, max: 180, hint: '0 leaves it untimed' },
      { key: 'reset_jam_number_each_period', label: 'Restart jam numbers each period', type: 'bool' },
    ],
  },
  {
    title: 'Timeouts & reviews',
    fields: [
      { key: 'team_timeouts', label: 'Team timeouts per game', min: 0, max: 20 },
      { key: 'team_timeout_duration_ms', label: 'Timeout length', unit: 'sec', min: 1, max: 3600 },
      { key: 'official_reviews_per_period', label: 'Official reviews per period', min: 0, max: 20 },
      { key: 'post_timeout_start_limit_ms', label: 'Jam start after a timeout', unit: 'sec', min: 1, max: 3600 },
    ],
  },
  {
    title: 'Penalties & injuries',
    fields: [
      { key: 'penalty_duration_ms', label: 'Penalty length', unit: 'sec', min: 1, max: 3600 },
      { key: 'penalty_standing_cue_ms', label: 'Stand cue', unit: 'sec', min: 0, maxFrom: 'penalty_duration_ms', hint: 'Remaining time when a seated skater stands' },
      { key: 'foul_out_limit', label: 'Foul-out limit', min: 0, max: 20, hint: '0 turns foul-outs off' },
      { key: 'injury_sit_out_jams', label: 'Injury sit-out (jams)', min: 0, max: 20, hint: '0 records injuries without a sit-out' },
      { key: 'max_injuries_per_period', label: 'Injuries before removal', min: 0, max: 20, hint: 'Per period; 0 never removes' },
      { key: 'injury_continuation', label: 'Resume jams called off for injury', type: 'bool' },
    ],
  },
  {
    title: 'Scoring & roster',
    fields: [
      { key: 'max_points_per_trip', label: 'Max points per trip', min: 1, max: 20 },
      { key: 'late_score_correction_threshold_ms', label: 'Late score-correction window', unit: 'sec', min: 0, max: 10800 },
      { key: 'sudden_scoring', label: 'Sudden scoring at halftime', type: 'bool' },
      { key: 'sudden_scoring_min_points_difference', label: 'Sudden scoring: min lead', min: 0, max: 1000, when: 'sudden_scoring' },
      { key: 'sudden_scoring_max_trailing_points', label: 'Sudden scoring: max trailing score', min: 0, max: 1000, when: 'sudden_scoring' },
      { key: 'sudden_scoring_jam_duration_ms', label: 'Sudden scoring: jam length', unit: 'sec', min: 1, max: 3600, when: 'sudden_scoring' },
      { key: 'min_eligible_skaters', label: 'Forfeit warning below (skaters)', min: 0, max: 50 },
      { key: 'max_roster_size', label: 'Max roster size', min: 0, max: 50, hint: '0 means no limit' },
    ],
  },
];

const unitScale = { min: 60_000, sec: 1000 };

const toDisplay = (field, v) => (field.unit ? Math.round((v / unitScale[field.unit]) * 100) / 100 : v);
const fromDisplay = (field, v) => (field.unit ? Math.round(v * unitScale[field.unit]) : Math.round(v));

export function presetFor(presets, id) {
  return presets.find((p) => p.id === id) ?? presets.find((p) => p.id === STANDARD_PRESET_ID);
}

export function baseRules(presets, id) {
  return { ...STANDARD_RULES, ...presetFor(presets, id)?.ruleset };
}

// rulesetOverrides is the diff a bout sends as ruleset_overrides; an empty object means the preset as-is.
export function rulesetOverrides(presets, id, rules) {
  const base = baseRules(presets, id);
  const diff = {};
  for (const [k, v] of Object.entries(rules ?? {})) {
    if (k in base && base[k] !== v) diff[k] = v;
  }
  return diff;
}

function RuleField({ field, rules, onSet }) {
  const id = useId();
  const value = rules[field.key];
  if (field.type === 'bool') {
    return (
      <label class="ruleset-toggle">
        <input type="checkbox" checked={Boolean(value)} onChange={(e) => onSet(field.key, e.currentTarget.checked)} />
        <span>{field.label}</span>
      </label>
    );
  }
  return (
    <div class="stack ruleset-field">
      <label for={id}>
        {field.label}
        {field.unit && <span class="muted"> ({field.unit})</span>}
      </label>
      <input
        id={id}
        type="number"
        inputMode="decimal"
        min={field.min}
        max={field.maxFrom ? toDisplay(field, rules[field.maxFrom]) : field.max}
        step={field.unit ? 'any' : 1}
        required
        value={toDisplay(field, value)}
        onInput={(e) => {
          const n = e.currentTarget.valueAsNumber;
          if (Number.isFinite(n)) onSet(field.key, fromDisplay(field, n));
        }}
      />
      {field.hint && <small class="muted">{field.hint}</small>}
    </div>
  );
}

// RulesetEditor picks a preset and optionally customizes it; onChange receives the preset id and the full ruleset.
export function RulesetEditor({ presets, presetId, rules, onChange, readOnly = false }) {
  const selectId = useId();
  const preset = presetFor(presets, presetId);
  const current = rules ?? baseRules(presets, presetId);
  const customized = Object.keys(rulesetOverrides(presets, presetId, current)).length > 0;
  const knownPreset = presets.some((p) => p.id === presetId);
  const set = (key, value) => onChange({ presetId, rules: { ...current, [key]: value } });

  return (
    <fieldset class="stack ruleset-editor" disabled={readOnly}>
      <legend>Ruleset</legend>
      <div class="row ruleset-head">
        <label class="stack ruleset-preset" for={selectId}>
          <span>Preset</span>
          <select
            id={selectId}
            value={presetId}
            onChange={(e) => onChange({ presetId: e.currentTarget.value, rules: baseRules(presets, e.currentTarget.value) })}
          >
            {!knownPreset && <option value={presetId}>Custom ({presetId})</option>}
            {presets.map((p) => (
              <option key={p.id} value={p.id}>{p.name}</option>
            ))}
          </select>
        </label>
        {customized && <span class="badge ruleset-customized">Customized</span>}
        {customized && !readOnly && (
          <button type="button" class="btn-compact" onClick={() => onChange({ presetId, rules: baseRules(presets, presetId) })}>
            Reset to preset
          </button>
        )}
      </div>
      <p class="muted ruleset-summary">
        <strong>{rulesetSummary(current)}</strong>
        {preset?.summary && knownPreset && <> — {preset.summary}</>}
        {readOnly && <> Locked once the first jam starts.</>}
      </p>
      {/* invalid events do not bubble, so capture one from any rule field: a closed panel would otherwise block submit with "invalid form control is not focusable". */}
      <details class="ruleset-details" onInvalidCapture={(e) => { e.currentTarget.open = true; }}>
        <summary>{readOnly ? 'Show rules' : 'Customize rules'}</summary>
        <div class="ruleset-groups">
          {groups.map((g) => (
            <fieldset key={g.title} class="ruleset-group">
              <legend>{g.title}</legend>
              <div class="ruleset-grid">
                {g.fields
                  .filter((f) => !f.when || current[f.when])
                  .map((f) => (
                    <RuleField key={f.key} field={f} rules={current} onSet={set} />
                  ))}
              </div>
            </fieldset>
          ))}
        </div>
      </details>
    </fieldset>
  );
}
