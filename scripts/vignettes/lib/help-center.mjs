import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

export function escapeHtml(str) {
  return String(str ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

export function sanitizeDisplayUrl(rawUrl) {
  if (!rawUrl || rawUrl === 'about:blank') return '/';
  let parsed;
  try {
    parsed = new URL(rawUrl, 'https://bout.day');
  } catch {
    return '/';
  }
  const pathname = (parsed.pathname || '/').replace(/^(\/b\/)[2-9A-HJ-NP-Z]{6}/i, '$1:code');
  const params = new URLSearchParams(parsed.search);
  if (params.has('pin')) params.set('pin', ':pin');
  const qs = params.toString().replace(/%3A/gi, ':');
  return qs ? `${pathname}?${qs}` : pathname;
}

export const REFERENCE_GUIDES = [
  {
    slug: 'quickstart',
    title: 'Bout Night Quick Start',
    category: 'Reference Guides',
    summary: 'Get from zero to a live arena scoreboard and connected NSO crew in under 5 minutes.',
    body: `
      <p>bout.day runs entirely in modern browsers—no local server installs or LAN IP configuration required.</p>
      <ol class="guide-list">
        <li><strong>Sign in as Head NSO:</strong> Go to <code>/login</code>, create an account or sign in, and open your Dashboard.</li>
        <li><strong>Create &amp; Edit Teams &amp; Sponsors:</strong> Add Home and Away teams with hex colors and skater rosters (<code>number name</code> per line)—use <strong>Edit roster</strong> anytime to update saved teams. Optionally upload PNG/WebP/JPEG sponsor banners or intermission slides.</li>
        <li><strong>Create the Bout:</strong> Pick Home/Away, venue, and sanctioning body, then open the <strong>Head NSO Hub</strong>. Need a last-minute skater added before Jam 1? Tap <strong>Edit rosters</strong> right inside the Hub.</li>
        <li><strong>Onboard Your Crew:</strong> Tap <strong>Show QR</strong> or share the join link and 6-digit PIN from the HNSO Hub. Volunteers pick their station—no accounts needed—and tap <em>Request station</em>. Approve them in one tap.</li>
        <li><strong>Launch Venue Displays:</strong> Click any Display chip (<strong>Arena TV</strong>, <strong>Projector</strong>, <strong>Low-res LED</strong>, or <strong>OBS overlay</strong>) to open full-screen displays in a new tab.</li>
      </ol>
    `,
  },
  {
    slug: 'nso-roles',
    title: 'NSO Roles & Alternate Views',
    category: 'Reference Guides',
    summary: 'How bout.day maps official flat-track NSO positions, split vs. solo consoles, optional eJT, and HNSO safe peek.',
    body: `
      <p>bout.day supports both full-crew staffing and small-league solo operators, organized into the three official flat-track officiating categories:</p>
      <h3>Score &amp; Clocks</h3>
      <ul class="guide-list">
        <li><strong>Scoreboard Operator (<code>sbo</code>):</strong> Holds the Master Clock lease—runs Start/End Jam (<code>Space</code>, guarded while a timeout is active), Official &amp; Team Timeouts (<code>T</code>), Official Reviews, Undo (<code>Z</code>), Period Clock edits (<code>↑/↓</code> while stopped), <strong>Overtime</strong>, and <strong>Additional Jam</strong>.</li>
        <li><strong>Jam Timer (<code>jt</code> — Read-only or Active eJT):</strong> Defaults to a zero-login <strong>Read-only</strong> infield clock with synced 5-second lineup cues (visual + optional beep/vibrate). Crews that prefer CRG-style infield control can claim &amp; approve <strong>Jam Timer (eJT)</strong> to unlock thumb-friendly Start/End Jam, Official Timeout, and Undo buttons on their phone.</li>
        <li><strong>Scorekeeper — Home (<code>sk1</code>), Away (<code>sk2</code>), or Both Teams (<code>sk</code>):</strong> Run two dedicated scorekeepers or a single solo scorekeeper with side-by-side/stacked <code>0–4</code> quick-score decks, Lead/Lost/Call-off/Injury toggles, Star Pass (and Clear Star Pass), and Remove Trip.</li>
      </ul>
      <h3>Penalties &amp; Lineup</h3>
      <ul class="guide-list">
        <li><strong>Penalty Tracker — Both Teams (<code>pt</code>), Home (<code>pt1</code>), or Away (<code>pt2</code>):</strong> Zero-scroll 3-tab entry matching ref call order—<strong>By Team</strong> (<em>Team → # → Code</em>), <strong>By Number</strong> (<em># → Team → Code</em>), or <strong>By Penalty</strong> (<em>Code → # → Team</em>). Includes a <strong>20-second quick Edit &amp; Undo</strong> bar right after each entry.</li>
        <li><strong>Lineup Trackers — Both Teams (<code>plt</code>), Home (<code>plt1</code>), or Away (<code>plt2</code>):</strong> Track lineups for one team or both teams via tap-to-open or press-slide-release <strong>[Jammer | Blocker | Pivot]</strong> picker, record jam-stopping <strong>Injury (Sit 3)</strong> sit-outs, and display an automatic <strong>Forfeit warning</strong> if fewer than 6 eligible skaters remain.</li>
      </ul>
      <h3>Penalty Box &amp; Head NSO</h3>
      <ul class="guide-list">
        <li><strong>Penalty Box Timer (<code>pbt</code>):</strong> Side-by-side Home/Away boxes with live 30-second countdowns, audio Stand/Done cues, +1/−1 penalties, <strong>Pause/Resume</strong>, <strong>3rd-Blocker In Queue (<code>Queued</code>)</strong>, automatic <strong>Jammer Swap</strong> shortening/release, between-jams <strong>Box Substitution (<code>Sub</code>)</strong>, and one-tap Release.</li>
        <li><strong>Head NSO (<code>hnso</code>):</strong> Zero-scroll Mission Control Hub with <strong>Show QR</strong> onboarding, <strong>Read-only peek</strong> + explicit <strong>Take control</strong> lockout switch, <strong>All Penalties</strong> inline audit/editor, <strong>Edit rosters</strong> (pre-bout or live), and <strong>Remove skater</strong> (expulsion, safety/medical, or foul-out).</li>
      </ul>
    `,
  },
  {
    slug: 'displays-and-obs',
    title: 'Arena, Projector, LED & OBS Displays',
    category: 'Reference Guides',
    summary: 'Exact URLs and modes for TVs, gym projectors, low-res rink LED walls, and OBS streams.',
    body: `
      <p>Every spectator and venue display shares one route—<code>/b/:code</code>—with opt-in display modes and high-contrast jersey support (including Black vs. White scrimmages):</p>
      <ul class="guide-list">
        <li><strong>Fans (Phone &amp; Tablet):</strong> <code>/b/:code</code> — Zero-scroll live scoreboard with team-colored glows, live momentum bar, sponsor banner, and an optional <em>Penalties</em> modal button.</li>
        <li><strong>Arena TV (1080p / 4K):</strong> <code>/b/:code?mode=arena</code> — Full-viewport obsidian jumbotron with live jam progress bar, 60-foot condensed typography, a <em>Follow live</em> QR footer, and automatic intermission/timeout sponsor takeovers.</li>
        <li><strong>Gym Projector:</strong> <code>/b/:code?mode=projector</code> — Pure <code>#ffffff</code> bright canvas with bold <code>#000000</code> type, framed color bars (keeping even white jerseys clearly visible), and a <em>Follow live</em> QR footer so overhead gym lights never wash out the wall.</li>
        <li><strong>Low-Res LED Matrix (640×360 / 800×480):</strong> <code>/b/:code?mode=led</code> — Pure black, oversized digits, zero secondary clutter, no sponsor ads.</li>
        <li><strong>OBS Lower-Third:</strong> <code>/b/:code?mode=overlay&amp;sponsors=1&amp;lower-third</code> — Transparent Browser Source with a sleek floating glass scorebug and optional top-right sponsor bug.</li>
        <li><strong>OBS Corner Bug:</strong> <code>/b/:code?mode=overlay&amp;sponsors=1&amp;corner-bug</code> — Compact stacked TV-style corner scorebug (Home row, Away row, compact clock bar).</li>
      </ul>
    `,
  },
  {
    slug: 'failover-and-statsbook',
    title: 'Offline Failover & StatsBook Export',
    category: 'Reference Guides',
    summary: 'How bout.day handles Wi-Fi hiccups, dead SBO batteries, and post-bout StatsBook .xlsx export.',
    body: `
      <ul class="guide-list">
        <li><strong>Installable Offline-Ready PWA:</strong> Install bout.day to any phone or tablet home screen. The app shell and broadcast fonts are cached locally so venue Wi-Fi blips never white-screen a console.</li>
        <li><strong>Brief Wi-Fi Drops:</strong> Every NSO console buffers taps in an IndexedDB FIFO outbox with idempotency keys and displays a <code>N queued</code> badge until connectivity returns, then flushes automatically in order.</li>
        <li><strong>Master Clock Transfer:</strong> If the SBO's tablet dies, a spare device scans the join link and requests <em>Scoreboard Operator</em>. Approving it bumps the station lease epoch—immediately demoting the old device to read-only <em>Standby</em> so two clocks can never conflict.</li>
        <li><strong>StatsBook Export:</strong> Once Regulation (or Overtime) ends, tap <strong>Finalize bout</strong> in the HNSO Hub to lock all stations, then tap <strong>Export StatsBook</strong> to generate and download the populated <code>.xlsx</code> workbook.</li>
      </ul>
    `,
  },
  {
    slug: 'faq',
    title: 'Frequently Asked Questions',
    category: 'Reference Guides',
    summary: 'Quick answers on accounts, ad-free officiating, rules flexibility, offline support, and simultaneous bouts.',
    body: `
      <h3>Do volunteer NSOs need accounts?</h3>
      <p>No. Only the Head NSO signs in to create teams and bouts. Volunteers scan the bout QR code or link, enter their name and 6-digit PIN, pick a station, and wait for 1-tap HNSO approval.</p>
      <h3>Does bout.day work for scrimmages, non-WFTDA leagues, or future rule changes?</h3>
      <p>Yes. Human officials enforce the rules—bout.day records what officials decided using configurable ruleset defaults and visual cues rather than locking out NSOs on early whistles, call-offs, or star passes.</p>
      <h3>Do sponsor ads ever appear on NSO screens?</h3>
      <p>Never. All <code>/b/:code/nso/*</code> routes and <code>?mode=led</code> are strictly ad-free.</p>
      <h3>Can we run multiple bouts at the same time?</h3>
      <p>Yes. Every bout has its own short code, PIN, station leases, and real-time channel—multiple tracks can run simultaneously without interfering.</p>
    `,
  },
];

export function getHelpCss() {
  return `:root {
  color-scheme: dark;
  --bg: #0b0e15;
  --surface: #141925;
  --surface-2: #1d2435;
  --line: #2b344a;
  --text: #f8fafc;
  --muted: #94a3b8;
  --accent: #22d3ee;
  --ok: #4ade80;
  --warn: #fbbf24;
  --radius: 12px;
  --font-display: 'Barlow Condensed', 'Arial Narrow', system-ui, sans-serif;
  --font: 'Inter', system-ui, -apple-system, sans-serif;
  --mono: 'JetBrains Mono', ui-monospace, monospace;
}
* { box-sizing: border-box; }
body {
  margin: 0;
  background: var(--bg);
  color: var(--text);
  font-family: var(--font);
  line-height: 1.55;
}
a { color: var(--accent); text-underline-offset: 0.2em; }
code { font-family: var(--mono); font-size: 0.88em; background: var(--surface-2); padding: 0.12rem 0.4rem; border-radius: 6px; }
.layout { display: grid; grid-template-columns: 260px 1fr; min-block-size: 100dvh; }
.sidebar {
  position: sticky; top: 0; block-size: 100dvh; overflow-y: auto;
  background: var(--surface); border-inline-end: 1px solid var(--line); padding: 1.25rem 1rem;
  display: grid; align-content: start; gap: 1.15rem;
}
.brand { display: flex; align-items: center; justify-content: space-between; gap: 0.5rem; text-decoration: none; color: var(--text); }
.brand strong { font-family: var(--font-display); font-size: 1.65rem; letter-spacing: 0.04em; text-transform: uppercase; }
.nav-group { display: grid; gap: 0.25rem; }
.nav-label { font-family: var(--font-display); font-size: 0.82rem; font-weight: 700; text-transform: uppercase; letter-spacing: 0.12em; color: var(--muted); padding-inline: 0.5rem; margin-block-end: 0.15rem; }
.nav-link {
  display: block; padding: 0.42rem 0.6rem; border-radius: 8px; text-decoration: none; color: var(--text); font-size: 0.9rem;
}
.nav-link:hover { background: var(--surface-2); }
.nav-link.active { background: rgba(34, 211, 238, 0.14); color: var(--accent); font-weight: 600; }
.main { max-inline-size: 76rem; inline-size: 100%; margin-inline: auto; padding: 2rem 2.25rem 4rem; display: grid; gap: 1.75rem; align-content: start; }
.page-head { border-block-end: 1px solid var(--line); padding-block-end: 1rem; display: grid; gap: 0.4rem; }
.page-head h1 { margin: 0; font-family: var(--font-display); font-size: clamp(2rem, 4vw, 2.8rem); text-transform: uppercase; letter-spacing: 0.03em; line-height: 1.05; }
.page-head p { margin: 0; color: var(--muted); font-size: 1.02rem; }
.card-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(18rem, 1fr)); gap: 1rem; }
.hub-card {
  background: var(--surface); border: 1px solid var(--line); border-radius: var(--radius); overflow: hidden;
  text-decoration: none; color: var(--text); display: grid; align-content: start; transition: border-color 120ms ease;
}
.hub-card:hover { border-color: var(--accent); }
.hub-card img { inline-size: 100%; block-size: 165px; object-fit: cover; object-position: top; background: #090c12; border-block-end: 1px solid var(--line); }
.hub-card-body { padding: 0.9rem 1rem; display: grid; gap: 0.35rem; }
.hub-card h3 { margin: 0; font-family: var(--font-display); font-size: 1.3rem; text-transform: uppercase; letter-spacing: 0.03em; }
.hub-card p { margin: 0; font-size: 0.88rem; color: var(--muted); }
.step-card { background: var(--surface); border: 1px solid var(--line); border-radius: var(--radius); padding: 1.25rem; display: grid; gap: 0.9rem; }
.step-card h2 { margin: 0; font-family: var(--font-display); font-size: 1.55rem; text-transform: uppercase; letter-spacing: 0.03em; }
.step-summary { margin: 0; color: var(--muted); font-size: 0.95rem; }
.shots { display: flex; flex-wrap: wrap; gap: 1rem; align-items: flex-start; }
figure {
  margin: 0; background: var(--surface-2); border: 1px solid var(--line); border-radius: 10px;
  padding: 0.55rem; display: grid; gap: 0.45rem; max-inline-size: 100%;
}
figure img {
  display: block; max-block-size: 360px; max-inline-size: 100%; border-radius: 6px; cursor: zoom-in;
  background: repeating-conic-gradient(#262c3a 0 25%, #1a1f2b 0 50%) 0 0 / 16px 16px;
}
figcaption { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 0.4rem; font-size: 0.8rem; color: var(--muted); }
.pill { display: inline-block; padding: 0.1rem 0.5rem; border-radius: 999px; background: var(--surface); border: 1px solid var(--line); color: var(--text); font-weight: 600; font-size: 0.76rem; }
.route-tag { font-family: var(--mono); font-size: 0.74rem; color: var(--accent); }
.guide-body { background: var(--surface); border: 1px solid var(--line); border-radius: var(--radius); padding: 1.4rem 1.6rem; display: grid; gap: 0.85rem; }
.guide-body h3 { margin: 0.5rem 0 0; font-family: var(--font-display); font-size: 1.35rem; text-transform: uppercase; color: var(--accent); }
.guide-list { margin: 0; padding-inline-start: 1.25rem; display: grid; gap: 0.55rem; }
dialog.lightbox {
  background: rgba(8, 10, 16, 0.94); border: 1px solid var(--line); border-radius: var(--radius);
  padding: 1rem; max-inline-size: 95vw; max-block-size: 95dvh; color: var(--text);
}
dialog.lightbox::backdrop { background: rgba(0, 0, 0, 0.8); backdrop-filter: blur(4px); }
dialog.lightbox img { display: block; max-inline-size: 90vw; max-block-size: 82dvh; margin-inline: auto; border-radius: 8px; }
dialog.lightbox .lb-bar { display: flex; justify-content: space-between; align-items: center; gap: 1rem; margin-block-start: 0.65rem; font-size: 0.9rem; color: var(--muted); }
dialog.lightbox button { background: var(--surface-2); color: var(--text); border: 1px solid var(--line); border-radius: 8px; padding: 0.35rem 0.8rem; cursor: pointer; }
@media (width <= 820px) {
  .layout { grid-template-columns: 1fr; }
  .sidebar { position: static; block-size: auto; border-inline-end: none; border-block-end: 1px solid var(--line); }
  .main { padding: 1.25rem 1rem 3rem; }
}
`;
}

export function getHelpJs() {
  return `const dlg = document.createElement('dialog');
dlg.className = 'lightbox';
dlg.innerHTML = '<img alt=""><div class="lb-bar"><span class="lb-cap"></span><button type="button">Close (Esc)</button></div>';
document.body.appendChild(dlg);
const lbImg = dlg.querySelector('img');
const lbCap = dlg.querySelector('.lb-cap');
dlg.querySelector('button').addEventListener('click', () => dlg.close());
dlg.addEventListener('click', (e) => { if (e.target === dlg) dlg.close(); });
document.addEventListener('click', (e) => {
  const img = e.target.closest('figure img');
  if (!img) return;
  lbImg.src = img.src;
  lbImg.alt = img.alt;
  lbCap.textContent = img.closest('figure')?.querySelector('figcaption')?.textContent?.trim() ?? img.alt;
  dlg.showModal();
});
`;
}

function renderShell({ activeSlug, title, chapters, content }) {
  const guideLinks = REFERENCE_GUIDES.map(
    (g) => `<a class="nav-link ${activeSlug === g.slug ? 'active' : ''}" href="${g.slug}.html">${escapeHtml(g.title)}</a>`,
  ).join('\n');
  const walkLinks = chapters
    .map(
      (c) => `<a class="nav-link ${activeSlug === c.slug ? 'active' : ''}" href="${c.slug}.html">${escapeHtml(c.shortTitle || c.title)}</a>`,
    )
    .join('\n');
  return `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>${escapeHtml(title)} — bout.day Help</title>
  <link rel="stylesheet" href="walkthrough.css" />
</head>
<body>
  <div class="layout">
    <aside class="sidebar">
      <a class="brand" href="index.html"><strong>bout.day Help</strong></a>
      <a class="nav-link" href="/">← Back to bout.day</a>
      <nav class="nav-group" aria-label="Reference Guides">
        <span class="nav-label">Reference Guides</span>
        <a class="nav-link ${activeSlug === 'index' ? 'active' : ''}" href="index.html">Help Center Hub</a>
        ${guideLinks}
      </nav>
      <nav class="nav-group" aria-label="Visual Walkthroughs">
        <span class="nav-label">Visual Walkthroughs</span>
        ${walkLinks}
      </nav>
    </aside>
    <main class="main">${content}</main>
  </div>
  <script src="walkthrough.js"></script>
</body>
</html>
`;
}

export function writeHelpCenter(outDir, chapters, findings) {
  mkdirSync(outDir, { recursive: true });
  writeFileSync(join(outDir, 'walkthrough.css'), getHelpCss());
  writeFileSync(join(outDir, 'walkthrough.js'), getHelpJs());

  // 1. Reference guide pages
  for (const g of REFERENCE_GUIDES) {
    const content = `
      <header class="page-head">
        <h1>${escapeHtml(g.title)}</h1>
        <p>${escapeHtml(g.summary)}</p>
      </header>
      <article class="guide-body">${g.body}</article>
    `;
    writeFileSync(join(outDir, `${g.slug}.html`), renderShell({ activeSlug: g.slug, title: g.title, chapters, content }));
  }

  // 2. Visual walkthrough pages (one per chapter)
  for (const c of chapters) {
    const stepsHtml = c.steps
      .map(
        (s, idx) => `
      <section class="step-card">
        <h2>${idx + 1}. ${escapeHtml(s.title)}</h2>
        ${s.summary ? `<p class="step-summary">${escapeHtml(s.summary)}</p>` : ''}
        <div class="shots">
          ${s.shots
            .map(
              (x) => `<figure>
                <img src="${escapeHtml(x.relPath)}" alt="${escapeHtml(x.name)}" loading="lazy" />
                <figcaption>
                  <span class="pill">${escapeHtml(x.name)}</span>
                  ${x.route ? `<span class="route-tag">${escapeHtml(x.route)}</span>` : ''}
                </figcaption>
              </figure>`,
            )
            .join('\n')}
        </div>
      </section>`,
      )
      .join('\n');

    const content = `
      <header class="page-head">
        <h1>${escapeHtml(c.title)}</h1>
        <p>${escapeHtml(c.summary)}</p>
      </header>
      ${stepsHtml}
    `;
    writeFileSync(join(outDir, `${c.slug}.html`), renderShell({ activeSlug: c.slug, title: c.title, chapters, content }));
  }

  // 3. Help Center Hub (index.html)
  const walkCards = chapters
    .map((c) => {
      const thumb = c.steps.flatMap((s) => s.shots).find((x) => !x.name.includes('scrolled')) ?? c.steps[0]?.shots[0];
      return `<a class="hub-card" href="${c.slug}.html">
        ${thumb ? `<img src="${escapeHtml(thumb.relPath)}" alt="${escapeHtml(c.title)}" loading="lazy" />` : ''}
        <div class="hub-card-body">
          <h3>${escapeHtml(c.shortTitle || c.title)}</h3>
          <p>${escapeHtml(c.summary)}</p>
        </div>
      </a>`;
    })
    .join('\n');

  const guideCards = REFERENCE_GUIDES.map(
    (g) => `<a class="hub-card" href="${g.slug}.html">
      <div class="hub-card-body">
        <h3>${escapeHtml(g.title)}</h3>
        <p>${escapeHtml(g.summary)}</p>
      </div>
    </a>`,
  ).join('\n');

  const hubContent = `
    <header class="page-head">
      <h1>bout.day Help Center</h1>
      <p>Live roller derby scoreboards, NSO consoles, and venue displays—verified automatically from real multi-device browser walkthroughs.</p>
    </header>
    <section class="stack">
      <h2>Visual Walkthroughs</h2>
      <div class="card-grid">${walkCards}</div>
    </section>
    <section class="stack">
      <h2>Reference Guides</h2>
      <div class="card-grid">${guideCards}</div>
    </section>
  `;
  writeFileSync(join(outDir, 'index.html'), renderShell({ activeSlug: 'index', title: 'Help Center', chapters, content: hubContent }));
  writeFileSync(join(outDir, 'manifest.json'), JSON.stringify({ chapters: chapters.map((c) => ({ slug: c.slug, title: c.title, steps: c.steps.length })), findings }, null, 2));
}
