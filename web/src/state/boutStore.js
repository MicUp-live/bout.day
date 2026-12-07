import { signal } from '@preact/signals';
import { get } from './api.js';
import { subscribe } from '../realtime/appsyncClient.js';

// One store per bout_id so a fan with two tracks open in adjacent tabs never mixes state between bouts.
const stores = new Map();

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
    };
    stores.set(boutId, s);
  }
  return s;
}

// ingest applies a public delta or a command result; older results never overwrite newer state.
export function ingest(store, delta) {
  if (!delta) return;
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

// connectBout keeps a store current: AppSync when the deployment has it, polling otherwise (local mode). After any
// reconnect, spectators re-read the CDN-cached public snapshot and NSO consoles replay events after their last timestamp.
export function connectBout({ boutId, code, realtime, token, store, isBusy }) {
  const catchUp = async () => {
    try {
      if (token) {
        const page = await get(`/api/bouts/${boutId}/events?after_ts=${store.lastEventTs.value}`, { token });
        ingest(store, { state: page.state, last_event_ts: page.last_event_ts });
      } else {
        const snap = await get(`/api/bouts/${code}/public-snapshot`);
        store.snapshot.value = snap;
        ingest(store, { state: snap.state, last_event_ts: snap.last_event_ts });
        if (snap.status === 'final') store.final.value = true;
      }
    } catch {
      store.connection.value = 'offline';
    }
  };
  if (!realtime) {
    store.connection.value = 'polling';
    const id = setInterval(catchUp, 2000);
    return () => clearInterval(id);
  }
  const channel = `/public/${boutId.replaceAll('_', '-')}`;
  if (realtime.sse_url) {
    let openedOnce = false;
    store.connection.value = 'connecting';
    const es = new EventSource(`${realtime.sse_url}?channel=${encodeURIComponent(channel)}`);
    es.onopen = () => {
      store.connection.value = 'live';
      if (openedOnce && !isBusy?.()) void catchUp();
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
      if ((s === 'live' || s === 'resync') && !isBusy?.()) void catchUp();
    },
  });
}
