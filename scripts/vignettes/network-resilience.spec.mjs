// Not a Help Center story: checks how the web client behaves when the network lies (gateway error pages, Wi-Fi sign-in
// pages, half-open sockets, revoked realtime tokens).
import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { setupBout, VIEWPORTS } from './lib/bout-fixture.mjs';
import { api, ApiError, TRANSIENT_HTTP_CODES } from '../../web/src/state/api.js';
import { applyOptimistic } from '../../web/src/state/optimisticReducer.js';
import { subscribe } from '../../web/src/realtime/appsyncClient.js';

const htmlResponse = (status, body) => new Response(body, { status, headers: { 'Content-Type': 'text/html' } });

test('tablet clock controls ignore a double tap and accumulate stopped-clock nudges', async ({ browser }) => {
  const { claim } = await setupBout(browser, { title: 'Tablet Clock' });
  const { page } = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const button = (name) => page.getByRole('button', { name, exact: true });
  await button('Start jam').dblclick();
  await expect(button('End jam')).toBeEnabled();
  await expect(button('Period +1s')).toHaveCount(0);
  await button('End jam').dblclick();
  await expect(button('Start jam')).toBeEnabled();
  await button('Official timeout').click();
  await expect(button('End timeout')).toBeVisible();
  const taps = [];
  await page.route('**/api/bouts/*/commands', (route) => {
    taps.push(route.request().postDataJSON().remaining_ms);
    return route.continue();
  });
  await button('Period +1s').click();
  await button('Period −1s').click();
  await expect.poll(() => taps.length).toBe(2);
  expect(taps[0] - taps[1]).toBe(1000);
});

test('a fast jam change preserves lineup drafts and the penalty call in progress', async ({ browser }) => {
  const { claim } = await setupBout(browser, { title: 'Fast Jam Change' });
  const { page: sbo } = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const { page: plt } = await claim(VIEWPORTS.phone, 'plt1', 'Taylor');
  const { page: pt } = await claim(VIEWPORTS.tablet, 'pt', 'Pat');
  const start = sbo.getByRole('button', { name: 'Start jam' });
  await start.click();
  await expect(pt.locator('.phase-line')).toContainText('Jam 1 · Jam');
  await pt.locator('.pt-team-card.home').getByRole('button', { name: /^7\b/ }).click();
  const pick = (number) => plt.locator('.plt-skater-btn').filter({ hasText: new RegExp(`^${number}\\b`) });
  await pick(3).click();
  await pick(7).click();
  await sbo.getByRole('button', { name: 'End jam', exact: true }).click();
  await expect(plt.getByRole('heading', { name: 'Lineup · P1 J2' })).toBeVisible();
  await pick(12).click();
  await plt.getByRole('button', { name: 'Resume P1 J1' }).click();
  await expect(pick(3)).toHaveAttribute('data-pos', 'jammer');
  await expect(pick(7)).toHaveAttribute('data-pos', 'pivot');
  await expect(pick(12)).toHaveAttribute('aria-pressed', 'false');
  await plt.getByRole('button', { name: 'Save lineup (2/5)' }).click();
  await expect(plt.getByRole('button', { name: 'Saved lineup (2/5)' })).toBeVisible();
  await plt.getByRole('button', { name: 'Resume P1 J2' }).click();
  await expect(pick(12)).toHaveAttribute('data-pos', 'jammer');
  await start.click();
  await expect(pt.locator('.phase-line')).toContainText('Jam 2 · Jam');
  await pt.context().setOffline(true);
  await pt.getByRole('button', { name: 'B Back block' }).click();
  await expect(pt.getByText(/Pending: Rink Rockets #7 B · P1 J1/)).toBeVisible();
  await pt.waitForTimeout(21_000);
  await pt.context().setOffline(false);
  await pt.getByRole('button', { name: 'Edit', exact: true }).click();
  const dialog = pt.getByRole('dialog', { name: 'edit recent penalty' });
  await expect(dialog.getByLabel('Jam')).toHaveValue('1');
  await dialog.getByLabel('Jam').fill('2');
  const edit = pt.waitForResponse('**/api/bouts/*/commands');
  await dialog.getByRole('button', { name: 'Save' }).click();
  const response = await edit;
  expect(response.ok()).toBe(true);
  expect(response.request().postDataJSON()).toMatchObject({ type: 'edit_penalty', period: 1, jam: 2 });
  await expect(pt.getByText(/Updated: Rink Rockets #7 B · P1 J2/)).toBeVisible();
  await pt.context().setOffline(true);
  await pt.getByRole('button', { name: 'Undo', exact: true }).click();
  await expect(pt.getByText(/Removal pending: Rink Rockets #7 B/)).toBeVisible();
  await expect(pt.getByText(/Undone:/)).toHaveCount(0);
  await pt.context().setOffline(false);
  await expect(pt.getByText(/Undone: Rink Rockets #7 B/)).toBeVisible();
});

test('a pending box seat survives reload and double taps without starting a false timer', async ({ browser }) => {
  const { claim } = await setupBout(browser, { title: 'Pending Seat' });
  const { page } = await claim(VIEWPORTS.tablet, 'pbt', 'Bo');
  const commands = '**/api/bouts/*/commands';
  await page.route(commands, (route) => route.abort());
  const box = page.locator('.box-card.away');
  const seat = box.locator('.pbt-roster').getByRole('button', { name: /^7\b/ });
  await seat.evaluate((button) => { button.click(); button.click(); });
  await expect(page.getByText(/1 queued tap/)).toBeVisible();
  await expect(seat).toBeDisabled();
  await page.reload();
  await expect(seat).toContainText('Pending');
  await expect(seat).toBeDisabled();
  await expect(box.locator('.box-trip')).toHaveCount(0);
  await expect(page.getByText(/time manually/)).toBeVisible();
  await page.unroute(commands);
  await page.evaluate(() => dispatchEvent(new Event('online')));
  await expect(box.locator('.box-trip')).toHaveCount(1);
  await expect(page.getByText(/time manually/)).toHaveCount(0);
});

test('a station rebuilds pending taps across polling, truncated replay and reload', async ({ browser }) => {
  const { claim } = await setupBout(browser, { title: 'Partial Outage' });
  const { page } = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const commands = '**/api/bouts/*/commands';
  await page.route(commands, (route) => route.abort());
  await page.getByRole('button', { name: 'Start jam' }).click();
  const end = page.getByRole('button', { name: 'End jam', exact: true });
  await expect(end).toBeVisible();
  await page.waitForResponse('**/api/bouts/*/events?after_ts=*');
  await expect(page.locator('.phase-line')).toContainText('Period 1 · Jam 1 · Jam');
  await page.route('**/api/bouts/*/events?after_ts=*', (route) => route.fulfill({ json: { truncated: true } }), { times: 1 });
  await page.waitForResponse('**/api/bouts/*/nso-snapshot');
  await expect(end).toBeVisible();
  await page.reload();
  await expect(end).toBeVisible();
  await expect(page.getByText(/1 queued tap/)).toBeVisible();
  await page.unroute(commands);
  await page.evaluate(() => dispatchEvent(new Event('online')));
  await expect(page.getByText(/queued tap/)).toHaveCount(0);
  await expect(page.locator('.phase-line')).toContainText('Period 1 · Jam 1 · Jam');
});

test('same-count penalty edits retry a failed private refresh without advancing past the edit', async ({ browser }) => {
  const { claim } = await setupBout(browser, { title: 'Private Replay' });
  const { page } = await claim(VIEWPORTS.tablet, 'pt', 'Taylor');
  let reads = 0;
  const cursors = [];
  await page.route('**/api/bouts/*/nso-snapshot', (route) => {
    if (++reads === 1) return route.fulfill({ status: 503, json: { error: 'UNAVAILABLE' } });
    return route.continue();
  });
  await page.route('**/api/bouts/*/events?after_ts=*', async (route) => {
    const cursor = Number(new URL(route.request().url()).searchParams.get('after_ts'));
    cursors.push(cursor);
    const ts = cursors[0] + 10_000;
    await route.fulfill({ json: { last_event_ts: ts, events: [{ type: 'edit_penalty', event_id: 'edit', created_at_ms: ts }] } });
  });
  await expect.poll(() => reads).toBeGreaterThanOrEqual(2);
  expect(cursors[1]).toBe(cursors[0]);
});

test('a jam expiring offline uses the confirmed jam identity and anchor after recovery', async ({ browser }) => {
  test.setTimeout(210_000);
  const { claim } = await setupBout(browser, { title: 'Offline Expiry' });
  const { page, context } = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  await context.setOffline(true);
  await page.getByRole('button', { name: 'Start jam' }).click();
  await expect(page.locator('.phase-line')).toContainText('Period 1 · Jam 1 · Jam');
  await page.waitForTimeout(121_000);
  await expect(page.getByText(/1 queued tap/)).toBeVisible();
  await context.setOffline(false);
  const expiry = page.waitForResponse((r) => r.url().endsWith('/commands') && r.request().postDataJSON().type === 'commit_clock_expiry');
  await page.getByRole('button', { name: 'Replay original times' }).click();
  const response = await expiry;
  expect(response.ok()).toBe(true);
  const { state } = await response.json();
  expect([state.period, state.jam, state.phase]).toEqual([1, 1, 'lineup']);
  expect(state.jam_clock.base_ms).toBe(0);
});

test('offline starts follow period numbering rules and keep running period anchors', () => {
  const start = { type: 'start_jam' };
  for (const reset of [true, false]) {
    const before = { phase: 'between_periods', period: 1, jam: 14, ruleset: { reset_jam_number_each_period: reset } };
    const next = applyOptimistic(before, start, 1000);
    expect([next.period, next.jam]).toEqual([2, reset ? 1 : 15]);
    const lineup = applyOptimistic(next, { type: 'end_jam' }, 3000);
    const again = applyOptimistic(lineup, start, 5000);
    expect(again.period_clock.started_at_server_ms).toBe(1000);
    expect(again.jam).toBe(next.jam + 1);
  }
});

test('a 55-second outage pauses both clock taps until the SBO confirms the original 35-second jam', async ({ browser }) => {
  const { claim } = await setupBout(browser, { title: 'Clock Recovery' });
  const { page } = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const start = page.getByRole('button', { name: 'Start jam' });
  await expect(start).toBeVisible();
  await page.context().setOffline(true);
  await start.click();
  await page.waitForTimeout(35_000);
  await page.getByRole('button', { name: 'End jam', exact: true }).click();
  await expect(page.getByText(/2 queued taps/)).toBeVisible();
  await page.waitForTimeout(20_000);
  await page.context().setOffline(false);
  const replay = page.getByRole('button', { name: 'Replay original times' });
  await expect(replay).toBeVisible();
  await page.reload();
  await expect(replay).toBeVisible();
  const response = page.waitForResponse((r) => r.url().endsWith('/commands') && r.ok());
  await replay.click();
  const result = await response;
  const { state } = await result.json();
  const [first] = result.request().postDataJSON().clock_recovery.taps;
  expect(state.jam).toBe(1);
  expect(state.phase).toBe('lineup');
  expect(state.lineup_clock.started_at_server_ms - first.command.client_occurred_at_server_ms).toBeCloseTo(35_000, -3);
  await expect(start).toBeVisible();
});

test('a lost start reply advances the delayed end cursor and locks controls through replay retries', async ({ browser }) => {
  const { claim } = await setupBout(browser, { title: 'Lost Clock Reply' });
  const { page, context } = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const committed = Promise.withResolvers();
  const release = Promise.withResolvers();
  const batches = [];
  let first = true;
  await page.route('**/api/bouts/*/commands', async (route) => {
    const body = route.request().postDataJSON();
    if (first) {
      first = false;
      const response = await route.fetch();
      await context.setOffline(true);
      committed.resolve(await response.json());
      return route.abort();
    }
    if (!body.clock_recovery) return route.continue();
    batches.push(body.clock_recovery);
    if (batches.length === 1) return route.fulfill({ status: 503, json: { error: 'UNAVAILABLE' } });
    await release.promise;
    return route.continue();
  });
  await page.getByRole('button', { name: 'Start jam' }).click();
  const { created_at_ms } = await committed.promise;
  const end = page.getByRole('button', { name: 'End jam', exact: true });
  await end.click();
  await expect(page.getByText(/2 queued taps/)).toBeVisible();
  await page.waitForTimeout(46_000);
  await context.setOffline(false);
  await page.getByRole('button', { name: 'Discard queued taps' }).click();
  await expect(page.getByRole('button', { name: 'Confirm discard' })).toBeVisible();
  await page.getByRole('button', { name: 'Cancel', exact: true }).click();
  await page.getByRole('button', { name: 'Replay original times' }).evaluate((button) => {
    button.click();
    button.click();
  });
  try {
    await expect.poll(() => batches.length).toBe(2);
    expect(batches[0].after_ts).toBe(created_at_ms);
    expect(batches[0].taps.map(({ command }) => command.type)).toEqual(['end_jam']);
    expect(batches[1]).toEqual(batches[0]);
    await expect(page.getByRole('button', { name: 'Replaying…' })).toBeDisabled();
    await expect(end).toHaveCount(0);
  } finally {
    release.resolve();
  }
  await expect(page.getByRole('button', { name: 'Start jam' })).toBeVisible();
  expect(batches).toHaveLength(2);
});

async function apiError(res) {
  const realFetch = globalThis.fetch;
  globalThis.fetch = async () => res;
  try {
    await api('/api/anything');
  } catch (err) {
    return err;
  } finally {
    globalThis.fetch = realFetch;
  }
  throw new Error('api() resolved for a non-JSON reply');
}

test('api() turns HTML gateway errors and Wi-Fi sign-in pages into ApiErrors, never SyntaxErrors', async () => {
  for (const status of [502, 504, 403]) {
    const err = await apiError(htmlResponse(status, '<html><body>Bad gateway</body></html>'));
    expect(err).toBeInstanceOf(ApiError);
    expect([err.status, err.code, err.message]).toEqual([status, 'HTTP_ERROR', `HTTP ${status}`]);
  }
  const portal = await apiError(htmlResponse(200, '<html><body>Sign in to venue Wi-Fi</body></html>'));
  expect(portal).toBeInstanceOf(ApiError);
  expect([portal.status, portal.code]).toEqual([200, 'NON_JSON_RESPONSE']);
  expect(portal.message).toMatch(/Wi-Fi sign-in page/);
  for (const err of [portal, await apiError(htmlResponse(502, '<html></html>'))]) {
    expect(TRANSIENT_HTTP_CODES.has(err.code)).toBe(true);
  }

  const json = await apiError(new Response('{"error":"LEASE_STALE","message":"stale"}', { status: 409, headers: { 'Content-Type': 'application/json' } }));
  expect([json.status, json.code, json.message]).toEqual([409, 'LEASE_STALE', 'stale']);
});

test('a stalled response body reports a timeout but caller cancellation stays an abort', async () => {
  const original = globalThis.fetch;
  globalThis.fetch = async (_, { signal }) => ({
    text: () => new Promise((_, reject) => {
      signal.addEventListener('abort', () => reject(new DOMException('Cancelled', 'AbortError')), { once: true });
    }),
  });
  try {
    await expect(api('/api/time', { timeoutMs: 20 })).rejects.toThrow('Request timed out.');
    const caller = new AbortController();
    const request = api('/api/time', { signal: caller.signal });
    await Promise.resolve();
    caller.abort();
    await expect(request).rejects.toMatchObject({ name: 'AbortError' });
  } finally {
    globalThis.fetch = original;
  }
});

test('cached SBO controls return when time and snapshot requests hang', async ({ browser }) => {
  const { claim } = await setupBout(browser, { title: 'Stalled Snapshots' });
  const { page } = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const held = Promise.withResolvers();
  await page.route('**/api/time', () => held.promise);
  const start = page.getByRole('button', { name: 'Start jam' });
  try {
    for (const kind of ['public', 'nso']) {
      const path = `**/api/bouts/*/${kind}-snapshot`;
      const stalled = page.waitForRequest(path);
      await page.route(path, () => held.promise, { times: 1 });
      await page.reload();
      await stalled;
      await expect(start).toBeVisible({ timeout: 10_000 });
    }
  } finally {
    held.resolve();
  }
});

test('a stalled clock sample and lost command reply do not strand an SBO', async ({ browser }) => {
  const { claim } = await setupBout(browser, { title: 'Stalled Requests' });
  const { page } = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const held = Promise.withResolvers();
  const keys = [];
  await page.route('**/api/time', () => held.promise);
  await page.route('**/api/bouts/*/commands', async (route) => {
    keys.push(route.request().headers()['idempotency-key']);
    if (keys.length > 1) return route.continue();
    expect((await route.fetch()).ok()).toBe(true);
    await held.promise;
  });
  try {
    await page.reload();
    await page.getByRole('button', { name: 'Start jam' }).click({ timeout: 6000 });
    await expect(page.getByText(/1 queued tap/)).toBeVisible();
    await expect(page.getByText(/queued tap/)).toHaveCount(0, { timeout: 15_000 });
    expect(keys[0]).toBeTruthy();
    expect(keys).toEqual([keys[0], keys[0]]);
    await expect(page.getByRole('button', { name: 'End jam', exact: true })).toBeVisible();
  } finally {
    held.resolve();
  }
});

// The realtime client reads setTimeout and WebSocket at call time, so each scenario swaps in recorders for one
// synchronous stretch and restores the real ones before returning; nothing here awaits while they are installed.
function withFakeRealtime(run) {
  const real = { setTimeout: globalThis.setTimeout, clearTimeout: globalThis.clearTimeout, WebSocket: globalThis.WebSocket, random: Math.random };
  const timers = new Map();
  let nextId = 1;
  const sockets = [];
  globalThis.setTimeout = (fn, ms) => {
    timers.set(nextId, { fn, ms });
    return nextId++;
  };
  globalThis.clearTimeout = (id) => timers.delete(id);
  globalThis.WebSocket = class {
    constructor() {
      this.sent = [];
      this.closeCalls = 0;
      sockets.push(this);
    }
    send(data) {
      this.sent.push(JSON.parse(data));
    }
    close() {
      this.closeCalls++;
    }
    receive(msg) {
      this.onmessage({ data: JSON.stringify(msg) });
    }
  };
  const live = () => [...timers.values()];
  // Fires the newest pending timer once, as the clock would.
  const fireLatest = () => {
    const [id, timer] = [...timers.entries()].at(-1);
    timers.delete(id);
    timer.fn();
    return timer;
  };
  try {
    return run({ sockets, timers, live, fireLatest, setRandom: (v) => { Math.random = () => v; } });
  } finally {
    Object.assign(globalThis, { setTimeout: real.setTimeout, clearTimeout: real.clearTimeout, WebSocket: real.WebSocket });
    Math.random = real.random;
  }
}

const realtime = { realtime_domain: 'rt.example', http_domain: 'http.example', api_key: 'k' };
const open = (onState = () => {}) => subscribe({ realtime, channel: '/bouts/b1', token: 'tok', onEvent: () => {}, onState });

test('realtime reconnects with ±30% jitter on a capped exponential backoff', () => {
  // Delay before the Nth reconnect when Math.random returns `random`.
  const delays = (random, attempts) =>
    withFakeRealtime(({ sockets, fireLatest, setRandom }) => {
      setRandom(random);
      open();
      const out = [];
      for (let i = 0; i < attempts; i++) {
        sockets.at(-1).onclose();
        out.push(fireLatest().ms);
      }
      return out;
    });
  // Base is 500 * 2^attempt capped at 15000 ms, so the 1st reconnect waits 1000 ms ±30% and the 2nd 2000 ms ±30%.
  expect(delays(0, 2)).toEqual([700, 1400]);
  expect(delays(1, 2)).toEqual([1300, 2600]);
  expect(delays(0.5, 2)).toEqual([1000, 2000]);
  expect(delays(0, 12).at(-1)).toBe(10_500);
  expect(delays(1, 12).at(-1)).toBe(19_500);
});

test('realtime closes a silent socket after the acked timeout and re-arms on every frame, ka included', () => {
  withFakeRealtime(({ sockets, live }) => {
    const states = [];
    const stop = open((s) => states.push(s));
    const [ws] = sockets;
    expect(live().map((t) => t.ms)).toEqual([15_000]);

    ws.receive({ type: 'connection_ack', connectionTimeoutMs: 90_000 });
    expect(live().map((t) => t.ms)).toEqual([90_000]);
    ws.receive({ type: 'ka' });
    expect(live().map((t) => t.ms)).toEqual([90_000]);
    expect(ws.closeCalls).toBe(0);

    live()[0].fn();
    expect(ws.closeCalls).toBe(1);

    ws.onclose();
    expect(live().map((t) => t.ms)).toHaveLength(1);
    expect(states.at(-1)).toBe('offline');
    stop();
    expect(live()).toHaveLength(0);
  });

  withFakeRealtime(({ sockets, live }) => {
    open();
    sockets[0].receive({ type: 'connection_ack' });
    expect(live().map((t) => t.ms)).toEqual([300_000]);
  });
});

test('realtime stops reconnecting once the subscription is denied', () => {
  withFakeRealtime(({ sockets, live }) => {
    const states = [];
    open((s) => states.push(s));
    const [ws] = sockets;
    ws.receive({ type: 'connection_ack', connectionTimeoutMs: 60_000 });
    ws.receive({ type: 'subscribe_error', errors: [{ errorType: 'UnauthorizedException' }] });
    expect(ws.closeCalls).toBe(1);
    expect(live()).toHaveLength(0);
    ws.onclose();
    expect(live()).toHaveLength(0);
    expect(sockets).toHaveLength(1);
    expect(states.at(-1)).toBe('denied');
  });
});

async function mockAppSync(page, { denySubscription } = {}) {
  const sockets = [];
  const closed = [];
  await page.routeWebSocket('**/event/realtime', (ws) => {
    sockets.push(ws);
    ws.onClose(() => closed.push(ws));
    ws.onMessage((raw) => {
      const { type } = JSON.parse(raw);
      if (type === 'connection_init') ws.send(JSON.stringify({ type: 'connection_ack' }));
      if (type === 'subscribe') {
        ws.send(JSON.stringify({ type: sockets.length === denySubscription ? 'subscribe_error' : 'subscribe_success' }));
      }
    });
  });
  return { sockets, closed };
}

function withAppSync(snapshot) {
  if (snapshot.realtime?.realtime_domain) return snapshot;
  return { ...snapshot, realtime: { realtime_domain: 'realtime.test', http_domain: 'http.test', api_key: 'test' } };
}

async function mockStationRealtime(page, code, options) {
  await page.route(`**/api/bouts/${code}/public-snapshot`, async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: withAppSync(await response.json()) });
  });
  return mockAppSync(page, options);
}

test('NSO verifies a denied socket over HTTP before reconnecting or going on standby', async ({ browser }) => {
  const { code, claim } = await setupBout(browser, { title: 'Subscription Recovery' });
  const { page } = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const { sockets } = await mockStationRealtime(page, code);
  const held = Promise.withResolvers();
  const events = '**/api/bouts/*/events?after_ts=*';
  const firstRead = page.waitForRequest(events);
  await page.route(events, async (route) => {
    await held.promise;
    await route.fulfill({ status: 503, json: { error: 'UNAVAILABLE' } });
  }, { times: 1 });
  await page.reload();
  await firstRead;
  const deny = () => sockets.at(-1).send(JSON.stringify({ type: 'subscribe_error' }));
  try {
    deny();
    await expect.poll(() => sockets.length, { timeout: 5000 }).toBe(2);
  } finally {
    held.resolve();
  }
  await expect(page.locator('.status-pill')).toHaveText('Live');
  await page.route(events, (route) => route.fulfill({ status: 409, json: { error: 'LEASE_STALE' } }));
  deny();
  await expect(page.getByText(/Standby: this station/)).toBeVisible({ timeout: 5000 });
  expect(sockets.length).toBe(2);
});

test('NSO keeps a denied subscription pending across a failed lease check and labels fallback updates', async ({ browser }) => {
  const { code, claim } = await setupBout(browser, { title: 'Delayed Updates' });
  const { page } = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const { sockets } = await mockStationRealtime(page, code, { denySubscription: 2 });
  const events = '**/api/bouts/*/events?after_ts=*';
  const initial = page.waitForResponse(events);
  await page.reload();
  await initial;
  await page.route(events, (route) => route.fulfill({ status: 503, json: { error: 'UNAVAILABLE' } }), { times: 1 });
  sockets[0].send(JSON.stringify({ type: 'subscribe_error' }));
  const badge = page.locator('.status-pill');
  await expect(badge).toHaveText('Reconnecting', { timeout: 5000 });
  await expect(badge).toHaveText('Delayed', { timeout: 22_000 });
  expect(sockets.length).toBe(2);
  await expect(badge).toHaveText('Live', { timeout: 22_000 });
  expect(sockets.length).toBe(3);
});

test('an NSO resync replaces a stalled replay after the socket reconnects', async ({ browser }) => {
  const { code, claim } = await setupBout(browser, { title: 'NSO Reconnect' });
  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const { page } = await claim(VIEWPORTS.phone, 'sk1', 'Sam');
  const { sockets } = await mockStationRealtime(page, code);

  let replays = 0;
  const held = Promise.withResolvers();
  await page.route('**/api/bouts/*/events?after_ts=*', async (route) => {
    if (++replays !== 1) return route.continue();
    await held.promise;
    await route.fulfill({ status: 503, json: { error: 'UNAVAILABLE' } });
  });

  try {
    await page.reload();
    await expect.poll(() => replays).toBe(1);
    await expect(page.locator('.status-pill')).toHaveText('Live');
    const started = sbo.page.waitForResponse('**/api/bouts/*/commands');
    await sbo.page.getByRole('button', { name: 'Start jam' }).click();
    expect((await started).ok()).toBe(true);
    await sockets[0].close();
    await expect.poll(() => sockets.length).toBe(2);
    await expect(page.locator('.phase-line')).toContainText(/· Jam$/, { timeout: 5000 });
    await expect(page.locator('.status-pill')).toHaveText('Live');
    expect(replays).toBe(2);
  } finally {
    held.resolve();
  }
});

test('a live scoreboard recovers a missed jam stop and finalization on the same socket', async ({ browser }) => {
  const { code, hnso, claim, device } = await setupBout(browser, { title: 'Missed Live Update' });
  const snapshotPath = `/api/bouts/${code}/public-snapshot`;
  const initial = await (await hnso.request.get(snapshotPath)).json();
  const boutPath = `/api/bouts/${initial.bout_id}`;
  const headers = { Origin: new URL(hnso.url()).origin };
  await expect(await hnso.request.put(boutPath, {
    headers, data: { title: initial.title, ruleset_overrides: { periods: 1, team_timeouts: 1 } },
  })).toBeOK();
  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const { page: fan } = await device(VIEWPORTS.phone);
  const clockStart = Date.now();
  await fan.clock.install({ time: clockStart });
  await fan.clock.pauseAt(clockStart + 1000);
  const { sockets, closed } = await mockAppSync(fan);

  let reads = 0;
  let staleSnapshot;
  await fan.route(`**${snapshotPath}`, async (route) => {
    const response = await route.fetch();
    const snap = staleSnapshot ?? await response.json();
    staleSnapshot = undefined;
    await route.fulfill({ response, json: withAppSync(snap) });
    reads++;
  });
  await fan.goto(`/b/${code}`);
  await fan.clock.runFor(100);
  await expect(fan.locator('.status-pill')).toHaveText('Live');
  await expect.poll(() => reads).toBe(2);

  const command = async (type, button) => {
    const response = sbo.page.waitForResponse((r) => r.url().endsWith(`${boutPath}/commands`)
      && r.request().postDataJSON()?.type === type);
    await button.click();
    const result = await response;
    expect(result.ok()).toBe(true);
    return result.json();
  };
  const start = await command('start_jam', sbo.page.getByRole('button', { name: 'Start jam' }));
  const sparse = { ...start, state: { ...start.state, ruleset: { periods: 1, team_timeouts: 1 } } };
  sockets[0].send(JSON.stringify({ type: 'data', event: JSON.stringify(sparse) }));
  await expect(fan.locator('.phase-line')).toContainText(/· Jam$/);
  await expect(fan.locator('.team-card.home .to-badge .pip')).toHaveCount(1);
  await command('end_jam', sbo.page.getByRole('button', { name: 'End jam' }));
  await expect(fan.locator('.phase-line')).toContainText(/· Jam$/);

  const reconcile = async () => {
    const previousReads = reads;
    await fan.clock.fastForward(17_500);
    await expect.poll(() => reads, { timeout: 2500 }).toBeGreaterThan(previousReads);
    await fan.clock.runFor(100);
  };
  const readsBeforeShortWait = reads;
  await fan.clock.fastForward(10_000);
  await fan.clock.runFor(100);
  expect(reads).toBe(readsBeforeShortWait);
  staleSnapshot = { ...initial, title: 'Stale scoreboard title' };
  await reconcile();
  await expect(fan.locator('.phase-line')).toContainText(/· Jam$/);
  await expect(fan.getByRole('heading', { name: 'Missed Live Update' })).toBeVisible();
  sockets[0].send(JSON.stringify({ type: 'ka' }));
  await reconcile();
  await expect(fan.locator('.phase-line')).toContainText('Lineup');
  await expect(fan.locator('.team-card.home .to-badge .pip')).toHaveCount(1);

  await sbo.page.getByRole('button', { name: 'End period' }).click();
  await command('end_period', sbo.page.getByRole('dialog').getByRole('button', { name: 'End period' }));
  await reconcile();
  await expect(fan.locator('.phase-line')).toContainText('Unofficial Final');
  await expect(await hnso.request.post(`${boutPath}/finalize`, { headers, data: {} })).toBeOK();
  await reconcile();
  await expect(fan.locator('.phase-line')).toContainText('Official Final');
  expect(sockets).toHaveLength(1);
  await expect.poll(() => closed).toEqual([sockets[0]]);

  const extraRead = fan.waitForRequest(`**${snapshotPath}`, { timeout: 1000 });
  const pollingStopped = expect(extraRead).rejects.toThrow(/Timeout/);
  await fan.clock.fastForward(20_000);
  await pollingStopped;
});

test('an arena that missed the last correction shows the confirmed winner at sign-off', async ({ browser }) => {
  const { code, device } = await setupBout(browser, { title: 'Final Score Correction' });
  const { page } = await device(VIEWPORTS.wide);
  const { sockets, closed } = await mockAppSync(page);
  let reads = 0;
  await page.route(`**/api/bouts/${code}/public-snapshot`, async (route) => {
    const response = await route.fetch();
    const snap = withAppSync(await response.json());
    snap.state.phase = 'regulation_ended';
    snap.state.score = { home: 147, away: 145 };
    await route.fulfill({ response, json: snap });
    reads++;
  });
  await page.goto(`/b/${code}?mode=arena`);
  await expect.poll(() => reads).toBe(2);
  await expect(page.locator('.phase-line')).toContainText('Unofficial Final');
  await expect(page.getByTestId('score-away')).toHaveText('145');

  const final = { type: 'bout_final', score: { home: 147, away: 149 } };
  sockets[0].send(JSON.stringify({ type: 'data', event: JSON.stringify(final) }));
  await expect(page.locator('.phase-line')).toContainText('Official Final');
  await expect(page.getByTestId('score-home')).toHaveText('147');
  await expect(page.getByTestId('score-away')).toHaveText('149');
  await expect.poll(() => closed).toEqual([sockets[0]]);
  expect(reads).toBe(2);
});

test('a hidden spectator tab pauses its socket and polling, then refreshes on return', async ({ browser }) => {
  const { code, claim, device } = await setupBout(browser, { title: 'Hidden Spectator Tab' });
  const snapshotPath = `/api/bouts/${code}/public-snapshot`;
  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const { page: fan } = await device(VIEWPORTS.phone);
  await fan.addInitScript(() => {
    let hidden = false;
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
    globalThis.__setTabHidden = (next) => {
      hidden = next;
      document.dispatchEvent(new Event('visibilitychange'));
    };
  });
  const clockStart = Date.now();
  await fan.clock.install({ time: clockStart });
  await fan.clock.pauseAt(clockStart + 1000);
  const { sockets, closed } = await mockAppSync(fan);

  let reads = 0;
  await fan.route(`**${snapshotPath}`, async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: withAppSync(await response.json()) });
    reads++;
  });
  await fan.goto(`/b/${code}`);
  await fan.clock.runFor(100);
  await expect(fan.locator('.status-pill')).toHaveText('Live');
  await expect.poll(() => reads).toBe(2);
  expect(sockets).toHaveLength(1);

  await fan.evaluate(() => globalThis.__setTabHidden(true));
  await expect.poll(() => closed).toEqual([sockets[0]]);
  const readsWhileHidden = reads;
  await fan.clock.fastForward(25_000);
  await fan.clock.runFor(100);
  expect(reads).toBe(readsWhileHidden);
  expect(sockets).toHaveLength(1);

  const started = sbo.page.waitForResponse('**/api/bouts/*/commands');
  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  expect((await started).ok()).toBe(true);

  await fan.evaluate(() => globalThis.__setTabHidden(false));
  await expect.poll(() => sockets.length).toBe(2);
  await expect.poll(() => reads).toBeGreaterThan(readsWhileHidden);
  await expect(fan.locator('.phase-line')).toContainText(/Period 1 · Jam 1 · Jam$/);
  await expect(fan.locator('.status-pill')).toHaveText('Live');
});

// End to end: the NSO outbox must keep a tap queued, and keep retrying it, while the network answers with a gateway
// error page or a Wi-Fi sign-in page, then deliver it once the real API is back.
test('NSO taps stay queued through HTML 502s and a captive portal, then flush', async ({ browser }) => {
  const { code, claim, device } = await setupBout(browser, { title: 'Network Resilience' });
  const fan = (await device(VIEWPORTS.phone, `/b/${code}`)).page;
  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');

  const replies = [];
  let mode = 'portal';
  await sbo.page.route('**/api/bouts/*/commands', (route) => {
    replies.push(mode);
    if (mode === 'portal') return route.fulfill({ status: 200, contentType: 'text/html', body: '<html><body>Sign in to venue Wi-Fi</body></html>' });
    return route.fulfill({ status: 502, contentType: 'text/html', body: '<html><body>502 Bad Gateway</body></html>' });
  });

  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(sbo.page.getByText(/Syncing 1 queued tap/)).toBeVisible();
  await expect.poll(() => replies.filter((m) => m === 'portal').length, { timeout: 15_000 }).toBeGreaterThanOrEqual(2);
  mode = 'gateway';
  await expect.poll(() => replies.filter((m) => m === 'gateway').length, { timeout: 15_000 }).toBeGreaterThanOrEqual(2);
  await expect(sbo.page.getByText(/Syncing 1 queued tap/)).toBeVisible();
  await expect(fan.getByText(/Period 1 · Jam 1 · Jam/)).toHaveCount(0);

  // Wi-Fi can report online before the gateway is ready. One more 502 should
  // restart at the shortest retry interval, not inherit the outage's backoff.
  const gateway = sbo.page.waitForResponse('**/api/bouts/*/commands', { timeout: 4000 });
  await sbo.page.evaluate(() => dispatchEvent(new Event('online')));
  expect((await gateway).status()).toBe(502);
  await sbo.page.unroute('**/api/bouts/*/commands');
  await expect(sbo.page.getByText(/queued tap/)).toHaveCount(0, { timeout: 5000 });
  await expect(fan.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();
});

// End to end: standard spectator loads derive clock offset from public-snapshot without calling /api/time,
// while venue displays (?mode=arena) still run /api/time for tight clock sync.
test('spectator loads skip /api/time while arena displays sync clock', async ({ browser }) => {
  const { code, device } = await setupBout(browser, { title: 'Clock Sync Budget' });

  const fan = (await device(VIEWPORTS.phone, '/')).page;
  let fanTimeCalls = 0;
  await fan.route('**/api/time', (route) => {
    fanTimeCalls++;
    return route.continue();
  });
  await fan.goto(`/b/${code}`);
  await expect(fan.locator('.phase-line')).toBeVisible();
  expect(fanTimeCalls).toBe(0);

  const arena = (await device(VIEWPORTS.arena, '/')).page;
  let arenaTimeCalls = 0;
  await arena.route('**/api/time', (route) => {
    arenaTimeCalls++;
    return route.continue();
  });
  await arena.goto(`/b/${code}?mode=arena`);
  await expect(arena.locator('.phase-line')).toBeVisible();
  await expect.poll(() => arenaTimeCalls).toBeGreaterThanOrEqual(1);
});

test('applyOptimistic previews record_star_pass matching server engine transitions', () => {
  const base = {
    period: 1,
    jam: 1,
    in_overtime: false,
    in_sudden_scoring: false,
    score: { home: 4, away: 0 },
    teams: {
      home: {
        jam: {
          lead: true,
          lost: false,
          calloff: false,
          star_pass_trip: 0,
          points: 4,
          trips: [
            { before_star_pass: 0, after_star_pass: 0 },
            { before_star_pass: 4, after_star_pass: 0 },
          ],
        },
      },
      away: { jam: { lead: false, lost: false, calloff: false, star_pass_trip: 0, points: 0, trips: [{ before_star_pass: 0, after_star_pass: 0 }] } },
    },
  };

  // Passing the star on trip 1 loses lead, marks star_pass_trip=1, and moves subsequent trip points after the star pass.
  const passed = applyOptimistic(base, { type: 'record_star_pass', team: 'home', period: 1, jam: 1, trip: 1 }, 1000);
  expect(passed.teams.home.jam.star_pass_trip).toBe(1);
  expect(passed.teams.home.jam.lost).toBe(true);
  expect(passed.teams.home.jam.lead).toBe(false);
  expect(passed.teams.home.jam.trips).toEqual([
    { before_star_pass: 0, after_star_pass: 0 },
    { before_star_pass: 0, after_star_pass: 4 },
  ]);

  // Moving the star pass to trip 2 folds trip 2 back to before_star_pass.
  const moved = applyOptimistic(passed, { type: 'record_star_pass', team: 'home', period: 1, jam: 1, trip: 2 }, 1100);
  expect(moved.teams.home.jam.star_pass_trip).toBe(2);
  expect(moved.teams.home.jam.trips).toEqual([
    { before_star_pass: 0, after_star_pass: 0 },
    { before_star_pass: 4, after_star_pass: 0 },
  ]);

  // Immediate scoring (overtime) does not set lost.
  const ot = applyOptimistic({ ...base, in_overtime: true }, { type: 'record_star_pass', team: 'away', period: 1, jam: 1, trip: 1 }, 1200);
  expect(ot.teams.away.jam.star_pass_trip).toBe(1);
  expect(ot.teams.away.jam.lost).toBe(false);

  // Out-of-range trip leaves state untouched.
  expect(applyOptimistic(base, { type: 'record_star_pass', team: 'home', period: 1, jam: 1, trip: 3 }, 1300)).toBe(base);
});

test('a claimed NSO station reloads offline from cached snapshot and BoutView recovers on online', async ({ browser }) => {
  const { code, claim, device } = await setupBout(browser, { title: 'Offline Reload' });
  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  await expect(sbo.page.getByRole('button', { name: 'Start jam' })).toBeVisible();

  // Abort all bout API calls to simulate dead venue Wi-Fi during a reload.
  await sbo.page.route('**/api/bouts/**', (route) => route.abort('internetdisconnected'));
  await sbo.page.reload();
  await expect(sbo.page.getByRole('button', { name: 'Start jam' })).toBeVisible();
  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(sbo.page.getByText(/1 queued tap/)).toBeVisible();

  // Bring the network back and verify the queued tap flushes to the server.
  await sbo.page.unroute('**/api/bouts/**');
  await sbo.page.evaluate(() => window.dispatchEvent(new Event('online')));
  await expect(sbo.page.getByText(/queued tap/)).toHaveCount(0, { timeout: 15_000 });

  // A spectator whose initial public-snapshot failed offline recovers automatically on the online event.
  const fan = (await device(VIEWPORTS.phone, '/')).page;
  await fan.route(`**/api/bouts/${code}/public-snapshot`, (route) => route.abort('internetdisconnected'));
  await fan.goto(`/b/${code}`);
  await expect(fan.locator('.error')).toBeVisible();

  await fan.unroute(`**/api/bouts/${code}/public-snapshot`);
  await fan.evaluate(() => window.dispatchEvent(new Event('online')));
  await expect(fan.locator('.phase-line')).toContainText(/Period 1 · Jam 1 · Jam/, { timeout: 10_000 });
});

test('useRoleJoin survives transient 5xx and network poll errors without dropping claim_secret', async ({ browser }) => {
  const { code, pin, hnso, device } = await setupBout(browser, { title: 'Join Poll Resilience' });
  const joiner = await device(VIEWPORTS.phone, `/b/${code}/nso/join?role=jt&pin=${pin}`);

  let pollErrors = 0;
  await joiner.page.route('**/api/bouts/*/role-requests/*', (route) => {
    if (route.request().method() !== 'GET') return route.continue();
    pollErrors++;
    if (pollErrors <= 2) {
      return route.fulfill({ status: 503, contentType: 'text/html', body: '<html>503</html>' });
    }
    return route.abort('internetdisconnected');
  });

  await joiner.page.getByLabel('Your name').fill('Riley');
  await joiner.page.getByRole('button', { name: 'Request station' }).click();
  await expect(joiner.page.getByRole('status')).toContainText('Waiting for the Head NSO');
  await expect.poll(() => pollErrors, { timeout: 15_000 }).toBeGreaterThanOrEqual(3);
  await expect(joiner.page.getByRole('status')).toContainText('Connection interrupted');
  await expect(joiner.page.getByRole('button', { name: 'Request station' })).toHaveCount(0);

  await joiner.page.unroute('**/api/bouts/*/role-requests/*');
  await joiner.page.reload();
  await expect(joiner.page.getByRole('status')).toContainText('Waiting for the Head NSO');
  await hnso.getByRole('listitem').filter({ hasText: 'Riley wants' }).getByRole('button', { name: 'Approve' }).click();
  await expect(joiner.page).toHaveURL(new RegExp(`/b/${code}/nso/jt$`), { timeout: 10_000 });
  await expect(joiner.page.getByRole('button', { name: 'Start jam' })).toBeVisible();
});

