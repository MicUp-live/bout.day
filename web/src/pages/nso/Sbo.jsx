import { JamReports } from './JamReports.jsx';
import { useEffect, useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { serverNow } from '../../state/clockSync.js';
import { computeDisplayMs } from '../../state/optimisticReducer.js';
import { activeBindings, ariaShortcuts, CLOCKS_GROUP, formatCombo, useKeymap } from '../../state/keybindings.js';
import { ShortcutsButton } from '../../components/KeybindingsDialog.jsx';

const hintParts = [
  ['sbo.toggle_jam', 'start/end jam'],
  ['sbo.toggle_official_timeout', 'timeout'],
  ['sbo.undo', 'undo'],
  ['sbo.period_plus_1s', 'period clock +1s while stopped'],
  ['sbo.period_minus_1s', 'period clock −1s while stopped'],
];

function shortcutHint() {
  const b = activeBindings.value;
  const parts = hintParts.filter(([id]) => b[id]).map(([id, text]) => `${formatCombo(b[id])} ${text}`);
  return parts.length ? parts.join(' · ') : 'Keyboard shortcuts are off. Use Shortcuts to assign keys.';
}

// Sbo runs clocks and jam flow. The master-clock worker reports jam-clock expiry at the exact instant it hit zero.
export function Sbo({ ctx, readOnly = false, embedded = false }) {
  const s = ctx.store.state.value;
  const nso = ctx.nso.value;
  const endPeriodDialog = useRef(null);
  const cooling = useSignal(false);
  const cooldown = useRef(null);
  useEffect(() => () => clearTimeout(cooldown.current), []);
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
    // A pending start may have a custom duration or continuation. On reconnect the worker
    // sees the confirmed anchor and reports even an expiry that happened while offline.
    const unsub = ctx.expiryState.subscribe((state) => worker.postMessage({ type: 'state', state }));
    return () => {
      clearInterval(offsetTimer);
      unsub();
      worker.terminate();
    };
  }, [ctx, readOnly]);

  const phase = () => ctx.store.state.value?.phase;
  const toggleJam = () => {
    if (readOnly || cooling.value || phase() === 'official_timeout') return;
    cooling.value = true;
    cooldown.current = setTimeout(() => (cooling.value = false), 350);
    send(phase() === 'jam' ? 'end_jam' : 'start_jam');
  };
  const nudgePeriod = (deltaMs) => {
    const st = ctx.store.state.value;
    if (readOnly || !st || st.period_clock.running) return false;
    const ms = computeDisplayMs(st.period_clock, serverNow()) + deltaMs;
    ctx.send({ type: 'set_period_clock', remaining_ms: Math.max(0, ms) });
  };
  useKeymap({
    'sbo.toggle_jam': toggleJam,
    'sbo.toggle_official_timeout': () => ctx.send({ type: phase() === 'official_timeout' ? 'end_timeout' : 'start_official_timeout' }),
    'sbo.undo': () => ctx.send({ type: 'clock_undo' }),
    'sbo.period_plus_1s': () => nudgePeriod(1000),
    'sbo.period_minus_1s': () => nudgePeriod(-1000),
    'sbo.start_jam': () => (phase() === 'jam' || phase() === 'official_timeout' ? false : ctx.send({ type: 'start_jam' })),
    'sbo.end_jam': () => (phase() === 'jam' ? ctx.send({ type: 'end_jam' }) : false),
    'sbo.official_timeout': () => (phase() === 'official_timeout' ? false : ctx.send({ type: 'start_official_timeout' })),
    'sbo.end_timeout': () => (phase() === 'official_timeout' ? ctx.send({ type: 'end_timeout' }) : false),
    'sbo.home_timeout': () => ctx.send({ type: 'start_team_timeout', team: 'home' }),
    'sbo.away_timeout': () => ctx.send({ type: 'start_team_timeout', team: 'away' }),
    'sbo.home_review': () => ctx.send({ type: 'start_official_review', team: 'home' }),
    'sbo.away_review': () => ctx.send({ type: 'start_official_review', team: 'away' }),
  }, { enabled: !readOnly });

  if (!s) return null;
  const inJam = s.phase === 'jam';
  const inTimeout = s.phase === 'official_timeout';
  const home = nso?.teams?.home;
  const away = nso?.teams?.away;

  return (
    <section class="stack" aria-label="clock controls">
      <JamReports state={s} />
      <button class="primary tap-xl" type="button" disabled={inTimeout || cooling.value} onClick={toggleJam}
        aria-keyshortcuts={ariaShortcuts('sbo.toggle_jam', inJam ? 'sbo.end_jam' : 'sbo.start_jam')}>
        {inJam ? 'End jam' : 'Start jam'}
      </button>
      <div class="nso-grid">
        <button type="button" onClick={() => send(inTimeout ? 'end_timeout' : 'start_official_timeout')}
          aria-keyshortcuts={ariaShortcuts('sbo.toggle_official_timeout', inTimeout ? 'sbo.end_timeout' : 'sbo.official_timeout')}>
          {inTimeout ? 'End timeout' : 'Official timeout'}
        </button>
        <button type="button" aria-label="Home timeout" aria-keyshortcuts={ariaShortcuts('sbo.home_timeout')} onClick={() => send('start_team_timeout', { team: 'home' })}>
          {home?.color_hex && <span class="swatch" style={{ background: home.color_hex }} />} {home?.name ?? 'Home'} timeout
        </button>
        <button type="button" aria-label="Away timeout" aria-keyshortcuts={ariaShortcuts('sbo.away_timeout')} onClick={() => send('start_team_timeout', { team: 'away' })}>
          {away?.color_hex && <span class="swatch" style={{ background: away.color_hex }} />} {away?.name ?? 'Away'} timeout
        </button>
        <button type="button" aria-label="Home review" aria-keyshortcuts={ariaShortcuts('sbo.home_review')} onClick={() => send('start_official_review', { team: 'home' })}>
          {home?.color_hex && <span class="swatch" style={{ background: home.color_hex }} />} {home?.name ?? 'Home'} review
        </button>
        <button type="button" aria-label="Away review" aria-keyshortcuts={ariaShortcuts('sbo.away_review')} onClick={() => send('start_official_review', { team: 'away' })}>
          {away?.color_hex && <span class="swatch" style={{ background: away.color_hex }} />} {away?.name ?? 'Away'} review
        </button>
        {s.phase === 'regulation_ended' && (
          <button type="button" onClick={() => {
            if (s.score.home === s.score.away || window.confirm('Scores are not tied. Start overtime on officials’ instruction?')) send('start_overtime');
          }}>Overtime</button>
        )}
        {['between_periods', 'lineup', 'official_timeout', 'after_timeout', 'regulation_ended'].includes(s.phase) && (
          <button type="button" onClick={() => send('start_additional_jam')}>Additional jam</button>
        )}
        <button type="button" aria-pressed={s.in_sudden_scoring} onClick={() => send('set_sudden_scoring', { value: !s.in_sudden_scoring })}>
          Sudden scoring {s.in_sudden_scoring ? 'on' : 'off'} (next jam)
        </button>
        {['home', 'away'].map((team) => {
          const retained = s.teams[team].review_retained;
          const reviewing = inTimeout && s.timeout_kind === 'official_review';
          if (reviewing && team !== s.timeout_team) return null;
          return <button key={team} type="button" aria-pressed={retained}
            onClick={() => send('set_official_review_retained', { team, value: !retained })}>
            {!reviewing && `${team} · `}Review retained
          </button>;
        })}
        {inTimeout && s.timeout_kind === 'official_review' && (
          <>
            <button type="button" onClick={() => send('use_official_review_as_timeout', { team: s.timeout_team })}>Use as timeout</button>
          </>
        )}
      </div>
      {!readOnly && !s.period_clock.running && s.period > 0 && (
        <fieldset class="row" aria-label="Adjust period clock">
          <button type="button" onClick={() => nudgePeriod(-1000)}>Period −1s</button>
          <button type="button" onClick={() => nudgePeriod(1000)}>Period +1s</button>
        </fieldset>
      )}
      {!s.period_clock.running && (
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
            <span>Period clock</span> <input name="clock" required pattern="[0-9]{1,2}:[0-5][0-9]" placeholder="m:ss" size={5} inputMode="text" />
          </label>
          <button type="submit">Set</button>
        </form>
      )}
      <div class="row sbo-danger-row">
        <p class="muted">{shortcutHint()}</p>
        <div class="row">
          {!embedded && <ShortcutsButton groups={[CLOCKS_GROUP]} />}
          <button type="button" class="btn-compact" onClick={() => send('clock_undo')} aria-keyshortcuts={ariaShortcuts('sbo.undo')}>Undo</button>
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
