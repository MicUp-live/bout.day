import { effect, signal } from '@preact/signals';
import { get } from './api.js';
import { subscribe } from '../realtime/appsyncClient.js';

// One store per bout_id so a fan with two tracks open in adjacent tabs never mixes state between bouts.
const stores = new Map();

const MAX_SEEN_EVENTS = 1000;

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
  if (!delta) return;
  if (delta.event_id) rememberEvent(store.seenEvents, delta.event_id);
  if (delta.type === 'bout_final') {
    store.final.value = true;
    return;
  }
  if (!delta.state) return;
  const ts = delta.created_at_ms ?? delta.last_event_ts ?? 0;
  if (ts && ts < store.lastEventTs.value) return;
  store.state.value = delta.state;
  if (ts) store.lastEventTs.value = ts;
  if (delta.type) store.lastEvent.value = delta;
}

async function replayNsoEvents({ boutId, token, store, signal }) {
  const page = await get(`/api/bouts/${boutId}/events?after_ts=${store.lastEventTs.value}`, { token, signal });
  if (signal.aborted) return;
  for (const ev of page.events ?? []) {
    if (ev.event_id && !rememberEvent(store.seenEvents, ev.event_id)) continue;
    if (ev.type) store.lastEvent.value = ev;
  }
  ingest(store, { state: page.state, last_event_ts: page.last_event_ts });
}

async function rereadPublicSnapshot({ code, store, signal }) {
  const snap = await get(`/api/bouts/${code}/public-snapshot`, { signal });
  if (signal.aborted || (snap.last_event_ts ?? 0) < store.lastEventTs.value) return;
  store.snapshot.value = snap;
  ingest(store, { state: snap.state, last_event_ts: snap.last_event_ts });
  if (snap.status === 'final') store.final.value = true;
}

function connectRealtime({ boutId, realtime, token, store, isBusy }, catchUp) {
  const channel = `/public/${boutId.replaceAll('_', '-')}`;
  if (realtime.sse_url) {
    let openedOnce = false;
    store.connection.value = 'connecting';
    const es = new EventSource(`${realtime.sse_url}?channel=${encodeURIComponent(channel)}`);
    es.onopen = () => {
      store.connection.value = 'live';
      if (openedOnce && !isBusy?.()) void catchUp(true);
      openedOnce = true;
    };
    es.onmessage = (m) => {
      if (isBusy?.()) return;
      try { ingest(store, JSON.parse(m.data)); } catch { /* ignore malformed frame */ }
    };
    es.onerror = () => { store.connection.value = 'offline'; };
    return () => es.close();
  }
  return subscribe({
    realtime,
    channel,
    token,
    onEvent: (delta) => { if (!isBusy?.()) ingest(store, delta); },
    onState: (s) => {
      store.connection.value = s === 'resync' ? 'live' : s;
      if ((s === 'live' || s === 'resync') && !isBusy?.()) void catchUp(s === 'resync');
    },
  });
}

export function connectBout(options) {
  const { boutId, code, realtime, token, store, reconcilePublic = false } = options;
  if (reconcilePublic && store.final.value) return () => {};
  let stopped = false;
  let activeRead;
  const catchUp = async (reconnected = false) => {
    if (stopped || (activeRead && !reconnected)) return;
    // The previous HTTP connection may still be stalled after the realtime transport reconnects.
    activeRead?.abort();
    const read = new AbortController();
    activeRead = read;
    const { signal } = read;
    try {
      if (token) await replayNsoEvents({ boutId, token, store, signal });
      else await rereadPublicSnapshot({ code, store, signal });
      if (!signal.aborted && !realtime) store.connection.value = 'polling';
    } catch {
      if (!signal.aborted && (!reconcilePublic || !realtime)) store.connection.value = 'offline';
    } finally {
      if (activeRead === read) activeRead = undefined;
    }
  };

  const disconnect = realtime ? connectRealtime(options, catchUp) : null;
  const stop = () => {
    if (stopped) return;
    stopped = true;
    activeRead?.abort();
    disconnect?.();
  };
  if (!realtime) store.connection.value = 'polling';
  const stopPolling = (!realtime || reconcilePublic) ? effect(() => {
    if (reconcilePublic && store.final.value) {
      stop();
      return;
    }
    // A failed publish leaves the socket healthy. Spread periodic reads across viewers and use the CDN cache.
    const timer = setInterval(catchUp, realtime ? 4000 + 2000 * Math.random() : 2000);
    return () => clearInterval(timer);
  }) : null;

  return () => {
    stopPolling?.();
    stop();
  };
}
