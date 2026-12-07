import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { fileURLToPath } from 'node:url';
import { Walkthrough } from './walkthrough.mjs';
import { setupBout, VIEWPORTS } from './lib/bout-fixture.mjs';

const out = process.env.JAMLINE_WALKTHROUGH_DIR || fileURLToPath(new URL('../../web/test-results/help/', import.meta.url));

test('clock undo on early start, timeout guard, call-off, clear star pass, and overtime tiebreaker', async ({ browser }) => {
  const wt = new Walkthrough(out);
  wt.chapter('overtime-and-clock-recovery', {
    title: 'Overtime, Call-Offs & Clock Recovery',
    shortTitle: 'Overtime & Recovery',
    summary: 'Recovering from an accidental early Jam Start with Undo, preventing jam starts during timeouts, Lead Jammer Call-Off, clearing an illegal Star Pass, and playing a WFTDA Overtime tiebreaker.',
  });

  const { code, claim, device } = await setupBout(browser, { title: 'Overtime & Recovery' , homeColor: '#f97316', awayColor: '#06b6d4' });
  const arena = (await device(VIEWPORTS.wide, `/b/${code}?mode=arena`)).page;
  const fan = (await device(VIEWPORTS.phone, `/b/${code}`)).page;
  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const jt = await claim(VIEWPORTS.phone, 'jt', 'Drew');
  const sk = await claim(VIEWPORTS.tablet, 'sk', 'Casey');

  // 1. Active eJT starts Jam 1 from infield -> Undo -> eJT restarts Jam 1 cleanly (CRG #913/#988 guard)
  await jt.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(arena.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();
  await jt.page.getByRole('button', { name: 'Undo' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Pre-game');
  await jt.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(arena.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();
  await wt.step('Active eJT starts Jam 1 from infield, reverses an accidental early start with Undo, and restarts cleanly', {
    'jt-active-phone': jt.page, sbo: sbo.page, arena,
  });

  // 2. Solo Scorekeeper: Lead + 4 pts, accidental Star Pass -> Clear Star Pass -> Remove Trip, Away ties 4-4, Lead Call-Off
  const homeCard = sk.page.locator('.scorer-card.home');
  const awayCard = sk.page.locator('.scorer-card.away');
  await homeCard.getByRole('button', { name: 'Lead' }).click();
  await homeCard.getByRole('button', { name: 'Next trip' }).click();
  await homeCard.getByRole('button', { name: '4', exact: true }).click();
  await homeCard.getByRole('button', { name: 'Next trip' }).click();
  await homeCard.getByRole('button', { name: 'Star pass' }).click();
  await expect(arena.getByText('Star pass', { exact: true })).toBeVisible();
  await homeCard.getByRole('button', { name: 'Clear star pass' }).click();
  await homeCard.getByRole('button', { name: 'Lost' }).click();
  await homeCard.getByRole('button', { name: 'Remove trip' }).click();

  await awayCard.getByRole('button', { name: 'Next trip' }).click();
  await awayCard.getByRole('button', { name: '4', exact: true }).click();
  await expect(arena.getByTestId('score-home')).toHaveText('4');
  await expect(arena.getByTestId('score-away')).toHaveText('4');

  await homeCard.getByRole('button', { name: 'Call off' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await wt.step('Scorekeeper clears an illegal Star Pass, removes the extra trip, and records Lead Jammer Call-Off with score tied 4–4', {
    sk: sk.page, arena, phone: fan,
  });

  // 3. Timeout guard (CRG #757): Start jam is disabled while a timeout is active; run down Period 1 to Intermission
  const runDownPeriod = async () => {
    await sbo.page.getByRole('button', { name: 'Official timeout' }).click();
    await expect(sbo.page.getByRole('button', { name: 'Start jam' })).toBeDisabled();
    await expect(arena.locator('.phase-line')).toContainText('Timeout');
    await sbo.page.getByRole('textbox', { name: 'Period clock' }).fill('0:00');
    await sbo.page.getByRole('button', { name: 'Set', exact: true }).click();
    await expect(fan.getByText(/^0:00$/).first()).toBeVisible();
    await sbo.page.getByRole('button', { name: 'End timeout' }).click();
  };
  await runDownPeriod();
  await expect(fan.getByText(/Intermission/)).toBeVisible();

  // 4. Period 2 starts tied 4-4 and ends at 0:00 -> Overtime & Additional Jam buttons appear
  await expect(async () => {
    const startBtn = sbo.page.getByRole('button', { name: 'Start jam' });
    if (await startBtn.isVisible() && await startBtn.isEnabled()) await startBtn.click();
    await expect(arena.getByText(/Period 2 · Jam 1 · Jam/)).toBeVisible({ timeout: 2_000 });
  }).toPass({ timeout: 35_000 });
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await runDownPeriod();

  await expect(sbo.page.getByRole('button', { name: 'Overtime' })).toBeVisible();
  await expect(sbo.page.getByRole('button', { name: 'Additional jam' })).toBeVisible();
  await wt.step('Regulation ends tied 4–4: SBO unlocks Overtime and Additional Jam controls', { sbo: sbo.page, arena });

  // 5. Enter Overtime (60s lineup, no Lead Jammer, immediate scoring on Trip 1)
  await sbo.page.getByRole('button', { name: 'Overtime' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await expect(async () => {
    const startBtn = sbo.page.getByRole('button', { name: 'Start jam' });
    if (await startBtn.isVisible() && await startBtn.isEnabled()) await startBtn.click();
    await expect(arena.locator('.phase-line')).toHaveText(/Period 2 · Jam 2 · Jam/, { timeout: 2_000 });
  }).toPass({ timeout: 75_000 });

  await expect(sk.page.locator('.phase-line')).toHaveText(/Period 2 · Jam 2 · Jam/);
  await expect(homeCard.getByText(/Trip 1: 0 pts/)).toBeVisible();
  await homeCard.getByRole('button', { name: '4', exact: true }).click();
  await expect(arena.getByTestId('score-home')).toHaveText('8');
  await expect(arena.getByTestId('score-away')).toHaveText('4');
  await wt.step('Overtime Jam: Home scores 4 immediately on Trip 1 to break the tie (8–4)', {
    sk: sk.page, arena, phone: fan,
  });

  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(fan.getByText(/Final/).first()).toBeVisible();
  await wt.step('Overtime ends with Home winning 8–4', { sbo: sbo.page, arena, phone: fan });

  wt.write();
  const failing = wt.findings.filter((f) => f.severity === 'high' || f.severity === 'medium');
  expect(failing, `QA findings:\n${JSON.stringify(failing, null, 2)}`).toEqual([]);
});
