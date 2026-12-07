import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { fileURLToPath } from 'node:url';
import { Walkthrough } from './walkthrough.mjs';
import { setupBout, VIEWPORTS } from './lib/bout-fixture.mjs';

const out = process.env.JAMLINE_WALKTHROUGH_DIR || fileURLToPath(new URL('../../web/test-results/help/', import.meta.url));

test('HNSO safe takeover, 7-penalty foul-out, penalty box controls, and penalty edit/delete', async ({ browser }) => {
  const wt = new Walkthrough(out);
  wt.chapter('hnso-takeover-and-penalties', {
    title: 'HNSO Takeover, Penalty Editing & Foul-Out',
    shortTitle: 'HNSO Takeover & Foul-Out',
    summary: 'HNSO read-only peek and lockout takeover, multi-seat Penalty Trackers recording a 7-penalty foul-out, PBT controls, and HNSO penalty edit/delete.',
  });

  const { hnso, code, claim, device } = await setupBout(browser, { title: 'Penalties & Takeover' , homeColor: '#facc15', awayColor: '#4c1d95' });
  const fan = (await device(VIEWPORTS.phone, `/b/${code}`)).page;
  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const pt1 = await claim(VIEWPORTS.phone, 'pt1', 'Morgan');
  const pt2 = await claim(VIEWPORTS.phone, 'pt2', 'Devon');
  const plt1 = await claim(VIEWPORTS.phone, 'plt1', 'Taylor');
  const pbt = await claim(VIEWPORTS.tablet, 'pbt', 'Bo');

  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(fan.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();

  // 1. HNSO Safe Peek -> Take control -> volunteer SBO drops to Standby -> Release control
  await hnso.getByRole('button', { name: /Scoreboard Operator/ }).click();
  const takeSwitch = hnso.getByRole('switch', { name: 'Take control' });
  await expect(takeSwitch).toHaveAttribute('aria-checked', 'false');
  await takeSwitch.click();
  const takeDlg = hnso.getByRole('dialog', { name: 'confirm take control' });
  await expect(takeDlg).toBeVisible();
  await takeDlg.getByRole('button', { name: 'Take control' }).click();
  await expect(hnso.getByRole('switch', { name: 'Release control' })).toHaveAttribute('aria-checked', 'true');
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(sbo.page.getByRole('alert').filter({ hasText: 'Standby' })).toBeVisible();
  await wt.step('HNSO toggles Take control: locks out active SBO device to Standby', {
    'hnso-control-active': hnso, 'sbo-locked-out': sbo.page,
  });
  await hnso.getByRole('button', { name: '← Crew' }).click();

  // 2. Multi-seat Penalty Trackers: pt2 tests quick Undo on a misclick, then logs Away #7 B; pt1 logs 7 penalties on Home #3 -> Foul-out!
  await pt2.page.getByRole('button', { name: /^21/ }).click();
  await pt2.page.getByRole('button', { name: /^F Forearm$/ }).click();
  await expect(pt2.page.getByText(/Track Titans #21 F/)).toBeVisible();
  await pt2.page.getByRole('button', { name: 'Undo' }).click();
  await expect(pt2.page.getByText(/Undone: Track Titans #21 F/)).toBeVisible();

  await pt2.page.getByRole('button', { name: /^7/ }).click();
  await pt2.page.getByRole('button', { name: /^B Back block$/ }).click();
  await expect(pt2.page.getByText(/Track Titans #7 B/)).toBeVisible();

  const homeCodes = ['B Back block', 'X Cut', 'M Multiplayer', 'F Forearm', 'L Low block', 'A High block', 'C Illegal contact'];
  for (const label of homeCodes) {
    await pt1.page.locator('.pt-numbers button').filter({ has: pt1.page.locator('strong', { hasText: /^3$/ }) }).click();
    await pt1.page.getByRole('button', { name: new RegExp(`^${label}$`) }).click();
  }
  await expect(pt1.page.getByText(/Rink Rockets #3 C/)).toBeVisible();
  // Skater #3 is now fouled out (ineligible on Home PLT)
  await expect(plt1.page.locator('.nso-grid button').filter({ has: plt1.page.locator('strong', { hasText: /^3$/ }) })).toBeDisabled();
  await wt.step('7 penalties on Home #3 trigger foul-out ineligibility on PLT', {
    'pt1-foulout': pt1.page, 'plt1-ineligible': plt1.page,
  });

  // 3. Penalty Box Timer: seat Away #7, +1 pen, -1 pen, Stand, Release
  await pbt.page.getByRole('radio', { name: 'Track Titans' }).click();
  await pbt.page.locator('.nso-grid.skaters').getByRole('button', { name: /^7/ }).click();
  await expect(pbt.page.locator('.box-trip')).toHaveCount(1);
  await pbt.page.getByRole('button', { name: '+1 pen' }).click();
  await pbt.page.getByRole('button', { name: 'Stand', exact: true }).click();
  await wt.step('Penalty Box Timer: seated skater with +1 penalty and Stand toggle', { 'pbt-active': pbt.page });
  await pbt.page.getByRole('button', { name: 'Release' }).click();
  await expect(pbt.page.locator('.box-trip')).toHaveCount(0);

  // 4. HNSO All Penalties Audit -> Edit Away #7 B to #12 X -> verify on Fan Penalties modal
  await hnso.getByRole('button', { name: /All Penalties/ }).click();
  const awayRow = hnso.locator('.penalty-audit-row').filter({ hasText: '#7' }).filter({ hasText: 'Track Titans' }).first();
  await expect(awayRow).toBeVisible();
  await awayRow.getByRole('button', { name: 'Edit' }).click();
  const editDlg = hnso.getByRole('dialog', { name: 'edit penalty' });
  await expect(editDlg).toBeVisible();
  await editDlg.getByLabel('Skater').selectOption({ label: '#12 Titan 12' });
  await editDlg.getByLabel('Penalty code').selectOption('X');
  await wt.step('HNSO edits a called penalty (#7 B -> #12 X Cut)', { 'hnso-edit-penalty': hnso });
  await editDlg.getByRole('button', { name: 'Save' }).click();
  await expect(hnso.locator('.penalty-audit-row').filter({ hasText: '#12' })).toBeVisible();

  await fan.getByRole('button', { name: /Penalties/ }).click();
  await expect(fan.getByRole('dialog')).toContainText('#12×1');
  await wt.step('Edited penalty (#12) reflected live in Fan Penalties modal', {
    'hnso-penalties-updated': hnso, 'fan-penalties-updated': fan,
  });

  wt.write();
  const failing = wt.findings.filter((f) => f.severity === 'high' || f.severity === 'medium');
  expect(failing, `QA findings:\n${JSON.stringify(failing, null, 2)}`).toEqual([]);
});
