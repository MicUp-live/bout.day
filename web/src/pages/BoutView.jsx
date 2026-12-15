import { useSignal } from '@preact/signals';
import { useEffect, useRef } from 'preact/hooks';
import { get } from '../state/api.js';
import { boutStore, connectBout, ingest } from '../state/boutStore.js';
import { seedClockFromServer, startTicker, syncClock } from '../state/clockSync.js';
import { ClockText, Scoreboard } from '../components/Scoreboard.jsx';
import { QrCode } from '../components/QrCode.jsx';
import { bindDialogLightDismiss } from '../components/dialogLightDismiss.js';
import { useWakeLock } from '../components/wakeLock.js';
import '../styles/scoreboard.css';

function useRotation(list, fallbackMs = 8000) {
  const index = useSignal(0);
  useEffect(() => {
    if (list.length < 2) return;
    const ms = list[index.value % list.length]?.display_ms || fallbackMs;
    const id = setTimeout(() => (index.value = index.value + 1), ms);
    return () => clearTimeout(id);
  }, [list.length, index.value]);
  return list.length ? list[index.value % list.length] : null;
}

function Sponsor({ sponsor, class: cls }) {
  if (!sponsor) return null;
  const img = <img src={sponsor.asset_url} alt={sponsor.name} decoding="async" />;
  const safeClickUrl = /^https?:\/\//i.test(sponsor.click_url ?? '') ? sponsor.click_url : '';
  return (
    <div class={`sponsor ${cls}`} data-testid={`sponsor-${cls}`}>
      {safeClickUrl ? <a href={safeClickUrl} target="_blank" rel="noopener sponsored">{img}</a> : img}
    </div>
  );
}

function formatJamSummary(jam) {
  if (!jam) return '–';
  const flags = [jam.lead ? ', lead' : '', jam.lost ? ', lost lead' : ''].join('');
  return `${jam.points} pts, ${jam.trips?.length ?? 0} trips${flags}`;
}

function boardConnectionLabel(conn, isFinal) {
  if (isFinal) return 'Final';
  if (conn === 'denied') return 'Access denied';
  if (conn === 'offline') return 'Reconnecting';
  if (conn === 'connecting') return 'Connecting';
  return 'Live';
}

function PenaltiesModal({ state, teams }) {
  const dialog = useRef(null);
  const s = state.value;
  if (!s) return null;
  const sides = ['home', 'away'];
  const number = (side, id) => teams[side].roster.find((r) => r.id === id)?.number ?? '?';
  const totalPenalties = sides.reduce(
    (sum, side) => sum + Object.values(s.teams?.[side]?.penalty_counts ?? {}).reduce((a, b) => a + b, 0),
    0,
  );
  return (
    <div class="fan-actions row">
      <button type="button" class="btn-compact" onClick={() => dialog.current?.showModal()}>
        Penalties{totalPenalties > 0 ? ` (${totalPenalties})` : ''}
      </button>
      <dialog ref={bindDialogLightDismiss(dialog)} aria-label="penalties" closedby="any">
        <div class="stack">
          <div class="row crew-head">
            <h2>Penalties</h2>
            <button type="button" class="btn-compact" onClick={() => dialog.current?.close()}>Close</button>
          </div>
          {sides.map((side) => {
            const counts = Object.entries(s.teams?.[side]?.penalty_counts ?? {}).filter(([, n]) => n > 0);
            return (
              <p key={side} class="team-stat-row" style={{ '--team': teams[side].color_hex }}>
                <strong>{teams[side].name}:</strong> {counts.length ? counts.map(([id, n]) => `#${number(side, id)}×${n}`).join('  ') : 'none'}
              </p>
            );
          })}
          <h3>Jam {s.jam || '–'}</h3>
          {sides.map((side) => (
            <p key={side} class="team-stat-row" style={{ '--team': teams[side].color_hex }}>
              <strong>{teams[side].name}:</strong> {formatJamSummary(s.teams?.[side]?.jam)}
            </p>
          ))}
        </div>
      </dialog>
    </div>
  );
}

function resolveProjectorTheme(query) {
  return query.has('light') || query.has('bright') || query.get('theme') === 'light' ? 'light' : 'dark';
}

function resolveProjectorProfile(query) {
  return query.has('classic') || query.has('xga') || query.get('profile') === 'classic' ? 'classic' : 'modern';
}

function IntermissionTakeover({ snap, state, phase, slides }) {
  const s = state.value;
  const timeout = phase === 'official_timeout';
  return (
    <aside class="intermission" aria-label="sponsor">
      <div class="takeover-bar">
        <span class="takeover-team" style={{ '--team': snap.teams.home.color_hex }}>
          <span>{snap.teams.home.name}</span>
          <strong>{s?.score?.home ?? 0}</strong>
        </span>
        <span class="takeover-clock">
          <span class="takeover-phase">{timeout ? 'Timeout' : 'Intermission'}</span>
          <ClockText state={state} clock={timeout ? 'timeout_clock' : 'period_clock'} />
        </span>
        <span class="takeover-team" style={{ '--team': snap.teams.away.color_hex }}>
          <strong>{s?.score?.away ?? 0}</strong>
          <span>{snap.teams.away.name}</span>
        </span>
      </div>
      <Sponsor sponsor={slides} class="full" />
    </aside>
  );
}

// One route for every screen: container queries pick phone/tablet layouts; ?mode=arena and ?mode=overlay are opt-in.
export function BoutView({ code, mode, query }) {
  const store = boutStore(`public:${code}`);
  const error = useSignal('');
  const retry = useSignal(0);
  const snap = store.snapshot.value;

  const venueDisplay = mode === 'arena' || mode === 'projector' || mode === 'overlay' || mode === 'led';

  useEffect(() => {
    const onOnline = () => {
      if (error.value) {
        error.value = '';
        retry.value = retry.value + 1;
      }
    };
    addEventListener('online', onOnline);
    return () => removeEventListener('online', onOnline);
  }, []);

  useEffect(() => {
    let cancelled = false;
    let stop = () => {};
    error.value = '';
    startTicker();
    if (venueDisplay) syncClock().catch(() => {});
    const t0 = performance.timeOrigin + performance.now();
    get(`/api/bouts/${code}/public-snapshot`)
      .then((s) => {
        if (cancelled) return;
        if (!venueDisplay) seedClockFromServer(s.server_now_ms, Math.max(0, performance.timeOrigin + performance.now() - t0));
        store.snapshot.value = s;
        ingest(store, { state: s.state, last_event_ts: s.last_event_ts });
        if (s.status === 'final') store.final.value = true;
        stop = connectBout({ boutId: s.bout_id, code, realtime: s.realtime, store, reconcilePublic: true });
        if (cancelled) stop();
      })
      .catch((err) => {
        if (!cancelled) error.value = err.status === 404 ? 'No bout with that code.' : err.message;
      });
    return () => {
      cancelled = true;
      stop();
    };
  }, [code, venueDisplay, retry.value]);

  useEffect(() => {
    // OBS 28–30 ships CEF 103 (no CSS :has()), so mode lives on <html> for transparent overlay backgrounds.
    if (!mode) return;
    document.documentElement.dataset.mode = mode;
    return () => {
      delete document.documentElement.dataset.mode;
    };
  }, [mode]);

  useWakeLock(mode !== 'overlay' && !!snap && !store.final.value);

  const sponsors = snap?.sponsors ?? [];
  const strip = useRotation(sponsors.filter((s) => s.tier === 'banner' || s.tier === 'ticker'));
  const slides = useRotation(sponsors.filter((s) => s.tier === 'intermission' || s.tier === 'presenting'));
  const presenting = sponsors.find((s) => s.tier === 'presenting');

  if (error.value) return <main class="page"><h1>Scoreboard</h1><p class="error">{error.value}</p><a href="/">Try another code</a></main>;
  if (!snap) return <main class="page"><p class="muted">Loading…</p></main>;
  const s = store.state.value;
  const phase = s?.phase;
  const overlay = mode === 'overlay';
  const led = mode === 'led';
  const projector = mode === 'projector';
  const arena = mode === 'arena' || projector;
  const theme = projector ? resolveProjectorTheme(query) : undefined;
  const projectorProfile = projector ? resolveProjectorProfile(query) : undefined;
  const swap = query.has('swap') && query.get('swap') !== '0' ? 'true' : undefined;
  const ads = !led && (!overlay || query.get('sponsors') === '1');
  const takeover = arena && (phase === 'between_periods' || phase === 'official_timeout') && slides;
  const variant = ['lower-third', 'corner-bug', 'jam-banner'].find((v) => query.has(v)) ?? '';
  const showStatusPill = !arena || store.final.value || (store.connection.value !== 'live' && store.connection.value !== 'polling');

  return (
    <main
      class="scoreboard-shell"
      data-mode={mode}
      data-theme={theme}
      data-projector={projectorProfile}
      data-swap={swap}
      data-variant={variant}
    >
      {!overlay && !led && (
        <header class="board-head">
          <div class="board-title-group">
            <h1>{snap.title || `${snap.teams.home.name} vs ${snap.teams.away.name}`}</h1>
          </div>
          <Sponsor sponsor={presenting} class="presenting" />
          {showStatusPill && (
            <span class={`badge status-pill conn-${store.final.value ? 'final' : store.connection.value}`}>
              <span class="status-dot" aria-hidden="true" />
              {boardConnectionLabel(store.connection.value, store.final.value)}
            </span>
          )}
        </header>
      )}
      <Scoreboard state={store.state} teams={snap.teams} isFinal={store.final.value} />
      {!arena && ads && <Sponsor sponsor={strip} class={overlay ? 'bug' : 'banner'} />}
      {!overlay && !arena && !led && <PenaltiesModal state={store.state} teams={snap.teams} />}
      {!overlay && !arena && !led && <footer class="board-credit"><a href="/">Scoreboard by bout.day</a></footer>}
      {arena && (
        <footer class="venue-foot">
          {ads ? <Sponsor sponsor={strip} class="banner" /> : <span />}
          <div class="fan-link">
            <QrCode value={`${location.origin}/b/${snap.short_code}`} size={58} label="Follow live scoreboard QR code" />
            <span>Follow live: {location.host}/b/{snap.short_code}</span>
          </div>
        </footer>
      )}
      {takeover && <IntermissionTakeover snap={snap} state={store.state} phase={phase} slides={slides} />}
    </main>
  );
}
