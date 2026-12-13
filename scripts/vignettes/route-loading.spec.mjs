import { once } from 'node:events';
import { createServer } from 'node:http';
import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { setupBout, VIEWPORTS } from './lib/bout-fixture.mjs';

const loginHeading = 'Head NSO sign-in';
const loginChunk = /\/assets\/Login-[\w-]+\.js$/;

function shellAssets(html) {
  return new Set(Array.from(html.matchAll(/(?:src|href)="(\/assets\/[^"]+)"/g), ([, path]) => path));
}

async function serveDeploys(baseURL) {
  const originalShell = await (await fetch(new URL('/app.html', baseURL))).text();
  const entry = [...shellAssets(originalShell)].find((path) => /^\/assets\/main-[\w-]+\.js$/.test(path));
  const originalEntry = await (await fetch(new URL(entry, baseURL))).text();
  const originalLogin = '/assets/' + originalEntry.match(/Login-[\w-]+\.js/)[0];
  const newEntry = entry.replace(/\.js$/, '-next.js');
  const newLogin = originalLogin.replace(/\.js$/, '-next.js');
  const nextAssets = new Map([
    [newEntry, originalEntry.replaceAll(originalLogin.split('/').at(-1), newLogin.split('/').at(-1))],
    [newLogin, await (await fetch(new URL(originalLogin, baseURL))).text()],
  ]);
  let published = false;
  const server = createServer(async (request, response) => {
    try {
      const path = new URL(request.url, baseURL).pathname;
      if (published && nextAssets.has(path)) {
        response.writeHead(200, { 'Content-Type': 'application/javascript' });
        response.end(nextAssets.get(path));
        return;
      }
      const upstream = await fetch(new URL(request.url, baseURL), { method: request.method });
      const contentType = upstream.headers.get('Content-Type') ?? 'application/octet-stream';
      const body = published && contentType.startsWith('text/html')
        ? (await upstream.text()).replaceAll(entry, newEntry)
        : Buffer.from(await upstream.arrayBuffer());
      response.writeHead(upstream.status, { 'Content-Type': contentType });
      response.end(body);
    } catch {
      response.writeHead(502).end();
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  return {
    url: `http://127.0.0.1:${server.address().port}`,
    newEntry,
    newLogin,
    originalLogin,
    publish: () => { published = true; },
    close: () => server.close(),
  };
}

test('a cold spectator loads public assets and an open tab keeps its chunks across a deploy', async ({ browser, baseURL }) => {
  const { code } = await setupBout(browser, { title: 'Spectator route loading' });
  const deploy = await serveDeploys(baseURL);
  const context = await browser.newContext({ viewport: VIEWPORTS.phone });
  try {
    const fan = await context.newPage();
    const requests = [];
    fan.on('request', (request) => {
      const url = new URL(request.url());
      if (url.origin === deploy.url && url.pathname.startsWith('/assets/')) requests.push(url.pathname);
    });
    const first = await fan.goto(`${deploy.url}/b/${code}`);
    await expect(fan.getByTestId('score-home')).toHaveText('0');
    const initial = shellAssets(await first.text());
    expect(requests.length).toBeGreaterThan(0);
    expect(requests.filter((path) => !initial.has(path))).toEqual([]);

    await expect.poll(() => fan.evaluate(() => Boolean(navigator.serviceWorker.controller))).toBe(true);
    await fan.reload();
    await expect(fan.getByTestId('score-home')).toHaveText('0');
    deploy.publish();

    const warmed = await context.newPage();
    const newChunk = warmed.waitForResponse((response) => new URL(response.url()).pathname === deploy.newLogin);
    await warmed.goto(`${deploy.url}/login`);
    expect((await newChunk).ok()).toBe(true);
    await expect(warmed.getByRole('heading', { name: loginHeading })).toBeVisible();
    await context.setOffline(true);
    await warmed.reload();
    await expect(warmed.locator(`script[src="${deploy.newEntry}"]`)).toHaveCount(1);
    await expect(warmed.getByRole('heading', { name: loginHeading })).toBeVisible();
    await context.setOffline(false);

    await fan.getByRole('link', { name: 'Scoreboard by bout.day' }).click();
    const oldChunk = fan.waitForResponse((response) => new URL(response.url()).pathname === deploy.originalLogin);
    await fan.getByRole('link', { name: 'Sign in' }).click();
    expect((await oldChunk).ok()).toBe(true);
    await expect(fan.getByRole('heading', { name: loginHeading })).toBeVisible();
    await expect(fan.locator(`script[src="${deploy.newEntry}"]`)).toHaveCount(0);
  } finally {
    await context.close();
    deploy.close();
  }
});

test('a sign-in chunk failure recovers on the next visit in the same document', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ serviceWorkers: 'block' });
  try {
    const page = await context.newPage();
    const isLoginChunk = (url) => loginChunk.test(url.pathname);
    await page.route(isLoginChunk, (route) => route.abort());
    await page.goto(baseURL);
    await page.evaluate(() => { window.routeRetryWitness = true; });
    await page.getByRole('link', { name: 'Sign in' }).click();
    await expect(page.getByText('This page couldn’t load.')).toBeVisible();
    await page.unroute(isLoginChunk);
    await page.getByRole('link', { name: 'Go to bout.day' }).click();
    await page.getByRole('link', { name: 'Sign in' }).click();
    await expect(page.getByRole('heading', { name: loginHeading })).toBeVisible();
    expect(await page.evaluate(() => window.routeRetryWitness)).toBe(true);
  } finally {
    await context.close();
  }
});
