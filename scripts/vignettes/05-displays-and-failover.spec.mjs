import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { Walkthrough } from './walkthrough.mjs';
import { assertNoQaFindings, setupBout, VIEWPORTS, WALKTHROUGH_DIR } from './lib/bout-fixture.mjs';

test('all venue/broadcast displays, intermission sponsors, offline outbox flush, and SBO master clock handoff', async ({ browser }) => {
  const wt = new Walkthrough(WALKTHROUGH_DIR);

  const { code, claim, device } = await setupBout(browser, {
    title: 'Displays & Failover',
    homeColor: '#e94b5a',
    awayColor: '#3fa7ff',
    withSponsors: true,
  });

  const fans = {
    phone: (await device(VIEWPORTS.phone, `/b/${code}`)).page,
    tablet: (await device(VIEWPORTS.tablet, `/b/${code}`)).page,
    arena: (await device(VIEWPORTS.wide, `/b/${code}?mode=arena`)).page,
    obs: (await device(VIEWPORTS.wide, `/b/${code}?mode=overlay&sponsors=1&lower-third`)).page,
  };
  for (const page of Object.values(fans)) await expect(page.getByTestId('score-home')).toHaveText('0');
  await expect(fans.phone.getByTestId('sponsor-banner')).toBeVisible();

  const sbo = await claim(VIEWPORTS.tablet, 'sbo', 'Alex');
  const sk1 = await claim(VIEWPORTS.phone, 'sk1', 'Sam');
  const pt = await claim(VIEWPORTS.tablet, 'pt', 'Pat');
  const pbt = await claim(VIEWPORTS.tablet, 'pbt', 'Bo');

  // Seed live Jam 1 state: Home Lead + 4 pts, Away #7 penalty & seated in box
  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(fans.phone.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();
  await sk1.page.getByRole('button', { name: 'Lead' }).click();
  await sk1.page.getByRole('button', { name: 'Next trip' }).click();
  await sk1.page.getByRole('button', { name: '4', exact: true }).click();
  for (const page of Object.values(fans)) await expect(page.getByTestId('score-home')).toHaveText('4');

  await pt.page.locator('.pt-team-card.away').getByRole('button', { name: /^7/ }).click();
  await pt.page.getByRole('button', { name: /^B Back block$/ }).click();
  await pbt.page.locator('.box-card.away .nso-grid.skaters').getByRole('button', { name: /^7\b/ }).click();
  await expect(fans.tablet.getByText(/^Box /)).toBeVisible();

  // =========================================================================
  // CHAPTER 6: Venue Displays & Broadcast Overlays
  // =========================================================================
  wt.chapter('displays-and-broadcast', {
    title: 'Venue Displays & Broadcast Overlays',
    shortTitle: 'Displays & Broadcast',
    phase: 'Venue & Fans',
    summary: 'Every spectator, arena, projector generation, and stream mode from one /b/:code URL: Arena TV, Projector (Dark Laser, Bright Gym Lamp, and 4:3 XGA Classic), Low-res LED, OBS Lower-Third & Corner Bug, Fan Phone + Penalties modal, and Intermission sponsors.',
  });

  const projectorDark = await device(VIEWPORTS.projector, `/b/${code}?mode=projector`);
  const projectorLight = await device(VIEWPORTS.projector, `/b/${code}?mode=projector&light`);
  const projectorClassic = await device(VIEWPORTS.projectorXga, `/b/${code}?mode=projector&classic`);
  const led = await device(VIEWPORTS.led, `/b/${code}?mode=led`);
  const obsCorner = await device(VIEWPORTS.wide, `/b/${code}?mode=overlay&sponsors=1&corner-bug`);
  await expect(projectorDark.page.getByTestId('score-home')).toHaveText('4');
  await expect(projectorLight.page.getByTestId('score-home')).toHaveText('4');
  await expect(projectorClassic.page.getByTestId('score-home')).toHaveText('4');
  await expect(led.page.getByTestId('score-home')).toHaveText('4');
  await expect(obsCorner.page.getByTestId('score-home')).toHaveText('4');

  await wt.step(
    'Arena TV (1080p) and Low-res LED (640×360)',
    { arena: fans.arena, led: led.page },
    {
      summary: 'Open full-screen displays in any browser tab: obsidian Arena TV for 1080p/4K screens and ad-free oversized digits for low-res LED walls.',
      roles: ['displays', 'hnso'],
    },
  );
  await wt.step(
    'Projector Views Across Generations: Dark Laser, Bright Gym Lamp, and 4:3 XGA Classic',
    {
      'projector-dark': projectorDark.page,
      'projector-light': projectorLight.page,
      'projector-classic-4x3': projectorClassic.page,
    },
    {
      summary: 'Match your venue hardware: flat #000 Dark for modern laser projectors and dimmed rinks, #fff Bright Gym for older lamp DLP/3LCD projectors under overhead lights, and 4:3 Classic (1024×768) for legacy soft-optics halls. Append &swap=1 on any display to flip team sides.',
      roles: ['displays', 'hnso'],
    },
  );
  await wt.step(
    'OBS Broadcast Overlays: Lower-Third & Stacked Corner Bug',
    { obs: fans.obs, 'obs-corner': obsCorner.page },
    {
      summary: 'Transparent Browser Sources drop straight into OBS Studio with a floating lower-third glass scorebug or a compact stacked TV corner bug.',
      roles: ['displays'],
    },
  );

  await wt.step(
    'Fan live scoreboard (zero-scroll)',
    { fan: fans.phone },
    {
      summary: 'Fans scan the QR code on the venue display to follow live scores, clocks, box status, and sponsor banners on their own device without downloading an app.',
      roles: ['displays'],
    },
  );
  await fans.phone.getByRole('button', { name: /Penalties/ }).click();
  await expect(fans.phone.getByRole('dialog')).toBeVisible();
  await wt.step(
    'Fan Phone optional Penalties & Jam modal',
    { 'phone-penalties-modal': fans.phone },
    {
      summary: 'Spectators can tap Penalties to inspect live skater penalty counts without cluttering the primary zero-scroll scoreboard.',
      roles: ['displays'],
    },
  );
  await fans.phone.getByRole('button', { name: 'Close' }).click();

  await projectorDark.context.close();
  await projectorLight.context.close();
  await projectorClassic.context.close();
  await led.context.close();
  await obsCorner.context.close();

  // =========================================================================
  // CHAPTER 7: Offline Failover & Clock Handoff
  // =========================================================================
  wt.chapter('failover-and-recovery', {
    title: 'Offline Failover & Clock Handoff',
    shortTitle: 'Offline & Failover',
    phase: 'Resilience',
    summary: 'IndexedDB offline outbox buffering & auto-flush on Wi-Fi drop, plus zero-downtime SBO Master Clock transfer to a spare tablet.',
  });

  await sk1.context.setOffline(true);
  await sk1.page.getByRole('button', { name: 'Next trip' }).click();
  await sk1.page.getByRole('button', { name: '3', exact: true }).click();
  await expect(sk1.page.getByText(/queued/)).toBeVisible();
  await wt.step(
    'Scorekeeper offline: taps buffered locally in IndexedDB outbox',
    { 'sk1-offline': sk1.page },
    {
      summary: 'If venue Wi-Fi drops, officials keep tapping normally—actions queue locally in FIFO order with idempotency keys and a visible queued counter.',
      roles: ['scorekeeper', 'hnso'],
    },
  );

  await sk1.context.setOffline(false);
  for (const page of Object.values(fans)) await expect(page.getByTestId('score-home')).toHaveText('7');
  await wt.step(
    'Scorekeeper back online: queued taps flush automatically to all displays',
    { phone: fans.phone, sk1: sk1.page },
    {
      summary: 'As soon as connectivity returns, buffered taps flush in exact order and update every venue and fan scoreboard to 7 without duplicate points.',
      roles: ['scorekeeper', 'displays'],
    },
  );

  const spare = await claim(VIEWPORTS.tablet, 'sbo', 'Jordan');
  await expect(sbo.page.getByRole('alert').filter({ hasText: 'Standby' })).toBeVisible({ timeout: 22_000 });
  await expect(sbo.page.getByRole('button', { name: 'End jam' })).toHaveCount(0);
  await expect(fans.phone.getByText(/· Jam$/)).toBeVisible();
  await spare.page.getByRole('button', { name: 'End jam' }).click();
  await expect(fans.phone.getByText(/Period 1 · Jam 1 · Lineup/)).toBeVisible();
  await wt.step(
    'Zero-downtime Master Clock handoff: spare tablet takes over, old SBO demoted to Standby',
    { 'old-sbo-standby': sbo.page, 'spare-sbo-active': spare.page, phone: fans.phone },
    {
      summary: 'If an SBO device runs out of battery, approving a spare tablet transfers the Master Clock lease atomically—stale taps from the old tablet are fenced out in Standby.',
      roles: ['sbo-jt', 'hnso'],
    },
  );

  // Intermission sponsor takeover on Arena TV vs. unobstructed OBS overlay
  const clock = spare.page;
  await clock.getByRole('button', { name: 'Official timeout' }).click();
  await expect(fans.arena.getByTestId('sponsor-full')).toBeVisible();
  await expect(fans.obs.getByTestId('sponsor-full')).toHaveCount(0);
  await clock.getByRole('textbox', { name: 'Period clock' }).fill('0:00');
  await clock.getByRole('button', { name: 'Set', exact: true }).click();
  await expect(fans.phone.getByText(/^0:00$/).first()).toBeVisible();
  await clock.getByRole('button', { name: 'End timeout' }).click();
  await expect(fans.phone.locator('.phase-line', { hasText: 'Intermission' })).toBeVisible();
  await expect(fans.arena.getByTestId('sponsor-full')).toBeVisible();

  // Switch back to displays-and-broadcast? No — keep Intermission sponsor step cleanly in displays-and-broadcast by capturing it right after, or document it in displays-and-broadcast?
  // Note: capturing it in failover-and-recovery would split display shots; let's attach it cleanly as the final step of displays-and-broadcast by keeping a reference!
  wt.current = wt.chapters.find((c) => c.slug === 'displays-and-broadcast');
  await wt.step(
    'Intermission sponsor takeover on Arena TV (unobstructed OBS overlay)',
    { arena: fans.arena, obs: fans.obs, fan: fans.phone },
    {
      summary: 'During timeouts and intermission, Arena TV showcases full-screen league sponsors automatically while OBS broadcast overlays stay completely unobstructed.',
      roles: ['displays'],
    },
  );

  wt.write();
  assertNoQaFindings(wt);
});
