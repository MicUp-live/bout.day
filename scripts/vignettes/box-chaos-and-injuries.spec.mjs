import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { fileURLToPath } from 'node:url';
import { Walkthrough } from './walkthrough.mjs';
import { setupBout, VIEWPORTS } from './lib/bout-fixture.mjs';

const out = process.env.JAMLINE_WALKTHROUGH_DIR || fileURLToPath(new URL('../../web/test-results/help/', import.meta.url));

test('jammer swap, 3rd blocker queue, box pause and substitution, injury sit-3, and expulsion', async ({ browser }) => {
  const wt = new Walkthrough(out);
  wt.chapter('box-chaos-and-injuries', {
    title: 'Penalty Box Chaos, Injuries & Expulsions',
    shortTitle: 'Box Chaos & Injuries',
    summary: 'WFTDA 3rd-blocker Queue, Jammer Swap shortening/release, Penalty Box Pause & Substitution between jams, PLT 3-jam Injury Sit-Out, and HNSO Expulsion.',
  });

  const { hnso, code, claim, device } = await setupBout(browser, { title: 'Box Chaos & Injuries' , homeColor: '#ec4899', awayColor: '#15803d' });
  const arena = (await device(VIEWPORTS.wide, `/b/${code}?mode=arena`)).page;
  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const plt1 = await claim(VIEWPORTS.phone, 'plt1', 'Taylor');
  const plt2 = await claim(VIEWPORTS.phone, 'plt2', 'Jordan');
  const pbt = await claim(VIEWPORTS.tablet, 'pbt', 'Bo');

  // 0. Pre-bout roster edit: HNSO adds late-arriving skater #99 to Home before Jam 1
  await hnso.getByRole('button', { name: 'Edit rosters' }).click();
  const rosterDlg = hnso.getByRole('dialog', { name: 'edit bout rosters' });
  await expect(rosterDlg).toBeVisible();
  const curRoster = await rosterDlg.getByLabel(/Roster/).inputValue();
  await rosterDlg.getByLabel(/Roster/).fill(`${curRoster}\n99 Late Arrival`);
  await rosterDlg.getByRole('button', { name: 'Save roster' }).click();
  await expect(rosterDlg).toBeHidden();
  await expect(async () => {
    await plt1.page.reload();
    await expect(plt1.page.locator('.nso-grid.skaters').getByRole('button', { name: /^99\b/ })).toBeVisible({ timeout: 2_000 });
  }).toPass({ timeout: 10_000 });

  // 1. Declare Jam 1 lineups on PLT1 & PLT2 via tap -> [Blocker | Pivot | Jammer] popover
  const assignPos = async (page, num, pos) => {
    await page.locator('.plt-skater-btn').filter({ has: page.locator('strong', { hasText: new RegExp(`^${num}$`) }) }).click();
    await page.locator('.plt-popover').getByRole('button', { name: pos, exact: true }).click();
  };
  const pltBoth = await claim(VIEWPORTS.phone, 'plt', 'Casey');
  await assignPos(pltBoth.page, '3', 'Jammer');
  await assignPos(pltBoth.page, '7', 'Blocker');
  // Open the [Jammer | Blocker | Pivot] popover on #12 so it is showcased in the Help Center walkthrough
  await pltBoth.page.locator('.plt-skater-btn').filter({ has: pltBoth.page.locator('strong', { hasText: /^12$/ }) }).click();
  await expect(pltBoth.page.locator('.plt-popover')).toBeVisible();
  await wt.step('Solo Both-Teams Lineup Tracker (plt) with [Jammer | Blocker | Pivot] tap/hold-slide picker', {
    'plt-both-phone': pltBoth.page,
  });
  await pltBoth.page.locator('.plt-popover').getByRole('button', { name: 'Blocker', exact: true }).click();
  await pltBoth.context.close();

  for (const plt of [plt1, plt2]) {
    await assignPos(plt.page, '3', 'Jammer');
    for (const num of ['7', '12', '21']) {
      await assignPos(plt.page, num, 'Blocker');
    }
    await plt.page.getByRole('button', { name: /Save .*lineup|Save lineup/ }).click();
  }

  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(arena.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();

  // 2. 3rd Blocker In Queue (WFTDA 4.4.1) + Box Timer Pause/Resume
  const homeBox = pbt.page.locator('.box-card').first();
  for (const num of ['7', '12', '21']) {
    await pbt.page.locator('.nso-grid.skaters').getByRole('button', { name: new RegExp(`^${num}$`) }).click();
  }
  await expect(homeBox.locator('.box-trip')).toHaveCount(3);
  await expect(homeBox.getByText('Queued', { exact: true })).toBeVisible();

  const trip7 = homeBox.locator('.box-trip').filter({ hasText: '#7' });
  await trip7.getByRole('button', { name: 'Pause' }).click();
  await expect(trip7.getByRole('button', { name: 'Resume' })).toBeVisible();
  await trip7.getByRole('button', { name: 'Resume' }).click();
  await expect(trip7.getByRole('button', { name: 'Pause' })).toBeVisible();
  await wt.step('3rd Home blocker (#21) enters Queue while #7 and #12 occupy the two blocker seats', {
    pbt: pbt.page, arena,
  });

  // 3. Jammer Swap (WFTDA 4.4.2): Home Jammer #3 sits, then Away Jammer #3 sits -> Home #3 is immediately released
  await pbt.page.locator('.nso-grid.skaters').getByRole('button', { name: /^3$/ }).click();
  await expect(homeBox.locator('.box-trip').filter({ hasText: '#3' })).toBeVisible();
  await pbt.page.waitForTimeout(1200);
  await pbt.page.getByRole('radio', { name: 'Track Titans' }).click();
  await pbt.page.locator('.nso-grid.skaters').getByRole('button', { name: /^3$/ }).click();
  await expect(homeBox.locator('.box-trip').filter({ hasText: '#3' })).toHaveCount(0);
  const awayBox = pbt.page.locator('.box-card').nth(1);
  await expect(awayBox.locator('.box-trip').filter({ hasText: '#3' })).toBeVisible();
  await wt.step('Jammer Swap: Away Jammer #3 sits and Home Jammer #3 is immediately released', {
    pbt: pbt.page, arena,
  });

  // 4. PLT Injury (Sit 3): stops the jam and disables injured skater #45 on PLT1
  await plt1.page.getByRole('button', { name: 'Injury (Sit 3)' }).click();
  const injDialog = plt1.page.getByRole('dialog', { name: 'record skater injury' });
  await expect(injDialog).toBeVisible();
  await injDialog.getByLabel('Injured skater').selectOption({ label: '#45 Rocket 45' });
  await injDialog.getByRole('button', { name: 'Record injury' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await expect(plt1.page.locator('.nso-grid.skaters').getByRole('button', { name: /^45\b/ })).toBeDisabled();
  await wt.step('PLT Injury (Sit 3) stops the jam and disables #45 for the next 3 jams', {
    plt1: plt1.page, arena,
  });

  // 5. Penalty Box Substitution between jams: substitute #33 in for Home #7
  await expect(trip7.getByRole('button', { name: 'Sub' })).toBeEnabled();
  await trip7.getByRole('button', { name: 'Sub' }).click();
  const subDialog = pbt.page.getByRole('dialog', { name: 'substitute box skater' });
  await expect(subDialog).toBeVisible();
  await subDialog.getByLabel('Substitute skater').selectOption({ label: '#33 Rocket 33' });
  await subDialog.getByRole('button', { name: 'Substitute' }).click();
  await expect(homeBox.getByText('#7 (sub #33)')).toBeVisible();
  await wt.step('Penalty Box Substitution between jams: #33 takes over #7’s remaining box time', {
    pbt: pbt.page,
  });

  // 6. HNSO Expulsion: Remove Home #58 from play -> disabled on PLT1
  await hnso.getByRole('button', { name: 'Remove skater' }).click();
  const remDialog = hnso.getByRole('dialog', { name: 'remove skater from play' });
  await expect(remDialog).toBeVisible();
  await remDialog.getByLabel('Skater').selectOption({ label: '#58 Rocket 58' });
  await remDialog.getByLabel('Reason').selectOption('expulsion');
  await remDialog.getByRole('button', { name: 'Remove skater' }).click();
  await expect(plt1.page.locator('.nso-grid.skaters').getByRole('button', { name: /^58\b/ })).toBeDisabled();
  await wt.step('HNSO Expulsion removes #58 from play and locks them out of PLT lineups', {
    hnso, plt1: plt1.page,
  });

  wt.write();
  const failing = wt.findings.filter((f) => f.severity === 'high' || f.severity === 'medium');
  expect(failing, `QA findings:\n${JSON.stringify(failing, null, 2)}`).toEqual([]);
});
