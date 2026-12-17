import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { Walkthrough } from './walkthrough.mjs';
import { assertNoQaFindings, setupChapterBout, VIEWPORTS, WALKTHROUGH_DIR } from './lib/bout-fixture.mjs';

test('3-tab penalty tracker, quick undo, 7-penalty foul-out, lineup picker, injury sit-3, penalty audit, and expulsion', async ({ browser }) => {
  const wt = new Walkthrough(WALKTHROUGH_DIR);
  const { hnso, claim, arena, fan, sbo } = await setupChapterBout(
    browser,
    wt,
    'penalties-and-lineups',
    {
      title: 'Penalties, Lineups & Injuries',
      shortTitle: 'Penalties & Lineups',
      phase: 'Live Bout',
      summary: 'Zero-scroll 3-tab Penalty Trackers with quick Undo, 7-penalty Foul-Out, solo & split Lineup Trackers, Injury (Sit 3), HNSO Penalty Edit, and Expulsion.',
    },
    {
      title: 'Penalties & Lineups',
      homeColor: '#facc15',
      awayColor: '#4c1d95',
    },
  );
  const pt = await claim(VIEWPORTS.tablet, 'pt', 'Pat');
  const pt1 = await claim(VIEWPORTS.phone, 'pt1', 'Morgan');
  const pt2 = await claim(VIEWPORTS.phone, 'pt2', 'Devon');
  const plt = await claim(VIEWPORTS.phone, 'plt', 'Casey');
  const plt1 = await claim(VIEWPORTS.phone, 'plt1', 'Taylor');
  const plt2 = await claim(VIEWPORTS.phone, 'plt2', 'Jordan');

  // 1. Solo Both-Teams Lineup Tracker (plt) with 1-tap Position Brush (auto-advances Jammer -> Pivot -> Blocker per team)
  const tapSkater = (root, num) =>
    root.locator('.plt-skater-btn').filter({ hasText: new RegExp(`^${num}\\b`) }).click();
  // Starts in Jammer mode -> tap #3 (auto-advances to Pivot) -> tap #21 (auto-advances to Blocker) -> tap #7 & #12
  const pltHome = plt.page.locator('.plt-team-card.home');
  const pltAway = plt.page.locator('.plt-team-card.away');
  const pltTabs = plt.page.getByRole('tablist', { name: 'lineup team' });
  const pltHomeTab = pltTabs.getByRole('tab').first();
  const pltAwayTab = pltTabs.getByRole('tab').nth(1);
  await pltHomeTab.press('ArrowRight');
  await expect(pltAwayTab).toBeFocused();
  await expect(pltAway).toHaveAttribute('role', 'tabpanel');
  await expect(pltAway).toHaveAttribute('id', await pltAwayTab.getAttribute('aria-controls'));
  await expect(pltAway).toHaveAttribute('aria-labelledby', await pltAwayTab.getAttribute('id'));
  await expect(pltHome).toBeHidden();
  await pltAwayTab.press('ArrowLeft');
  await expect(pltHomeTab).toBeFocused();
  await expect(pltHome.getByRole('radio', { name: /Jammer/ })).toHaveAttribute('aria-checked', 'true');
  await tapSkater(pltHome, '3');
  await expect(pltHome.getByRole('radio', { name: /Pivot/ })).toHaveAttribute('aria-checked', 'true');
  await tapSkater(pltHome, '21');
  await expect(pltHome.getByRole('radio', { name: /Blocker/ })).toHaveAttribute('aria-checked', 'true');
  await tapSkater(pltHome, '7');
  await tapSkater(pltHome, '12');
  await wt.step(
    'Lineup Tracker 1-tap position selector (solo both-teams & split Home/Away)',
    { 'plt-both': plt.page, 'plt1-home': plt1.page },
    {
      summary: 'Assign a full 5-skater lineup in 5 taps: the position bar starts on Jammer, automatically advances to Pivot after you tap the Jammer, and then stays on Blocker for the rest of the pack (tap Blocker directly if skating no Pivot, or tap any assigned skater again to clear them).',
      roles: ['lineup-tracker'],
    },
  );
  // Resize solo plt to tall portrait (stacked) and tablet (side-by-side) to showcase both dedicated-team layouts
  await plt.page.setViewportSize(VIEWPORTS.tallPortrait);
  await expect(pltHome).toBeVisible();
  await expect(pltAway).toBeVisible();
  await expect(plt.page.getByRole('tabpanel')).toHaveCount(0);
  await tapSkater(pltAway, '3');
  await wt.step(
    'Lineup Tracker (Both Teams) on tall portrait: dedicated stacked team panels',
    { 'plt-both-tall-portrait': plt.page },
    {
      summary: 'On tall portrait displays (height >= 960px), Both-Teams Lineup Tracker stacks dedicated Home and Away panels vertically without tabs.',
      roles: ['lineup-tracker'],
    },
  );
  await plt.page.setViewportSize(VIEWPORTS.tablet);
  await expect(pltHome).toBeVisible();
  await expect(pltAway).toBeVisible();
  await wt.step(
    'Lineup Tracker (Both Teams) on tablet: dedicated side-by-side team panels',
    { 'plt-both-tablet': plt.page },
    {
      summary: 'When screen width allows (>= 640px), Both-Teams Lineup Tracker expands into side-by-side Home and Away panels—each team advances its own Jammer → Pivot → Blocker selection independently.',
      roles: ['lineup-tracker'],
    },
  );
  await plt.context.close();

  for (const tracker of [plt1, plt2]) {
    await tapSkater(tracker.page, '3'); // Jammer -> auto-advances to Pivot
    await tracker.page.getByRole('radio', { name: /Blocker/ }).click();
    for (const num of ['7', '12', '21']) {
      await tapSkater(tracker.page, num);
    }
    await tracker.page.getByRole('button', { name: /Save .*lineup|Save lineup/ }).click();
  }

  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(arena.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();

  // 2. 3-tab Penalty Tracker (By Team shows side-by-side cards on tablet and stacked cards on phone)
  await wt.step(
    'Penalty Tracker (Both Teams): By Team side-by-side panels on tablet',
    { 'pt-by-team': pt.page },
    {
      summary: 'On tablets and laptops, By Team opens straight into side-by-side Home and Away rosters (2 taps per penalty). By Number and By Penalty remain one tap away.',
      roles: ['penalty-tracker'],
    },
  );
  await pt.page.setViewportSize(VIEWPORTS.phone);
  await expect(pt.page.locator('.pt-team-card.home')).toBeVisible();
  await expect(pt.page.locator('.pt-team-card.away')).toBeVisible();
  await wt.step(
    'Penalty Tracker (Both Teams) on phone: dedicated stacked team panels',
    { 'pt-by-team-phone': pt.page },
    {
      summary: 'On narrow phones, By Team stacks dedicated Home and Away roster cards vertically so officials still log penalties in 2 taps without an extra team-selection step.',
      roles: ['penalty-tracker'],
    },
  );
  await pt.page.setViewportSize(VIEWPORTS.tablet);
  await pt.page.locator('.pt-team-card.away').getByRole('button', { name: /^7/ }).click();
  await wt.step(
    'Penalty Tracker: 16-code WFTDA penalty grid after selecting #7',
    { 'pt-codes': pt.page },
    {
      summary: 'Large thumb-friendly code buttons prevent mis-taps during fast jams and map directly to StatsBook penalty columns.',
      roles: ['penalty-tracker'],
    },
  );
  await pt.page.getByRole('button', { name: /^B Back block$/ }).click();
  await expect(pt.page.getByText(/Track Titans #7 B/)).toBeVisible();

  // Log an explicit '?' (Unknown) penalty on Away #33 -> appears in persistent Needs code strip -> resolve in 1 tap
  await pt.page.locator('.pt-team-card.away').getByRole('button', { name: /^33\b/ }).click();
  await pt.page.getByRole('button', { name: '? Unknown' }).click();
  const pendingRegion = pt.page.getByRole('region', { name: 'penalties needing code' });
  await expect(pendingRegion).toBeVisible();
  await expect(pendingRegion).toContainText('#33');
  await wt.step(
    'Penalty Tracker: explicit ? (Unknown) code with persistent Needs code resolver',
    { 'pt-unknown-pending': pt.page },
    {
      summary: 'When a tracker catches Team + Number but misses the signal, tapping ? Unknown logs the penalty immediately (alerting PBT and foul-out counts) and pins it in a Needs code strip for 1-tap resolution later—no HNSO escalation needed.',
      roles: ['penalty-tracker'],
    },
  );
  await pendingRegion.getByRole('button', { name: /#33/ }).click();
  await expect(pt.page.getByText(/Resolving Track Titans #33/)).toBeVisible();
  await pt.page.getByRole('button', { name: /^D Direction$/ }).click();
  await expect(pt.page.getByText(/Resolved: Track Titans #33 D/)).toBeVisible();
  await expect(pendingRegion).toBeHidden();

  await pt.page.getByRole('tab', { name: 'By Team' }).focus();
  await pt.page.keyboard.press('ArrowRight');
  await expect(pt.page.getByRole('tab', { name: 'By Number' })).toHaveAttribute('aria-selected', 'true');
  const ptByNumber = pt.page;
  await wt.step(
    'Penalty Tracker alternate entry: By Number tab',
    { 'pt-by-number': ptByNumber },
    {
      summary: 'When a referee calls a skater number first, By Number lets the tracker enter # → Team → Code without backing out.',
      roles: ['penalty-tracker'],
    },
  );
  await pt.page.keyboard.press('ArrowRight');
  const byPenalty = pt.page.getByRole('tab', { name: 'By Penalty' });
  const ptPanel = pt.page.getByRole('tabpanel', { name: 'By Penalty' });
  await expect(byPenalty).toHaveAttribute('aria-selected', 'true');
  await expect(byPenalty).toBeFocused();
  await expect(ptPanel).toHaveAttribute('id', await byPenalty.getAttribute('aria-controls'));
  await wt.step(
    'Penalty Tracker alternate entry: By Penalty tab',
    { 'pt-by-penalty': pt.page },
    {
      summary: 'When a referee signals the foul first, By Penalty lets the tracker tap the code immediately and attach the skater afterward.',
      roles: ['penalty-tracker'],
    },
  );

  await pt2.page.getByRole('button', { name: /^21/ }).click();
  await pt2.page.getByRole('button', { name: /^F Forearm$/ }).click();
  await expect(pt2.page.getByText(/Track Titans #21 F/)).toBeVisible();
  await pt2.page.getByRole('button', { name: 'Edit', exact: true }).click();
  const quickEdit = pt2.page.getByRole('dialog', { name: 'edit recent penalty' });
  await expect(quickEdit.getByLabel('Jam')).toHaveValue('1');
  await wt.step(
    'Correct the period or jam on a late penalty',
    { 'pt-quick-edit': pt2.page },
    {
      summary: 'Check the period and jam captured on the first tap. Use Edit within 20 seconds after confirmation to correct the latest call.',
      roles: ['penalty-tracker'],
    },
  );
  await quickEdit.getByRole('button', { name: 'Cancel' }).click();
  await pt2.page.getByRole('button', { name: 'Undo' }).click();
  await expect(pt2.page.getByText(/Undone: Track Titans #21 F/)).toBeVisible();

  const homeCodes = ['B Back block', 'X Cut', 'M Multiplayer', 'F Forearm', 'L Low block', 'A High block', 'C Illegal contact'];
  for (const label of homeCodes) {
    await pt1.page.locator('.pt-numbers button').filter({ has: pt1.page.locator('strong', { hasText: /^3$/ }) }).click();
    await pt1.page.getByRole('button', { name: new RegExp(`^${label}$`) }).click();
  }
  await expect(pt1.page.getByText(/Rink Rockets #3 C/)).toBeVisible();
  const warning = plt1.page.locator('.eligibility-warning[role="alert"]');
  await expect(warning).toContainText('#3: Foul-out limit reached (7)');
  await wt.step(
    '7-penalty Foul-Out flags Home #3 on Lineup Tracker',
    { 'pt1-foulout': pt1.page, 'plt1-ineligible': plt1.page },
    {
      summary: 'Use quick Undo within 20 seconds for a misclick. Review the foul-out warning and record the lineup as directed by officials.',
      roles: ['penalty-tracker', 'lineup-tracker'],
    },
  );

  // 4. HNSO All Penalties Audit & Edit (#7 B -> #12 X Cut) reflected live in Fan Penalties modal
  await hnso.getByRole('button', { name: /All Penalties/ }).click();
  const awayRow = hnso.locator('.penalty-audit-row').filter({ hasText: '#7' }).filter({ hasText: 'Track Titans' }).first();
  await expect(awayRow).toBeVisible();
  await awayRow.getByRole('button', { name: 'Edit' }).click();
  const editDlg = hnso.getByRole('dialog', { name: 'edit penalty' });
  await expect(editDlg).toBeVisible();
  await editDlg.getByLabel('Skater').selectOption({ label: '#12 Titan 12' });
  await editDlg.getByLabel('Penalty code').selectOption('X');
  await wt.step(
    'HNSO All Penalties audit & inline edit (#7 B → #12 X Cut)',
    { 'hnso-edit-penalty': hnso },
    {
      summary: 'Head NSOs can audit every called penalty and reassign a misheard skater number or code without stopping play.',
      roles: ['hnso', 'penalty-tracker'],
    },
  );
  await editDlg.getByRole('button', { name: 'Save' }).click();
  await expect(hnso.locator('.penalty-audit-row').filter({ hasText: '#12' })).toBeVisible();
  await expect(hnso.getByRole('region', { name: 'Penalty history' }).getByText(/away #7 B .* → away #12 X/)).toBeVisible();

  await fan.getByRole('button', { name: /Penalties/ }).click();
  await expect(fan.getByRole('dialog')).toContainText('#12×1');
  await wt.step(
    'Edited penalty (#12) reflected live in Fan Penalties modal',
    { 'hnso-penalties-updated': hnso, 'fan-penalties-updated': fan },
    {
      summary: 'Penalty corrections propagate immediately to connected officials, the Fan Penalties modal, and the post-bout StatsBook.',
      roles: ['hnso', 'displays'],
    },
  );
  await fan.getByRole('button', { name: 'Close' }).click();
  await hnso.getByRole('button', { name: '← Crew' }).click();
  await hnso.getByRole('button', { name: 'Activity / Audit Log' }).click();
  await hnso.getByLabel('Domain').selectOption('penalty');
  await hnso.getByLabel('Exceptions only').check();
  await hnso.getByRole('button', { name: 'Apply filters' }).click();
  await expect(hnso.getByRole('listitem').filter({ hasText: /away #7 B .* → away #12 X/ })).toContainText('edit penalty');
  await wt.step('Review penalty exceptions by actor and jam', { hnso }, {
    summary: 'Open Activity / Audit Log. Filter by domain, actor, period or jam. Select Exceptions only to review overrides and corrections.',
    roles: ['hnso'],
  });
  await hnso.getByRole('button', { name: '← Crew' }).click();

  await plt1.page.getByRole('button', { name: 'Injury (Sit 3)' }).click();
  const injDialog = plt1.page.getByRole('dialog', { name: 'record skater injury' });
  await expect(injDialog).toBeVisible();
  await injDialog.getByLabel('Injured skater').selectOption({ label: '#45 Rocket 45' });
  await injDialog.getByRole('button', { name: 'Record injury' }).click();
  await expect(sbo.page.getByText(/Injury reported/)).toBeVisible();
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await expect(plt1.page.getByRole('heading', { name: 'Lineup · P1 J2' })).toBeVisible();
  await plt1.page.getByRole('radio', { name: /Blocker/ }).click();
  await expect(plt1.page.getByRole('button', { name: /^45\b.*Flagged/ })).toBeEnabled();
  await tapSkater(plt1.page, '45');
  await expect(plt1.page.getByText(/No jammer\./)).toBeVisible();
  await expect(warning).toContainText('#45: Marked ineligible');
  await plt1.page.getByRole('button', { name: 'Save lineup anyway (1/5)' }).click();
  await expect(plt1.page.getByRole('button', { name: 'Saved lineup (1/5)' })).toBeVisible();
  await wt.step(
    'PLT flags #45 for 3 jams; SBO ends the jam',
    { plt1: plt1.page, arena },
    {
      summary: 'Report the injury without stopping play. End the jam from SBO/JT on the whistle. Check sit-out warnings and confirm missing jammers or extra skaters before saving anyway.',
      roles: ['lineup-tracker', 'sbo-jt'],
    },
  );

  await hnso.getByRole('button', { name: 'Remove skater' }).click();
  const remDialog = hnso.getByRole('dialog', { name: 'remove skater from play' });
  await expect(remDialog).toBeVisible();
  await remDialog.getByLabel('Skater').selectOption({ label: '#58 Rocket 58' });
  await remDialog.getByLabel('Reason').selectOption('expulsion');
  await remDialog.getByRole('button', { name: 'Remove skater' }).click();
  await expect(plt1.page.getByRole('button', { name: /^58\b.*Flagged/ })).toBeEnabled();
  await wt.step(
    'HNSO Expulsion removes #58 from play and flags them on PLT',
    { hnso, plt1: plt1.page },
    {
      summary: 'Check the PLT eligibility flag. To correct a mistaken expulsion or safety removal, reopen Remove skater, select the skater and choose Restore to play.',
      roles: ['hnso', 'lineup-tracker'],
    },
  );

  await hnso.getByRole('button', { name: 'Remove skater' }).click();
  await remDialog.getByLabel('Skater').selectOption({ label: '#58 Rocket 58' });
  await remDialog.getByRole('button', { name: /Restore to play/ }).click();
  await expect(plt1.page.getByRole('button', { name: /^58\b.*Flagged/ })).toHaveCount(0);
  await expect(plt1.page.getByRole('heading', { name: 'Lineup · P1 J2' })).toBeVisible();
  await plt1.page.getByRole('button', { name: 'P1 J1 (prev)' }).click();
  await expect(plt1.page.getByRole('heading', { name: 'Lineup · P1 J1' })).toBeVisible();
  await expect(plt1.page.getByRole('button', { name: /Saved lineup \(4\/5\)/ })).toBeVisible();
  await expect(plt1.page.locator('.plt-skater-btn').filter({ hasText: /^7\b/ })).toHaveAttribute('aria-pressed', 'true');
  await plt1.page.getByRole('radio', { name: /Blocker/ }).click();
  await tapSkater(plt1.page, '33');
  await tapSkater(plt1.page, '90');
  await plt1.page.getByRole('button', { name: 'Save lineup anyway (6/5)' }).click();
  await expect(plt1.page.getByRole('button', { name: 'Saved lineup (6/5)' })).toBeVisible();
  await tapSkater(plt1.page, '90');
  await plt1.page.getByRole('button', { name: 'Save lineup anyway (5/5)' }).click();
  await expect(plt1.page.getByRole('button', { name: /Saved lineup \(5\/5\)/ })).toBeVisible();

  await plt1.page.reload();
  await plt1.page.getByRole('button', { name: 'P1 J1 (prev)' }).click();
  await expect(plt1.page.getByRole('button', { name: /Saved lineup \(5\/5\)/ })).toBeVisible();
  await expect(plt1.page.locator('.plt-skater-btn').filter({ hasText: /^33\b/ })).toHaveAttribute('aria-pressed', 'true');

  await plt1.page.getByRole('button', { name: 'P1 J2', exact: true }).click();
  await expect(warning).toContainText('#45: Marked ineligible');
  await plt1.page.getByRole('button', { name: 'Copy prev jam' }).click();
  for (const num of ['3', '7', '12', '21', '33']) {
    await expect(plt1.page.locator('.plt-skater-btn').filter({ hasText: new RegExp(`^${num}\\b`) })).toHaveAttribute('aria-pressed', 'true');
  }
  await expect(warning).toContainText('#3: Foul-out limit reached (7)');
  await expect(warning).not.toContainText('#45');
  await wt.step(
    'Check flagged skaters before saving a copied lineup',
    { 'plt1-lineup-warning': plt1.page },
    {
      summary: 'Review the flagged numbers after Copy prev jam. Tap a skater to clear the assignment or choose Save lineup anyway if officials confirm the lineup.',
      roles: ['lineup-tracker'],
    },
  );
  await plt1.page.getByRole('button', { name: 'Save lineup anyway (5/5)' }).click();
  await expect(plt1.page.getByRole('button', { name: 'Saved lineup (5/5)' })).toBeVisible();

  wt.write();
  assertNoQaFindings(wt);
});
