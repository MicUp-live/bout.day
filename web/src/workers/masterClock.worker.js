// The SBO laptop's boundary loop: it watches the jam clock against server time and reports the exact expiry instant
// once, so the console can commit commit_clock_expiry stamped with when the clock hit zero rather than when the tab
// happened to notice. Running in a worker keeps it ticking when the main thread is busy or the tab is backgrounded.
let state = null;
let offset = 0;
let reported = '';

const serverNow = () => performance.timeOrigin + performance.now() + offset;

self.onmessage = (e) => {
  if (e.data.type === 'state') state = e.data.state;
  if (e.data.type === 'offset') offset = e.data.offset;
};

setInterval(() => {
  if (state?.phase !== 'jam') {
    reported = '';
    return;
  }
  const c = state.jam_clock;
  if (!c?.running || !c.count_down) return;
  const expiresAt = c.started_at_server_ms + c.base_ms;
  const key = `${state.period}:${state.jam}:${c.started_at_server_ms}:${c.base_ms}`;
  if (serverNow() >= expiresAt && reported !== key) {
    reported = key;
    self.postMessage({ type: 'jam_expired', period: state.period, jam: state.jam, at_ms: expiresAt });
  }
}, 50);
