// scripts/vignettes sits outside web/, so the pinned Playwright is imported from web/node_modules by path.
import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { accessSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { Walkthrough } from './walkthrough.mjs';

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
const out = process.env.JAMLINE_WALKTHROUGH_DIR || fileURLToPath(new URL('../../web/test-results/help/', import.meta.url));

test('bout night from setup to StatsBook', async ({ browser }) => {
  const wt = new Walkthrough(out);
  const device = async (viewport, path) => {
    const context = await browser.newContext({ viewport });
    const page = await context.newPage();
    if (path) await page.goto(path);
    return { context, page };
  };
  const laptop = { width: 1280, height: 800 };
  const tablet = { width: 768, height: 1024 };
  const phone = { width: 375, height: 812 };
  const wide = { width: 1920, height: 1080 };

  // =========================================================================
  // CHAPTER 1: Getting Started (Landing, Sign-up, Dashboard Setup)
  // =========================================================================
  wt.chapter('getting-started', {
    title: 'Getting Started & Bout Setup',
    shortTitle: 'Getting Started',
    summary: 'Landing page bout-code entry, Head NSO sign-in, and setting up teams, colors, sponsors, and a bout.',
  });

  const owner = await device(tablet, '/');
  const hnso = owner.page;
  const landingPhone = await device(phone, '/');
  await expect(hnso.getByRole('heading', { name: 'bout.day' })).toBeVisible();
  await expect(landingPhone.page.getByLabel('Bout code')).toBeVisible();
  const manifestRes = await hnso.request.get('/manifest.webmanifest');
  expect(manifestRes.status()).toBe(200);
  await wt.step('Landing page: bout code entry and Head NSO sign-in', { phone: landingPhone.page, tablet: hnso });
  await landingPhone.context.close();

  await hnso.getByRole('link', { name: 'Sign in' }).click();
  await expect(hnso).toHaveURL(/\/login$/);
  if (process.env.JAMLINE_HNSO_EMAIL && process.env.JAMLINE_HNSO_PASSWORD) {
    await wt.step('Head NSO sign-in', { tablet: hnso });
    await hnso.getByLabel('Email').fill(process.env.JAMLINE_HNSO_EMAIL);
    await hnso.getByLabel('Password').fill(process.env.JAMLINE_HNSO_PASSWORD);
    await hnso.getByRole('button', { name: 'Sign in' }).click();
  } else {
    await hnso.getByRole('button', { name: 'Create an account' }).click();
    await wt.step('Head NSO sign-in & account creation', { tablet: hnso });
    await hnso.getByLabel('Email').fill(`hnso-${Date.now()}@example.test`);
    await hnso.getByLabel('Password').fill('correct horse battery');
    await hnso.getByRole('button', { name: 'Create account' }).click();
  }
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
  await wt.step('Dashboard with teams, sponsors, and newly created bout', { dashboard: hnso });

  // =========================================================================
  // CHAPTER 2: Crew Onboarding (HNSO Hub, NSO Join & Approvals)
  // =========================================================================
  wt.chapter('crew-onboarding', {
    title: 'Crew Onboarding & Station Locks',
    shortTitle: 'Crew Onboarding',
    summary: 'Zero-scroll Head NSO Hub on tablet and phone, volunteer PIN join, and 1-tap station approvals.',
  });

  await boutRow.getByRole('link', { name: 'Head NSO console' }).click();
  const pin = (await hnso.getByTestId('join-pin').textContent()).trim();

  const fans = {
    phone: (await device(phone, `/b/${code}`)).page,
    tablet: (await device(tablet, `/b/${code}`)).page,
    arena: (await device(wide, `/b/${code}?mode=arena`)).page,
    obs: (await device(wide, `/b/${code}?mode=overlay&sponsors=1&lower-third`)).page,
  };
  for (const page of Object.values(fans)) await expect(page.getByTestId('score-home')).toHaveText('0');
  await expect(fans.phone.getByTestId('sponsor-banner')).toBeVisible();
  await wt.step('Head NSO Hub ready with bout PIN and display launchers', { 'hnso-tablet': hnso });
  await hnso.getByRole('button', { name: 'Show QR' }).click();
  await expect(hnso.getByRole('dialog', { name: 'crew join qr' })).toBeVisible();
  await wt.step('Head NSO Crew Join QR modal for 1-scan volunteer onboarding', { 'hnso-qr-modal': hnso });
  await hnso.getByRole('button', { name: 'Done' }).click();

  // Capture the volunteer NSO Join screen before submitting
  const joinPreview = await device(phone, `/b/${code}/nso/join?role=sk&pin=${pin}`);
  await expect(joinPreview.page.getByLabel('Your name')).toBeVisible();
  await wt.step('Volunteer NSO Join screen with categorized station picker', { 'nso-join-phone': joinPreview.page });
  await joinPreview.context.close();

  const claim = async (viewport, role, name) => {
    const d = await device(viewport, `/b/${code}/nso/join?role=${role}&pin=${pin}`);
    await d.page.getByLabel('Your name').fill(name);
    await d.page.getByRole('button', { name: 'Request station' }).click();
    await expect(d.page.getByRole('status')).toContainText('Waiting for the Head NSO');
    await hnso.getByRole('listitem').filter({ hasText: `${name} wants` }).getByRole('button', { name: 'Approve' }).click();
    await expect(d.page).toHaveURL(new RegExp(`/b/${code}/nso/${role}$`));
    await expect(d.page.locator('.scoreboard-shell, .board-grid').first()).toBeVisible();
    return d;
  };
  const sbo = await claim(tablet, 'sbo', 'Alex');
  const sk1 = await claim(phone, 'sk1', 'Sam');
  const pt = await claim(tablet, 'pt', 'Pat');
  const pbt = await claim(tablet, 'pbt', 'Bo');
  for (const nso of [sbo, sk1, pt, pbt]) await expect(nso.page.locator('.sponsor')).toHaveCount(0);

  const hnsoPhone = await owner.context.newPage();
  await hnsoPhone.setViewportSize(phone);
  await hnsoPhone.goto(`/b/${code}/nso/hnso`);
  await expect(hnsoPhone.getByTestId('join-pin')).toBeVisible();
  await wt.step('Four officials hold named stations on tablet and phone HNSO hubs', {
    'hnso-tablet': hnso, 'hnso-phone': hnsoPhone, sbo: sbo.page, sk1: sk1.page,
  });
  await hnsoPhone.close();

  // =========================================================================
  // CHAPTER 3: Officiating Consoles & Alternate Views
  // =========================================================================
  wt.chapter('officiating-consoles', {
    title: 'Officiating Consoles & Alternate Views',
    shortTitle: 'Officiating Consoles',
    summary: 'SBO, split and solo dual-team Scorekeepers (sk1, sk2, sk), 3-tab Penalty Trackers (pt, pt1, pt2), PBT, and HNSO safe peek/lockout + penalty audit.',
  });

  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(fans.phone.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();
  await sk1.page.getByRole('button', { name: 'Lead' }).click();
  await sk1.page.getByRole('button', { name: 'Next trip' }).click();
  await expect(sk1.page.getByRole('heading', { name: /Trip 2/ })).toBeVisible();
  await sk1.page.getByRole('button', { name: '4', exact: true }).click();
  for (const page of Object.values(fans)) await expect(page.getByTestId('score-home')).toHaveText('4');

  // Capture 3-tab Penalty Tracker (By Team -> Number -> Penalty) plus By Number and By Penalty tabs
  await wt.step('Penalty Tracker (Both Teams): By Team tab (ref calls team first)', { 'pt-by-team': pt.page });
  await pt.page.getByRole('button', { name: /Track Titans/ }).click();
  await wt.step('Penalty Tracker: skater number grid after picking team', { 'pt-numbers': pt.page });
  await pt.page.getByRole('button', { name: /^7/ }).click();
  await wt.step('Penalty Tracker: 16-code penalty grid after picking #7', { 'pt-codes': pt.page });
  await pt.page.getByRole('button', { name: /^B Back block$/ }).click();
  await expect(pt.page.getByText(/Track Titans #7 B/)).toBeVisible();

  await pt.page.getByRole('tab', { name: 'By Number' }).click();
  await wt.step('Penalty Tracker alternate tabs: By Number & By Penalty', { 'pt-by-number': pt.page });
  await pt.page.getByRole('tab', { name: 'By Penalty' }).click();
  await wt.step('Penalty Tracker: By Penalty tab (ref signals penalty first)', { 'pt-by-penalty': pt.page });

  // Penalty Box Timer
  await pbt.page.getByRole('radio', { name: 'Track Titans' }).click();
  await pbt.page.locator('.nso-grid.skaters').getByRole('button', { name: /^7/ }).click();
  await expect(pbt.page.locator('.box-trip')).toHaveCount(1);
  await expect(fans.tablet.getByText(/^Box /)).toBeVisible();

  // Claim alternate solo/split views to showcase sk (Both Teams on tablet + phone), sk2 (Away), pt1 (Home PT), and jt
  const skBoth = await claim(tablet, 'sk', 'Casey');
  await expect(skBoth.page.getByRole('button', { name: 'Next trip' }).first()).toBeVisible();

  const sk2 = await claim(phone, 'sk2', 'Riley');
  const pt1 = await claim(phone, 'pt1', 'Morgan');
  const plt1 = await claim(phone, 'plt1', 'Taylor');
  const jt = await device(phone, `/b/${code}/nso/jt`);
  await expect(jt.page.getByTestId('score-home')).toHaveText('4');

  await wt.step('Scorekeeper alternate views: Solo Both Teams (sk tablet), Home (sk1), and Away (sk2)', {
    'sk-both-tablet': skBoth.page, 'sk1-home': sk1.page, 'sk2-away': sk2.page,
  });
  await skBoth.page.setViewportSize(phone);
  await wt.step('Solo Both-Teams Scorekeeper (sk) on phone, Home PT (pt1), Home PLT (plt1), PBT, and Jam Timer (jt)', {
    'sk-both-phone': skBoth.page, 'pt1-home-phone': pt1.page, 'plt1-home-phone': plt1.page, 'pbt-tablet': pbt.page, 'jt-phone': jt.page,
  });

  await skBoth.context.close();
  await sk2.context.close();
  await pt1.context.close();
  await plt1.context.close();
  await jt.context.close();

  // HNSO Read-Only Peek -> All Penalties Audit screen
  await hnso.getByRole('button', { name: /Scoreboard Operator/ }).click();
  await expect(hnso.getByRole('switch', { name: 'Take control' })).toBeVisible();
  await wt.step('Head NSO safe read-only peek into Scoreboard Operator (Take control switch off)', { 'hnso-peek-sbo': hnso });
  await hnso.getByRole('button', { name: '← Crew' }).click();

  await hnso.getByRole('button', { name: /All Penalties/ }).click();
  await expect(hnso.getByText(/#7/)).toBeVisible();
  await wt.step('Head NSO All Penalties audit & edit screen', { 'hnso-penalties-audit': hnso });
  await hnso.getByRole('button', { name: '← Crew' }).click();

  // =========================================================================
  // CHAPTER 4: Venue & Broadcast Displays
  // =========================================================================
  wt.chapter('displays-and-broadcast', {
    title: 'Arena, Projector, LED, Fan & OBS Displays',
    shortTitle: 'Displays & Broadcast',
    summary: 'Every spectator and venue display mode during a live jam: Fan Phone (+ Penalties modal), Fan Tablet, Arena TV, White Projector, Low-res LED, and OBS overlays.',
  });

  const projector = await device({ width: 1280, height: 720 }, `/b/${code}?mode=projector`);
  const led = await device({ width: 640, height: 360 }, `/b/${code}?mode=led`);
  const obsCorner = await device(wide, `/b/${code}?mode=overlay&sponsors=1&corner-bug`);
  await expect(projector.page.getByTestId('score-home')).toHaveText('4');
  await expect(led.page.getByTestId('score-home')).toHaveText('4');
  await expect(obsCorner.page.getByTestId('score-home')).toHaveText('4');

  await wt.step('Arena TV (1080p), Gym Projector (light mode), and Low-res LED (640x360)', {
    arena: fans.arena, projector: projector.page, led: led.page,
  });
  await wt.step('OBS Broadcast Overlays: Lower-Third & Stacked Corner Bug', {
    obs: fans.obs, 'obs-corner': obsCorner.page,
  });

  // Open Fan Penalties modal on phone to document it cleanly
  await wt.step('Fan Phone & Tablet live scoreboard (zero-scroll)', {
    phone: fans.phone, tablet: fans.tablet,
  });
  await fans.phone.getByRole('button', { name: /Penalties/ }).click();
  await expect(fans.phone.getByRole('dialog')).toBeVisible();
  await wt.step('Fan Phone optional Penalties & Jam modal', { 'phone-penalties-modal': fans.phone });
  await fans.phone.getByRole('button', { name: 'Close' }).click();

  await projector.context.close();
  await led.context.close();
  await obsCorner.context.close();

  // =========================================================================
  // CHAPTER 5: Resilience & Failover (Offline Queue & SBO Handoff)
  // =========================================================================
  wt.chapter('resilience-and-failover', {
    title: 'Offline Outbox & Master Clock Failover',
    shortTitle: 'Offline & Failover',
    summary: 'Scorekeeper taps queued locally during a Wi-Fi drop and flushed on reconnect, plus zero-downtime SBO Master Clock transfer.',
  });

  await sk1.context.setOffline(true);
  await sk1.page.getByRole('button', { name: 'Next trip' }).click();
  await sk1.page.getByRole('button', { name: '3', exact: true }).click();
  await expect(sk1.page.getByText(/queued/)).toBeVisible();
  await wt.step('Scorekeeper offline: taps buffered in IndexedDB outbox', { 'sk1-offline': sk1.page });

  await sk1.context.setOffline(false);
  for (const page of Object.values(fans)) await expect(page.getByTestId('score-home')).toHaveText('7');
  await wt.step('Scorekeeper back online: queued taps flush to live scoreboards', { phone: fans.phone, sk1: sk1.page });

  const spare = await claim(tablet, 'sbo', 'Jordan');
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(sbo.page.getByRole('alert').filter({ hasText: 'Standby' })).toBeVisible();
  await expect(fans.phone.getByText(/· Jam$/)).toBeVisible();
  await spare.page.getByRole('button', { name: 'End jam' }).click();
  await expect(fans.phone.getByText(/Period 1 · Jam 1 · Lineup/)).toBeVisible();
  await wt.step('Master Clock transferred to spare tablet; old SBO automatically demoted to Standby', {
    'old-sbo-standby': sbo.page, 'spare-sbo-active': spare.page, phone: fans.phone,
  });

  // =========================================================================
  // CHAPTER 6: Intermission, Final & StatsBook Export
  // =========================================================================
  wt.chapter('final-and-statsbook', {
    title: 'Intermission, Bout Final & StatsBook Export',
    shortTitle: 'Final & StatsBook',
    summary: 'Intermission sponsor takeover on Arena TV (ad-free on OBS), Period 2 to Final, HNSO finalize lock, and StatsBook .xlsx export.',
  });

  const clock = spare.page;
  await clock.getByRole('button', { name: 'Official timeout' }).click();
  await expect(fans.arena.getByTestId('sponsor-full')).toBeVisible();
  await expect(fans.obs.getByTestId('sponsor-full')).toHaveCount(0);
  const runDownPeriod = async () => {
    await clock.getByRole('textbox', { name: 'Period clock' }).fill('0:00');
    await clock.getByRole('button', { name: 'Set', exact: true }).click();
    await expect(fans.phone.getByText(/^0:00$/).first()).toBeVisible();
    await clock.getByRole('button', { name: 'End timeout' }).click();
  };
  await runDownPeriod();
  await expect(fans.phone.getByText(/Intermission/)).toBeVisible();
  await expect(fans.arena.getByTestId('sponsor-full')).toBeVisible();
  await wt.step('Intermission: Derby Diner sponsor slide on Arena TV, unobstructed OBS overlay', {
    arena: fans.arena, obs: fans.obs, phone: fans.phone, tablet: fans.tablet,
  });

  await expect(async () => {
    const startBtn = clock.getByRole('button', { name: 'Start jam' });
    if (await startBtn.isVisible()) await startBtn.click();
    await expect(fans.phone.getByText(/Period 2 · Jam 1 · Jam/)).toBeVisible({ timeout: 2_000 });
  }).toPass({ timeout: 35_000 });
  await expect(fans.arena.getByTestId('sponsor-full')).toHaveCount(0);
  await clock.getByRole('button', { name: 'End jam' }).click();
  await clock.getByRole('button', { name: 'Official timeout' }).click();
  await runDownPeriod();
  await expect(fans.phone.getByText(/Final/).first()).toBeVisible();

  await hnso.getByRole('button', { name: 'Finalize bout' }).click();
  await hnso.getByRole('dialog').getByRole('button', { name: 'Finalize' }).click();
  await expect(hnso.getByRole('button', { name: 'Export StatsBook' })).toBeVisible();

  await sk1.page.getByRole('button', { name: 'Next trip' }).click();
  await expect(sk1.page.getByText(/This bout is final/)).toBeVisible();

  await hnso.getByRole('button', { name: 'Export StatsBook' }).click();
  const expected = (templateAvailable || process.env.JAMLINE_BASE_URL) ? 'ready' : 'failed';
  await expect(hnso.getByText(`StatsBook ${expected}`)).toBeVisible({ timeout: 15_000 });
  if (templateAvailable) {
    const dl = hnso.getByRole('link', { name: 'Download StatsBook' });
    await expect(dl).toBeVisible();
    const res = await hnso.request.get(await dl.getAttribute('href'));
    expect(res.status()).toBe(200);
    expect((await res.body()).subarray(0, 2).toString('ascii')).toBe('PK');
  }
  await wt.step(`Bout finalized & StatsBook export ${expected}`, {
    hnso, arena: fans.arena, obs: fans.obs, phone: fans.phone, tablet: fans.tablet,
  });

  wt.write();

  // Fail the test if MicUp-style QA checks caught any pageerror, broken image, or horizontal overflow
  const failing = wt.findings.filter((f) => f.severity === 'high' || f.severity === 'medium');
  expect(failing, `Automated UI QA findings:\n${JSON.stringify(failing, null, 2)}`).toEqual([]);
});
