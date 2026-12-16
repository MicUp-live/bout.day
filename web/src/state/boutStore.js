import { batch, effect, signal } from '@preact/signals';
import { get } from './api.js';
import { subscribe } from '../realtime/appsyncClient.js';

// One store per bout_id so a fan with two tracks open in adjacent tabs never mixes state between bouts.
const stores = new Map();

const MAX_SEEN_EVENTS = 1000;
const RECONCILE_MIN_MS = 13_000;
const RECONCILE_JITTER_MS = 4_000;

function reconcileIntervalMs() {
  const [sample] = crypto.getRandomValues(new Uint32Array(1));
  return RECONCILE_MIN_MS + Math.floor(RECONCILE_JITTER_MS * sample / 2 ** 32);
}

function rememberEvent(seen, eventId) {
  if (!eventId || seen.has(eventId)) return false;
  seen.add(eventId);
  if (seen.size > MAX_SEEN_EVENTS) {
    const oldest = seen.values().next().value;
    seen.delete(oldest);
  }
  return true;
}

export function boutStore(boutId) {
  let s = stores.get(boutId);
  if (!s) {
    s = {
      snapshot: signal(null),
      state: signal(null),
      lastEventTs: signal(0),
      lastEvent: signal(null),
      final: signal(false),
      connection: signal('offline'),
      seenEvents: new Set(),
    };
    stores.set(boutId, s);
  }
  return s;
}

// ingest applies a public delta or a command result; older results never overwrite newer state.
export function ingest(store, delta) {
  if (!delta || store.final.value) return;
  if (delta.event_id) rememberEvent(store.seenEvents, delta.event_id);
  if (delta.type === 'bout_final') {
    // The last correction or period end may have been missed. Final stops public reconciliation.
    const { home, away } = delta.score ?? {};
    if (!Number.isSafeInteger(home) || !Number.isSafeInteger(away)) return;
    batch(() => {
      store.state.value = { ...store.state.value, phase: 'regulation_ended', score: { home, away } };
      store.final.value = true;
    });
    return;
  }
  if (!delta.state) return;
  const ts = delta.created_at_ms ?? delta.last_event_ts ?? 0;
  if (ts < store.lastEventTs.value) return;
  batch(() => {
    store.state.value = delta.state;
    store.lastEventTs.value = ts;
    if (delta.type) store.lastEvent.value = delta;
  });
}

async function replayNsoEvents({ boutId, token, store, hydrate, needsSnapshot }, cursor, signal) {
  const page = await get(`/api/bouts/${boutId}/events?after_ts=${cursor}`, { token, signal });
  if (signal.aborted) return cursor;
  // A public echo may already be in seenEvents even though its private snapshot read failed.
  if (page.truncated || page.events?.some(needsSnapshot)) {
    await hydrate(signal);
    return page.last_event_ts ?? cursor;
  }
  for (const ev of page.events ?? []) {
    if (ev.event_id && !rememberEvent(store.seenEvents, ev.event_id)) continue;
    if (ev.type) store.lastEvent.value = ev;
  }
  ingest(store, { state: page.state, last_event_ts: page.last_event_ts });
  return page.last_event_ts;
}

async function rereadPublicSnapshot({ code, store, signal }) {
  const snap = await get(`/api/bouts/${code}/public-snapshot`, { signal });
  if (signal.aborted || (snap.last_event_ts ?? 0) < store.lastEventTs.value) return;
  store.snapshot.value = snap;
  ingest(store, { state: snap.state, last_event_ts: snap.last_event_ts });
  if (snap.status === 'final') store.final.value = true;
}

function connectRealtime({ boutId, realtime, token, store }, onState) {
  const channel = `/public/${boutId.replaceAll('_', '-')}`;
  if (realtime.sse_url) {
    let openedOnce = false;
    onState('connecting');
    const es = new EventSource(`${realtime.sse_url}?channel=${encodeURIComponent(channel)}`);
    es.onopen = () => {
      onState(openedOnce ? 'resync' : 'live');
      openedOnce = true;
    };
    es.onmessage = (m) => {
      try { ingest(store, JSON.parse(m.data)); } catch { /* ignore malformed frame */ }
    };
    es.onerror = () => onState('offline');
    return () => es.close();
  }
  return subscribe({
    realtime,
    channel,
    token,
    onEvent: (delta) => ingest(store, delta),
    onState,
  });
}

export function connectBout(options) {
  const { code, realtime, token, store, reconcilePublic = false } = options;
  if (reconcilePublic && store.final.value) return () => {};
  let stopped = false;
  let activeRead;
  let disconnect = null;
  let pollTimer = null;
  // Public frames and local command replies can advance past missed private edits.
  let privateCursor = options.privateCursor ?? store.lastEventTs.value;
  let denied = false;
  let retryingSubscription = false;
  let pushLive = false;

  const onState = (state) => {
    if (stopped) return;
    pushLive = state === 'live' || state === 'resync';
    if (token && state === 'denied') {
      denied = true;
      // A valid HTTP lease doesn't guarantee AppSync will accept the next subscription.
      // Verify immediately once, then let periodic reconciliation pace repeated denials.
      store.connection.value = retryingSubscription ? 'delayed' : 'connecting';
      if (!retryingSubscription) void catchUp(true);
      return;
    }
    store.connection.value = pushLive ? 'live' : state;
    if (!pushLive) return;
    retryingSubscription = false;
    if (state === 'resync' || !realtime.sse_url) void catchUp(state === 'resync');
  };

  const refreshStation = async (signal) => {
    const cursor = await replayNsoEvents(options, privateCursor, signal);
    if (signal.aborted) return;
    privateCursor = cursor;
    if (!denied) return;
    denied = false;
    retryingSubscription = true;
    disconnect?.();
    disconnect = connectRealtime(options, onState);
  };

  const updateConnection = () => {
    if (!realtime) store.connection.value = 'polling';
    else if (token) store.connection.value = pushLive ? 'live' : 'delayed';
    else if (store.connection.value === 'offline') store.connection.value = 'polling';
  };

  const catchUp = async (reconnected = false) => {
    if (stopped || (activeRead && !reconnected)) return;
    // The previous HTTP connection may still be stalled after the realtime transport reconnects.
    activeRead?.abort();
    const read = new AbortController();
    activeRead = read;
    const { signal } = read;
    try {
      if (token) await refreshStation(signal);
      else await rereadPublicSnapshot({ code, store, signal });
      if (!signal.aborted) updateConnection();
    } catch (err) {
      if (signal.aborted) return;
      if (token && (err.status === 401 || err.code === 'LEASE_STALE' || err.code === 'BOUT_FINAL')) {
        options.demote(err);
        return;
      }
      if (!reconcilePublic || !realtime) store.connection.value = 'offline';
    } finally {
      if (activeRead === read) activeRead = undefined;
    }
  };

  const pauseTransport = () => {
    activeRead?.abort();
    disconnect?.();
    disconnect = null;
    if (pollTimer !== null) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  };

  const startTransport = (resuming = false) => {
    if (stopped || (reconcilePublic && store.final.value)) return;
    if (realtime && !disconnect) {
      disconnect = connectRealtime(options, onState);
    }
    if (!realtime) store.connection.value = 'polling';
    if ((!realtime || reconcilePublic || token) && pollTimer === null) {
      // A failed publish leaves the socket healthy. Spread periodic reads across devices.
      const intervalMs = realtime ? reconcileIntervalMs() : 2000;
      pollTimer = setInterval(catchUp, intervalMs);
    }
    if (resuming && (!realtime || realtime.sse_url)) void catchUp(true);
  };

  const onVisibilityChange = () => {
    if (stopped || store.final.value) return;
    if (document.hidden) pauseTransport();
    else if (!disconnect && pollTimer === null) startTransport(true);
  };
  const trackVisibility = reconcilePublic && typeof document !== 'undefined';
  if (trackVisibility) document.addEventListener('visibilitychange', onVisibilityChange);

  const stop = () => {
    if (stopped) return;
    stopped = true;
    if (trackVisibility) document.removeEventListener('visibilitychange', onVisibilityChange);
    pauseTransport();
  };

  if (!trackVisibility || !document.hidden) startTransport(false);

  const stopFinalWatch = reconcilePublic ? effect(() => {
    if (store.final.value) stop();
  }) : null;

  return () => {
    stopFinalWatch?.();
    stop();
  };
}
