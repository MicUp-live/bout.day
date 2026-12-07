import { api, ApiError } from './api.js';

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
    req.onerror = () => reject(req.error);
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
const clear = async (boutId) => {
  for (const item of await pending(boutId)) await remove(item.seq);
};

export function createOutbox(boutId, { token, onResult, onDrop, onDemote, onResync }) {
  let flushing = false;
  let retryTimer;
  const count = { value: 0 };

  async function enqueue(cmd) {
    await tx('readwrite', (s) => s.add({ boutId, cmd, key: crypto.randomUUID(), queuedAt: Date.now() }));
    count.value++;
    return flush();
  }

  async function flush() {
    if (flushing) return;
    flushing = true;
    clearTimeout(retryTimer);
    try {
      for (;;) {
        const [next] = await pending(boutId);
        if (!next) break;
        try {
          const { data } = await api(`/api/bouts/${boutId}/commands`, {
            method: 'POST', body: next.cmd, token: token(), headers: { 'Idempotency-Key': next.key },
          });
          await remove(next.seq);
          const rest = await pending(boutId);
          count.value = rest.length;
          onResult?.(data, rest.length > 0);
        } catch (err) {
          if (!(err instanceof ApiError) || err.status >= 500 || err.status === 429) {
            // Network failure or transient server/rate-limit error: keep the queue and retry with the same Idempotency-Key.
            retryTimer = setTimeout(flush, 1500);
            break;
          }
          if (err.code === 'LEASE_STALE' || err.code === 'BOUT_FINAL' || err.status === 401) {
            await clear(boutId);
            onDemote?.(err);
            break;
          }
          await remove(next.seq);
          if (err.code === 'DRIFT_EXCEEDED') onResync?.(err);
          onDrop?.(next.cmd, err);
        }
      }
    } finally {
      flushing = false;
      count.value = (await pending(boutId)).length;
    }
  }

  addEventListener('online', flush);
  return { enqueue, flush, count, dispose: () => removeEventListener('online', flush) };
}
