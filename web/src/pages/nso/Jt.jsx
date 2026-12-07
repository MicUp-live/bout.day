import { useEffect } from 'preact/hooks';
import { useComputed, useSignal } from '@preact/signals';
import { now } from '../../state/clockSync.js';
import { computeDisplayMs, formatClock } from '../../state/optimisticReducer.js';

let audio;
function chirp(freq = 880, ms = 140) {
  try {
    audio ??= new AudioContext();
    const osc = audio.createOscillator();
    osc.type = 'square';
    osc.frequency.value = freq;
    osc.connect(audio.destination);
    osc.start();
    osc.stop(audio.currentTime + ms / 1000);
  } catch { /* ignore autoplay restrictions */ }
}

// JtCue provides synced 5-second lineup warning and whistle cues for both read-only and active eJT infield phones.
export function JtCue({ state }) {
  const cuesOn = useSignal(false);
  const info = useComputed(() => {
    const s = state.value;
    if (!s) return { label: '', kind: '' };
    const inLineup = s.phase === 'lineup' || s.phase === 'after_timeout';
    if (!inLineup) return { label: '', kind: '' };
    const maxMs = s.lineup_clock?.max_ms || (s.in_overtime ? 60_000 : 30_000);
    const elapsed = computeDisplayMs(s.lineup_clock, now.value);
    const rem = Math.max(0, maxMs - elapsed);
    if (rem === 0) return { label: 'Lineup complete — blow whistle', kind: 'go' };
    if (rem <= 5000) return { label: `5 SECONDS (${formatClock(rem)})`, kind: 'warn' };
    return { label: `Next jam in ${formatClock(rem)}`, kind: 'idle' };
  });

  useEffect(() => {
    if (!cuesOn.value) return;
    if (info.value.kind === 'warn') {
      chirp(740, 120);
      navigator.vibrate?.(150);
    } else if (info.value.kind === 'go') {
      chirp(980, 180);
      navigator.vibrate?.([120, 60, 120]);
    }
  }, [info.value.kind, cuesOn.value]);

  return (
    <div class="stack">
      <label class="row">
        <input type="checkbox" checked={cuesOn.value} onChange={(e) => (cuesOn.value = e.currentTarget.checked)} />
        Beep / vibrate at 5-second lineup cue
      </label>
      {info.value.label && (
        <p class={info.value.kind === 'idle' ? 'badge' : 'standby'} role="status" aria-live="polite">
          <strong>{info.value.label}</strong>
        </p>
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
