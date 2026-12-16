import { signal } from '@preact/signals';
import { api, ApiError, randomId, reconnectDelay, TRANSIENT_HTTP_CODES } from './api.js';

// The outbox keeps NSO taps through Wi-Fi blips: commands persist in IndexedDB (keyed by bout_id so tabs on different
// bouts never share a queue) and flush single-flight in FIFO order, each with the Idempotency-Key it was created with
// so a retry after a lost response can never double-apply.
const DB = 'jamline-outbox';
const STORE = 'commands';

let dbPromise;
function db() {
  dbPromise ??= new Promise((resolve, reject) => {
    const req = indexedDB.open(DB, 1);
    req.onupgradeneeded = () => {
      const store = req.result.createObjectStore(STORE, { keyPath: 'seq', autoIncrement: true });
      store.createIndex('bout', 'boutId');
    };
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => {
      dbPromise = undefined;
      reject(req.error);
    };
  });
  return dbPromise;
}

async function tx(mode, fn) {
  const d = await db();
  return new Promise((resolve, reject) => {
    const t = d.transaction(STORE, mode);
    const out = fn(t.objectStore(STORE));
    t.oncomplete = () => resolve(out?.result ?? out);
    t.onerror = () => reject(t.error);
  });
}

const pending = (boutId) => tx('readonly', (s) => s.index('bout').getAll(boutId));
const remove = (seq) => tx('readwrite', (s) => s.delete(seq));

function acknowledge(group, createdAt) {
  const [head] = group;
  return tx('readwrite', (s) => {
    for (const item of group) s.delete(item.seq);
    // Include taps enqueued during the POST. A crash must not leave the next head
    // pointing at a cursor from before its own predecessor committed.
    const req = s.index('bout').openCursor(head.boutId);
    req.onsuccess = () => {
      const row = req.result;
      if (!row) return;
      if (row.value.cursor === head.cursor && createdAt > head.cursor) {
        row.update({ ...row.value, cursor: createdAt });
      }
      row.continue();
    };
  });
}

const clear = (boutId) =>
  tx('readwrite', (s) => {
    const req = s.index('bout').openKeyCursor(boutId);
    req.onsuccess = () => {
      const cur = req.result;
      if (!cur) return;
      s.delete(cur.primaryKey);
      cur.continue();
    };
  });

export function createOutbox(boutId, { role = '', token, onResult, onDrop, onDemote, onResync, onCountChange, onPause }) {
  // Partition the IDB index by boutId + role so two stations on one shared laptop never flush or drop each other's taps.
  const queueKey = role ? `${boutId}:${role}` : boutId;
  let flushing = false;
  let resolving = false;
  let disposed = false;
  let retryTimer;
  let attempt = 0;
  const count = signal(0);

  const setCount = (n) => {
    count.value = n;
    onCountChange?.(n);
  };

  const ready = pending(queueKey)
    .then((items) => {
      if (disposed) return;
      setCount(items.length);
      const first = items[0];
      if (first?.paused || first?.batchSize) onPause({ items, reason: first.paused ?? 'REPLAYING' }, Boolean(first.paused));
    });

  async function enqueue(cmd, cursor) {
    await tx('readwrite', (s) => s.add({ boutId: queueKey, cmd, cursor, key: randomId(), queuedAt: Date.now() }));
    setCount(count.value + 1);
    if (!retryTimer) return flush();
  }

  async function resolvePause(items, replay) {
    if (disposed || resolving) return;
    resolving = true;
    const [first] = items;
    onPause({ items, reason: replay ? 'REPLAYING' : 'DISCARDING' });
    try {
      await tx('readwrite', (s) => {
        if (replay) {
          s.put({ ...first, paused: null, batchSize: items.length });
        } else {
          for (const item of items) s.delete(item.seq);
        }
      });
      if (!replay) onPause(null, true);
    } catch (err) {
      onPause({ items, reason: first.paused });
      throw err;
    } finally {
      resolving = false;
    }
    await resume();
  }

  async function sendNext(items) {
    const [next] = items;
    if (next.paused) return false;
    const group = items.slice(0, next.batchSize ?? 1);
    const body = next.batchSize ? {
      clock_recovery: { after_ts: next.cursor, taps: group.map(({ key, cmd }) => ({ key, command: cmd })) },
    } : next.cmd;
    try {
      const { data } = await api(`/api/bouts/${boutId}/commands`, {
        method: 'POST', body, token: token(), headers: { 'Idempotency-Key': next.key }, timeoutMs: 8000,
      });
      attempt = 0;
      await acknowledge(group, data.created_at_ms);
      const rest = await pending(queueKey);
      setCount(rest.length);
      onResult?.(data, rest.length > 0, next.cmd);
      if (next.batchSize) onPause(null);
      return true;
    } catch (err) {
      if (!(err instanceof ApiError) || err.status >= 500 || err.status === 429 || TRANSIENT_HTTP_CODES.has(err.code)) {
        // Network failure, transient server/rate-limit error, or a non-JSON reply from a gateway or Wi-Fi sign-in page:
        // keep the queue and retry with the same Idempotency-Key.
        if (!disposed) retryTimer = setTimeout(flush, reconnectDelay(++attempt));
        return false;
      }
      attempt = 0;
      if (err.code === 'LEASE_STALE' || err.code === 'BOUT_FINAL' || err.status === 401) {
        await clear(queueKey);
        setCount(0);
        onPause(null);
        onDemote?.(err);
        return false;
      }
      if (err.code === 'DRIFT_EXCEEDED' || next.batchSize) {
        await tx('readwrite', (s) => s.put({ ...next, paused: err.code }));
        onResync?.(err);
        const paused = await pending(queueKey);
        onPause({ items: paused, reason: err.code }, true);
        return false;
      }
      await remove(next.seq);
      onDrop?.(next.cmd, err);
      return true;
    }
  }

  async function syncRemainingCount() {
    flushing = false;
    try {
      const rest = await pending(queueKey);
      if (!disposed) setCount(rest.length);
    } catch {
      // Ignore IDB errors during teardown.
    }
  }

  async function flush() {
    if (flushing || resolving || disposed) return;
    flushing = true;
    clearTimeout(retryTimer);
    retryTimer = undefined;
    try {
      while (!disposed) {
        const items = await pending(queueKey);
        if (!items.length || !(await sendNext(items))) break;
      }
    } finally {
      await syncRemainingCount();
    }
  }

  function resume() {
    attempt = 0;
    return flush();
  }

  addEventListener('online', resume);
  return {
    ready,
    enqueue,
    resolvePause,
    flush,
    count,
    dispose: () => {
      disposed = true;
      clearTimeout(retryTimer);
      removeEventListener('online', resume);
    },
  };
}
