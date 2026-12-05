import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { fileURLToPath } from 'node:url';
import { Walkthrough } from './walkthrough.mjs';
import { setupBout, VIEWPORTS } from './lib/bout-fixture.mjs';

const out = process.env.JAMLINE_WALKTHROUGH_DIR || fileURLToPath(new URL('../../web/test-results/help/', import.meta.url));

test('solo scorekeeper, star pass, team timeouts, official review, and undo', async ({ browser }) => {
  const wt = new Walkthrough(out);
  wt.chapter('scoring-and-timeouts', {
    title: 'Star Pass, Solo Scorekeeper & Timeouts',
    shortTitle: 'Star Pass & Timeouts',
    summary: 'Solo scorekeeper scoring both teams live, recording a Star Pass and Lost Lead, Team Timeouts, retained Official Reviews, and SBO Undo.',
  });

  const { hnso, code, claim, device } = await setupBout(browser, { title: 'Star Pass & Timeouts', homeColor: '#000000', awayColor: '#ffffff' });
  const arena = (await device(VIEWPORTS.wide, `/b/${code}?mode=arena`)).page;
  const fan = (await device(VIEWPORTS.phone, `/b/${code}`)).page;
  const projector = (await device({ width: 1280, height: 720 }, `/b/${code}?mode=projector`)).page;
  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const sk = await claim(VIEWPORTS.tablet, 'sk', 'Casey');

  // Start Jam 1: Solo Scorekeeper scores Home (Lead + 4 pts + Star Pass + 3 pts = 7) and Away (Lost + 2 pts)
  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(arena.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();

  const homeCard = sk.page.locator('.scorer-card.home');
  const awayCard = sk.page.locator('.scorer-card.away');
  await homeCard.getByRole('button', { name: 'Lead' }).click();
  await homeCard.getByRole('button', { name: 'Next trip' }).click();
  await homeCard.getByRole('button', { name: '4', exact: true }).click();
  await homeCard.getByRole('button', { name: 'Next trip' }).click();
  await homeCard.getByRole('button', { name: 'Star pass' }).click();
  await homeCard.getByRole('button', { name: '3', exact: true }).click();

  await awayCard.getByRole('button', { name: 'Lost' }).click();
  await awayCard.getByRole('button', { name: 'Next trip' }).click();
  await awayCard.getByRole('button', { name: '2', exact: true }).click();

  await expect(arena.getByTestId('score-home')).toHaveText('7');
  await expect(arena.getByTestId('score-away')).toHaveText('2');
  await expect(arena.getByText('Star pass', { exact: true })).toBeVisible();
  await expect(projector.getByTestId('score-home')).toHaveText('7');
  await wt.step('Black vs. White jerseys: Solo Scorekeeper, Arena TV, Projector (light), and Fan Phone', {
    'sk-both-live': sk.page, arena, projector, phone: fan,
  });

  // Accidental End Jam -> SBO hits Undo -> Jam resumes cleanly
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await sbo.page.getByRole('button', { name: 'Undo' }).click();
  await expect(arena.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();
  await wt.step('SBO Undo reverses an accidental jam call-off', { sbo: sbo.page, arena });

  // End jam properly -> Home Team Timeout (TO drops 3 -> 2)
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await sbo.page.getByRole('button', { name: 'Home timeout' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Timeout');
  await expect(arena.locator('.home')).toContainText('TO 2');
  await wt.step('Home Team Timeout drops Home timeout pips from 3 to 2 across displays', {
    sbo: sbo.page, arena, phone: fan,
  });

  // End Home timeout, then Away Official Review -> Review retained (OR stays 1)
  await sbo.page.getByRole('button', { name: 'End timeout' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await sbo.page.getByRole('button', { name: 'Away review' }).click();
  await expect(sbo.page.getByRole('button', { name: 'Review retained' })).toBeVisible();
  await sbo.page.getByRole('button', { name: 'Review retained' }).click();
  await expect(arena.locator('.away')).toContainText('OR 1');
  await wt.step('Away Official Review retained: OR pip restored to 1', { sbo: sbo.page, arena });

  wt.write();
  const failing = wt.findings.filter((f) => f.severity === 'high' || f.severity === 'medium');
  expect(failing, `QA findings:\n${JSON.stringify(failing, null, 2)}`).toEqual([]);
});
