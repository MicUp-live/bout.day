import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { Walkthrough } from './walkthrough.mjs';
import { assertNoQaFindings, setupBout, VIEWPORTS, WALKTHROUGH_DIR } from './lib/bout-fixture.mjs';

test('bench coach multi-device join, live box timer, J/P/B rest tracker, synced next-jam plan, auto-clear on jam start, and per-device revoke', async ({ browser }) => {
  const wt = new Walkthrough(WALKTHROUGH_DIR);
  wt.chapter('bench-coach', {
    title: 'Bench Coach & Next Jam Planner',
    shortTitle: 'Bench Coach',
    phase: 'Live Bout',
    summary: 'Multi-device read-only team bench access with live Active Penalty Box timers, J/P/B & jams-since-last rest tracking, penalty cues, and a private team-synced Next Jam planner that auto-clears on jam start.',
  });

  const { code, pin, hnso, claim, device } = await setupBout(browser, {
    title: 'Bench Coach Bout',
    homeColor: '#e94b5a',
    awayColor: '#3fa7ff',
  });

  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const plt1 = await claim(VIEWPORTS.phone, 'plt1', 'Taylor');
  const pt = await claim(VIEWPORTS.tablet, 'pt', 'Pat');
  const pbt = await claim(VIEWPORTS.tablet, 'pbt', 'Bo');

  // 1. Two Home coaches join via /b/:code/coach/join and are approved by HNSO.
  const joinCoach = async (viewport, name) => {
    const dev = await device(viewport, `/b/${code}/coach/join?pin=${pin}`);
    await dev.page.getByLabel('Team Bench').selectOption('coach1');
    await dev.page.getByLabel('Your name').fill(name);
    await dev.page.getByRole('button', { name: 'Request bench access' }).click();
    await expect(dev.page.getByRole('status')).toContainText('Waiting for the Head NSO');
    const row = hnso.getByRole('listitem').filter({ hasText: name });
    await expect(row).toBeVisible();
    await row.getByRole('button', { name: 'Approve' }).click();
    await dev.page.waitForURL(new RegExp(`/b/${code}/coach/coach1$`));
    await expect(dev.page.getByRole('heading', { name: /Rink Rockets Bench/ })).toBeVisible();
    return dev;
  };

  const coach1A = await joinCoach(VIEWPORTS.tablet, 'Morgan');
  const coach1B = await joinCoach(VIEWPORTS.phone, 'Casey');

  const benchSection = hnso.locator('.bench-coaches');
  await expect(benchSection).toContainText('Morgan');
  await expect(benchSection).toContainText('Casey');

  // 2. Declare Jam 1 Home lineup (#3 Jammer, #7 Pivot, #12/#21/#33 Blockers), start Jam 1, log penalty + seat #12 in box.
  const tapSkater = (page, num) =>
    page.locator('.plt-skater-btn').filter({ has: page.locator('strong', { hasText: new RegExp(`^${num}$`) }) }).click();
  await tapSkater(plt1.page, '3');
  await tapSkater(plt1.page, '7');
  for (const num of ['12', '21', '33']) {
    await tapSkater(plt1.page, num);
  }
  await plt1.page.getByRole('button', { name: /Save .*lineup|Save lineup/ }).click();

  await sbo.page.getByRole('button', { name: 'Start jam' }).click();

  await pt.page.locator('.pt-team-card.home').getByRole('button', { name: /^12\b/ }).click();
  await pt.page.getByRole('button', { name: /^B Back block$/ }).click();
  await pbt.page.locator('.box-card.home .nso-grid.skaters').getByRole('button', { name: /^12\b/ }).click();

  // Verify live inline Penalty Box timer + highlight + J/P/B + On/— rest tracker on Coach 1A.
  await expect(coach1A.page.locator('tr[data-skater-num="12"]')).toHaveAttribute('data-in-box', 'true');
  await expect(coach1A.page.getByTestId('box-12')).toContainText('Seated');
  await expect(coach1A.page.getByTestId('box-12')).toContainText(/0:\d\d/);
  await expect(coach1A.page.getByTestId('rest-3')).toHaveText('On');
  await expect(coach1A.page.getByTestId('rest-45')).toHaveText('—');
  await expect(coach1A.page.getByTestId('pen-12')).toHaveText('1');

  // 3. Coach 1A taps skaters directly in the Roster Tracker to highlight Next Jam (P1 · J2) —
  // Jammer #45 -> auto-advances to Pivot #58 -> auto-advances to Blockers #12 (in box, soft warning) and #90.
  const plannerA = coach1A.page.getByTestId('coach-next-jam');
  await expect(plannerA).toContainText('P1 · J2');
  const tapCoachSkater = (page, num) => page.locator(`tr[data-skater-num="${num}"] .coach-skater-btn`).click();
  await tapCoachSkater(coach1A.page, '45');
  await expect(coach1A.page.locator('tr[data-skater-num="45"]')).toHaveAttribute('data-plan-pos', 'jammer');
  await tapCoachSkater(coach1A.page, '58');
  await expect(coach1A.page.locator('tr[data-skater-num="58"]')).toHaveAttribute('data-plan-pos', 'pivot');
  await tapCoachSkater(coach1A.page, '12');
  await expect(coach1A.page.locator('tr[data-skater-num="12"]')).toHaveAttribute('data-plan-pos', 'blocker');
  await tapCoachSkater(coach1A.page, '90');
  await expect(coach1A.page.locator('tr[data-skater-num="90"]')).toHaveAttribute('data-plan-pos', 'blocker');
  await expect(plannerA.getByRole('status').first()).toContainText('#12 Rocket 12 is currently in the penalty box');

  // Coach 1B automatically receives the synced Next Jam highlights via the 2.5s poll.
  const plannerB = coach1B.page.getByTestId('coach-next-jam');
  await expect(coach1B.page.locator('tr[data-skater-num="45"]')).toHaveAttribute('data-plan-pos', 'jammer', { timeout: 8000 });
  await expect(coach1B.page.locator('tr[data-skater-num="58"]')).toHaveAttribute('data-plan-pos', 'pivot');
  await expect(coach1B.page.locator('tr[data-skater-num="12"]')).toHaveAttribute('data-plan-pos', 'blocker');
  await expect(plannerB.getByRole('status').first()).toContainText('#12 Rocket 12 is currently in the penalty box');

  await wt.step(
    'Plan Next Jam with 1-tap roster highlights, inline Penalty Box timer, and soft warnings',
    { 'coach-bench': coach1A.page, hnso },
    {
      summary: 'Select Jammer, Pivot, or Blocker in the position bar and tap skater rows to highlight your Next Jam lineup (gold J, cyan P, green B); the brush auto-advances Jammer → Pivot → Blocker and syncs across every approved coach on your team. Skaters serving a penalty show their live 30-second countdown inline on their row, and picking a boxed, 5–6 penalty, or ineligible skater surfaces a soft inline warning.',
      roles: ['bench-coach', 'hnso'],
    },
  );

  // Test 1-tap sort toggles (Rest and Penalties).
  await coach1A.page.getByRole('button', { name: 'Rest', exact: true }).click();
  await expect(coach1A.page.locator('tbody tr').first()).toHaveAttribute('data-skater-num', '45');
  await coach1A.page.getByRole('button', { name: 'Penalties', exact: true }).click();
  await expect(coach1A.page.locator('tbody tr').first()).toHaveAttribute('data-skater-num', '12');

  // 4. SBO ends Jam 1 and starts Jam 2 -> Next Jam highlights auto-clear and advance to P1 · J3.
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(plannerA).toContainText('P1 · J3', { timeout: 8000 });
  await expect(coach1A.page.locator('tr[data-plan-pos]')).toHaveCount(0);
  await expect(plannerB).toContainText('P1 · J3', { timeout: 8000 });
  await expect(coach1B.page.locator('tr[data-plan-pos]')).toHaveCount(0);

  // After Jam 2 starts without Jam 2 lineup, Jam 1 skaters (#3) show 1 jam since last.
  await expect(coach1A.page.getByTestId('rest-3')).toHaveText('1');

  await wt.step(
    'Next Jam highlights auto-clear when the jam starts and rest counts advance',
    { 'coach-cleared': coach1A.page },
    {
      summary: 'The moment SBO starts the planned jam, the previous Next Jam highlights clear automatically across all team devices, the header advances to the next upcoming jam (P1 · J3), and skater rest counts update so coaches can immediately plan the following jam.',
      roles: ['bench-coach'],
    },
  );

  // 5. HNSO revokes Casey (Coach 1B) via confirmation dialog; Morgan (Coach 1A) stays connected.
  const caseyRow = benchSection.getByRole('listitem').filter({ hasText: 'Casey' });
  await caseyRow.getByRole('button', { name: 'Revoke' }).click();
  const revokeDialog = hnso.getByRole('dialog', { name: 'Revoke bench coach?' });
  await expect(revokeDialog).toBeVisible();
  await revokeDialog.getByRole('button', { name: 'Revoke' }).click();
  await expect(benchSection).not.toContainText('Casey');
  await expect(benchSection).toContainText('Morgan');

  // Coach 1B sees revoked state on next poll; Coach 1A stays live.
  await expect(coach1B.page.getByRole('status')).toContainText('revoked', { timeout: 8000 });
  await expect(coach1A.page.getByRole('heading', { name: /Rink Rockets Bench/ })).toBeVisible();

  wt.write();
  assertNoQaFindings(wt);
});
