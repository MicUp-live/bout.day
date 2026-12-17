import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { Walkthrough } from './walkthrough.mjs';
import { assertNoQaFindings, setupBout, VIEWPORTS, WALKTHROUGH_DIR } from './lib/bout-fixture.mjs';

// Playwright's keyboard stops at F12, so Stream Deck keys (F13–F24) arrive as dispatched events on the focused element.
const pressDeckKey = (page, code) => page.evaluate((c) => {
  const el = document.activeElement ?? document.body;
  for (const type of ['keydown', 'keyup']) el.dispatchEvent(new KeyboardEvent(type, { code: c, key: c, bubbles: true, cancelable: true }));
}, code);

test('active eJT, SBO undo, solo/split scorekeepers, star pass, call-off, timeouts, official reviews, and remapped shortcuts', async ({ browser }) => {
  const wt = new Walkthrough(WALKTHROUGH_DIR);
  wt.chapter('clocks-and-scoring', {
    title: 'Clocks, Scoring & Timeouts',
    shortTitle: 'Clocks & Scoring',
    phase: 'Live Bout',
    summary: 'Active eJT & SBO jam control with Undo recovery, solo and split Scorekeepers, Black vs. White contrast, Star Pass/Call-Off, Team Timeouts, and Official Reviews.',
  });

  const { code, claim, device, hnso } = await setupBout(browser, {
    title: 'Clocks & Scoring',
    homeColor: '#000000',
    awayColor: '#ffffff',
  });
  const arena = (await device(VIEWPORTS.wide, `/b/${code}?mode=arena`)).page;
  const fan = (await device(VIEWPORTS.phone, `/b/${code}`)).page;
  const projector = (await device(VIEWPORTS.projector, `/b/${code}?mode=projector&light`)).page;
  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const jt = await claim(VIEWPORTS.phone, 'jt', 'Drew');
  const sk = await claim(VIEWPORTS.tablet, 'sk', 'Casey');
  const sk1 = await claim(VIEWPORTS.phone, 'sk1', 'Sam');
  const sk2 = await claim(VIEWPORTS.phone, 'sk2', 'Riley');

  const signoff = hnso.getByRole('dialog', { name: 'finalize bout' });
  await hnso.getByRole('button', { name: 'Finalize bout' }).click();
  await expect(signoff.getByText('No late or uncertain corrections.')).toBeVisible();
  await expect(signoff.locator('ol')).toHaveCount(0);
  await expect(signoff.getByRole('button', { name: 'Finalize early' })).toBeVisible();
  await signoff.getByRole('button', { name: 'Cancel' }).click();

  // 1. Active eJT starts Jam 1 from infield -> Undo -> restarts cleanly (CRG #913/#988 guard)
  await jt.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(arena.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();
  await jt.page.getByRole('button', { name: 'Undo' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Pre-game');
  await jt.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(arena.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();
  await wt.step(
    'Active eJT infield start, early-start Undo, and clean restart',
    { 'jt-active-phone': jt.page, sbo: sbo.page, arena },
    {
      summary: 'Crews that use an electronic Jam Timer can start jams from the infield phone and immediately Undo an accidental early tap without burning Jam 1.',
      roles: ['sbo-jt'],
    },
  );

  // 2. Solo Scorekeeper scores Home (Lead + 4 + Star Pass + 3 = 7) and Away (Lost + 2)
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
  await wt.step(
    'Black vs. White jerseys: Solo Scorekeeper, Arena TV, Projector, and Fan Phone',
    { 'sk-both-live': sk.page, arena, projector, phone: fan },
    {
      summary: 'High-contrast jersey framing keeps pure Black (#000) and White (#fff) teams legible across dark Arena TVs, bright Projector walls, Fan phones, and the Solo Both-Teams Scorekeeper.',
      roles: ['scorekeeper', 'displays'],
    },
  );

  // 3. Showcase split Home/Away Scorekeepers (sk1, sk2) and Solo SK on phone
  await sk.page.setViewportSize(VIEWPORTS.phone);
  const skTablist = sk.page.getByRole('tablist', { name: 'scorekeeper team' });
  await expect(skTablist).toBeVisible();
  const homeTab = skTablist.getByRole('tab').first();
  const awayTab = skTablist.getByRole('tab').nth(1);
  await homeTab.focus();
  await sk.page.keyboard.press('ArrowRight');
  await expect(awayTab).toHaveAttribute('aria-selected', 'true');
  await expect(awayTab).toBeFocused();
  await expect(awayCard).toHaveAttribute('id', await awayTab.getAttribute('aria-controls'));
  await expect(awayCard).toHaveAttribute('aria-labelledby', await awayTab.getAttribute('id'));
  await expect(awayCard).toHaveAttribute('role', 'tabpanel');
  await expect(awayCard).toBeVisible();
  await expect(homeCard).toBeHidden();
  await sk.page.keyboard.press('ArrowLeft');
  await expect(homeTab).toHaveAttribute('aria-selected', 'true');
  await expect(homeCard).toBeVisible();
  await wt.step(
    'Split vs. Solo Scorekeeper layouts (sk1 Home, sk2 Away, sk phone tabs)',
    { 'sk1-home': sk1.page, 'sk2-away': sk2.page, 'sk-both-phone': sk.page },
    {
      summary: 'Run two dedicated scorekeepers for sanctioned bouts or a single solo operator—on compact phones, Home/Away tabs keep scoring zero-scroll.',
      roles: ['scorekeeper'],
    },
  );
  // Tall portrait viewport: both Home & Away scorekeeper cards stack vertically without tabs
  await sk.page.setViewportSize(VIEWPORTS.tallPortrait);
  await expect(sk.page.getByRole('tabpanel')).toHaveCount(0);
  await expect(skTablist).toBeHidden();
  await expect(homeCard).toBeVisible();
  await expect(awayCard).toBeVisible();
  await wt.step(
    'Solo Scorekeeper (Both Teams) on tall portrait display: stacked Home & Away panels',
    { 'sk-both-tall-portrait': sk.page },
    {
      summary: 'When vertical room allows (height >= 960px), Both-Teams Scorekeeper hides the tabs and stacks both dedicated team panels vertically.',
      roles: ['scorekeeper'],
    },
  );
  await sk.page.setViewportSize(VIEWPORTS.tablet);

  // 4. Accidental End Jam -> SBO Undo -> Jam resumes cleanly
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await sbo.page.getByRole('button', { name: 'Undo' }).click();
  await expect(arena.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();
  await wt.step(
    'SBO Undo reverses an accidental jam call-off',
    { sbo: sbo.page, arena },
    {
      summary: 'One tap on Undo (or keyboard Z) restores the running jam clock and period clock anchor if End Jam is triggered early.',
      roles: ['sbo-jt'],
    },
  );

  // 5. Clear illegal Star Pass, Remove Trip, Scorekeeper records Call-Off, and SBO ends the jam
  await homeCard.getByRole('button', { name: 'Clear star pass' }).click();
  await homeCard.getByRole('button', { name: 'Remove trip' }).click();
  await homeCard.getByRole('button', { name: 'Cancel' }).click();
  await homeCard.getByRole('button', { name: 'Remove trip' }).click();
  await homeCard.getByRole('button', { name: 'Confirm remove trip' }).click();
  await expect(arena.getByTestId('score-home')).toHaveText('4');
  await homeCard.getByRole('button', { name: 'Call off' }).click();
  await expect(homeCard.getByRole('button', { name: 'Call off' })).toHaveAttribute('aria-pressed', 'true');
  await expect(arena.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await wt.step(
    'Clear Star Pass, Remove Trip, and Lead Jammer Call-Off',
    { sk: sk.page, arena, phone: fan },
    {
      summary: 'Scorekeepers unwind an illegal star pass, remove an extra trip, and mark Call off on the scoresheet while Clocks ends the jam separately—two roles, zero cross-station clock surprises.',
      roles: ['scorekeeper', 'sbo-jt'],
    },
  );

  // 6. Home Team Timeout (TO 3 -> 2) + Timeout Start-Jam guard (CRG #757)
  await sbo.page.getByRole('button', { name: 'Home timeout' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Timeout');
  await expect(sbo.page.getByRole('button', { name: 'Start jam' })).toBeDisabled();
  await expect(arena.locator('.home')).toContainText('TO 2');
  await wt.step(
    'Home Team Timeout decrements TO pips (3 → 2) and guards Start Jam',
    { sbo: sbo.page, arena, phone: fan },
    {
      summary: 'Calling a Team Timeout decrements the team’s timeout counter across every display and disables Start Jam until the timeout is ended.',
      roles: ['sbo-jt', 'displays'],
    },
  );

  // 7. End Home timeout -> Away Official Review -> Review retained (OR stays 1)
  await sbo.page.getByRole('button', { name: 'End timeout' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await sbo.page.getByRole('button', { name: 'Away review' }).click();
  await sbo.page.getByRole('button', { name: 'Review retained', exact: true }).click();
  await expect(arena.locator('.away')).toContainText('OR 1');
  await wt.step(
    'Away Official Review retained restores the OR pip to 1',
    { sbo: sbo.page, arena },
    {
      summary: 'Toggle Review retained during or after review. Verify the OR count. Set the period clock while stopped; toggle sudden scoring for the next jam if instructed.',
      roles: ['sbo-jt'],
    },
  );

  // 8. SBO remaps Start/End jam to F13 for a Stream Deck key, then the deck key starts Jam 2
  await sbo.page.getByRole('button', { name: 'End timeout' }).click();
  const retained = sbo.page.getByRole('button', { name: /away · Review retained/i });
  await retained.click();
  await expect(retained).toHaveAttribute('aria-pressed', 'false');
  await retained.click();
  await expect(retained).toHaveAttribute('aria-pressed', 'true');
  await expect(sbo.page.getByRole('button', { name: 'Additional jam' })).toBeVisible();
  await sbo.page.getByRole('button', { name: /Sudden scoring off/ }).click();
  await sbo.page.getByRole('button', { name: /Sudden scoring on/ }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await sbo.page.getByRole('button', { name: 'Shortcuts' }).click();
  const shortcuts = sbo.page.getByRole('dialog', { name: 'Keyboard shortcuts' });
  await shortcuts.getByRole('button', { name: 'Start / end jam: Space' }).click();
  await pressDeckKey(sbo.page, 'F13');
  await expect(shortcuts.getByRole('button', { name: 'Start / end jam: F13' })).toBeVisible();
  await expect(shortcuts.getByRole('status')).toContainText('Start / end jam: F13');
  await wt.step(
    'SBO remaps Start/End jam to a Stream Deck key (F13)',
    { sbo: sbo.page },
    {
      summary: 'Shortcuts lets each station remap clock and score keys, including F13–F24 from Stream Decks and macro pads, and export the layout as JSON for other laptops.',
      roles: ['sbo-jt'],
    },
  );
  await shortcuts.getByRole('button', { name: 'Done' }).click();
  await expect(sbo.page.getByRole('button', { name: 'Start jam' })).toHaveAttribute('aria-keyshortcuts', 'F13');
  await pressDeckKey(sbo.page, 'F13');
  await expect(arena.getByText(/Period 1 · Jam 2 · Jam/)).toBeVisible();
  await expect(sk.page.getByText(/Period 1 · Jam 2 · Jam/)).toBeVisible();

  const skCommands = [];
  sk.page.on('request', (req) => {
    if (req.method() === 'POST' && req.url().endsWith('/commands')) {
      skCommands.push(req.postDataJSON());
    }
  });
  await homeCard.getByRole('button', { name: 'Next trip' }).click();
  await homeCard.getByRole('button', { name: '3', exact: true }).click();
  await homeCard.getByRole('button', { name: 'Next trip' }).click();
  await homeCard.getByRole('button', { name: '1', exact: true }).click();
  await expect(arena.getByTestId('score-home')).toHaveText('8');

  await sk.page.getByRole('button', { name: /Correct .* T2/ }).click();
  const correctDialog = sk.page.getByRole('dialog', { name: 'Correct trip score' });
  await expect(correctDialog).toBeVisible();
  await correctDialog.getByLabel('Enter points').fill('6');
  await correctDialog.getByLabel('Enter points').blur();
  await expect(correctDialog.getByText(/6 points exceeds/)).toBeVisible();
  await correctDialog.getByRole('group', { name: 'Trip points' }).getByRole('button', { name: '2', exact: true }).click();
  await correctDialog.getByRole('button', { name: 'Save correction' }).click();
  await expect(arena.getByTestId('score-home')).toHaveText('7');

  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(sk.page.locator('.phase-line')).toContainText('Lineup');
  // An unsynchronized station can't supply a reliable entry time.
  await sk.page.route('**/commands', (route) => {
    const command = route.request().postDataJSON();
    delete command.entered_at_ms;
    return route.continue({ postData: JSON.stringify(command) });
  }, { times: 1 });
  await sk.page.getByRole('button', { name: 'Correct trip' }).click();
  await expect(correctDialog).toBeVisible();
  await correctDialog.getByLabel('Jam').selectOption('1:1');
  await correctDialog.getByLabel('Team').selectOption('away');
  await correctDialog.getByLabel('Trip', { exact: true }).selectOption('2');
  await correctDialog.getByRole('group', { name: 'Trip points' }).getByRole('button', { name: '3', exact: true }).click();
  await wt.step(
    'Correct a recorded trip',
    { 'sk-correction': sk.page },
    {
      summary: 'Choose the jam, team, and trip. Save the points confirmed by officials. Late corrections still update the score and appear in the Head NSO review.',
      roles: ['scorekeeper'],
    },
  );
  await correctDialog.getByRole('button', { name: 'Save correction' }).click();
  await expect(arena.getByTestId('score-away')).toHaveText('3');
  expect(skCommands.filter((c) => c?.type === 'correct_trip_score')).toHaveLength(2);

  await hnso.setViewportSize(VIEWPORTS.phone);
  await hnso.getByRole('button', { name: 'Score corrections' }).click();
  const timeline = hnso.getByRole('dialog', { name: 'Score corrections' });
  await expect(timeline).toContainText('Removed trip');
  await expect(timeline).toContainText('Team total: 8 → 7');
  await timeline.getByLabel('Period / jam').selectOption('1:1');
  await expect(timeline.getByText('Team total: 8 → 7')).toBeHidden();
  await timeline.getByRole('combobox', { name: 'Team', exact: true }).selectOption('away');
  const correction = timeline.getByRole('listitem');
  await expect(correction).toContainText('Track Titans · P1 J1 T2');
  await expect(correction).toContainText('Casey · Scorekeeper');
  await expect(correction).toContainText('Team total: 2 → 3');
  await expect(correction).toContainText('During P1 J2 · lineup');
  await expect(correction).toContainText('Entered (UTC): Unknown');
  await expect(correction).toContainText('Applied (UTC):');
  await expect(correction).toContainText('Received (UTC):');
  await expect(correction.getByText('Late', { exact: true })).toBeVisible();
  await expect(correction.getByText('Timing uncertain')).toBeVisible();

  // Lose the first response after the append commits, then verify the persisted count.
  await hnso.route('**/score-audit/*/notes', async (route) => {
    const response = await route.fetch();
    expect(response.status()).toBe(201);
    await route.abort();
  }, { times: 1 });
  const note = 'Confirmed with the jam referee.';
  await correction.getByLabel('Optional note').fill(note);
  await correction.getByRole('button', { name: 'Add note' }).click();
  await expect(correction.getByRole('alert')).toContainText('Could not save note');
  await correction.getByRole('button', { name: 'Add note' }).click();
  await expect(correction.getByText(note)).toBeVisible();
  await expect(correction.locator('small')).toHaveText(/^(?:.+ · Head NSO|Head NSO · #[a-f0-9]{6}) · .* UTC$/);
  await wt.step(
    'Review a score correction and add a private note',
    { 'hnso-score-corrections': hnso },
    {
      summary: 'Open Score corrections. Filter by team and period / jam. Compare the trip and team totals before and after the change. Use Add note to record the officials’ decision for the Head NSO and Co-HNSOs.',
      roles: ['hnso'],
    },
  );
  await timeline.getByRole('button', { name: 'Close' }).click();
  await hnso.getByRole('button', { name: 'Finalize bout' }).click();
  await expect(signoff.getByText(note)).toHaveCount(1);
  await expect(signoff.getByText('Timing uncertain').first()).toBeVisible();
  await expect(signoff.getByRole('button', { name: 'Finalize' })).toBeEnabled();
  await wt.step(
    'Check flagged corrections before locking scores',
    { 'hnso-flagged-corrections': hnso },
    {
      summary: 'Review Late and Timing uncertain flags. Choose Cancel to investigate or correct a score. Choose Finalize to lock scores when officials are ready. Flags do not block sign-off.',
      roles: ['hnso'],
    },
  );
  await signoff.getByRole('button', { name: 'Cancel' }).click();

  wt.write();
  assertNoQaFindings(wt);
});
