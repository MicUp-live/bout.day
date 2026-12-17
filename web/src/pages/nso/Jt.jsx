import { JamReports } from './JamReports.jsx';
import { useEffect } from 'preact/hooks';
import { useComputed, useSignal } from '@preact/signals';
import { playAudioCue, unlockAudioCue } from '../../state/audioCue.js';
import { now } from '../../state/clockSync.js';
import { computeDisplayMs, formatClock } from '../../state/optimisticReducer.js';
import { lineupMaxMs } from '../../state/rules.js';

// JtCue provides synced 5-second lineup warning and whistle cues for both read-only and active eJT infield phones.
export function JtCue({ state }) {
  const cuesOn = useSignal(false);
  const remSec = useComputed(() => {
    const s = state.value;
    if (!s) return -1;
    const inLineup = s.phase === 'lineup' || s.phase === 'after_timeout';
    if (!inLineup) return -1;
    const maxMs = lineupMaxMs(s);
    const elapsed = computeDisplayMs(s.lineup_clock, now.value);
    return Math.ceil(Math.max(0, maxMs - elapsed) / 1000);
  });
  const kind = useComputed(() => {
    const r = remSec.value;
    if (r < 0) return '';
    if (r === 0) return 'go';
    if (r <= 5) return 'warn';
    return 'idle';
  });
  const label = useComputed(() => {
    const r = remSec.value;
    if (r < 0) return '';
    if (r === 0) return 'Lineup complete — blow whistle';
    const clock = formatClock(r * 1000);
    return r <= 5 ? `5 SECONDS (${clock})` : `Next jam in ${clock}`;
  });

  useEffect(() => {
    if (!cuesOn.value) return;
    if (kind.value === 'warn') {
      playAudioCue(740, 120);
      navigator.vibrate?.(150);
    } else if (kind.value === 'go') {
      playAudioCue(980, 180);
      navigator.vibrate?.([120, 60, 120]);
    }
  }, [kind.value, cuesOn.value]);

  return (
    <div class="stack">
      <label class="row">
        <input
          type="checkbox"
          checked={cuesOn.value}
          onChange={(e) => {
            const on = e.currentTarget.checked;
            if (on) unlockAudioCue();
            cuesOn.value = on;
          }}
        />
        <span>Beep / vibrate at 5-second lineup cue</span>
      </label>
      {kind.value && (
        <output class={kind.value === 'idle' ? 'badge' : 'standby'}>
          <strong>{label}</strong>
        </output>
      )}
    </div>
  );
}

// Jt is the opt-in active electronic Jam Timer console: thumb-friendly infield jam controls + synced lineup cues.
export function Jt({ ctx }) {
  const s = ctx.store.state.value;
  if (!s) return null;
  const send = (type) => ctx.send({ type });
  const inJam = s.phase === 'jam';
  const inTimeout = s.phase === 'official_timeout';

  return (
    <section class="stack" aria-label="jam timer controls">
      <JamReports state={s} />
      <JtCue state={ctx.store.state} />
      <button class="primary tap-xl" type="button" disabled={inTimeout} onClick={() => send(inJam ? 'end_jam' : 'start_jam')}>
        {inJam ? 'End jam' : 'Start jam'}
      </button>
      <button type="button" onClick={() => send(inTimeout ? 'end_timeout' : 'start_official_timeout')}>
        {inTimeout ? 'End timeout' : 'Official timeout'}
      </button>
      <div class="row" style={{ justifyContent: 'flex-end' }}>
        <button type="button" class="btn-compact" onClick={() => send('clock_undo')}>Undo</button>
      </div>
    </section>
  );
}
