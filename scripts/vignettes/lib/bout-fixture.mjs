import { randomInt } from 'node:crypto';
import { expect } from '../../../web/node_modules/@playwright/test/index.mjs';

export const VIEWPORTS = {
  tablet: { width: 768, height: 1024 },
  phone: { width: 375, height: 812 },
  wide: { width: 1920, height: 1080 },
};

const roster = (prefix) => ['3', '7', '12', '21', '33', '45', '58', '90'].map((n) => `${n} ${prefix} ${n}`).join('\n');

// Creates an isolated HNSO account (or signs in with JAMLINE_HNSO_EMAIL), seeds two colored teams + bout, and opens the HNSO Hub.
export async function setupBout(browser, { title = 'Bout Night', homeColor = '#e94b5a', awayColor = '#3fa7ff' } = {}) {
  const device = async (viewport, path) => {
    const context = await browser.newContext({ viewport });
    const page = await context.newPage();
    if (path) await page.goto(path);
    return { context, page };
  };

  const owner = await device(VIEWPORTS.tablet, '/login');
  const hnso = owner.page;
  if (process.env.JAMLINE_HNSO_EMAIL && process.env.JAMLINE_HNSO_PASSWORD) {
    await hnso.getByLabel('Email').fill(process.env.JAMLINE_HNSO_EMAIL);
    await hnso.getByLabel('Password').fill(process.env.JAMLINE_HNSO_PASSWORD);
    await hnso.getByRole('button', { name: 'Sign in' }).click();
  } else {
    await hnso.getByRole('button', { name: 'Create an account' }).click();
    await hnso.getByLabel('Email').fill(`hnso-${Date.now()}-${randomInt(1e4)}@example.test`);
    await hnso.getByLabel('Password').fill('correct horse battery');
    await hnso.getByRole('button', { name: 'Create account' }).click();
  }
  await expect(hnso).toHaveURL(/\/dashboard$/);

  for (const [name, prefix, color] of [['Rink Rockets', 'Rocket', homeColor], ['Track Titans', 'Titan', awayColor]]) {
    const form = hnso.locator('form', { has: hnso.getByRole('heading', { name: 'New team' }) });
    await form.getByLabel('Name', { exact: true }).fill(name);
    await form.getByLabel('Color').fill(color);
    await form.getByLabel(/Roster/).fill(roster(prefix));
    await form.getByRole('button', { name: 'Create team' }).click();
    await expect(hnso.getByText(`${name} · 8 skaters`).first()).toBeVisible();
  }

  const boutForm = hnso.locator('form', { has: hnso.getByRole('heading', { name: 'New bout' }) });
  await boutForm.getByLabel('Away').selectOption({ label: 'Track Titans' });
  await boutForm.getByLabel('Title').fill(title);
  await boutForm.getByLabel('Venue').fill('Roller Dome');
  await boutForm.getByLabel('Sanctioning body').selectOption('WFTDA');
  await boutForm.getByRole('button', { name: 'Create bout' }).click();
  const boutRow = hnso.getByRole('listitem').filter({ hasText: title }).first();
  await expect(boutRow).toBeVisible();
  const code = (await boutRow.locator('.badge').first().textContent()).trim();
  await boutRow.getByRole('link', { name: 'Head NSO console' }).click();
  const pin = (await hnso.getByTestId('join-pin').textContent()).trim();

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

  return { owner, hnso, code, pin, claim, device };
}
