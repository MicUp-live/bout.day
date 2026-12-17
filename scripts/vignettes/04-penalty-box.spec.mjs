import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { Walkthrough } from './walkthrough.mjs';
import { assertNoQaFindings, setupBout, VIEWPORTS, WALKTHROUGH_DIR } from './lib/bout-fixture.mjs';

test('penalty box timing, +1 pen/stand/release, 3rd blocker queue, pause/resume, jammer swap, and box substitution', async ({ browser }) => {
  const wt = new Walkthrough(WALKTHROUGH_DIR);
  wt.chapter('penalty-box', {
    title: 'Penalty Box Operations',
    shortTitle: 'Penalty Box',
    phase: 'Live Bout',
    summary: 'Seat skaters independently of PT. Check the automatic queue, standing cues and jammer exchange against the officials’ decision.',
  });

  const { code, claim, device } = await setupBout(browser, {
    title: 'Penalty Box Operations',
    homeColor: '#ec4899',
    awayColor: '#15803d',
  });
  const arena = (await device(VIEWPORTS.wide, `/b/${code}?mode=arena`)).page;
  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const plt1 = await claim(VIEWPORTS.phone, 'plt1', 'Taylor');
  const plt2 = await claim(VIEWPORTS.phone, 'plt2', 'Jordan');
  const pt = await claim(VIEWPORTS.tablet, 'pt', 'Pat');
  const pbt = await claim(VIEWPORTS.tablet, 'pbt', 'Bo');

  // Declare Jam 1 lineups so PBT knows Jammer (#3) vs. Blockers (#7, #12, #21)
  const tapSkater = (page, num) =>
    page.locator('.plt-skater-btn').filter({ has: page.locator('strong', { hasText: new RegExp(`^${num}$`) }) }).click();
  for (const plt of [plt1, plt2]) {
    await tapSkater(plt.page, '3'); // Jammer -> auto-advances to Pivot
    await plt.page.getByRole('radio', { name: /Blocker/ }).click();
    for (const num of ['7', '12', '21']) {
      await tapSkater(plt.page, num);
    }
    await plt.page.getByRole('button', { name: /Save .*lineup|Save lineup/ }).click();
  }

  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(arena.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();

  const homeBox = pbt.page.locator('.box-card.home');
  const awayBox = pbt.page.locator('.box-card.away');

  // 1. PT logs two stacked penalties on Away #7 (B + X) -> PBT sees amber cue + read-only Called Penalties feed, seats #7, adds +1 pen, Stand, Release
  await pt.page.locator('.pt-team-card.away').getByRole('button', { name: /^7\b/ }).click();
  await pt.page.getByRole('button', { name: /^B Back block$/ }).click();
  await pt.page.locator('.pt-team-card.away').getByRole('button', { name: /^7\b/ }).click();
  await pt.page.getByRole('button', { name: /^X Cut$/ }).click();
  await expect(pbt.page.getByRole('region', { name: 'called penalties' })).toContainText('#7');
  await expect(awayBox.locator('.nso-grid.skaters button[data-called="true"]')).toContainText('B+X');

  await pbt.context.setOffline(true);
  const seat = awayBox.locator('.nso-grid.skaters').getByRole('button', { name: /^7\b/ });
  await seat.click();
  await expect(seat).toContainText('Pending');
  await wt.step(
    'Time a pending seat manually during a connection loss',
    { 'pbt-pending-seat': pbt.page },
    {
      summary: 'Tap once. Track elapsed time manually and alert the Head NSO. The timer starts on server confirmation during a jam, not at the offline tap.',
      roles: ['penalty-box'],
    },
  );
  await pbt.context.setOffline(false);
  await expect(awayBox.locator('.box-trip')).toHaveCount(1);
  await awayBox.getByRole('button', { name: '+1 pen' }).click();
  await awayBox.getByRole('button', { name: 'Stand', exact: true }).click();
  await awayBox.getByRole('button', { name: 'Resume' }).click();
  await awayBox.getByRole('button', { name: 'Switch to jammer' }).click();
  await awayBox.getByRole('button', { name: 'Switch to blocker' }).click();
  await wt.step(
    'Seated skater with live 30s countdown, stacked PT cue (B + X), +1 pen, and Stand',
    { 'pbt-active': pbt.page },
    {
      summary: 'Use +1 pen to extend service, including from Expired trips after Done. Resume an automatic standing pause or switch roles without resetting served time.',
      roles: ['penalty-box', 'penalty-tracker'],
    },
  );
  await awayBox.getByRole('button', { name: 'Release' }).click();
  await awayBox.getByRole('button', { name: 'Cancel' }).click();
  await awayBox.getByRole('button', { name: 'Release' }).click();
  await awayBox.getByRole('button', { name: 'Confirm release' }).click();
  await expect(awayBox.locator('.box-trip')).toHaveCount(0);

  // 2. 3rd Blocker In Queue (WFTDA 4.4.1) + Pause/Resume
  for (const num of ['7', '12', '21']) {
    await homeBox.locator('.nso-grid.skaters').getByRole('button', { name: new RegExp(`^${num}\\b`) }).click();
  }
  await expect(homeBox.locator('.box-trip')).toHaveCount(3);
  await expect(homeBox.getByText('Queued', { exact: true })).toBeVisible();

  const trip7 = homeBox.locator('.box-trip').filter({ hasText: '#7' });
  await trip7.getByRole('button', { name: 'Sub' }).click();
  await expect(pbt.page.getByText(/Mid-jam substitution/)).toBeVisible();
  await pbt.page.getByRole('dialog', { name: 'substitute box skater' }).getByRole('button', { name: 'Cancel' }).click();
  await trip7.getByRole('button', { name: 'Pause' }).click();
  await expect(trip7.getByRole('button', { name: 'Resume' })).toBeVisible();
  await trip7.getByRole('button', { name: 'Resume' }).click();
  await expect(trip7.getByRole('button', { name: 'Pause' })).toBeVisible();
  await wt.step(
    '3rd Blocker In Queue (WFTDA 4.4.1) and per-seat Pause/Resume',
    { pbt: pbt.page, arena },
    {
      summary: 'Check the queued third blocker. Use Force seat to start service despite the seat count or a sole-blocker warning. Pause or resume each timer separately.',
      roles: ['penalty-box'],
    },
  );

  await homeBox.getByRole('button', { name: 'Force seat' }).click();
  await expect(homeBox.getByText('Queued', { exact: true })).toHaveCount(0);

  // 3. WFTDA Jammer Swap (4.4.2): Home Jammer #3 sits, then Away Jammer #3 sits -> Home #3 released immediately
  await homeBox.locator('.nso-grid.skaters').getByRole('button', { name: /^3\b/ }).click();
  const homeJammerTrip = homeBox.locator('.box-trip').filter({ hasText: '#3' });
  await expect(homeJammerTrip).toBeVisible();
  await expect(homeJammerTrip.locator('.box-timer')).not.toHaveText('0:30');
  await awayBox.locator('.nso-grid.skaters').getByRole('button', { name: /^3\b/ }).click();
  await expect(homeJammerTrip).toHaveCount(0);
  await expect(awayBox.locator('.box-trip').filter({ hasText: '#3' })).toBeVisible();
  await wt.step(
    'WFTDA Jammer Swap: opposing Jammer sits and first Jammer is released immediately',
    { pbt: pbt.page, arena },
    {
      summary: 'When Away Jammer #3 enters the box while Home Jammer #3 is already seated, bout.day automatically releases Home #3 and shortens Away #3’s remaining time per WFTDA 4.4.2.',
      roles: ['penalty-box'],
    },
  );

  // 4. End jam -> Between-jams Penalty Box Substitution: #33 takes over #7's remaining time
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await plt1.page.getByRole('button', { name: 'Injury (Sit 3)' }).click();
  const injury = plt1.page.getByRole('dialog', { name: 'record skater injury' });
  await injury.getByLabel('Injured skater').selectOption({ label: '#33 Rocket 33' });
  await injury.getByRole('button', { name: 'Record injury' }).click();
  await expect(trip7.getByRole('button', { name: 'Sub' })).toBeEnabled();
  await trip7.getByRole('button', { name: 'Sub' }).click();
  const subDialog = pbt.page.getByRole('dialog', { name: 'substitute box skater' });
  await expect(subDialog).toBeVisible();
  const substitute = subDialog.getByLabel('Substitute skater');
  await expect(substitute.locator('option').filter({ hasText: /^#(7|12|21)\b/ })).toHaveCount(0);
  await substitute.selectOption({ label: '#33 Rocket 33 · Flagged' });
  await expect(subDialog.getByRole('alert')).toContainText('#33: Marked ineligible');
  await substitute.selectOption({ label: '#45 Rocket 45' });
  await expect(subDialog.getByRole('alert')).toHaveCount(0);
  await substitute.selectOption({ label: '#33 Rocket 33 · Flagged' });
  await wt.step(
    'Check a flagged substitute before transferring box time',
    { 'pbt-substitution-warning': pbt.page },
    {
      summary: 'Tap Sub, including mid-jam if directed. Check warnings with officials. Choose another skater or tap Substitute anyway.',
      roles: ['penalty-box'],
    },
  );
  await subDialog.getByRole('button', { name: 'Substitute anyway' }).click();
  await expect(homeBox.getByText('#7 (sub #33)')).toBeVisible();
  await wt.step(
    'Between-jams Penalty Box Substitution (#7 → sub #33)',
    { pbt: pbt.page },
    {
      summary: 'Verify that the original skater and substitute appear together on the box timer.',
      roles: ['penalty-box'],
    },
  );

  wt.write();
  assertNoQaFindings(wt);
});
