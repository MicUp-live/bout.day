import { signal } from '@preact/signals';
import { get } from './api.js';

// offsetMs maps this device's monotonic clock onto server time: serverNow = timeOrigin + performance.now() + offset.
// performance.now() never jumps with wall-clock corrections, so clocks keep ticking smoothly between resyncs.
export const offsetMs = signal(0);
export const synced = signal(false);

const localNow = () => performance.timeOrigin + performance.now();
export const serverNow = () => localNow() + offsetMs.value;

// Seed clock offset from a snapshot's server_now_ms without extra /api/time round trips.
export function seedClockFromServer(serverNowMs, rttMs = 0) {
  if (typeof serverNowMs !== 'number' || !Number.isFinite(serverNowMs)) return;
  const halfRtt = typeof rttMs === 'number' && Number.isFinite(rttMs) && rttMs > 0 ? rttMs / 2 : 0;
  offsetMs.value = serverNowMs + halfRtt - localNow();
  synced.value = true;
}

// Three samples, keep the one with the shortest round trip: its midpoint estimate has the least queueing error.
export async function syncClock(samples = 3) {
  let best;
  const deadline = localNow() + 2500;
  for (let i = 0; i < samples; i++) {
    const t0 = localNow();
    if (best && t0 >= deadline) break;
    let server;
    try {
      ({ server_now_ms: server } = await get('/api/time', { timeoutMs: Math.max(1, deadline - t0) }));
    } catch (err) {
      if (!best) throw err;
      break;
    }
    const t1 = localNow();
    const rtt = t1 - t0;
    if (!best || rtt < best.rtt) {
      best = { rtt, offset: server + rtt / 2 - t1 };
    }
  }
  offsetMs.value = best.offset;
  synced.value = true;
  return best;
}

// now drives every visible clock at display rate; text nodes bound to computed signals update without re-rendering.
export const now = signal(serverNow());
let ticking = false;
export function startTicker() {
  if (ticking) return;
  ticking = true;
  const tick = () => {
    now.value = serverNow();
    requestAnimationFrame(tick);
  };
  requestAnimationFrame(tick);
}
