// scripts/vignettes sits outside web/, so the pinned Playwright is imported from web/node_modules by path.
import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { Walkthrough } from './walkthrough.mjs';
import {
  addDefaultSponsors,
  assertNoQaFindings,
  claimStation,
  defaultRoster,
  openDevice,
  VIEWPORTS,
  WALKTHROUGH_DIR,
} from './lib/bout-fixture.mjs';

test('pre-bout setup, roster edits, crew onboarding, and HNSO safe peek/takeover', async ({ browser }) => {
  const wt = new Walkthrough(WALKTHROUGH_DIR);
  const device = (viewport, path) => openDevice(browser, viewport, path);

  // =========================================================================
  // CHAPTER 1: Pre-Bout Setup & Rosters
  // =========================================================================
  wt.chapter('pre-bout-setup', {
    title: 'Pre-Bout Setup & Rosters',
    shortTitle: 'Pre-Bout Setup',
    phase: 'Pre-Bout',
    summary: 'Landing page bout-code entry, Head NSO sign-in, Account & Security (passkeys & recovery codes), creating teams, sponsors, and a bout, plus last-minute pre-bout roster edits.',
  });

  const owner = await device(VIEWPORTS.tablet, '/');
  const hnso = owner.page;
  await expect(hnso.getByRole('heading', { name: 'bout.day' })).toBeVisible();
  await expect(hnso.getByLabel('Bout code')).toBeVisible();
  const manifestRes = await hnso.request.get('/manifest.webmanifest');
  expect(manifestRes.status()).toBe(200);
  await wt.step(
    'Landing page: bout-code entry and Head NSO sign-in',
    { landing: hnso },
    {
      summary: 'Spectators and volunteers enter a 6-character bout code with no login required; Head NSOs sign in from the same entry screen. The app also serves a valid PWA manifest for home-screen install.',
      roles: ['hnso', 'displays'],
    },
  );

  await hnso.getByRole('link', { name: 'Sign in' }).click();
  await expect(hnso).toHaveURL(/\/login$/);
  const presetUser = process.env.JAMLINE_HNSO_USERNAME || process.env.JAMLINE_HNSO_EMAIL;
  if (presetUser && process.env.JAMLINE_HNSO_PASSWORD) {
    await wt.step(
      'Head NSO sign-in',
      { login: hnso },
      {
        summary: 'Only the Head NSO holds an account (username-only, no personal information required)—volunteers never need accounts or passwords.',
        roles: ['hnso'],
      },
    );
    await hnso.getByLabel('Username').fill(presetUser);
    await hnso.getByLabel('Password', { exact: true }).fill(process.env.JAMLINE_HNSO_PASSWORD);
    await hnso.getByRole('button', { name: 'Sign in', exact: true }).click();
  } else {
    await hnso.getByRole('button', { name: 'Create an account' }).click();
    await expect(hnso.getByText(/We don’t want your Personal Information/)).toBeVisible();
    await wt.step(
      'Head NSO account creation and sign-in',
      { login: hnso },
      {
        summary: 'We don’t want your Personal Information: only the Head NSO creates a username-only account (such as DerbyName@League, no email required) to manage teams, sponsors, and bouts—volunteers join with a bout PIN.',
        roles: ['hnso'],
      },
    );
    await hnso.getByLabel('Username').fill(`hnso-${Date.now()}`);
    await hnso.getByLabel('Password', { exact: true }).fill('correct horse battery');
    await hnso.getByLabel('Confirm password').fill('correct horse battery');
    await hnso.getByRole('button', { name: 'Create account' }).click();
  }
  await expect(hnso).toHaveURL(/\/dashboard$/);

  await hnso.locator('header a[href="/profile"]').click();
  await expect(hnso).toHaveURL(/\/profile$/);
  await expect(hnso.getByRole('heading', { name: 'Account & Security' })).toBeVisible();
  await expect(hnso.getByRole('heading', { name: 'Delete account' })).toBeVisible();
  if (!presetUser) {
    await hnso.getByRole('button', { name: 'Generate recovery codes' }).click();
    await expect(hnso.getByRole('list', { name: 'One-time recovery codes' })).toBeVisible();
  }
  await wt.step(
    'Account & Security: username, passkeys, recovery codes, password, and account deletion',
    { profile: hnso },
    {
      summary: 'Head NSOs can update their username (including migrating away from an older email handle), register passkeys, generate one-time recovery codes for password resets on /login, upload a StatsBook template, change their password, or permanently delete their account and all owned data (right to forget).',
      roles: ['hnso'],
    },
  );
  await hnso.getByRole('link', { name: '← Dashboard' }).click();
  await expect(hnso).toHaveURL(/\/dashboard$/);

  for (const [name, prefix, color] of [
    ['Rink Rockets', 'Rocket', '#e94b5a'],
    ['Track Titans', 'Titan', '#3fa7ff'],
  ]) {
    const form = hnso.locator('form', { has: hnso.getByRole('heading', { name: 'New team' }) });
    await form.getByLabel('Name', { exact: true }).fill(name);
    await form.getByLabel('Color').fill(color);
    await form.getByLabel(/Roster/).fill(defaultRoster(prefix));
    await form.getByRole('button', { name: 'Create team' }).click();
    await expect(hnso.getByText(`${name} · 8 skaters`)).toBeVisible();
  }
  await addDefaultSponsors(browser, hnso);

  const boutForm = hnso.locator('form', { has: hnso.getByRole('heading', { name: 'New bout' }) });
  await boutForm.getByLabel('Away').selectOption({ label: 'Track Titans' });
  await boutForm.getByLabel('Title').fill('Scratch Bout');
  await boutForm.getByRole('button', { name: 'Create bout' }).click();
  const scratchRow = hnso.getByRole('listitem').filter({ hasText: 'Scratch Bout' });
  await expect(scratchRow).toBeVisible();
  await scratchRow.getByRole('button', { name: 'Delete' }).click();
  const deleteBoutDlg = hnso.getByRole('dialog', { name: /Delete bout Scratch Bout/ });
  await expect(deleteBoutDlg).toBeVisible();
  await deleteBoutDlg.getByRole('button', { name: 'Delete bout' }).click();
  await expect(scratchRow).toHaveCount(0);

  // Ruleset presets: pick Junior flat track, customize one rule, reset, then return to Standard flat track
  // so the showcase bout is created with the standard rules the later steps expect.
  const rulesetPicker = boutForm.locator('.ruleset-editor');
  await expect(rulesetPicker).toBeVisible();
  await boutForm.getByLabel('Away').selectOption({ label: 'Track Titans' });
  await rulesetPicker.getByLabel('Preset').selectOption({ label: 'Junior flat track' });
  await expect(rulesetPicker.locator('.ruleset-summary')).toContainText('sudden scoring');
  await rulesetPicker.getByLabel('Preset').selectOption({ label: 'Roller Derby Sevens' });
  await expect(rulesetPicker.locator('.ruleset-summary')).toContainText('1 × 21m · 2m jams · 0 TO / 0 OR · FO 4');
  await rulesetPicker.getByLabel('Preset').selectOption({ label: 'Short format, 2 × 20' });
  await expect(rulesetPicker.locator('.ruleset-summary')).toContainText('2 × 20m · 2m jams · 2 TO / 1 OR');
  await rulesetPicker.getByText('Customize rules').click();
  await expect(rulesetPicker.getByRole('group', { name: 'Penalties & injuries' })).toBeVisible();
  await rulesetPicker.getByLabel('Foul-out limit').fill('6');
  await expect(rulesetPicker.locator('.ruleset-customized')).toBeVisible();
  await expect(rulesetPicker.getByRole('button', { name: 'Reset to preset' })).toBeVisible();
  await rulesetPicker.scrollIntoViewIfNeeded();
  await wt.step(
    'Ruleset presets and Customize rules on the New bout form',
    { 'dashboard-rulesets': hnso },
    {
      summary: 'Pick a built-in flat-track preset (Standard flat track, Junior flat track, Roller Derby Sevens, Short format 2 × 20, or Single period 1 × 30) and read its summary, such as "2 × 20m · 2m jams · 2 TO / 1 OR". Open Customize rules to change any setting in the grouped panels—Periods & clocks, Timeouts & reviews, Penalties & injuries, and Scoring & roster. Changed rulesets show a Customized badge and a Reset to preset button.',
      roles: ['hnso'],
      fullPage: true,
    },
  );
  await rulesetPicker.getByRole('button', { name: 'Reset to preset' }).click();
  await expect(rulesetPicker.locator('.ruleset-customized')).toHaveCount(0);
  await expect(rulesetPicker.getByLabel('Foul-out limit')).toHaveValue('7');
  await rulesetPicker.getByLabel('Preset').selectOption({ label: 'Standard flat track' });
  await expect(rulesetPicker.locator('.ruleset-summary')).toContainText('2 × 30m · 2m jams · 3 TO / 1 OR');

  // A cleared rule inside the closed panel opens it on submit instead of silently blocking the form.
  await rulesetPicker.getByText('Customize rules').click();
  await expect(rulesetPicker.locator('.ruleset-details')).not.toHaveAttribute('open', /.*/);
  await rulesetPicker.getByLabel('Foul-out limit').evaluate((el) => { el.value = ''; });
  await boutForm.getByRole('button', { name: 'Create bout' }).click();
  await expect(rulesetPicker.locator('.ruleset-details')).toHaveAttribute('open', /.*/);
  await rulesetPicker.getByLabel('Foul-out limit').fill('7');

  await boutForm.getByLabel('Away').selectOption({ label: 'Track Titans' });
  await boutForm.getByLabel('Title').fill('Season Opener');
  await boutForm.getByLabel('Venue').fill('Roller Dome');
  await boutForm.getByLabel('Sanctioning body').fill('WFTDA');
  await boutForm.getByLabel(/Derby Diner/).check();
  await boutForm.getByLabel(/Skate Shack/).check();
  await boutForm.getByRole('button', { name: 'Create bout' }).click();
  const boutRow = hnso.getByRole('listitem').filter({ hasText: 'Season Opener' });
  await expect(boutRow).toBeVisible();
  await expect(boutRow.getByRole('button', { name: 'Delete' })).toBeVisible();
  const code = (await boutRow.locator('.badge').first().textContent()).trim();
  expect(code).toMatch(/^[2-9A-HJ-NP-Z]{6}$/);
  await wt.step(
    'Dashboard with teams, sponsors, and newly created bout',
    { dashboard: hnso },
    {
      summary: 'Create reusable teams (hex jersey colors + pasteable rosters), upload optional fan/intermission sponsor graphics, launch a bout with a unique 6-character code, or delete unneeded bouts you own.',
      roles: ['hnso'],
    },
  );

  // Pre-bout ruleset edit: switch the scheduled bout to Single period 1 × 30, then back to Standard flat track.
  await boutRow.getByRole('button', { name: 'Edit' }).click();
  const editBoutDlg = hnso.getByRole('dialog').filter({ has: hnso.getByRole('heading', { name: /Edit bout/ }) });
  await expect(editBoutDlg).toBeVisible();
  const editRuleset = editBoutDlg.locator('.ruleset-editor');
  await expect(editRuleset.getByLabel('Preset')).toHaveValue('standard-flat-track');
  await editRuleset.getByLabel('Preset').selectOption({ label: 'Single period, 1 × 30' });
  await expect(editRuleset.locator('.ruleset-summary')).toContainText('1 × 30m · 2m jams · 2 TO / 1 OR');
  await wt.step(
    'Pre-bout ruleset change in the Edit bout dialog',
    { 'dashboard-edit-bout-ruleset': hnso },
    {
      summary: 'Until the first jam starts, Edit on a scheduled bout can switch its ruleset preset or customize individual rules. Once the bout is under way the ruleset is shown read-only and locked, while the title, venue, date, sanctioning body, and sponsors stay editable.',
      roles: ['hnso'],
    },
  );
  await editBoutDlg.getByRole('button', { name: 'Save bout' }).click();
  await expect(editBoutDlg).toBeHidden();
  await boutRow.getByRole('button', { name: 'Edit' }).click();
  await expect(editRuleset.getByLabel('Preset')).toHaveValue('single-period-30');
  await editRuleset.getByLabel('Preset').selectOption({ label: 'Standard flat track' });
  await editBoutDlg.getByRole('button', { name: 'Save bout' }).click();
  await expect(editBoutDlg).toBeHidden();
  await boutRow.getByRole('button', { name: 'Edit' }).click();
  await expect(editRuleset.getByLabel('Preset')).toHaveValue('standard-flat-track');
  await editBoutDlg.getByRole('button', { name: 'Cancel' }).click();
  await expect(editBoutDlg).toBeHidden();

  // =========================================================================
  // CHAPTER 2: Crew Onboarding & Station Locks
  // =========================================================================
  wt.chapter('crew-onboarding', {
    title: 'Crew Onboarding & Station Locks',
    shortTitle: 'Crew Onboarding',
    phase: 'Pre-Bout',
    summary: 'Zero-scroll Head NSO Hub, Crew QR modal, last-minute roster edits, volunteer PIN join, 1-tap approvals, and safe HNSO peek vs. lockout takeover.',
  });

  await boutRow.getByRole('link', { name: 'Head NSO console' }).click();
  const pin = (await hnso.getByTestId('join-pin').textContent()).trim();

  await expect(hnso.getByRole('button', { name: 'Copy link' })).toBeVisible();
  await wt.step(
    'Head NSO Hub ready with bout PIN and display launchers',
    { 'hnso-tablet': hnso },
    {
      summary: 'Mission Control shows the 6-digit crew PIN, one-click launchers for every venue/OBS display, and live station status without scrolling.',
      roles: ['hnso', 'displays'],
    },
  );

  await hnso.getByRole('button', { name: 'Show QR' }).click();
  await expect(hnso.getByRole('dialog', { name: 'crew join qr' })).toBeVisible();
  await wt.step(
    'Crew Join QR modal for 1-scan volunteer onboarding',
    { 'hnso-qr-modal': hnso },
    {
      summary: 'Hold up the HNSO tablet so volunteers scan straight into the station picker with the bout code and PIN pre-filled.',
      roles: ['hnso'],
    },
  );
  await hnso.getByRole('button', { name: 'Done' }).click();

  // Share HNSO access with a Co-HNSO account
  const shareDlg = hnso.getByRole('dialog', { name: 'Share Head NSO Access' });
  await hnso.getByRole('button', { name: 'Share HNSO' }).click();
  await expect(shareDlg).toBeVisible();
  if (!presetUser) {
    const coUser = `co-hnso-${Date.now()}`;
    const coCtx = await browser.newContext();
    try {
      const origin = new URL(hnso.url()).origin;
      const regRes = await coCtx.request.post(`${origin}/api/auth/register`, {
        headers: { Origin: origin },
        data: { username: coUser, password: 'correct horse battery', password_confirm: 'correct horse battery' },
      });
      expect(regRes.ok()).toBe(true);
    } finally {
      await coCtx.close();
    }
    await shareDlg.getByLabel('Co-HNSO username').fill(coUser);
    await shareDlg.getByRole('button', { name: 'Add Co-HNSO' }).click();
    await expect(shareDlg.getByText(coUser)).toBeVisible();
  }
  await wt.step(
    'Share Head NSO access with a Co-HNSO',
    { 'hnso-share': hnso },
    {
      summary: 'Add another bout.day account by username as a Co-HNSO so they see the bout on their Dashboard and can approve crew, run Master Control, finalize, and export the StatsBook.',
      roles: ['hnso'],
    },
  );
  await shareDlg.getByRole('button', { name: 'Done' }).click();
  await expect(shareDlg).toBeHidden();

  // Pre-bout roster edit inside the HNSO Hub
  await hnso.getByRole('button', { name: 'Edit rosters' }).click();
  const rosterDlg = hnso.getByRole('dialog', { name: 'edit bout rosters' });
  await expect(rosterDlg).toBeVisible();
  await rosterDlg.getByRole('button', { name: 'Add skater' }).click();
  const addedRow = rosterDlg.locator('.roster-editor-row').last();
  await addedRow.locator('input[placeholder="#"]').fill('99');
  await addedRow.locator('input[placeholder="Skater name"]').fill('Late Arrival');
  await wt.step(
    'Live roster edit from the HNSO Hub before Jam 1',
    { 'hnso-edit-rosters': hnso },
    {
      summary: 'Add a late-arriving skater or fix a jersey number directly from the HNSO Hub—connected Lineup, Penalty, and Box consoles pick up the change immediately.',
      roles: ['hnso', 'lineup-tracker'],
    },
  );
  await rosterDlg.getByRole('button', { name: 'Save roster' }).click();
  await expect(rosterDlg).toBeHidden();

  // Capture volunteer NSO Join screen before submitting
  const joinPreview = await device(VIEWPORTS.phone, `/b/${code}/nso/join?role=sk&pin=${pin}`);
  await expect(joinPreview.page.getByLabel('Your name')).toBeVisible();
  await wt.step(
    'Volunteer NSO Join screen with categorized station picker',
    { 'nso-join': joinPreview.page },
    {
      summary: 'Volunteers type their name and pick a station grouped by officiating category (Score & Clocks, Penalties & Lineup, Penalty Box)—no account needed.',
      roles: ['hnso', 'sbo-jt', 'scorekeeper', 'penalty-tracker', 'lineup-tracker', 'penalty-box'],
    },
  );
  await joinPreview.context.close();

  const claim = (viewport, role, name) => claimStation(browser, hnso, code, pin, viewport, role, name);

  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const sk1 = await claim(VIEWPORTS.phone, 'sk1', 'Sam');
  const sk2 = await claim(VIEWPORTS.phone, 'sk2', 'Riley');
  const pt = await claim(VIEWPORTS.tablet, 'pt', 'Pat');
  const plt1 = await claim(VIEWPORTS.phone, 'plt1', 'Taylor');
  const pbt = await claim(VIEWPORTS.tablet, 'pbt', 'Bo');
  for (const nso of [sbo, sk1, sk2, pt, plt1, pbt]) {
    await expect(nso.page.locator('.sponsor')).toHaveCount(0);
  }
  // Confirm the late-added #99 skater is visible on PLT1
  await expect(plt1.page.locator('.nso-grid.skaters').getByRole('button', { name: /^99\b/ })).toBeVisible();

  await wt.step(
    'Connected crew on HNSO hub and ad-free NSO consoles',
    { hnso, sbo: sbo.page, sk1: sk1.page },
    {
      summary: 'After 1-tap HNSO approval, every official holds a named station lease. Sponsor graphics never render on any /nso/* route.',
      roles: ['hnso', 'sbo-jt', 'scorekeeper'],
    },
  );

  // Start Jam 1 so HNSO safe peek + Take control lockout can be demonstrated live
  await expect(hnso.locator('.station-tile').getByRole('button', { name: 'Revoke' })).toHaveCount(0);
  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(sbo.page.locator('.phase-line')).toContainText('Period 1 · Jam 1 · Jam');

  // Mid-bout jersey-number edit preserves skater_id and recorded penalties.
  await pt.page.locator('.pt-team-card.home').getByRole('button', { name: /^99\b/ }).click();
  await pt.page.getByRole('button', { name: /^B Back block$/ }).click();
  await expect(pt.page.getByText(/#99 B/)).toBeVisible();
  await hnso.getByRole('button', { name: 'Edit rosters' }).click();
  await expect(rosterDlg).toBeVisible();
  const row99 = rosterDlg.locator('.roster-editor-row', { has: hnso.getByRole('button', { name: 'Remove skater 99' }) });
  const skaterId99 = await row99.getAttribute('data-skater-id');
  await row99.locator('input[placeholder="#"]').fill('98');
  await rosterDlg.getByRole('button', { name: 'Save roster' }).click();
  await expect(rosterDlg).toBeHidden();
  await expect(plt1.page.locator('.nso-grid.skaters').getByRole('button', { name: /^98\b/ })).toBeVisible();
  await hnso.getByRole('button', { name: 'Edit rosters' }).click();
  await expect(rosterDlg.locator(`.roster-editor-row[data-skater-id="${skaterId99}"] input[placeholder="#"]`)).toHaveValue('98');
  await rosterDlg.getByRole('button', { name: 'Cancel' }).click();
  await hnso.getByRole('button', { name: /All Penalties/ }).click();
  await expect(hnso.locator('.penalty-audit-row').filter({ hasText: '#98' })).toBeVisible();
  await hnso.getByRole('button', { name: '← Crew' }).click();

  await hnso.getByRole('button', { name: /Scoreboard Operator/ }).click();
  const takeSwitch = hnso.getByRole('switch', { name: 'Take control' });
  await expect(takeSwitch).toHaveAttribute('aria-checked', 'false');
  await expect(hnso.locator('.peek-bar').getByRole('button', { name: 'Revoke' })).toBeVisible();
  await wt.step(
    'HNSO safe read-only peek into an active station',
    { 'hnso-peek-sbo': hnso },
    {
      summary: 'Tapping any station from the Hub opens it in read-only peek mode by default so the HNSO can verify clocks or scores without stealing the volunteer’s lease.',
      roles: ['hnso', 'sbo-jt'],
    },
  );

  await takeSwitch.click();
  const takeDlg = hnso.getByRole('dialog', { name: 'confirm take control' });
  await expect(takeDlg).toBeVisible();
  await takeDlg.getByRole('button', { name: 'Take control' }).click();
  await expect(hnso.getByRole('switch', { name: 'Release control' })).toHaveAttribute('aria-checked', 'true');
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(sbo.page.getByRole('alert').filter({ hasText: 'Standby' })).toBeVisible();
  await wt.step(
    'HNSO Take control lockout: active SBO demoted to Standby',
    { 'hnso-control-active': hnso, 'sbo-locked-out': sbo.page },
    {
      summary: 'When intervention is needed, flipping Take control bumps the lease epoch—preventing split-brain inputs by putting the volunteer’s device into Standby.',
      roles: ['hnso', 'sbo-jt'],
    },
  );

  // Laptop Master Control: composable multi-panel desk for solo or understaffed bouts
  await hnso.getByRole('button', { name: '← Crew' }).click();
  await hnso.setViewportSize(VIEWPORTS.laptop);
  await hnso.getByRole('button', { name: 'Master Control' }).click();
  await expect(hnso).toHaveURL(new RegExp(`/b/${code}/nso/hnso\\?view=master&panels=sbo%2Csk$`));
  await expect(hnso.getByRole('region', { name: 'master Clocks' })).toBeVisible();
  await expect(hnso.getByRole('region', { name: 'master Scoring' })).toBeVisible();
  await wt.step(
    'Laptop Master Control: composable Clocks + Scoring desk with safe volunteer coexistence',
    { 'hnso-master-control-laptop': hnso },
    {
      summary: 'For scrimmages or understaffed bouts, Master Control opens Clocks (SBO) and Both-Teams Scoring side-by-side on a laptop, with 1-click toggles to dock Penalties, Lineups, or Penalty Box. Open stations are live immediately; volunteer-held stations stay safely read-only unless you click Take control.',
      roles: ['hnso', 'sbo-jt', 'scorekeeper'],
    },
  );

  // Toggle on Penalties, Lineups, and Penalty Box so HNSOs can see the full all-stations single-laptop desk
  const deskToggles = hnso.getByRole('group', { name: 'desk panels' });
  await deskToggles.getByRole('button', { name: /Penalties/ }).click();
  await deskToggles.getByRole('button', { name: /Lineups/ }).click();
  await deskToggles.getByRole('button', { name: /Penalty Box/ }).click();
  await expect(hnso).toHaveURL(new RegExp(`/b/${code}/nso/hnso\\?view=master&panels=sbo%2Csk%2Cpt%2Cplt%2Cpbt$`));
  await expect(hnso.getByRole('region', { name: 'master Penalties' })).toBeVisible();
  await expect(hnso.getByRole('region', { name: 'master Lineups' })).toBeVisible();
  await expect(hnso.getByRole('region', { name: 'master Penalty Box' })).toBeVisible();
  // Verify reload preserves the exact URL-encoded panel layout (for multi-monitor setups)
  await hnso.reload();
  await expect(hnso.getByRole('region', { name: 'master Penalty Box' })).toBeVisible();
  await wt.step(
    'Laptop Master Control: all 5 stations docked (Clocks, Scoring, Penalties, Lineups & Penalty Box)',
    { 'hnso-master-control-all': hnso },
    {
      summary: 'Turning on all five station toggles lets a single laptop operator oversee Clocks, Scoring, Penalties, Lineups, and Penalty Box from one page. The active panels stay in the URL (?view=master&panels=…) so you can open separate browser windows on multiple monitors and survive reloads.',
      roles: ['hnso', 'sbo-jt', 'scorekeeper', 'penalty-tracker', 'lineup-tracker', 'penalty-box'],
      fullPage: true,
    },
  );

  wt.write();
  assertNoQaFindings(wt);

  await hnso.addInitScript(() => {
    const schedule = window.setInterval.bind(window);
    // Keep the regular role poll from satisfying the explicit-refresh assertion.
    window.setInterval = (callback, delay, ...args) => schedule(callback, delay === 3000 ? 2 ** 31 - 1 : delay, ...args);
  });
  await hnso.reload();
  const scoring = hnso.getByRole('region', { name: 'master Scoring' });
  await expect(scoring.getByText('Held by Sam, Riley')).toBeVisible();
  const revokeRequests = [];
  await hnso.route('**/role-locks/revoke', async (route) => {
    const { role } = route.request().postDataJSON();
    revokeRequests.push(role);
    if (revokeRequests.length === 2) {
      await route.fulfill({ status: 503, json: { error: 'TEST_UNAVAILABLE', message: 'Try again' } });
    } else {
      await route.continue();
    }
  });
  const masterTake = hnso.getByRole('dialog', { name: 'confirm master take control' });
  await scoring.getByRole('button', { name: 'Take control' }).click();
  await masterTake.getByRole('button', { name: 'Take control' }).click();
  await expect(hnso.getByRole('alert')).toContainText('Try again');
  await expect(scoring.getByText('Held by Riley', { exact: true })).toBeVisible();
  await expect(scoring.getByRole('button', { name: 'Lead' }).first()).toBeDisabled();
  await scoring.getByRole('button', { name: 'Take control' }).click();
  await expect(masterTake).toContainText('Riley will be moved');
  await masterTake.getByRole('button', { name: 'Take control' }).click();
  await expect(scoring.getByText('Open · Ready')).toBeVisible();
  expect(revokeRequests).toEqual(['sk1', 'sk2', 'sk2']);

  if (!presetUser) {
    const temp = await device(VIEWPORTS.tablet, '/login');
    const tp = temp.page;
    const tempUser = `forget-${Date.now()}`;
    await tp.getByRole('button', { name: 'Create an account' }).click();
    await tp.getByLabel('Username').fill(tempUser);
    await tp.getByLabel('Password', { exact: true }).fill('correct horse battery');
    await tp.getByLabel('Confirm password').fill('correct horse battery');
    await tp.getByRole('button', { name: 'Create account' }).click();
    await expect(tp).toHaveURL(/\/dashboard$/);
    await tp.locator('header a[href="/profile"]').click();
    await expect(tp).toHaveURL(/\/profile$/);
    await tp.getByRole('button', { name: 'Delete account' }).click();
    const deleteAcctDlg = tp.getByRole('dialog', { name: /Delete your account permanently/ });
    await expect(deleteAcctDlg).toBeVisible();
    const confirmBtn = deleteAcctDlg.getByRole('button', { name: 'Permanently delete account' });
    await expect(confirmBtn).toBeDisabled();
    await deleteAcctDlg.getByLabel(/Type your username/).fill(tempUser);
    await expect(confirmBtn).toBeEnabled();
    await confirmBtn.click();
    await expect(tp).toHaveURL(/\/login$/);
  }
});
