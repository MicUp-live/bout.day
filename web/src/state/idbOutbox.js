import { signal } from '@preact/signals';
import { api, ApiError, randomId, TRANSIENT_HTTP_CODES } from './api.js';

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

export function createOutbox(boutId, { role = '', token, onResult, onDrop, onDemote, onResync, onCountChange }) {
  // Partition the IDB index by boutId + role so two stations on one shared laptop never flush or drop each other's taps.
  const queueKey = role ? `${boutId}:${role}` : boutId;
  let flushing = false;
  let disposed = false;
  let retryTimer;
  const count = signal(0);

  const setCount = (n) => {
    count.value = n;
    onCountChange?.(n);
  };

  void pending(queueKey)
    .then((items) => {
      if (!disposed) setCount(items.length);
    })
    .catch(() => {});

  async function enqueue(cmd) {
    await tx('readwrite', (s) => s.add({ boutId: queueKey, cmd, key: randomId(), queuedAt: Date.now() }));
    setCount(count.value + 1);
    return flush();
  }

  async function sendNext(next) {
    try {
      const { data } = await api(`/api/bouts/${boutId}/commands`, {
        method: 'POST', body: next.cmd, token: token(), headers: { 'Idempotency-Key': next.key },
      });
      await remove(next.seq);
      const rest = await pending(queueKey);
      setCount(rest.length);
      onResult?.(data, rest.length > 0, next.cmd);
      return true;
    } catch (err) {
      if (!(err instanceof ApiError) || err.status >= 500 || err.status === 429 || TRANSIENT_HTTP_CODES.has(err.code)) {
        // Network failure, transient server/rate-limit error, or a non-JSON reply from a gateway or Wi-Fi sign-in page:
        // keep the queue and retry with the same Idempotency-Key.
        if (!disposed) retryTimer = setTimeout(flush, 1500);
        return false;
      }
      if (err.code === 'LEASE_STALE' || err.code === 'BOUT_FINAL' || err.status === 401) {
        await clear(queueKey);
        setCount(0);
        onDemote?.(err);
        return false;
      }
      await remove(next.seq);
      if (err.code === 'DRIFT_EXCEEDED') onResync?.(err);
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
    if (flushing || disposed) return;
    flushing = true;
    clearTimeout(retryTimer);
    try {
      while (!disposed) {
        const [next] = await pending(queueKey);
        if (!next || !(await sendNext(next))) break;
      }
    } finally {
      await syncRemainingCount();
    }
  }

  addEventListener('online', flush);
  return {
    enqueue,
    flush,
    count,
    dispose: () => {
      disposed = true;
      clearTimeout(retryTimer);
      removeEventListener('online', flush);
    },
  };
}
