import { test, expect } from '../../web/node_modules/@playwright/test/index.mjs';
import { Walkthrough } from './walkthrough.mjs';
import {
  assertNoQaFindings,
  setupChapterBout,
  STATSBOOK_TEMPLATE_AVAILABLE,
  VIEWPORTS,
  WALKTHROUGH_DIR,
} from './lib/bout-fixture.mjs';

test('tied Period 2 overtime tiebreaker, HNSO finalize lock, and StatsBook .xlsx export', async ({ browser }) => {
  const wt = new Walkthrough(WALKTHROUGH_DIR);
  const { hnso, claim, arena, fan, sbo } = await setupChapterBout(
    browser,
    wt,
    'overtime-and-statsbook',
    {
      title: 'Overtime, Final & StatsBook Export',
      shortTitle: 'Overtime & StatsBook',
      phase: 'Post-Bout',
      summary: 'Record overtime or an additional jam, confirm final scores, then export the StatsBook and private audit trail.',
    },
    {
      title: 'Overtime & StatsBook',
      homeColor: '#f97316',
      awayColor: '#06b6d4',
    },
  );
  const sk = await claim(VIEWPORTS.tablet, 'sk', 'Casey');

  // Play Period 1 to a 4-4 tie
  await sbo.page.getByRole('button', { name: 'Start jam' }).click();
  await expect(arena.getByText(/Period 1 · Jam 1 · Jam/)).toBeVisible();
  const homeCard = sk.page.locator('.scorer-card.home');
  const awayCard = sk.page.locator('.scorer-card.away');
  await homeCard.getByRole('button', { name: 'Lead' }).click();
  await homeCard.getByRole('button', { name: 'Next trip' }).click();
  await expect(homeCard).toContainText('Trip 2:');
  await homeCard.getByLabel('Enter points').fill('5');
  await homeCard.getByLabel('Enter points').blur();
  await expect(homeCard.getByText(/5 points exceeds/)).toBeVisible();
  await homeCard.getByRole('button', { name: '+1 point', exact: true }).click();
  await expect(homeCard.getByText(/6 points exceeds/)).toBeVisible();
  await homeCard.getByRole('button', { name: '4', exact: true }).click();
  await awayCard.getByRole('button', { name: 'Next trip' }).click();
  await awayCard.getByRole('button', { name: '4', exact: true }).click();
  await expect(arena.getByTestId('score-home')).toHaveText('4');
  await expect(arena.getByTestId('score-away')).toHaveText('4');
  await sbo.page.getByRole('button', { name: 'End jam' }).click();

  const runDownPeriod = async () => {
    await sbo.page.getByRole('button', { name: 'Official timeout' }).click();
    await expect(sbo.page.getByRole('button', { name: 'Start jam' })).toBeDisabled();
    await sbo.page.getByRole('textbox', { name: 'Period clock' }).fill('0:00');
    await sbo.page.getByRole('button', { name: 'Set', exact: true }).click();
    await expect(fan.getByText(/^0:00$/).first()).toBeVisible();
    await sbo.page.getByRole('button', { name: 'End timeout' }).click();
  };

  await runDownPeriod();
  await expect(fan.locator('.phase-line', { hasText: 'Intermission' })).toBeVisible();

  // Start Period 2 and run it down still tied 4-4 -> Overtime & Additional Jam unlock
  await expect(async () => {
    const startBtn = sbo.page.getByRole('button', { name: 'Start jam' });
    if ((await startBtn.isVisible()) && (await startBtn.isEnabled())) await startBtn.click();
    await expect(arena.getByText(/Period 2 · Jam 1 · Jam/)).toBeVisible({ timeout: 2_000 });
  }).toPass({ timeout: 35_000 });
  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await runDownPeriod();

  await expect(sbo.page.getByRole('button', { name: 'Overtime' })).toBeVisible();
  await expect(sbo.page.getByRole('button', { name: 'Additional jam' })).toBeVisible();
  await wt.step(
    'Record the officials’ decision after regulation',
    { sbo: sbo.page, arena },
    {
      summary: 'Start Overtime after regulation. Confirm if scores differ. Use Additional jam during lineup, at a timeout, after a timeout or between periods to stay in the current period.',
      roles: ['sbo-jt'],
    },
  );

  // Enter Overtime (60s lineup, no Lead Jammer, immediate scoring on Trip 1)
  await sbo.page.getByRole('button', { name: 'Overtime' }).click();
  await expect(arena.locator('.phase-line')).toContainText('Lineup');
  await expect(async () => {
    const startBtn = sbo.page.getByRole('button', { name: 'Start jam' });
    if ((await startBtn.isVisible()) && (await startBtn.isEnabled())) await startBtn.click();
    await expect(arena.locator('.phase-line')).toHaveText(/Period 2 · Jam 2 · Jam/, { timeout: 2_000 });
  }).toPass({ timeout: 75_000 });

  await expect(sk.page.locator('.phase-line')).toHaveText(/Period 2 · Jam 2 · Jam/);
  await expect(homeCard.getByText(/Trip 1: 0 pts/)).toBeVisible();
  await homeCard.getByRole('button', { name: '4', exact: true }).click();
  await expect(arena.getByTestId('score-home')).toHaveText('8');
  await expect(arena.getByTestId('score-away')).toHaveText('4');
  await wt.step(
    'Overtime Jam: immediate Trip 1 scoring breaks the tie (8–4)',
    { sk: sk.page, arena, phone: fan },
    {
      summary: 'WFTDA Overtime runs a 60-second lineup with no Lead Jammer and immediate scoring on Trip 1—Home scores 4 to take the 8–4 lead.',
      roles: ['scorekeeper', 'sbo-jt'],
    },
  );

  await sbo.page.getByRole('button', { name: 'End jam' }).click();
  await expect(fan.getByText(/Final/).first()).toBeVisible();
  await wt.step(
    'Overtime ends with Home winning 8–4 (Unofficial Final)',
    { sbo: sbo.page, arena, phone: fan },
    {
      summary: 'Ending the tiebreaker jam moves all displays to Final while still allowing the HNSO to audit penalties before locking the bout.',
      roles: ['sbo-jt', 'displays'],
    },
  );

  // HNSO Finalize bout -> locks all stations -> Export StatsBook .xlsx
  await expect(sbo.page.getByRole('button', { name: 'Overtime' })).toBeVisible();
  await hnso.getByRole('button', { name: 'Finalize bout' }).click();
  await hnso.getByRole('dialog').getByRole('button', { name: 'Finalize' }).click();
  await expect(hnso.getByRole('button', { name: 'Export StatsBook' })).toBeVisible();
  for (const format of ['json', 'csv']) {
    await hnso.getByLabel('Audit format').selectOption(format);
    const download = hnso.waitForEvent('download');
    await hnso.getByRole('button', { name: 'Export Audit Trail' }).click();
    expect((await download).suggestedFilename()).toContain(`-audit.${format}`);
  }
  await wt.step('Export the private bout audit trail', { hnso }, {
    summary: 'Select JSON or CSV and tap Export Audit Trail during play or after sign-off. Keep the file private: it includes crew identities, score corrections and review notes.',
    roles: ['hnso'],
  });

  await expect(sk.page.locator('output.standby')).toHaveText('This bout is final. Commands are closed.', { timeout: 25_000 });
  await expect(sk.page.getByRole('button', { name: 'Next trip' })).toHaveCount(0);

  const uploadPath = process.env.JAMLINE_TEST_STATSBOOK_TEMPLATE;
  const templateLink = hnso.getByRole('link', { name: 'Manage StatsBook template' });
  await expect(templateLink).toBeVisible();
  if (uploadPath) {
    const finalizedURL = hnso.url();
    await templateLink.click();
    await hnso.getByLabel(/Blank workbook/).setInputFiles(uploadPath);
    await hnso.getByRole('button', { name: 'Upload template' }).click();
    await expect(hnso.getByText('Blank StatsBook saved.')).toBeVisible();
    await hnso.reload();
    await expect(hnso.getByRole('button', { name: 'Replace template' })).toBeVisible();
    await hnso.goto(finalizedURL);
  }
  const configured = !!uploadPath || STATSBOOK_TEMPLATE_AVAILABLE;
  if (configured) {
    await hnso.getByRole('button', { name: 'Export StatsBook' }).click();
    await expect(hnso.getByText('StatsBook ready')).toBeVisible({ timeout: 15_000 });
    const dl = hnso.getByRole('link', { name: 'Download StatsBook' });
    await expect(dl).toBeVisible();
    const res = await hnso.request.get(await dl.getAttribute('href'));
    expect(res.status()).toBe(200);
    expect((await res.body()).subarray(0, 2).toString('ascii')).toBe('PK');
  }
  await wt.step(
    configured ? 'Bout finalized, stations locked, and StatsBook ready' : 'Bout finalized with the StatsBook setup link',
    { hnso, 'sk-locked': sk.page, arena, phone: fan },
    {
      summary: 'Finalizing the bout locks every NSO station against post-bout edits. Installations with a configured workbook can export a StatsBook for sanctioning submission.',
      roles: ['hnso', 'scorekeeper', 'displays'],
    },
  );

  wt.write();
  assertNoQaFindings(wt);
  if (!process.env.JAMLINE_BASE_URL) {
    await verifyStatsbookRetry(hnso, configured, {
      reply: { status: 503, json: { error: 'STATSBOOK_SUBMISSION_FAILED', message: 'could not queue the StatsBook export, try again' } },
      message: 'could not queue the StatsBook export',
    });
    await verifyStatsbookRetry(hnso, configured, {
      reply: { status: 502, contentType: 'text/html', body: '<p>Bad gateway</p>' },
      message: 'HTTP 502',
      dropFirstRead: true,
    });
    await verifyStatsbookRetry(hnso, configured, { message: /failed to fetch/i });
  }
});

async function verifyStatsbookRetry(hnso, configured, { reply, message, dropFirstRead = false }) {
  const statsbookPath = '**/api/bouts/*/statsbook';
  let reads = 0;
  await hnso.route(statsbookPath, (route) => {
    if (route.request().method() === 'POST') return reply ? route.fulfill(reply) : route.abort();
    if (++reads === 1 && dropFirstRead) return route.abort();
    return route.fulfill({ json: { status: 'failed' } });
  });
  await hnso.getByRole('button', { name: /^(Export StatsBook|Retry StatsBook export)$/ }).click();
  await expect(hnso.getByRole('alert')).toContainText(message);
  await expect(hnso.getByRole('link', { name: 'Download StatsBook' })).toHaveCount(0);
  await expect(hnso.getByText('StatsBook failed', { exact: true })).toBeVisible();
  await hnso.unroute(statsbookPath);
  await hnso.getByRole('button', { name: 'Retry StatsBook export' }).click();
  if (configured) {
    await expect(hnso.getByRole('link', { name: 'Download StatsBook' })).toBeVisible({ timeout: 15_000 });
  } else {
    await expect(hnso.getByRole('alert')).toContainText('upload a blank StatsBook template');
  }
}
