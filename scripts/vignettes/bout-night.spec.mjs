// scripts/vignettes sits outside web/, so the pinned Playwright is imported from web/node_modules by path.
import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { accessSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { Walkthrough } from './walkthrough.mjs';

// One continuous multi-device story: Bout Setup → HNSO QR Join → Named-Role Lock → Live Jam, Scoring & Penalty Box →
// offline taps → SBO lease transfer → Intermission Sponsor Slides → Final StatsBook Export. Every spectator viewport
// (375 px phone, 768 px tablet, 1920 px arena, OBS overlay) is asserted and captured at each step.

async function makeSponsorPng(browser, { width, height, kicker, title, subtitle, accent }) {
  const ctx = await browser.newContext({ viewport: { width, height } });
  const page = await ctx.newPage();
  await page.setContent(`<!doctype html><html><body style="margin:0;width:${width}px;height:${height}px;display:grid;place-items:center;background:radial-gradient(ellipse at 50% 0%,${accent}44,#111622 72%);color:#f8fafc;font-family:system-ui,-apple-system,sans-serif;box-sizing:border-box;border:4px solid ${accent};border-radius:16px;text-align:center;padding:12px 24px">
    <div style="display:grid;gap:${height > 200 ? 14 : 2}px">
      <div style="font-size:${height > 200 ? 22 : 11}px;font-weight:700;letter-spacing:0.18em;text-transform:uppercase;color:${accent}">${kicker}</div>
      <div style="font-size:${height > 200 ? 74 : 28}px;font-weight:900;letter-spacing:0.05em;text-transform:uppercase;line-height:1">${title}</div>
      <div style="font-size:${height > 200 ? 26 : 12}px;color:#cbd5e1;font-weight:500">${subtitle}</div>
    </div>
  </body></html>`);
  const buf = await page.screenshot({ type: 'png' });
  await ctx.close();
  return buf;
}
const roster = (prefix) => ['3', '7', '12', '21', '33', '45', '58', '90'].map((n) => `${n} ${prefix} ${n}`).join('\n');
const root = fileURLToPath(new URL('../../', import.meta.url));
// Mirrors statsbook.LoadTemplate: STATSBOOK_TEMPLATE, then the repo path the API (cwd = repo root) falls back to.
const templateAvailable = [process.env.STATSBOOK_TEMPLATE, `${root}statsbook-blank.xlsx`, `${root}internal/statsbook/templates/statsbook-blank.xlsx`]
  .filter(Boolean)
  .some((p) => {
    try {
      accessSync(p);
      return true;
    } catch {
      return false;
    }
  });
const out = process.env.JAMLINE_WALKTHROUGH_DIR || fileURLToPath(new URL('../../web/test-results/walkthrough/', import.meta.url));

test('bout night from setup to StatsBook', async ({ browser }) => {
  const wt = new Walkthrough(out);
  const device = async (viewport, path) => {
    const context = await browser.newContext({ viewport });
    const page = await context.newPage();
    if (path) await page.goto(path);
    return { context, page };
  };
  const tablet = { width: 768, height: 1024 };
  const phone = { width: 375, height: 812 };
  const wide = { width: 1920, height: 1080 };

  // Landing: verify the public landing page, capture it, then follow Sign in to /login.
  const owner = await device(tablet, '/');
  const hnso = owner.page;
  const landingPhone = await device(phone, '/');
  await expect(hnso.getByRole('heading', { name: 'JamLine' })).toBeVisible();
  await expect(landingPhone.page.getByLabel('Bout code')).toBeVisible();
  await wt.step('Landing page: bout code entry and Head NSO sign-in', { phone: landingPhone.page, tablet: hnso });
  await landingPhone.context.close();
  await hnso.getByRole('link', { name: 'Sign in' }).click();
  await expect(hnso).toHaveURL(/\/login$/);
  await hnso.getByRole('button', { name: 'Create an account' }).click();
  await hnso.getByLabel('Email').fill(`hnso-${Date.now()}@example.test`);
  await hnso.getByLabel('Password').fill('correct horse battery');
  await hnso.getByRole('button', { name: 'Create account' }).click();
  await expect(hnso).toHaveURL(/\/dashboard$/);

  for (const [name, prefix, color] of [['Rink Rockets', 'Rocket', '#e94b5a'], ['Track Titans', 'Titan', '#3fa7ff']]) {
    const form = hnso.locator('form', { has: hnso.getByRole('heading', { name: 'New team' }) });
    await form.getByLabel('Name', { exact: true }).fill(name);
    await form.getByLabel('Color').fill(color);
    await form.getByLabel(/Roster/).fill(roster(prefix));
    await form.getByRole('button', { name: 'Create team' }).click();
    await expect(hnso.getByText(`${name} · 8 skaters`)).toBeVisible();
  }
  const intermissionPng = await makeSponsorPng(browser, {
    width: 960, height: 540, kicker: 'Official Intermission Sponsor', title: 'Derby Diner',
    subtitle: 'Post-bout burgers & shakes · 2 blocks from the rink', accent: '#f59e0b',
  });
  const bannerPng = await makeSponsorPng(browser, {
    width: 480, height: 96, kicker: 'Local Gear Partner', title: 'Skate Shack',
    subtitle: 'Wheels · Bearings · Toe Stops', accent: '#22d3ee',
  });
  for (const [name, tier, buffer] of [['Derby Diner', 'intermission', intermissionPng], ['Skate Shack', 'banner', bannerPng]]) {
    const form = hnso.locator('form', { has: hnso.getByRole('heading', { name: 'New sponsor' }) });
    await form.getByLabel('Name', { exact: true }).fill(name);
    await form.getByLabel('Tier').selectOption(tier);
    await form.getByLabel(/Image/).setInputFiles({ name: `${tier}.png`, mimeType: 'image/png', buffer });
    await form.getByRole('button', { name: 'Add sponsor' }).click();
    await expect(hnso.getByRole('listitem').filter({ hasText: name })).toBeVisible();
  }
  const boutForm = hnso.locator('form', { has: hnso.getByRole('heading', { name: 'New bout' }) });
  await boutForm.getByLabel('Away').selectOption({ label: 'Track Titans' });
  await boutForm.getByLabel('Title').fill('Season Opener');
  await boutForm.getByLabel('Venue').fill('Roller Dome');
  await boutForm.getByLabel('Sanctioning body').selectOption('WFTDA');
  await boutForm.getByLabel(/Derby Diner/).check();
  await boutForm.getByLabel(/Skate Shack/).check();
  await boutForm.getByRole('button', { name: 'Create bout' }).click();
  const boutRow = hnso.getByRole('listitem').filter({ hasText: 'Season Opener' });
  await expect(boutRow).toBeVisible();
  const code = (await boutRow.locator('.badge').first().textContent()).trim();
  expect(code).toMatch(/^[2-9A-HJ-NP-Z]{6}$/);

  await boutRow.getByRole('link', { name: 'Head NSO console' }).click();
  const pin = (await hnso.getByTestId('join-pin').textContent()).trim();

  const fans = {
    phone: (await device(phone, `/b/${code}`)).page,
    tablet: (await device(tablet, `/b/${code}`)).page,
    arena: (await device(wide, `/b/${code}?mode=arena`)).page,
    obs: (await device(wide, `/b/${code}?mode=overlay&sponsors=1&lower-third`)).page,
  };
  for (const page of Object.values(fans)) await expect(page.getByTestId('score-home')).toHaveText('0');
  const transparent = await fans.obs.evaluate(() => getComputedStyle(document.documentElement).backgroundColor);
  expect(transparent).toBe('rgba(0, 0, 0, 0)');
  await expect(fans.phone.getByTestId('sponsor-banner')).toBeVisible();
  await wt.step('Bout created; spectators open the scoreboard', { hnso, ...fans });

  // HNSO QR Join → Named-Role Lock: each official requests a station with the PIN and the Head NSO approves by name.
  const join = async (role, name, viewport = tablet) => {
    const d = await device(viewport, `/b/${code}/nso/join?pin=${pin}&role=${role}`);
    await d.page.getByLabel('Your name').fill(name);
    await d.page.getByRole('button', { name: 'Request station' }).click();
    await expect(d.page.getByRole('status')).toContainText('Waiting for the Head NSO');
    await hnso.getByRole('listitem').filter({ hasText: `${name} wants` }).getByRole('button', { name: 'Approve' }).click();
    await expect(d.page).toHaveURL(new RegExp(`/nso/${role}$`));
    await expect(d.page.locator('.scoreboard-shell, .board-grid').first()).toBeVisible();
    return d;
  };
  const sbo = await join('sbo', 'Alex');
  const sk1 = await join('sk1', 'Sam', phone);
  const pt = await join('pt', 'Pat');
  const pbt = await join('pbt', 'Bo');
  for (const nso of [sbo, sk1, pt, pbt]) await expect(nso.page.locator('.sponsor')).toHaveCount(0);
  const hnsoPhone = await owner.context.newPage();
  await hnsoPhone.setViewportSize(phone);
  await hnsoPhone.goto(`/b/${code}/nso/hnso`);
  await expect(hnsoPhone.getByTestId('join-pin')).toBeVisible();
  await wt.step('Four officials hold named stations; NSO consoles stay ad-free', {
    hnso, 'hnso-phone': hnsoPhone, sbo: sbo.page, sk1: sk1.page,
  });
  await hnsoPhone.close();

  // Live Jam, Scoring & Penalty Box.
  await sbo.page.keyboard.press('Space');
  await expect(fans.phone.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();
  await sk1.page.getByRole('button', { name: 'Lead' }).click();
  await sk1.page.getByRole('button', { name: 'Next trip' }).click();
  await expect(sk1.page.getByRole('heading', { name: /Trip 2/ })).toBeVisible();
  await sk1.page.getByRole('button', { name: '4', exact: true }).click();
  for (const page of Object.values(fans)) await expect(page.getByTestId('score-home')).toHaveText('4');

  await pt.page.getByRole('button', { name: /Track Titans/ }).click();
  await pt.page.getByRole('button', { name: /^7/ }).click();
  await pt.page.getByRole('button', { name: /^B Back block$/ }).click();
  await expect(pt.page.getByText(/Track Titans #7 B/)).toBeVisible();

  await pbt.page.getByRole('radio', { name: 'Track Titans' }).click();
  await pbt.page.locator('.nso-grid.skaters').getByRole('button', { name: /^7/ }).click();
  await expect(pbt.page.locator('.box-trip')).toHaveCount(1);
  await expect(fans.tablet.getByText(/^Box /)).toBeVisible();
  const projector = await device({ width: 1280, height: 720 }, `/b/${code}?mode=projector`);
  const led = await device({ width: 640, height: 360 }, `/b/${code}?mode=led`);
  const obsCorner = await device(wide, `/b/${code}?mode=overlay&sponsors=1&corner-bug`);
  await expect(projector.page.getByTestId('score-home')).toHaveText('4');
  await expect(led.page.getByTestId('score-home')).toHaveText('4');
  await expect(obsCorner.page.getByTestId('score-home')).toHaveText('4');
  await wt.step('Jam 1: lead, a 4-point trip, a penalty and a box trip', {
    ...fans, projector: projector.page, led: led.page, 'obs-corner': obsCorner.page, sk1: sk1.page, pbt: pbt.page,
  });
  await projector.context.close();
  await led.context.close();
  await obsCorner.context.close();

  // Offline taps survive a Wi-Fi blip: the outbox keeps them and flushes in order on reconnect.
  await sk1.context.setOffline(true);
  await sk1.page.getByRole('button', { name: 'Next trip' }).click();
  await sk1.page.getByRole('button', { name: '3', exact: true }).click();
  await expect(sk1.page.getByText(/queued/)).toBeVisible();
  await sk1.context.setOffline(false);
  for (const page of Object.values(fans)) await expect(page.getByTestId('score-home')).toHaveText('7');
  await wt.step('Scorekeeper taps made offline arrive after reconnect', { phone: fans.phone, sk1: sk1.page });

  // Transfer Master Clock: a spare laptop takes the SBO station; the old device drops to standby on its next tap.
  const spare = await join('sbo', 'Jordan');
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(sbo.page.getByRole('alert').filter({ hasText: 'Standby' })).toBeVisible();
  await expect(fans.phone.getByText(/· Jam$/)).toBeVisible();
  await spare.page.getByRole('button', { name: 'End jam' }).click();
  await expect(fans.phone.getByText(/Period 1 · Jam 1 · Lineup/)).toBeVisible();
  await wt.step('Master Clock transferred; the old SBO is on standby', { sbo: sbo.page, spare: spare.page, phone: fans.phone });

  // Intermission Sponsor Slides: an official timeout and then the intermission take over the arena screen.
  const clock = spare.page;
  await clock.getByRole('button', { name: 'Official timeout' }).click();
  await expect(fans.arena.getByTestId('sponsor-full')).toBeVisible();
  await expect(fans.obs.getByTestId('sponsor-full')).toHaveCount(0);
  // Officials zero the period clock during a timeout; ending the timeout then closes the period (WFTDA 1.3).
  const closePeriod = async () => {
    await clock.getByRole('textbox', { name: 'Period clock' }).fill('0:00');
    await clock.getByRole('button', { name: 'Set', exact: true }).click();
    await expect(fans.phone.getByText(/^0:00$/).first()).toBeVisible();
    await clock.getByRole('button', { name: 'End timeout' }).click();
  };
  await closePeriod();
  await expect(fans.phone.getByText(/Intermission/)).toBeVisible();
  await expect(fans.arena.getByTestId('sponsor-full')).toBeVisible();
  await wt.step('Intermission: sponsor slides on the arena screen, none on the overlay', fans);

  // The next period cannot start until the 30 s lineup since the last jam has passed; only tap while Start jam is shown
  // so a slow fan update after Start jam succeeds does not hang waiting for a button that has flipped to End jam.
  await expect(async () => {
    const startBtn = clock.getByRole('button', { name: 'Start jam' });
    if (await startBtn.isVisible()) await startBtn.click();
    await expect(fans.phone.getByText(/Period 2 · Jam 1 · Jam/)).toBeVisible({ timeout: 2_000 });
  }).toPass({ timeout: 45_000, intervals: [1_000] });
  await expect(fans.arena.getByTestId('sponsor-full')).toHaveCount(0);
  await clock.getByRole('button', { name: 'End jam' }).click();
  await clock.getByRole('button', { name: 'Official timeout' }).click();
  await closePeriod();
  await expect(fans.phone.getByText(/Final/).first()).toBeVisible();

  // Final StatsBook Export.
  await hnso.getByRole('button', { name: 'Finalize bout' }).click();
  await hnso.getByRole('dialog').getByRole('button', { name: 'Finalize' }).click();
  await expect(hnso.getByRole('button', { name: 'Export StatsBook' })).toBeVisible();
  // Finalize bumps every lease epoch, so a late scorekeeper tap is refused and the score stays put.
  await sk1.page.getByRole('button', { name: 'Next trip' }).click();
  await expect(sk1.page.locator('.standby')).toContainText(/final|Standby/);
  await expect(fans.phone.getByTestId('score-home')).toHaveText('7');
  await hnso.getByRole('button', { name: 'Export StatsBook' }).click();
  const expected = templateAvailable ? 'ready' : 'failed';
  await expect(hnso.getByText(`StatsBook ${expected}`)).toBeVisible({ timeout: 30_000 });
  if (expected === 'ready') {
    const href = await hnso.getByRole('link', { name: 'Download StatsBook' }).getAttribute('href');
    const res = await hnso.request.get(href);
    expect(res.ok()).toBeTruthy();
    const book = await res.body();
    expect(book.subarray(0, 2).toString()).toBe('PK');
    expect(book.length).toBeGreaterThan(100_000);
  }
  await wt.step(`Bout final; StatsBook export ${expected}`, { hnso, ...fans });
  wt.write();
});
