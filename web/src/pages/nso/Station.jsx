import { computed, useSignal, useSignalEffect } from '@preact/signals';
import { useEffect, useMemo } from 'preact/hooks';
import { get, roleToken } from '../../state/api.js';
import { boutStore, connectBout, ingest } from '../../state/boutStore.js';
import { serverNow, startTicker, syncClock, synced } from '../../state/clockSync.js';
import { createOutbox } from '../../state/idbOutbox.js';
import { applyOptimistic } from '../../state/optimisticReducer.js';
import { Scoreboard } from '../../components/Scoreboard.jsx';
import { useWakeLock } from '../../components/wakeLock.js';
import { Sbo } from './Sbo.jsx';
import { Jt, JtCue } from './Jt.jsx';
import { Sk } from './Sk.jsx';
import { Plt } from './Plt.jsx';
import { Pt } from './Pt.jsx';
import { Pbt } from './Pbt.jsx';
import { pinnedTeam, roleNames } from './roles.js';
import '../../styles/layout.css';

const errorText = {
  INVALID_TRANSITION: 'That action is not available in the current phase.',
  STALE_TRANSITION: 'Another official updated the bout just before that tap.',
  LEASE_STALE: 'This station was handed to another device.',
  BOUT_FINAL: 'This bout is final. Commands are closed.',
  NO_TIMEOUTS_REMAINING: 'No team timeouts remaining.',
  NO_REVIEWS_REMAINING: 'No official reviews remaining this period.',
  ROSTER_LIMIT_EXCEEDED: 'Roster exceeds the maximum number of skaters.',
};
const friendlyError = (cmd, err) => errorText[err.code] ?? `${cmd.type.replaceAll('_', ' ')} could not be applied (${err.message || err.code}).`;

// The SBO's taps are the record of when a clock started or stopped, so they carry the calibrated tap instant.
const clockCommands = new Set([
  'start_jam', 'end_jam', 'end_period', 'commit_clock_expiry', 'start_overtime', 'start_additional_jam', 'clock_undo',
  'start_official_timeout', 'start_team_timeout', 'start_official_review', 'use_official_review_as_timeout',
  'set_official_review_retained', 'end_timeout', 'set_period_clock', 'set_next_jam_clock', 'set_injury_continuation_upcoming', 'set_sudden_scoring',
]);

const scoreAuditCommands = new Set(['set_trip_score', 'correct_trip_score', 'remove_scoring_trip']);
const STATION_CACHE_PREFIX = 'jamline.station.';
const CODE_CACHE_PREFIX = 'jamline.code.';

function saveStationCache(code, role, pub, snap) {
  try {
    if (!pub?.bout_id || !snap) return;
    localStorage.setItem(`${CODE_CACHE_PREFIX}${code}`, pub.bout_id);
    localStorage.setItem(`${STATION_CACHE_PREFIX}${pub.bout_id}.${role}`, JSON.stringify({ pub, nso: snap }));
  } catch {
    // Quota or private-mode storage errors must never block live officiating.
  }
}

function loadStationCache(code, role, boutId) {
  try {
    const id = boutId || localStorage.getItem(`${CODE_CACHE_PREFIX}${code}`);
    if (!id) return null;
    const raw = localStorage.getItem(`${STATION_CACHE_PREFIX}${id}.${role}`);
    if (!raw) return null;
    const parsed = JSON.parse(raw);
    if (!parsed?.pub?.bout_id || !parsed?.nso) return null;
    return parsed;
  } catch {
    return null;
  }
}

function clearStationCache(boutId, role) {
  try {
    localStorage.removeItem(`${STATION_CACHE_PREFIX}${boutId}.${role}`);
  } catch {
    // Ignore storage teardown errors.
  }
}

const penaltyEvents = new Set(['record_penalty', 'edit_penalty', 'remove_penalty']);
const penaltySyncRoles = new Set(['hnso', 'pbt', 'pt', 'pt1', 'pt2']);
const lineupSyncRoles = new Set(['hnso', 'plt', 'plt1', 'plt2']);

async function loadPublicWithCache(code, role, tokenOverride) {
  try {
    return { pub: await get(`/api/bouts/${code}/public-snapshot`), offlineNso: null };
  } catch (err) {
    const cached = loadStationCache(code, role);
    const cachedToken = cached ? (tokenOverride ?? roleToken.get(cached.pub.bout_id, role)) : null;
    if (!cached || !cachedToken) throw err;
    return { pub: cached.pub, offlineNso: cached.nso };
  }
}

function applyNsoSnapshot(store, nso, pub, snap) {
  nso.value = snap;
  store.snapshot.value = pub;
  ingest(store, { state: snap.state, last_event_ts: snap.confirmed_ts ?? snap.last_event_ts });
  if (snap.status === 'final') store.final.value = true;
}

async function hydrateInitialSnapshot({ offlineNso, hydrate, applySnapshot, code, role, boutId }) {
  if (offlineNso) {
    applySnapshot(offlineNso);
    return null;
  }
  try {
    await hydrate();
    return null;
  } catch (err) {
    if (err.status === 401 || err.code === 'LEASE_STALE') {
      return { status: 'standby', message: err.message };
    }
    const cached = loadStationCache(code, role, boutId);
    if (!cached?.nso) {
      return { status: 'error', message: err.message };
    }
    applySnapshot(cached.nso);
    return null;
  }
}

function prepareCommand(role, cmd, at) {
  const full = { ...cmd };
  if (pinnedTeam[role] && !full.team) full.team = pinnedTeam[role];
  if (clockCommands.has(cmd.type)) full.client_occurred_at_server_ms = at;
  if (scoreAuditCommands.has(cmd.type) && synced.value) full.entered_at_ms = at;
  return full;
}

function shouldRefreshOnResult(role, res, cmd) {
  return Boolean(res.penalty_id || res.box_trip_id || (lineupSyncRoles.has(role) && cmd?.type === 'set_jam_lineup'));
}

function shouldRefreshOnEvent(role, ev) {
  return (
    ev?.type === 'set_team_roster' ||
    (penaltySyncRoles.has(role) && penaltyEvents.has(ev?.type)) ||
    (lineupSyncRoles.has(role) && ev?.type === 'set_jam_lineup')
  );
}

function demoteStatus(err) {
  return err.code === 'BOUT_FINAL' ? 'final' : 'standby';
}

// useStation hydrates an NSO console from the uncached snapshot, keeps it live, and routes taps through the outbox.
export function useStation(code, role, tokenOverride) {
  const store = boutStore(`nso:${code}:${role}`);
  const nso = useSignal(null);
  const status = useSignal('loading');
  const notice = useSignal('');
  const queue = useSignal([]);
  const lastPenalty = useSignal(null);
  const paused = useSignal(null);
  const retry = useSignal(0);
  const ctx = useMemo(() => {
    const state = computed(() => {
      const confirmed = store.state.value;
      if (paused.value || store.final.value) return confirmed;
      return queue.value.reduce((s, { cmd, queuedAt }) =>
        applyOptimistic(s, cmd, cmd.client_occurred_at_server_ms ?? queuedAt), confirmed);
    });
    return {
      store: { ...store, state }, nso, status, notice, paused, lastPenalty,
      queuedCommands: computed(() => queue.value.map(({ cmd, key, feedback }) => ({ ...cmd, queueKey: key, feedback }))),
      expiryState: computed(() => paused.value || queue.value.some(({ cmd }) => clockCommands.has(cmd.type)) ? null : store.state.value),
      pending: computed(() => queue.value.length), send: () => Promise.resolve(), refresh: () => Promise.resolve(),
    };
  }, [store]);

  useEffect(() => {
    const onOnline = () => {
      if (status.value === 'error') {
        status.value = 'loading';
        notice.value = '';
        retry.value = retry.value + 1;
      } else if (status.value === 'ready') {
        syncClock().catch(() => {});
        ctx.refresh();
      }
    };
    addEventListener('online', onOnline);
    return () => removeEventListener('online', onOnline);
  }, [ctx]);

  useEffect(() => {
    let stop = () => {};
    let outbox;
    let cancelled = false;
    (async () => {
      startTicker();
      await syncClock().catch(() => {});
      const { pub, offlineNso } = await loadPublicWithCache(code, role, tokenOverride);
      if (cancelled) return;
      const token = tokenOverride ?? roleToken.get(pub.bout_id, role);
      if (!token) {
        // Without a lease this device is a read-only standby: live clocks from the public channel, no controls.
        store.snapshot.value = pub;
        ingest(store, { state: pub.state, last_event_ts: pub.last_event_ts });
        status.value = 'unclaimed';
        stop = connectBout({ boutId: pub.bout_id, code, realtime: pub.realtime, store });
        return;
      }
      const applySnapshot = (snap) => applyNsoSnapshot(store, nso, pub, snap);
      const hydrate = async (signal) => {
        const snap = await get(`/api/bouts/${pub.bout_id}/nso-snapshot`, { token, signal });
        if (cancelled || signal?.aborted || snap.last_event_ts < (nso.value?.last_event_ts ?? 0)) return;
        applySnapshot(snap);
        saveStationCache(code, role, pub, { ...snap, state: store.state.value, confirmed_ts: store.lastEventTs.value });
      };
      ctx.refresh = () => hydrate().catch(() => {});
      const failure = await hydrateInitialSnapshot({ offlineNso, hydrate, applySnapshot, code, role, boutId: pub.bout_id });
      if (cancelled) return;
      if (failure) {
        status.value = failure.status;
        notice.value = failure.message;
        return;
      }
      const demote = (err) => {
        paused.value = null;
        roleToken.clear(pub.bout_id, role);
        clearStationCache(pub.bout_id, role);
        status.value = demoteStatus(err);
        stop();
        outbox?.dispose();
      };
      outbox = createOutbox(pub.bout_id, {
        role,
        token: () => token,
        onPending: (items) => (queue.value = items),
        onResult: (res, cmd, feedback) => {
          ingest(store, res);
          if (res.penalty_id && (cmd.type === 'record_penalty' || cmd.type === 'edit_penalty')) {
            lastPenalty.value = { ...cmd, penalty_id: res.penalty_id, feedback };
          } else if (cmd.type === 'remove_penalty') {
            lastPenalty.value = { ...cmd, feedback };
          }
          if (cmd.type === 'remove_penalty' || shouldRefreshOnResult(role, res, cmd)) hydrate().catch(() => {});
        },
        onDrop: (cmd, err) => {
          notice.value = friendlyError(cmd, err);
          hydrate().catch(() => {});
        },
        onResync: () => syncClock().catch(() => {}),
        onPause: (review, refresh) => {
          paused.value = review;
          if (refresh) ctx.refresh();
        },
        onDemote: demote,
      });
      await outbox.ready;
      if (cancelled) return;
      ctx.resolvePause = (items, replay) => outbox.resolvePause(items, replay).catch((err) => {
        notice.value = `Could not update queued taps: ${err.message}`;
      });
      ctx.send = (cmd, feedback) => {
        if (paused.value || status.value !== 'ready' || store.final.value) return Promise.resolve();
        const at = Math.round(serverNow());
        const full = prepareCommand(role, cmd, at);
        return outbox.enqueue(full, store.lastEventTs.value, feedback).catch((err) => {
          notice.value = `Could not queue tap: ${err.message}`;
        });
      };
      status.value = 'ready';
      const stopCache = store.state.subscribe((state) => {
        if (state && nso.value && !cancelled && status.value === 'ready') {
          saveStationCache(code, role, pub, { ...nso.value, state, confirmed_ts: store.lastEventTs.value });
        }
      });
      void outbox.flush();
      const stopConn = connectBout({
        boutId: pub.bout_id, code, realtime: pub.realtime, token, store, hydrate, demote,
        privateCursor: nso.value.last_event_ts,
        needsSnapshot: (ev) => ev.created_at_ms > nso.value.last_event_ts && shouldRefreshOnEvent(role, ev),
      });
      const stopEvents = store.lastEvent.subscribe((ev) => {
        if (shouldRefreshOnEvent(role, ev)) hydrate().catch(() => {});
      });
      stop = () => {
        stopCache();
        stopEvents();
        stopConn();
      };
    })().catch((err) => {
      if (!cancelled) {
        status.value = 'error';
        notice.value = err.message;
      }
    });
    return () => {
      cancelled = true;
      stop();
      outbox?.dispose();
    };
  }, [code, role, tokenOverride, retry.value]);

  return ctx;
}

export const panels = { sbo: Sbo, jt: Jt, sk: Sk, sk1: Sk, sk2: Sk, plt: Plt, plt1: Plt, plt2: Plt, pt: Pt, pt1: Pt, pt2: Pt, pbt: Pbt };

function stationConnectionLabel(isOnline, conn) {
  if (!isOnline) return 'Offline';
  if (conn === 'denied') return 'Access denied';
  if (conn === 'delayed') return 'Delayed';
  if (conn === 'offline') return 'Reconnecting';
  if (conn === 'connecting') return 'Connecting';
  return 'Live';
}

function offlineBannerMessage(isOnline, pendingCount) {
  const plural = pendingCount === 1 ? '' : 's';
  if (!isOnline) return `Offline — ${pendingCount} queued tap${plural} waiting to sync on reconnect.`;
  if (pendingCount > 0) return `Syncing ${pendingCount} queued tap${plural}…`;
  return 'Reconnecting to server…';
}

function ClockReview({ ctx }) {
  const { items, reason } = ctx.paused.value;
  const confirming = useSignal(false);
  const busy = reason === 'REPLAYING' || reason === 'DISCARDING';
  const replayable = reason === 'DRIFT_EXCEEDED' && items.length <= 16 && items[0].cursor != null &&
    items.every(({ cmd }) => clockCommands.has(cmd.type));
  const discard = () => {
    if (confirming.value) void ctx.resolvePause(items, false);
    else confirming.value = true;
  };
  return (
    <div class="offline-banner" role="alert">
      <p>Queue paused. {replayable ? 'Replay within five minutes. Clock, box or lineup changes may require Head NSO review.' :
        !busy && 'Cannot replay safely. Reconcile with the Head NSO before discarding.'}</p>
      <ol>{items.map(({ cmd, key, queuedAt }) => (
        <li key={key}>{cmd.type.replaceAll('_', ' ')} · {new Date(cmd.client_occurred_at_server_ms ?? queuedAt).toLocaleTimeString()}</li>
      ))}</ol>
      {busy && <button disabled>{reason === 'REPLAYING' ? 'Replaying…' : 'Discarding…'}</button>}
      {replayable && !confirming.value && <button onClick={() => ctx.resolvePause(items, true)}>Replay original times</button>}
      {!busy && <button onClick={discard}>{confirming.value ? 'Confirm discard' : 'Discard queued taps'}</button>}
      {!busy && confirming.value && <button onClick={() => (confirming.value = false)}>Cancel</button>}
    </div>
  );
}

export function StationFrame({ ctx, role, className = '', children }) {
  const { status, notice, store, nso, pending } = ctx;
  const online = useSignal(typeof navigator === 'undefined' ? true : navigator.onLine);
  useEffect(() => {
    const on = () => (online.value = true);
    const off = () => (online.value = false);
    addEventListener('online', on);
    addEventListener('offline', off);
    return () => {
      removeEventListener('online', on);
      removeEventListener('offline', off);
    };
  }, []);
  useWakeLock(status.value === 'ready');
  useSignalEffect(() => {
    if (notice.value) {
      const id = setTimeout(() => (notice.value = ''), 6000);
      return () => clearTimeout(id);
    }
  });
  const officialName = nso.value?.official_name;
  const showOfficialName = officialName && officialName !== (roleNames[role] ?? role);
  const connClass = !online.value ? 'offline' : store.connection.value;
  const showOfflineBanner = !online.value || store.connection.value === 'offline' || pending.value > 0;
  return (
    <main class={`page nso${className ? ` ${className}` : ''}`} data-role={role}>
      <header class="row">
        <h1>{roleNames[role] ?? role}</h1>
        {showOfficialName && <span class="muted">{officialName}</span>}
        <span class={`badge status-pill conn-${connClass}`}>
          <span class="status-dot" aria-hidden="true" />
          {stationConnectionLabel(online.value, store.connection.value)}
        </span>
      </header>
      {status.value === 'standby' && (
        <div class="standby" role="alert">
          Standby: this station was handed to another device or revoked. <a href={`/b/${nso.value?.short_code ?? ''}/nso/join`}>Rejoin</a>
        </div>
      )}
      {(status.value === 'final' || store.final.value) && <output class="standby">This bout is final. Commands are closed.</output>}
      {ctx.paused.value ? <ClockReview ctx={ctx} /> : showOfflineBanner && (
        <div class="offline-banner" role="alert">
          {offlineBannerMessage(online.value, pending.value)}
        </div>
      )}
      {notice.value && <p class="error" role="alert">{notice.value}</p>}
      {nso.value && <Scoreboard state={store.state} teams={nso.value.teams} />}
      {status.value === 'ready' && !ctx.paused.value && children}
    </main>
  );
}

export function Station({ code, role }) {
  const ctx = useStation(code, role);
  useWakeLock(role === 'jt' && ctx.status.value === 'unclaimed');
  const Panel = panels[role];
  if (!Panel) return <main class="page"><h1>Unknown station</h1><a href={`/b/${code}/nso/join`}>Pick a station</a></main>;
  if (ctx.status.value === 'unclaimed') {
    if (role === 'jt') {
      return (
        <main class="page nso" data-role="jt">
          <h1>{roleNames.jt}</h1>
          <p class="muted">
            Read-only infield clock (synced with SBO).{' '}
            <a href={`/b/${code}/nso/join?role=jt`}>Request active eJT</a> to tap Start/End jam from the track.
          </p>
          <JtCue state={ctx.store.state} />
          {ctx.store.snapshot.value && <Scoreboard state={ctx.store.state} teams={ctx.store.snapshot.value.teams} />}
        </main>
      );
    }
    return (
      <main class="page nso" data-role={role}>
        <h1>{roleNames[role]}</h1>
        <output class="standby">
          Standby: {role === 'sbo' ? 'the Master Clock is locked to the approved SBO device' : 'this device does not hold the station'}. Controls are
          read-only. <a href={`/b/${code}/nso/join?role=${role}`}>Request this station</a>
        </output>
        {ctx.store.snapshot.value && <Scoreboard state={ctx.store.state} teams={ctx.store.snapshot.value.teams} />}
      </main>
    );
  }
  return (
    <StationFrame ctx={ctx} role={role}>
      {!ctx.store.final.value && <Panel ctx={ctx} role={role} />}
    </StationFrame>
  );
}
