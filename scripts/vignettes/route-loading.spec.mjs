import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { setupBout, VIEWPORTS } from './lib/bout-fixture.mjs';

const privateAssets = /^\/assets\/(?:Login|Dashboard|Profile|Station|HnsoConsole|NsoJoin|CoachJoin|CoachView|layout|passkeys)-/;
const loginChunk = /^\/assets\/Login-.*\.js$/;

test('a cold spectator loads public assets and can open sign-in across a shell update and an offline reload', async ({ browser }) => {
  const { code, device } = await setupBout(browser, { title: 'Spectator route loading' });
  const path = `/b/${code}`;
  const { page: fan, context } = await device(VIEWPORTS.phone);
  const requests = [];
  fan.on('request', (request) => requests.push(new URL(request.url()).pathname));
  await fan.goto(path);
  await expect(fan.getByTestId('score-home')).toHaveText('0');
  expect(requests.filter((url) => privateAssets.test(url))).toEqual([]);

  await expect.poll(() => fan.evaluate(() => Boolean(navigator.serviceWorker.controller))).toBe(true);
  await fan.reload();
  await expect(fan.getByTestId('score-home')).toHaveText('0');

  const next = await browser.newContext({ serviceWorkers: 'block' });
  try {
    const published = await next.newPage();
    await published.route(`**${path}`, async (route) => {
      const response = await route.fetch();
      const body = (await response.text()).replace('<html ', '<html data-published="updated" ');
      await route.fulfill({ response, body });
    });
    await published.goto(fan.url());
    await expect(published.locator('html')).toHaveAttribute('data-published', 'updated');
    await expect(fan.locator('html')).not.toHaveAttribute('data-published');

    await fan.getByRole('link', { name: 'Scoreboard by bout.day' }).click();
    const oldChunk = fan.waitForResponse((response) => loginChunk.test(new URL(response.url()).pathname));
    await fan.getByRole('link', { name: 'Sign in' }).click();
    expect((await oldChunk).ok()).toBe(true);
    await expect(fan.getByRole('heading', { name: 'Head NSO sign-in' })).toBeVisible();
    await expect(fan.locator('html')).not.toHaveAttribute('data-published');
    expect(requests.filter((url) => url === '/login')).toEqual([]);
  } finally {
    await next.close();
  }

  await context.setOffline(true);
  await fan.reload();
  await expect(fan.getByRole('heading', { name: 'Head NSO sign-in' })).toBeVisible();
});
