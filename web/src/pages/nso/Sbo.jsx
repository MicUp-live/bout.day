import { useEffect, useRef } from 'preact/hooks';
import { serverNow } from '../../state/clockSync.js';
import { computeDisplayMs } from '../../state/optimisticReducer.js';

// Sbo runs clocks and jam flow. The master-clock worker reports jam-clock expiry at the exact instant it hit zero.
export function Sbo({ ctx, readOnly = false }) {
  const s = ctx.store.state.value;
  const nso = ctx.nso.value;
  const endPeriodDialog = useRef(null);
  const send = (type, extra = {}) => {
    if (readOnly) return;
    ctx.send({ type, ...extra });
  };

  useEffect(() => {
    if (readOnly) return;
    const worker = new Worker(new URL('../../workers/masterClock.worker.js', import.meta.url), { type: 'module' });
    worker.onmessage = (e) => {
      if (e.data.type === 'jam_expired') {
        ctx.send({
          type: 'commit_clock_expiry', expected_period: e.data.period, expected_jam: e.data.jam, at_ms: e.data.at_ms,
        });
      }
    };
    const postOffset = () => worker.postMessage({ type: 'offset', offset: serverNow() - (performance.timeOrigin + performance.now()) });
    postOffset();
    const offsetTimer = setInterval(postOffset, 1000);
    const unsub = ctx.store.state.subscribe((state) => worker.postMessage({ type: 'state', state }));
    return () => {
      clearInterval(offsetTimer);
      unsub();
      worker.terminate();
    };
  }, [ctx, readOnly]);

  useEffect(() => {
    if (readOnly) return;
    const onKey = (e) => {
      if (e.target.closest('input, select, textarea, dialog, button, a, [role="button"], [role="switch"]') || e.repeat) return;
      const phase = ctx.store.state.value?.phase;
      if (e.code === 'Space') {
        e.preventDefault();
        if (phase === 'official_timeout') return;
        ctx.send({ type: phase === 'jam' ? 'end_jam' : 'start_jam' });
      } else if (e.key === 't' || e.key === 'T') {
        ctx.send({ type: phase === 'official_timeout' ? 'end_timeout' : 'start_official_timeout' });
      } else if (e.key === 'z' || e.key === 'Z') {
        ctx.send({ type: 'clock_undo' });
      } else if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
        const st = ctx.store.state.value;
        if (!st || st.period_clock.running) return;
        e.preventDefault();
        const ms = computeDisplayMs(st.period_clock, serverNow()) + (e.key === 'ArrowUp' ? 1000 : -1000);
        ctx.send({ type: 'set_period_clock', remaining_ms: Math.max(0, ms) });
      }
    };
    addEventListener('keydown', onKey);
    return () => removeEventListener('keydown', onKey);
  }, [ctx, readOnly]);

  if (!s) return null;
  const inJam = s.phase === 'jam';
  const inTimeout = s.phase === 'official_timeout';
  const home = nso?.teams?.home;
  const away = nso?.teams?.away;

  return (
    <section class="stack" aria-label="clock controls">
      <button class="primary tap-xl" type="button" disabled={inTimeout} onClick={() => send(inJam ? 'end_jam' : 'start_jam')} aria-keyshortcuts="Space">
        {inJam ? 'End jam' : 'Start jam'}
      </button>
      <div class="nso-grid">
        <button type="button" onClick={() => send(inTimeout ? 'end_timeout' : 'start_official_timeout')} aria-keyshortcuts="T">
          {inTimeout ? 'End timeout' : 'Official timeout'}
        </button>
        <button type="button" aria-label="Home timeout" onClick={() => send('start_team_timeout', { team: 'home' })}>
          {home?.color_hex && <span class="swatch" style={{ background: home.color_hex }} />} {home?.name ?? 'Home'} timeout
        </button>
        <button type="button" aria-label="Away timeout" onClick={() => send('start_team_timeout', { team: 'away' })}>
          {away?.color_hex && <span class="swatch" style={{ background: away.color_hex }} />} {away?.name ?? 'Away'} timeout
        </button>
        <button type="button" aria-label="Home review" onClick={() => send('start_official_review', { team: 'home' })}>
          {home?.color_hex && <span class="swatch" style={{ background: home.color_hex }} />} {home?.name ?? 'Home'} review
        </button>
        <button type="button" aria-label="Away review" onClick={() => send('start_official_review', { team: 'away' })}>
          {away?.color_hex && <span class="swatch" style={{ background: away.color_hex }} />} {away?.name ?? 'Away'} review
        </button>
        {s.phase === 'regulation_ended' && s.in_overtime === false && (s.score?.home ?? 0) === (s.score?.away ?? 0) && (
          <button type="button" onClick={() => send('start_overtime')}>Overtime</button>
        )}
        {s.phase === 'regulation_ended' && s.in_overtime === false && (
          <button type="button" onClick={() => send('start_additional_jam')}>Additional jam</button>
        )}
        {inTimeout && s.timeout_kind === 'official_review' && (
          <>
            <button type="button" onClick={() => send('set_official_review_retained', { team: s.timeout_team, value: true })}>Review retained</button>
            <button type="button" onClick={() => send('use_official_review_as_timeout', { team: s.timeout_team })}>Use as timeout</button>
          </>
        )}
      </div>
      {inTimeout && (
        <form
          class="row"
          aria-label="set period clock"
          onSubmit={(e) => {
            e.preventDefault();
            const [m, sec] = new FormData(e.currentTarget).get('clock').split(':').map(Number);
            send('set_period_clock', { remaining_ms: (m * 60 + sec) * 1000 });
          }}
        >
          <label>
            <span>Period clock</span> <input name="clock" required pattern="[0-9]{1,2}:[0-5][0-9]" placeholder="m:ss" size={5} inputMode="numeric" />
          </label>
          <button type="submit">Set</button>
        </form>
      )}
      <div class="row sbo-danger-row">
        <p class="muted">Space start/end jam · T timeout · Z undo · ↑/↓ period clock ±1s while stopped</p>
        <div class="row">
          <button type="button" class="btn-compact" onClick={() => send('clock_undo')} aria-keyshortcuts="Z">Undo</button>
          <button type="button" class="btn-compact danger" disabled={inJam} onClick={() => endPeriodDialog.current?.showModal()}>End period</button>
        </div>
      </div>
      <dialog ref={endPeriodDialog} aria-label="confirm end period">
        <form method="dialog" class="stack">
          <h2>End Period {s.period}?</h2>
          <p class="muted">This closes the current period immediately.</p>
          <div class="row">
            <button type="submit" value="cancel">Cancel</button>
            <button class="danger" type="submit" value="confirm" onClick={() => send('end_period')}>End period</button>
          </div>
        </form>
      </dialog>
    </section>
  );
}
