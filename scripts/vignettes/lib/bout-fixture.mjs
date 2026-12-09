import { randomInt } from 'node:crypto';
import { accessSync } from 'node:fs';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';

const require = createRequire(new URL('../../../web/package.json', import.meta.url));
const { expect } = require('@playwright/test');

export const VIEWPORTS = {
  laptop: { width: 1280, height: 800 },
  tablet: { width: 768, height: 1024 },
  phone: { width: 375, height: 812 },
  tallPortrait: { width: 480, height: 1000 },
  wide: { width: 1920, height: 1080 },
  projector: { width: 1280, height: 720 },
  projectorXga: { width: 1024, height: 768 },
  led: { width: 640, height: 360 },
};

export const WALKTHROUGH_DIR =
  process.env.JAMLINE_WALKTHROUGH_DIR || fileURLToPath(new URL('../../../web/test-results/help/', import.meta.url));

const root = fileURLToPath(new URL('../../../', import.meta.url));

export const STATSBOOK_TEMPLATE_AVAILABLE = (process.env.STATSBOOK_TEMPLATE ? [process.env.STATSBOOK_TEMPLATE] : [
  `${root}statsbook-blank.xlsx`,
  `${root}internal/statsbook/templates/statsbook-blank.xlsx`,
])
  .filter(Boolean)
  .some((p) => {
    try {
      accessSync(p);
      return true;
    } catch {
      return false;
    }
  });

export const defaultRoster = (prefix) =>
  ['3', '7', '12', '21', '33', '45', '58', '90'].map((n) => `${n} ${prefix} ${n}`).join('\n');

export async function makeSponsorPng(browser, { width, height, kicker, title, subtitle, accent }) {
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

export async function addDefaultSponsors(browser, hnso) {
  const intermissionPng = await makeSponsorPng(browser, {
    width: 960,
    height: 540,
    kicker: 'Official Intermission Sponsor',
    title: 'Derby Diner',
    subtitle: 'Post-bout burgers & shakes · 2 blocks from the rink',
    accent: '#f59e0b',
  });
  const bannerPng = await makeSponsorPng(browser, {
    width: 480,
    height: 96,
    kicker: 'Local Gear Partner',
    title: 'Skate Shack',
    subtitle: 'Wheels · Bearings · Toe Stops',
    accent: '#22d3ee',
  });
  for (const [name, tier, buffer] of [
    ['Derby Diner', 'intermission', intermissionPng],
    ['Skate Shack', 'banner', bannerPng],
  ]) {
    const form = hnso.locator('form', { has: hnso.getByRole('heading', { name: 'New sponsor' }) });
    await form.getByLabel('Name', { exact: true }).fill(name);
    await form.getByLabel('Tier').selectOption(tier);
    await form.getByLabel(/Image/).setInputFiles({ name: `${tier}.png`, mimeType: 'image/png', buffer });
    await form.getByRole('button', { name: 'Add sponsor' }).click();
    await expect(hnso.getByRole('listitem').filter({ hasText: name })).toBeVisible();
  }
}

export function assertNoQaFindings(wt) {
  const failing = wt.findings.filter((f) => f.severity === 'high' || f.severity === 'medium');
  expect(failing, `Automated UI QA findings:\n${JSON.stringify(failing, null, 2)}`).toEqual([]);
}

export async function openDevice(browser, viewport, path) {
  const context = await browser.newContext({ viewport });
  const page = await context.newPage();
  if (path) await page.goto(path);
  return { context, page };
}

export async function claimStation(browser, hnso, code, pin, viewport, role, name) {
  const d = await openDevice(browser, viewport, `/b/${code}/nso/join?role=${role}&pin=${pin}`);
  await d.page.getByLabel('Your name').fill(name);
  await d.page.getByRole('button', { name: 'Request station' }).click();
  await expect(d.page.getByRole('status')).toContainText('Waiting for the Head NSO');
  await hnso.getByRole('listitem').filter({ hasText: `${name} wants` }).getByRole('button', { name: 'Approve' }).click();
  await expect(d.page).toHaveURL(new RegExp(`/b/${code}/nso/${role}$`));
  await expect(d.page.locator('.scoreboard-shell, .board-grid').first()).toBeVisible();
  return d;
}

// Creates an isolated HNSO account (or signs in with JAMLINE_HNSO_EMAIL), seeds two colored teams + bout, and opens the HNSO Hub.
export async function setupBout(
  browser,
  {
    title = 'Bout Night',
    homeName = 'Rink Rockets',
    awayName = 'Track Titans',
    homePrefix = 'Rocket',
    awayPrefix = 'Titan',
    homeColor = '#e94b5a',
    awayColor = '#3fa7ff',
    withSponsors = false,
    openHub = true,
  } = {},
) {
  const device = (viewport, path) => openDevice(browser, viewport, path);

  const owner = await device(VIEWPORTS.tablet, '/login');
  const hnso = owner.page;
  const presetUser = process.env.JAMLINE_HNSO_USERNAME || process.env.JAMLINE_HNSO_EMAIL;
  if (presetUser && process.env.JAMLINE_HNSO_PASSWORD) {
    await hnso.getByLabel('Username').fill(presetUser);
    await hnso.getByLabel('Password', { exact: true }).fill(process.env.JAMLINE_HNSO_PASSWORD);
    await hnso.getByRole('button', { name: 'Sign in', exact: true }).click();
  } else {
    await hnso.getByRole('button', { name: 'Create an account' }).click();
    await hnso.getByLabel('Username').fill(`hnso-${Date.now()}-${randomInt(1e4)}`);
    await hnso.getByLabel('Password', { exact: true }).fill('correct horse battery');
    await hnso.getByLabel('Confirm password').fill('correct horse battery');
    await hnso.getByRole('button', { name: 'Create account' }).click();
  }
  await expect(hnso).toHaveURL(/\/dashboard$/);

  for (const [name, prefix, color] of [
    [homeName, homePrefix, homeColor],
    [awayName, awayPrefix, awayColor],
  ]) {
    const form = hnso.locator('form', { has: hnso.getByRole('heading', { name: 'New team' }) });
    await form.getByLabel('Name', { exact: true }).fill(name);
    await form.getByLabel('Color').fill(color);
    await form.getByLabel(/Roster/).fill(defaultRoster(prefix));
    await form.getByRole('button', { name: 'Create team' }).click();
    await expect(hnso.getByText(`${name} · 8 skaters`).first()).toBeVisible();
  }

  if (withSponsors) {
    await addDefaultSponsors(browser, hnso);
  }

  const boutForm = hnso.locator('form', { has: hnso.getByRole('heading', { name: 'New bout' }) });
  await boutForm.getByLabel('Away').selectOption({ label: awayName });
  await boutForm.getByLabel('Title').fill(title);
  await boutForm.getByLabel('Venue').fill('Roller Dome');
  await boutForm.getByLabel('Sanctioning body').fill('WFTDA');
  if (withSponsors) {
    await boutForm.getByLabel(/Derby Diner/).check();
    await boutForm.getByLabel(/Skate Shack/).check();
  }
  await boutForm.getByRole('button', { name: 'Create bout' }).click();
  const boutRow = hnso.getByRole('listitem').filter({ hasText: title }).first();
  await expect(boutRow).toBeVisible();
  const code = (await boutRow.locator('.badge').first().textContent()).trim();
  expect(code).toMatch(/^[2-9A-HJ-NP-Z]{6}$/);

  let pin = '';
  const openHnsoHub = async () => {
    await boutRow.getByRole('link', { name: 'Head NSO console' }).click();
    pin = (await hnso.getByTestId('join-pin').textContent()).trim();
    return pin;
  };
  if (openHub) {
    await openHnsoHub();
  }

  const claim = (viewport, role, name) => claimStation(browser, hnso, code, pin, viewport, role, name);

  return { owner, hnso, code, get pin() { return pin; }, openHnsoHub, claim, device };
}

export async function setupChapterBout(browser, wt, slug, chapterMeta, boutOpts) {
  wt.chapter(slug, chapterMeta);
  const ctx = await setupBout(browser, boutOpts);
  const arena = (await ctx.device(VIEWPORTS.wide, `/b/${ctx.code}?mode=arena`)).page;
  const fan = (await ctx.device(VIEWPORTS.phone, `/b/${ctx.code}`)).page;
  const sbo = await ctx.claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  return { ...ctx, arena, fan, sbo };
}
