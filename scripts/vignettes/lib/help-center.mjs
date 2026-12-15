import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const HELP_BASE_URL = 'https://bout.day/docs/help/';

export function helpPageUrl(slug) {
  return slug === 'index' ? HELP_BASE_URL : `${HELP_BASE_URL}${slug}.html`;
}

export function escapeHtml(str) {
  return String(str ?? '')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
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

const roleGuide = (id, title, shortTitle, codes, details) => ({
  id,
  slug: `role-${id}`,
  title,
  shortTitle,
  codes: codes.split(' '),
  ...details,
});

export const ROLE_GUIDES = [
  roleGuide(
    'hnso',
    'Head NSO (HNSO)',
    'Head NSO',
    'hnso',
    {
      deviceRec: 'Laptop (Master Control, multi-monitor desk, roster edits & StatsBook export) or Tablet (roaming Crew Hub & QR onboarding). Phone works great for quick approvals and peeks.',
      summary: 'Pre-bout setup, account security (passkeys & recovery codes), Co-HNSO bout sharing, QR crew onboarding, safe read-only peek & takeover, laptop Master Control for understaffed bouts, live edits, and StatsBook export.',
      intro: [
        'Only the Head NSO signs in (password, passkey, or one-time recovery codes managed in Account & Security at /profile, where you can also permanently delete your account)—volunteers join via QR code or 6-digit PIN with zero account creation.',
        'Use Share HNSO to grant full Co-HNSO access to another bout.day account so a second official can approve crew, run Master Control, finalize, or export the StatsBook from their own Dashboard.',
        'Tap any station to inspect it read-only without interrupting the active NSO, or open Master Control on a laptop to run Clocks, Scoring, and any unfilled stations side-by-side.',
        'Use Score corrections to review changes privately with Co-HNSOs. Keep notes separate from the public scoreboard.',
      ],
      playbook: [
        'Sign in at /login (password or passkey), optionally add a passkey and save your recovery codes under /profile, then create Home and Away teams with rosters and create the bout.',
        'In the HNSO Hub, click Show QR (or share the join link + 6-digit PIN) so volunteers can request their stations; click Share HNSO to add a Co-HNSO by username if co-managing the bout.',
        'Click Approve on each incoming crew request; click any station card to Peek read-only, or click Take control to operate it yourself.',
        'Running short-staffed? Click Master Control and toggle the station panels you want side-by-side.',
        'Use Edit rosters, All Penalties, or Remove skater anytime during or after regulation for live fixes or post-bout cleanup.',
        'Open Score corrections. Filter by Team and Period / jam. Compare the trip points and team totals. Select Add note to record the decision or Refresh to see new changes.',
        'Open Finalize bout after the final whistle. Check Late (outside the correction window) and Timing uncertain (missing or unreliable entry time). Treat both as cues for review, not reasons to reject points.',
        'Choose Cancel to investigate or fix a score. Choose Finalize to lock scores and close stations. Neither flags nor an unavailable review block sign-off.',
        'Upload a blank WFTDA workbook in Account & Security. After finalization, click Export StatsBook, then Download StatsBook when ready.',
        'Reopen a finalized bout from the Dashboard to review locked stats or add notes under Score corrections. Delete unneeded bouts you own to remove them while keeping your saved teams.',
      ],
    },
  ),
  roleGuide(
    'sbo-jt',
    'Scoreboard Operator & Jam Timer (SBO / eJT)',
    'SBO & Jam Timer',
    'sbo jt',
    {
      deviceRec: 'Laptop or Tablet for SBO (laptop unlocks Space / T / Z / ↑↓ keyboard shortcuts; tablet gives large touch buttons). Phone for infield Jam Timer (jt / eJT) for one-handed grip and vibration cues.',
      summary: 'Master Clock control, keyboard shortcuts, Undo recovery, timeouts & official reviews, Overtime, active eJT infield control, and clock failover.',
      intro: [
        'SBO holds the single Master Clock lease (Space for Start/End Jam, T for Timeout, Z for Undo by default; remap any of them, including F13–F24 Stream Deck keys, under Shortcuts).',
        'Jam Timer (jt) defaults to a zero-login read-only infield clock, or can be claimed as an active eJT for thumb-friendly Start/End Jam and Undo.',
        'If an SBO device dies mid-bout, approving a spare device transfers the Master Clock lease atomically and demotes the old device to Standby.',
      ],
      playbook: [
        'Join via the bout QR/PIN and pick Scoreboard Operator (or Jam Timer / eJT on an infield phone).',
        'On the jam-starting whistle, click Start jam (or press Space) — Period and Jam clocks start together.',
        'When the jam ends, click End jam (or press Space) — the 30-second Lineup clock starts automatically.',
        'For a stoppage, click Official timeout, Team timeout, or Official review (or press T). Click End timeout when ready, then Start jam on the whistle.',
        'Hit the wrong clock button? Click Undo (or press Z) to revert the last clock transition atomically.',
        'Use Period clock / Next jam clock controls to adjust times during stoppages, End period to close a period early, and Start overtime or Additional jam when signaled by the Head Ref.',
      ],
    },
  ),
  roleGuide(
    'scorekeeper',
    'Scorekeeper (SK / SK1 / SK2)',
    'Scorekeeper',
    'sk sk1 sk2',
    {
      deviceRec: 'Phone for split single-team scoring (sk1 / sk2) so one hand stays free; Tablet or Laptop for solo Both-Teams scoring (sk) to keep both decks side-by-side without switching tabs.',
      summary: 'Solo both-teams or split Home/Away scoring decks, live left-to-right trip table, Lead/Lost/Call-Off toggles, Star Pass & Clear Star Pass, and offline outbox resilience.',
      intro: [
        'Staff two dedicated scorekeepers (sk1 Home, sk2 Away) or one solo operator (sk Both Teams) on tablet or phone.',
        'A live Jam scoring trips table sits right under the scoreboard (both teams in solo sk, or only your assigned team in sk1/sk2), building left-to-right and auto-scrolling to the latest trip column with your active trip highlighted.',
        'Brief Wi-Fi drops buffer taps locally in an IndexedDB FIFO outbox and flush in order automatically on reconnect.',
      ],
      playbook: [
        'Watch the Jam scoring trips table under the scoreboard: each jam starts both teams on Trip 1 (Init), highlighted in team color.',
        'Initial Pass: when the Jammer completes their initial pass, tap Lead if the Jam Ref signals Lead (or Lost if ineligible), then tap Next trip to move the highlight to Trip 2 (T2).',
        'Scoring Passes (2-tap rhythm): when the Jam Ref holds up points (0–4), tap that number (0, 1, 2, 3, or 4) to fill the highlighted trip — then tap Next trip as the Jammer starts their next pass so the next score lands in T3, T4, etc. instead of overwriting T2.',
        'Fixing a point count: tap a different number (0–4) while still on that trip to update it; if you tapped Next trip by mistake, tap Remove trip to step back.',
        'Tap a completed trip in the scoresheet to correct it. To fix an earlier jam, tap Correct trip, choose the jam, choose a team if you score both teams, then choose the trip. Enter the corrected points and tap Save correction.',
        'Record the points officials confirm, even after the correction window. Late changes still update the score and are flagged for Head NSO review.',
        'Star Pass: tap Star pass on the trip where the Pivot takes the star (the trip cell shows ★ and points entered afterward credit the Pivot-turned-Jammer). Tap Clear star pass to undo.',
        'Jam End: tap Call off or Injury to mark the scoresheet when signaled by the Jam Ref (Clocks ends the jam separately); you can also finish entering late points after the whistle.',
      ],
    },
  ),
  roleGuide(
    'penalty-tracker',
    'Penalty Tracker (PT / PT1 / PT2)',
    'Penalty Tracker',
    'pt pt1 pt2',
    {
      deviceRec: 'Tablet for Both-Teams tracking (pt) so both team rosters and the Needs code (?) resolver stay visible without scrolling; Phone or Tablet for single-team (pt1 / pt2).',
      summary: 'Zero-scroll 3-tab penalty entry matching referee call order, 20-second quick Undo, and automatic foul-out tracking at the bout’s ruleset limit (7 penalties by default).',
      intro: [
        'Switch between By Team (Team → # → Code), By Number (# → Team → Code), and By Penalty (Code → # → Team) depending on how refs call penalties.',
        'Not sure of the signal? Tap ? Unknown to log Team + Number immediately and resolve it from the persistent Needs code strip in 1 tap once confirmed—no HNSO needed.',
        'Every logged penalty also surfaces a 20-second quick Undo bar, and hitting the foul-out limit (7 penalties by default; 4 in Roller Derby Sevens) marks foul-out live across Lineup Trackers and the HNSO Hub.',
      ],
      playbook: [
        'Pick the entry tab that matches your ref crew: By Team (Team → # → Code), By Number (# → Team → Code), or By Penalty (Code → # → Team).',
        'Tap Team, Skater #, and Penalty Code in order — the 3rd tap logs the penalty immediately.',
        'Missed the hand signal? Tap ? Unknown as the code to record Team + # right away, then tap that entry in the Needs code strip later to assign the code in 1 tap.',
        'Wrong tap? Click Undo or Edit in the 20-second quick-fix bar right after logging.',
        'Watch for the automatic Foul-out badge at the ruleset’s foul-out limit (7 penalties by default) — it updates Lineup Trackers, PBT, and the HNSO Hub automatically.',
      ],
    },
  ),
  roleGuide(
    'lineup-tracker',
    'Lineup Tracker (PLT / PLT1 / PLT2)',
    'Lineup Tracker',
    'plt plt1 plt2',
    {
      deviceRec: 'Phone for infield single-team tracking (plt1 / plt2) — lightweight and thumb-friendly at the pivot line; Tablet for solo Both-Teams tracking (plt) to see both rosters at once.',
      summary: 'Solo or split lineup declarations with a 1-tap Jammer → Pivot → Blocker selector and warnings for injury sit-outs, foul-outs, and expulsions.',
      intro: [
        'Assign a full 5-skater lineup in 5 taps: the position bar starts on Jammer, auto-advances to Pivot after your first tap, and then stays on Blocker for the remaining skaters.',
        'Fouled-out, injured (the Injury (Sit 3) button label follows the bout’s ruleset), and expelled skaters are clearly flagged on the roster grid.',
        'Recording an Injury (Sit 3) stops the jam and tracks the sit-out automatically (3 jams by default, set by the bout’s ruleset).',
      ],
      playbook: [
        'Select your team (if running solo plt) and verify the position brush at the top starts on Jammer.',
        'Tap the Jammer on the roster grid — the brush automatically advances to Pivot.',
        'Tap the Pivot (or tap Blocker in the brush first if the team is skating without a Pivot) — the brush advances to Blocker.',
        'Tap the remaining Blockers (3 with a Pivot, 4 without); tap any assigned skater again to clear them.',
        'Check flagged skaters after picking a lineup or using Copy prev jam. Clear a mistaken pick or tap Save lineup anyway if officials confirm the lineup.',
        'If a jam stops for an injured skater, tap Injury (Sit 3) and tap the skater to record the injury and start their sit-out counter.',
      ],
    },
  ),
  roleGuide(
    'penalty-box',
    'Penalty Box Timer (PBT)',
    'Penalty Box Timer',
    'pbt',
    {
      deviceRec: 'Tablet or Laptop so Home and Away boxes, live 30-second countdowns, and the read-only PT Called Penalties feed stay side-by-side. Phone works too (stacks teams vertically).',
      summary: 'Side-by-side Home/Away 30-second countdowns, +1/-1 penalties, Stand/Release cues, 3rd-blocker Queue, Pause/Resume, Jammer Swap, and Box Substitution.',
      intro: [
        'Seat skaters directly inside each team’s box card in one tap with live 30-second timers and high-contrast STAND / DONE cues.',
        'Shows a live read-only Called Penalties feed from PT (plus amber seat cues like B+X for stacked penalties) without ever blocking PBT if PT is behind or unstaffed.',
        'Automatically queues a 3rd blocker (Queued badge), handles WFTDA Jammer Swap shortening/release, supports Pause/Resume, and transfers remaining time via Sub between jams.',
      ],
      playbook: [
        'When a skater sits in the box, tap their skater button inside their team’s box card (or tap Seat for an unidentified skater) — the 30-second timer starts automatically while a jam is running.',
        'Use the read-only Called Penalties feed from PT as a cue for penalty codes, or tap +1 / -1 on the seat card to add or remove penalties.',
        'At 10 seconds remaining, the card cues STAND — tap Stand when the skater stands (opening their blocker seat for a 3rd queued blocker).',
        'At 0:00 (DONE), or on an early release / Jammer Swap, tap Release to close the box trip.',
        'Tap Pause / Resume for standing violations or official instructions, and tap Sub between jams to transfer remaining time to a substitute skater.',
        'Check any Flagged substitute with officials. Choose another skater or tap Substitute anyway if confirmed. Skaters already seated are not listed.',
      ],
    },
  ),
  roleGuide(
    'bench-coach',
    'Bench Coach (Home / Away)',
    'Bench Coach',
    'coach1 coach2',
    {
      deviceRec: 'Tablet or Phone on the team bench: multiple approved coaches per team stay synced on live inline box timers, skater rest/penalties, and 1-tap Next Jam roster highlights.',
      summary: 'Ad-free, read-only team bench view with scoreboard clocks, inline Penalty Box countdowns, J/P/B & rest tracking, and a 1-tap team-synced Next Jam lineup planner.',
      intro: [
        'Join via the dedicated Coach QR or /b/:code/coach/join link with the bout PIN—multiple approved devices per team stay active at once without taking any NSO station lease, and each coach sees only their own team’s data.',
        'Sort the roster in 1 tap by # (default), Rest (most jams since last first), or Penalties (highest first). Skaters currently in the penalty box are highlighted in amber with their live 30-second countdown timer right on their row.',
        'Picking a skater who is in the penalty box, has 5–6 penalties, or is ineligible shows a soft inline warning without blocking your plan.',
      ],
      playbook: [
        'Scan the Coach QR (or open /b/:code/coach/join), enter your name and bout PIN, and wait for HNSO approval.',
        'Watch the top scoreboard clocks and amber inline Penalty Box countdowns right on your roster rows.',
        'Tap #, Rest, or Penalties to sort your bench by jersey number, jams rested, or penalty count.',
        'To plan the next jam, pick Jammer, Pivot, or Blocker in the position bar and tap skater rows (auto-advances Jammer → Pivot → Blocker; tap a highlighted skater again to remove, or tap Clear to reset).',
        'Your plan syncs live across all approved coaches on your team and clears automatically when the next jam starts.',
      ],
    },
  ),
  roleGuide(
    'displays',
    'Venue Displays & Broadcast (Arena / Projector / LED / OBS / Fans)',
    'Displays & Broadcast',
    'arena projector led overlay',
    {
      deviceRec: 'Laptop or Mini-PC over HDMI for Arena TV (1080p/4K), Gym Projector (1280×720+), or LED wall (640×360); OBS Browser Source on your streaming PC for overlays; Phone for fans.',
      summary: 'Every spectator, venue, and stream output from one /b/:code route: Arena TV, high-contrast Projector, Low-res LED, OBS overlays, and Fan Phone.',
      intro: [
        'Launch Arena TV (?mode=arena), bright-room Projector (?mode=projector), Low-res LED (?mode=led), or transparent OBS Browser Sources directly from the HNSO Hub.',
        'High-contrast jersey framing keeps even Black vs. White scrimmages legible across dark Arena TVs and white Projector walls.',
        'Show intermission and timeout sponsor slides on Arena TV. OBS overlays are ad-free by default. Add &sponsors=1 to the overlay URL to show the optional corner sponsor bug. LED walls and all NSO consoles stay ad-free.',
      ],
      playbook: [
        'In the HNSO Hub, click Arena TV, Projector, Low-res LED, or an OBS overlay chip to open the display URL (or copy it to your venue/streaming PC).',
        'On an arena TV or gym projector laptop, press F11 for full-screen — clocks, scores, and intermission sponsor slides update automatically.',
        'In OBS Studio, add a Browser Source using the Lower-Third or Corner Bug URL with a transparent background.',
      ],
    },
  ),
];

const ROLE_BY_ID = new Map(ROLE_GUIDES.map((r) => [r.id, r]));

export const REFERENCE_GUIDES = [
  {
    slug: 'quickstart',
    title: 'Bout Night Quick Start',
    category: 'Reference Guides',
    summary: 'Get from zero to a live arena scoreboard and connected NSO crew in under 5 minutes.',
    body: `
      <p>bout.day runs entirely in modern browsers—no local server installs or LAN IP configuration required. <strong>We don’t want your Personal Information:</strong> Head NSO accounts use a plain username such as <code>DerbyName@League</code> (no email collected or sent), and volunteers never create accounts at all.</p>
      <ol class="guide-list">
        <li><strong>Sign in as Head NSO:</strong> Go to <code>/login</code>, create an account with any username (or sign in with password/passkey—existing users can sign in with their previous email as their username), and open your Dashboard. Click your username in the top bar anytime to open <strong>Account &amp; Security</strong> (<code>/profile</code>) to rename your username, add passkeys, save one-time recovery codes, upload a StatsBook template, or permanently delete your account.</li>
        <li><strong>Create &amp; Edit Teams &amp; Sponsors:</strong> Add Home and Away teams with hex colors and skater rosters (<code>number name</code> per line)—use <strong>Edit</strong> anytime to update a team’s name, color, or roster (or <strong>Delete</strong> unused teams). Optionally upload PNG/WebP/JPEG sponsors and edit their name, tier, link, display duration, image, or active state anytime (see <a href="sponsors.html">Sponsors &amp; Placements</a>).</li>
        <li><strong>Create &amp; Edit the Bout:</strong> Pick Home/Away, venue, and sanctioning body, choose a <a href="rulesets.html">ruleset preset</a> (and customize it if needed), then open the <strong>Head NSO Hub</strong> (use <strong>← Dashboard</strong> anytime to return; use <strong>Edit</strong> on the Dashboard to fix a bout’s title, venue, date, sanctioning body, ruleset while it is still scheduled, or attached sponsors). Need a second Head NSO? Tap <strong>Share HNSO</strong> to add a Co-HNSO by username, or tap <strong>Edit rosters</strong> for last-minute skater changes.</li>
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
        <li><strong>Scorekeeper — Home (<code>sk1</code>), Away (<code>sk2</code>), or Both Teams (<code>sk</code>):</strong> Run two dedicated scorekeepers or a single solo scorekeeper with side-by-side/stacked <code>0–4</code> quick-score decks, Lead/Lost/Call-off/Injury toggles, Star Pass (and Clear Star Pass), and Remove Trip. Tap a completed trip in the scoresheet or use <strong>Correct trip</strong> to fix a trip from an earlier jam.</li>
      </ul>
      <h3>Penalties &amp; Lineup</h3>
      <ul class="guide-list">
        <li><strong>Penalty Tracker — Both Teams (<code>pt</code>), Home (<code>pt1</code>), or Away (<code>pt2</code>):</strong> Zero-scroll 3-tab entry matching ref call order—<strong>By Team</strong> (<em>Team → # → Code</em>), <strong>By Number</strong> (<em># → Team → Code</em>), or <strong>By Penalty</strong> (<em>Code → # → Team</em>). Includes a <strong>20-second quick Edit &amp; Undo</strong> bar right after each entry.</li>
        <li><strong>Lineup Trackers — Both Teams (<code>plt</code>), Home (<code>plt1</code>), or Away (<code>plt2</code>):</strong> Track lineups for one team or both teams by tapping skaters directly—the <strong>Jammer · Pivot · Blocker</strong> selector auto-advances after each tap (tap Blocker if skating no Pivot, or tap an assigned skater again to clear them). Also records jam-stopping <strong>Injury (Sit 3)</strong> sit-outs and shows an automatic <strong>Forfeit warning</strong> if fewer than 6 eligible skaters remain (both follow the bout’s <a href="rulesets.html">ruleset</a>).</li>
      </ul>
      <h3>Penalty Box &amp; Head NSO</h3>
      <ul class="guide-list">
        <li><strong>Penalty Box Timer (<code>pbt</code>):</strong> Side-by-side Home/Away boxes with live 30-second countdowns, audio Stand/Done cues, +1/−1 penalties, <strong>Pause/Resume</strong>, <strong>3rd-Blocker In Queue (<code>Queued</code>)</strong>, automatic <strong>Jammer Swap</strong> shortening/release, between-jams <strong>Box Substitution (<code>Sub</code>)</strong>, and one-tap Release.</li>
        <li><strong>Head NSO (<code>hnso</code>):</strong> Zero-scroll Mission Control Hub with <strong>Show QR</strong> onboarding, <strong>Share HNSO</strong> (Co-HNSO access), <strong>Read-only peek</strong> + explicit <strong>Take control</strong> lockout switch, composable <strong>Master Control</strong>, <strong>All Penalties</strong> inline audit/editor, <strong>Edit rosters</strong> (pre-bout or live), and <strong>Remove skater</strong> (expulsion, safety/medical, or foul-out).</li>
      </ul>
      <h3>Recommended Devices by Role</h3>
      <p>Every station is responsive and works on phones, tablets, and laptops—use this quick guide when assigning crew hardware:</p>
      <ul class="guide-list">
        <li><strong>Head NSO (<code>hnso</code>):</strong> <strong>Laptop</strong> (for Master Control, multi-monitor desk &amp; StatsBook export) or <strong>Tablet</strong> (roaming Crew Hub &amp; QR onboarding).</li>
        <li><strong>Scoreboard Operator (<code>sbo</code>):</strong> <strong>Laptop</strong> (keyboard shortcuts) or <strong>Tablet</strong> (large touch targets).</li>
        <li><strong>Jam Timer (<code>jt</code> / eJT):</strong> <strong>Phone</strong> (one-handed infield grip with vibration/audio cues).</li>
        <li><strong>Scorekeeper (<code>sk</code> / <code>sk1</code> / <code>sk2</code>):</strong> <strong>Phone</strong> for single-team (<code>sk1</code>/<code>sk2</code>); <strong>Tablet or Laptop</strong> for solo Both-Teams (<code>sk</code>).</li>
        <li><strong>Penalty Tracker (<code>pt</code> / <code>pt1</code> / <code>pt2</code>):</strong> <strong>Tablet</strong> for Both-Teams (<code>pt</code>); <strong>Phone or Tablet</strong> for single-team (<code>pt1</code>/<code>pt2</code>).</li>
        <li><strong>Lineup Tracker (<code>plt</code> / <code>plt1</code> / <code>plt2</code>):</strong> <strong>Phone</strong> for infield single-team (<code>plt1</code>/<code>plt2</code>); <strong>Tablet</strong> for solo Both-Teams (<code>plt</code>).</li>
        <li><strong>Penalty Box Timer (<code>pbt</code>):</strong> <strong>Tablet or Laptop</strong> (side-by-side boxes + read-only PT penalty feed).</li>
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
        <li><strong>Projector — Dark Laser (16:9 / 16:10):</strong> <code>/b/:code?mode=projector</code> — Pure flat <code>#000000</code> canvas (zero gradients/glows), full-width team-color headers with automatic WCAG text contrast, and distinct Period vs. Jam/Lineup/Timeout tiles for modern laser 3LCD/DLP projectors and dimmed rinks.</li>
        <li><strong>Projector — Bright Gym Lamp:</strong> <code>/b/:code?mode=projector&amp;light</code> — Pure <code>#ffffff</code> canvas with <code>#000000</code> ink and inverted black active-clock tiles for older UHP lamp DLP/3LCD projectors under bright overhead gym lights.</li>
        <li><strong>Projector — Classic 4:3 XGA (1024×768):</strong> <code>/b/:code?mode=projector&amp;classic</code> (combinable with <code>&amp;light</code>) — Top horizontal clock strip over wide two-column scores with zero fine-detail pips/bars for legacy 4:3 soft-optics halls.</li>
        <li><strong>Side Swap:</strong> Append <code>&amp;swap=1</code> to any venue display (<code>arena</code>, <code>projector</code>, or <code>led</code>) to flip Home/Away left-to-right when the screen faces opposite the benches.</li>
        <li><strong>Low-Res LED Matrix (640×360 / 800×480):</strong> <code>/b/:code?mode=led</code> — Pure black, oversized digits, zero secondary clutter, no sponsor ads.</li>
        <li><strong>OBS Lower-Third:</strong> <code>/b/:code?mode=overlay&amp;sponsors=1&amp;lower-third</code> — Transparent Browser Source with a sleek floating glass scorebug and optional top-right sponsor bug.</li>
        <li><strong>OBS Corner Bug:</strong> <code>/b/:code?mode=overlay&amp;sponsors=1&amp;corner-bug</code> — Compact stacked TV-style corner scorebug (Home row, Away row, compact clock bar).</li>
      </ul>
    `,
  },
  {
    slug: 'rulesets',
    title: 'Rulesets & Game Settings',
    category: 'Reference Guides',
    summary: 'Built-in flat-track ruleset presets, customizing rules, pre-bout ruleset edits, and the intermission countdown.',
    body: `
      <p>Every bout carries its own <strong>ruleset</strong>. The <strong>New bout</strong> form on your Dashboard starts from <strong>Standard flat track</strong>; pick another preset from the <strong>Ruleset</strong> dropdown and the summary line (for example <code>2 × 20m · 2m jams · 2 TO / 1 OR</code>) updates to show its periods, jam length, team timeouts, and official reviews. Scoreboards, NSO consoles, and the Bench Coach view all read their limits from the bout’s ruleset, so foul-out badges, injury sit-out labels, trip buttons, and timeout/review pips match the format you chose.</p>
      <h3>Built-In Presets</h3>
      <ul class="guide-list">
        <li><strong>Standard flat track:</strong> The Rules of Flat Track Roller Derby as played under WFTDA and MRDA — 2 × 30 minute periods, 2 minute jams, 30 second lineups, 3 team timeouts of 60 seconds per game, 1 official review per period, 30 second penalties, and foul-out at 7 penalties.</li>
        <li><strong>Junior flat track:</strong> The JRDA edition — standard flat-track clocks and timeouts with <strong>Sudden scoring at halftime</strong> (1 minute jams when the lead is 150+ and the trailing team has 25 or fewer) and <strong>Resume jams called off for injury</strong> turned on.</li>
        <li><strong>Roller Derby Sevens:</strong> 1 × 21 minute period, standard 2 minute jams, no team timeouts or official reviews, foul-out at 4 penalties, and a maximum roster of 7.</li>
        <li><strong>Short format, 2 × 20:</strong> A short / tournament format — 2 × 20 minute periods, 2 minute jams, 2 team timeouts per game, and 1 official review per period.</li>
        <li><strong>Single period, 1 × 30:</strong> A single-period / scrimmage format — 1 × 30 minute period, 2 minute jams, 2 team timeouts, and 1 official review.</li>
      </ul>
      <h3>Customize Rules</h3>
      <p>Open <strong>Customize rules</strong> to adjust any setting in minutes or seconds. The fields are grouped:</p>
      <ul class="guide-list">
        <li><strong>Periods &amp; clocks:</strong> number of periods, period length, jam length, lineup and overtime lineup, short-period threshold, intermission length, and restarting jam numbers each period.</li>
        <li><strong>Timeouts &amp; reviews:</strong> team timeouts per game, timeout length, official reviews per period, and the jam-start limit after a timeout.</li>
        <li><strong>Penalties &amp; injuries:</strong> penalty length, stand cue, foul-out limit (0 turns foul-outs off), injury sit-out jams (0 records injuries without a sit-out), injuries before removal for the period, and resuming jams called off for injury.</li>
        <li><strong>Scoring &amp; roster:</strong> max points per trip, late score-correction window, sudden scoring at halftime (with its lead, trailing-score, and jam-length settings), forfeit-warning threshold, and max roster size.</li>
      </ul>
      <p>Any change from the preset shows a <strong>Customized</strong> badge; <strong>Reset to preset</strong> puts every field back. Only the changed values are saved on top of the preset.</p>
      <h3>Changing Rules Before the Bout</h3>
      <p>Click <strong>Edit</strong> on a scheduled bout to switch its preset or customize its rules along with its title, venue, date, and sponsors. The ruleset <strong>locks once the first jam starts</strong>: after that the Edit bout dialog shows it read-only, while the other bout details stay editable.</p>
      <h3>Intermission Countdown</h3>
      <p>Between periods, scoreboards show a display-only <strong>Intermission</strong> countdown (15 minutes by default, or untimed when set to 0). Reaching zero never starts a jam or changes the game — officials still start the next period.</p>
    `,
    renderExtra(chapters) {
      const picks = [
        {
          matchTitle: /Ruleset presets and Customize rules/,
          heading: '1. Ruleset Presets & Customize Rules',
          note: 'Pick a preset on the New bout form and open Customize rules to adjust the grouped settings; changed rulesets show the Customized badge and Reset to preset.',
        },
        {
          matchTitle: /Pre-bout ruleset change/,
          heading: '2. Pre-Bout Ruleset Change in Edit Bout',
          note: 'Edit a scheduled bout to switch its ruleset preset or customize rules. The ruleset locks once the first jam starts.',
        },
      ];
      const ch = chapters.find((c) => c.slug === 'pre-bout-setup');
      if (!ch) return '';
      const sections = [];
      for (const p of picks) {
        const sIdx = ch.steps.findIndex((s) => p.matchTitle.test(s.title));
        if (sIdx < 0) continue;
        sections.push(`
          <section class="step-card" id="ruleset-${sections.length + 1}">
            <div class="step-head">
              <h2>${escapeHtml(p.heading)}</h2>
              <a class="source-link" href="${ch.slug}.html#step-${sIdx + 1}">In Walkthrough: ${escapeHtml(ch.shortTitle || ch.title)} →</a>
            </div>
            <p class="step-summary">${escapeHtml(p.note)}</p>
            ${renderShots(ch.steps[sIdx].shots)}
          </section>`);
      }
      if (!sections.length) return '';
      return `${renderViewportBar()}${sections.join('\n')}`;
    },
  },
  {
    slug: 'sponsors',
    title: 'Sponsors & Placements',
    category: 'Reference Guides',
    summary: 'Where each sponsor tier appears across Fan, Arena TV, Projector, and OBS displays—with live placement screenshots.',
    body: `
      <p>Upload league or event sponsors once on your <strong>Dashboard</strong> (PNG, JPEG, or WebP, up to 2 MB; SVGs are refused for security), attach them to any bout, and edit their name, tier, click link, display duration (1–120 seconds, default 10 s), image, or active/paused state anytime.</p>
      <h3>Sponsor Tiers &amp; Screen Placements</h3>
      <ul class="guide-list">
        <li><strong><code>presenting</code>:</strong> Appears in the <strong>scoreboard header</strong> on Fan (<code>/b/:code</code>), Arena TV (<code>?mode=arena</code>), and Gym Projector (<code>?mode=projector</code>), and also rotates in the <strong>full-screen Arena TV / Projector takeover</strong> during official timeouts and intermission.</li>
        <li><strong><code>intermission</code>:</strong> Rotates in the <strong>full-screen Arena TV / Projector takeover</strong> during official timeouts and intermission (<code>between_periods</code>). Never covers live jams or OBS overlays.</li>
        <li><strong><code>banner</code> &amp; <code>ticker</code>:</strong> Rotates in the <strong>bottom sponsor strip</strong> on Fan phones/tablets, Arena TV, and Gym Projector, and appears as the <strong>corner sponsor bug</strong> on OBS overlays when <code>&amp;sponsors=1</code> is in the URL.</li>
      </ul>
      <h3>Strictly Ad-Free Screens</h3>
      <p>All NSO consoles (<code>/b/:code/nso/*</code>), Bench Coach views, Low-Res LED displays (<code>?mode=led</code>), and OBS overlays without <code>&amp;sponsors=1</code> are <strong>always ad-free</strong>.</p>
      <h3>Managing &amp; Pausing Sponsors</h3>
      <ul class="guide-list">
        <li><strong>Edit without detaching:</strong> Click <strong>Edit</strong> on any sponsor in your Dashboard to change its name, tier, click URL, rotation duration, or replace its image (the old image file is removed automatically).</li>
        <li><strong>Pause / resume:</strong> Uncheck <strong>Active</strong> in the Edit dialog to temporarily hide a sponsor across all bouts without deleting it.</li>
        <li><strong>Per-bout selection:</strong> Click <strong>Edit</strong> on any bout you own to add or remove sponsors for that specific bout.</li>
      </ul>
    `,
    renderExtra(chapters) {
      const picks = [
        {
          chapterSlug: 'pre-bout-setup',
          matchTitle: /Dashboard with teams, sponsors/,
          heading: '1. Dashboard: Sponsor Library & Bout Picker',
          note: 'Upload, edit, pause, or delete sponsors in your library and check which sponsors appear on each bout.',
        },
        {
          chapterSlug: 'displays-and-broadcast',
          matchTitle: /Fan live scoreboard/,
          heading: '2. Fan Phone & Tablet (/b/:code)',
          note: 'Presenting sponsors appear in the header; banner and ticker sponsors rotate in the bottom strip with optional click-through links.',
        },
        {
          chapterSlug: 'displays-and-broadcast',
          matchTitle: /Arena TV \(1080p\)/,
          heading: '3. Arena TV, Gym Projector & Ad-Free LED Wall',
          note: 'Arena TV (?mode=arena) and Gym Projector (?mode=projector) show header presenting logos and bottom banners during live jams, while Low-Res LED (?mode=led) stays strictly ad-free.',
        },
        {
          chapterSlug: 'displays-and-broadcast',
          matchTitle: /OBS Broadcast Overlays/,
          heading: '4. OBS Lower-Third & Corner Bug (?mode=overlay&sponsors=1)',
          note: 'Adding &sponsors=1 to an OBS Browser Source URL shows rotating banner/ticker sponsors in the compact overlay bug; omit &sponsors=1 for a sponsor-free broadcast.',
        },
        {
          chapterSlug: 'displays-and-broadcast',
          matchTitle: /Intermission sponsor takeover/,
          heading: '5. Timeout & Intermission Full-Screen Takeover',
          note: 'During official timeouts and intermission, Arena TV and Projector automatically rotate full-screen intermission and presenting sponsors while OBS overlays remain unobstructed.',
        },
      ];
      const sections = [];
      for (const p of picks) {
        const ch = chapters.find((c) => c.slug === p.chapterSlug);
        if (!ch) continue;
        const sIdx = ch.steps.findIndex((s) => p.matchTitle.test(s.title));
        if (sIdx < 0) continue;
        const step = ch.steps[sIdx];
        sections.push(`
          <section class="step-card" id="placement-${sections.length + 1}">
            <div class="step-head">
              <h2>${escapeHtml(p.heading)}</h2>
              <a class="source-link" href="${ch.slug}.html#step-${sIdx + 1}">In Walkthrough: ${escapeHtml(ch.shortTitle || ch.title)} →</a>
            </div>
            <p class="step-summary">${escapeHtml(p.note)}</p>
            ${renderShots(step.shots)}
          </section>`);
      }
      if (!sections.length) return '';
      return `${renderViewportBar()}${sections.join('\n')}`;
    },
  },
  {
    slug: 'failover-and-statsbook',
    title: 'Offline Failover & StatsBook Export',
    category: 'Reference Guides',
    summary: 'How bout.day handles Wi-Fi hiccups, dead SBO batteries, and post-bout StatsBook .xlsx export.',
    body: `
      <ul class="guide-list">
        <li><strong>Installable Offline-Ready PWA:</strong> Install bout.day to any phone or tablet home screen. The app shell and broadcast fonts are cached locally so venue Wi-Fi blips never white-screen a console.</li>
        <li><strong>Tab-Restart Persistence:</strong> Approved NSO and Bench Coach role tokens persist in <code>localStorage</code> per bout and station, so accidental tab closes or mobile browser tab eviction won’t drop an official mid-bout (while keeping separate stations on one device independent).</li>
        <li><strong>Brief Wi-Fi Drops:</strong> Every NSO console buffers taps in an IndexedDB FIFO outbox with idempotency keys and displays a <code>N queued</code> badge until connectivity returns, then flushes automatically in order.</li>
        <li><strong>Master Clock Transfer:</strong> If the SBO's tablet dies, a spare device scans the join link and requests <em>Scoreboard Operator</em>. Approving it bumps the station lease epoch—immediately demoting the old device to read-only <em>Standby</em> so two clocks can never conflict.</li>
        <li><strong>Offline Local Binary (Zero-Internet Venues)</strong> — Run <code>jamline</code> on a venue laptop and connect over local Wi-Fi. Save a blank workbook beside the executable as <code>statsbook-blank.xlsx</code> to provide a fallback for accounts without an uploaded template.</li>
        <li><strong>Score corrections</strong> — Filter changes by team and jam in the HNSO Hub. Add private notes for the Head NSO and Co-HNSOs. Review late or uncertain changes in <strong>Finalize bout</strong>. Cancel to make corrections or confirm to lock scores.</li>
        <li><strong>StatsBook Export &amp; Post-Bout Review</strong> — Download a <a href="https://resources.wftda.org/competition/statsbook/">blank WFTDA workbook</a> and upload it in <strong>Account &amp; Security</strong>. After finalization, click <strong>Export StatsBook</strong>, then <strong>Download StatsBook</strong> when ready. The workbook includes penalty-box trips, ruleset-specific foul-outs, and expulsions. Reopen finalized bouts from your Dashboard to review locked scores or add correction notes.</li>
      </ul>
    `,
  },
  {
    slug: 'faq',
    title: 'Frequently Asked Questions',
    category: 'Reference Guides',
    summary: 'Quick answers on accounts, ad-free officiating, rules flexibility, offline support, and simultaneous bouts.',
    body: `
      <h3>Do volunteer NSOs or coaches need accounts?</h3>
      <p>No. Only the Head NSO (and any optional Co-HNSOs added via <strong>Share HNSO</strong>) signs in. Volunteers and Bench Coaches scan the bout QR code or link, enter their name and 6-digit PIN, pick a station, and wait for 1-tap HNSO approval. Their session survives accidental tab closes.</p>
      <h3>Can I sign in with a passkey or recover my account if I forget my password?</h3>
      <p>Yes. Open <strong>Account &amp; Security</strong> (<code>/profile</code>) from your Dashboard to register passkeys (Touch ID, Face ID, Windows Hello, password manager, or security key) and generate one-time recovery codes you can use on <code>/login</code> to reset your password.</p>
      <h3>What if our venue has no internet access?</h3>
      <p>Run the self-contained offline <code>jamline</code> binary on a local laptop over venue Wi-Fi—it includes the scoreboard, NSO consoles, Help Center, and StatsBook export with zero cloud dependency.</p>
      <h3>Does bout.day work for scrimmages, non-WFTDA leagues, or future rule changes?</h3>
      <p>Yes. Human officials enforce the rules—bout.day records what officials decided using configurable ruleset defaults and visual cues rather than locking out NSOs on early whistles, call-offs, or star passes.</p>
      <h3>Do sponsor ads ever appear on NSO screens?</h3>
      <p>Never. All <code>/b/:code/nso/*</code> routes and <code>?mode=led</code> are strictly ad-free.</p>
      <h3>Can we run multiple bouts at the same time?</h3>
      <p>Yes. Every bout has its own short code, PIN, station leases, and real-time channel—multiple tracks can run simultaneously without interfering.</p>
      <h3>Why does bout.day ask for a username instead of an email?</h3>
      <p><strong>We don’t want your Personal Information.</strong> bout.day never sends or requires email—pick any handle such as <code>DerbyName@League</code> when signing up, and save your one-time recovery codes in <strong>Account &amp; Security</strong> (<code>/profile</code>). If you created an account earlier with an email address, that email is now your username and you can switch away from it anytime on <code>/profile</code>.</p>
      <h3>How do I delete a bout or delete my account (right to forget)?</h3>
      <p>Bout owners can delete any bout from the <strong>Dashboard</strong> using its <strong>Delete</strong> button—this permanently removes the bout, its scores, penalties, lineups, role locks, and any exported StatsBook while keeping saved teams and sponsors. To erase your entire profile, open <strong>Account &amp; Security</strong> (<code>/profile</code>) and use <strong>Delete account</strong> with username confirmation to permanently delete your credentials, passkeys, recovery codes, StatsBook template, teams, sponsors, owned bouts, and Co-HNSO links.</p>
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
.layout { display: grid; grid-template-columns: 270px 1fr; min-block-size: 100dvh; }
.sidebar {
  position: sticky; top: 0; block-size: 100dvh; overflow-y: auto;
  background: var(--surface); border-inline-end: 1px solid var(--line); padding: 1.25rem 1rem;
  display: grid; align-content: start; gap: 1.1rem;
}
.brand { display: flex; align-items: center; justify-content: space-between; gap: 0.5rem; text-decoration: none; color: var(--text); }
.brand strong { font-family: var(--font-display); font-size: 1.65rem; letter-spacing: 0.04em; text-transform: uppercase; }
.sidebar-nav { display: grid; }
.sidebar-nav[open] { gap: 1.1rem; }
.sidebar-nav-body { display: grid; gap: 1.1rem; }
.sidebar-toggle { display: none; }
.nav-group { display: grid; gap: 0.2rem; }
.nav-label { font-family: var(--font-display); font-size: 0.82rem; font-weight: 700; text-transform: uppercase; letter-spacing: 0.12em; color: var(--muted); padding-inline: 0.5rem; margin-block-end: 0.15rem; }
.nav-link {
  display: flex; align-items: baseline; gap: 0.45rem; padding: 0.4rem 0.6rem; border-radius: 8px;
  text-decoration: none; color: var(--text); font-size: 0.88rem;
}
.nav-link:hover { background: var(--surface-2); }
.nav-link.active { background: rgba(34, 211, 238, 0.14); color: var(--accent); font-weight: 600; }
.nav-num { font-family: var(--mono); font-size: 0.75rem; color: var(--muted); min-inline-size: 1.1rem; }
.nav-link.active .nav-num { color: var(--accent); }
.main { max-inline-size: 76rem; inline-size: 100%; margin-inline: auto; padding: 2rem 2.25rem 4rem; display: grid; gap: 1.75rem; align-content: start; }
.page-head { border-block-end: 1px solid var(--line); padding-block-end: 1rem; display: grid; gap: 0.45rem; }
.page-kicker { font-family: var(--font-display); font-size: 0.88rem; font-weight: 700; letter-spacing: 0.12em; text-transform: uppercase; color: var(--accent); }
.page-head h1 { margin: 0; font-family: var(--font-display); font-size: clamp(2rem, 4vw, 2.8rem); text-transform: uppercase; letter-spacing: 0.03em; line-height: 1.05; }
.page-head p { margin: 0; color: var(--muted); font-size: 1.02rem; }
.stack { display: grid; gap: 0.85rem; }
.section-head { display: grid; gap: 0.2rem; }
.section-head h2 { margin: 0; font-family: var(--font-display); font-size: 1.65rem; text-transform: uppercase; letter-spacing: 0.03em; }
.section-head p { margin: 0; color: var(--muted); font-size: 0.94rem; }
.card-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(18rem, 1fr)); gap: 1rem; }
.hub-card {
  background: var(--surface); border: 1px solid var(--line); border-radius: var(--radius); overflow: hidden;
  text-decoration: none; color: var(--text); display: grid; align-content: start; transition: border-color 120ms ease;
}
.hub-card:hover { border-color: var(--accent); }
.hub-card img { inline-size: 100%; block-size: 165px; object-fit: cover; object-position: top; background: #090c12; border-block-end: 1px solid var(--line); }
.hub-card-body { padding: 0.9rem 1rem; display: grid; gap: 0.4rem; }
.hub-card-meta { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 0.4rem; font-size: 0.76rem; color: var(--muted); }
.hub-card h3 { margin: 0; font-family: var(--font-display); font-size: 1.3rem; text-transform: uppercase; letter-spacing: 0.03em; }
.hub-card p { margin: 0; font-size: 0.88rem; color: var(--muted); }
.role-intro { background: var(--surface); border: 1px solid var(--line); border-radius: var(--radius); padding: 1.15rem 1.4rem; display: grid; gap: 0.65rem; }
.role-intro h2 { margin: 0; font-family: var(--font-display); font-size: 1.25rem; text-transform: uppercase; letter-spacing: 0.05em; color: var(--accent); }
.device-rec {
  margin: 0; padding: 0.65rem 0.85rem; border-radius: 8px;
  background: rgba(34, 211, 238, 0.08); border: 1px solid rgba(34, 211, 238, 0.28);
  font-size: 0.92rem; color: var(--text);
}
.device-rec strong { color: var(--accent); }
.step-card { background: var(--surface); border: 1px solid var(--line); border-radius: var(--radius); padding: 1.25rem; display: grid; gap: 0.85rem; scroll-margin-top: 1.5rem; }
.step-head { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 0.6rem; }
.step-card h2 { margin: 0; font-family: var(--font-display); font-size: 1.55rem; text-transform: uppercase; letter-spacing: 0.03em; }
.step-tags { display: flex; flex-wrap: wrap; gap: 0.35rem; align-items: center; }
.role-tag {
  display: inline-block; padding: 0.12rem 0.55rem; border-radius: 999px; background: rgba(34, 211, 238, 0.1);
  border: 1px solid rgba(34, 211, 238, 0.32); color: var(--accent); text-decoration: none; font-size: 0.76rem; font-weight: 600;
}
.role-tag:hover { background: rgba(34, 211, 238, 0.22); }
.source-link { font-size: 0.8rem; color: var(--muted); text-decoration: none; }
.source-link:hover { color: var(--accent); text-decoration: underline; }
.step-summary { margin: 0; color: #cbd5e1; font-size: 0.96rem; }
.shots { display: grid; gap: 0.9rem; }
.shot-group {
  background: rgba(11, 14, 21, 0.55); border: 1px solid var(--line); border-radius: 10px;
  padding: 0.7rem; display: grid; gap: 0.65rem;
}
.shot-group-head { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 0.45rem; }
.shot-group-grid { display: flex; flex-wrap: wrap; gap: 0.85rem; align-items: flex-start; }
.viewport-bar {
  display: flex; flex-wrap: wrap; align-items: center; gap: 0.45rem;
  background: var(--surface); border: 1px solid var(--line); border-radius: var(--radius);
  padding: 0.55rem 0.85rem;
}
.viewport-bar-label { font-size: 0.82rem; font-weight: 600; color: var(--muted); margin-inline-end: 0.2rem; }
.viewport-btn {
  background: var(--surface-2); color: var(--text); border: 1px solid var(--line);
  border-radius: 999px; padding: 0.3rem 0.75rem; font-size: 0.82rem; font-weight: 600; cursor: pointer;
}
.viewport-btn:hover { border-color: var(--accent); }
.viewport-btn[aria-pressed="true"] { background: rgba(34, 211, 238, 0.16); border-color: var(--accent); color: var(--accent); }
main[data-viewport-filter="desktop"] figure[data-variant="tablet"],
main[data-viewport-filter="desktop"] figure[data-variant="phone"],
main[data-viewport-filter="tablet"] figure[data-variant="desktop"],
main[data-viewport-filter="tablet"] figure[data-variant="phone"],
main[data-viewport-filter="phone"] figure[data-variant="desktop"],
main[data-viewport-filter="phone"] figure[data-variant="tablet"] { display: none; }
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
.pager {
  display: grid; grid-template-columns: 1fr 1fr; gap: 1rem;
  border-block-start: 1px solid var(--line); padding-block-start: 1.25rem;
}
.pager-link {
  display: grid; gap: 0.15rem; padding: 0.85rem 1rem; border-radius: var(--radius);
  background: var(--surface); border: 1px solid var(--line); text-decoration: none; color: var(--text);
  transition: border-color 120ms ease;
}
.pager-link:hover { border-color: var(--accent); }
.pager-link.next { text-align: end; grid-column: 2; }
.pager-dir { font-size: 0.76rem; text-transform: uppercase; letter-spacing: 0.1em; color: var(--muted); font-family: var(--font-display); font-weight: 700; }
.pager-title { font-family: var(--font-display); font-size: 1.2rem; text-transform: uppercase; letter-spacing: 0.03em; color: var(--accent); }
dialog.lightbox {
  background: rgba(8, 10, 16, 0.96); border: 1px solid var(--line); border-radius: var(--radius);
  padding: 1rem; max-inline-size: 95vw; max-block-size: 95dvh; color: var(--text);
  overscroll-behavior: contain;
}
dialog.lightbox::backdrop {
  background: rgba(0, 0, 0, 0.82); backdrop-filter: blur(4px);
  overflow: hidden; overscroll-behavior: contain;
}
dialog.lightbox img { display: block; max-inline-size: 90vw; max-block-size: 80dvh; margin-inline: auto; border-radius: 8px; }
dialog.lightbox .lb-bar { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 0.75rem; margin-block-start: 0.75rem; font-size: 0.9rem; color: var(--muted); }
dialog.lightbox .lb-actions { display: flex; align-items: center; gap: 0.45rem; }
dialog.lightbox button { background: var(--surface-2); color: var(--text); border: 1px solid var(--line); border-radius: 8px; padding: 0.35rem 0.75rem; cursor: pointer; font-size: 0.85rem; }
dialog.lightbox button:hover { border-color: var(--accent); }
@media (width <= 820px) {
  .layout { grid-template-columns: 1fr; }
  .sidebar { position: static; block-size: auto; border-inline-end: none; border-block-end: 1px solid var(--line); padding: 0.85rem 1rem; gap: 0.65rem; }
  .sidebar-nav[open] { gap: 0.75rem; }
  .sidebar-toggle {
    display: flex; align-items: center; justify-content: space-between;
    min-block-size: 44px; padding: 0.45rem 0.75rem; border-radius: 8px;
    background: var(--surface-2); border: 1px solid var(--line);
    cursor: pointer; font-weight: 600; list-style: none;
  }
  .sidebar-toggle::-webkit-details-marker { display: none; }
  .sidebar-toggle::after { content: '▾'; font-size: 0.9rem; color: var(--muted); rotate: -90deg; }
  .sidebar-nav[open] > .sidebar-toggle::after { rotate: 0deg; }
  @media (prefers-reduced-motion: no-preference) {
    .sidebar-toggle::after { transition: rotate 150ms ease; }
  }
  .main { padding: 1.25rem 1rem 3rem; }
  .pager { grid-template-columns: 1fr; }
  .pager-link.next { grid-column: auto; text-align: start; }
}
`;
}

export function getHelpJs() {
  return `if (window.matchMedia('(width <= 820px)').matches) {
  document.querySelector('.sidebar-nav')?.removeAttribute('open');
}

const dlg = document.createElement('dialog');
dlg.className = 'lightbox';
dlg.setAttribute('closedby', 'any');
dlg.setAttribute('aria-label', 'Screenshot preview');
dlg.innerHTML = '<img alt=""><div class="lb-bar"><span class="lb-cap"></span><div class="lb-actions"><button type="button" data-lb="prev" aria-label="Previous screenshot">← Prev</button><span class="lb-count"></span><button type="button" data-lb="next" aria-label="Next screenshot">Next →</button><button type="button" data-lb="close">Close (Esc)</button></div></div>';
document.body.appendChild(dlg);
const lbImg = dlg.querySelector('img');
const lbCap = dlg.querySelector('.lb-cap');
const lbCount = dlg.querySelector('.lb-count');
let gallery = [];
let idx = -1;

function show(i) {
  if (!gallery.length) return;
  idx = (i + gallery.length) % gallery.length;
  const img = gallery[idx];
  lbImg.src = img.src;
  lbImg.alt = img.alt;
  const fig = img.closest('figure');
  const stepTitle = img.closest('.step-card')?.querySelector('h2')?.textContent?.trim();
  const cap = fig?.querySelector('figcaption')?.textContent?.trim() ?? img.alt;
  lbCap.textContent = stepTitle ? stepTitle + ' — ' + cap : cap;
  lbCount.textContent = (idx + 1) + ' / ' + gallery.length;
}

dlg.addEventListener('click', (e) => {
  if (e.target === dlg) {
    if (!('closedBy' in HTMLDialogElement.prototype)) {
      const r = dlg.getBoundingClientRect();
      const inside = r.top <= e.clientY && e.clientY <= r.top + r.height && r.left <= e.clientX && e.clientX <= r.left + r.width;
      if (!inside) dlg.close();
    }
    return;
  }
  const act = e.target.closest('button')?.dataset.lb;
  if (act === 'close') dlg.close();
  else if (act === 'prev') show(idx - 1);
  else if (act === 'next') show(idx + 1);
});

document.addEventListener('keydown', (e) => {
  if (!dlg.open) return;
  if (e.key === 'ArrowLeft') { e.preventDefault(); show(idx - 1); }
  else if (e.key === 'ArrowRight') { e.preventDefault(); show(idx + 1); }
});

const mainEl = document.querySelector('main.main');
const vpBtns = [...document.querySelectorAll('.viewport-btn')];
function applyViewportFilter(mode) {
  if (!mainEl) return;
  if (!mode || mode === 'all') mainEl.removeAttribute('data-viewport-filter');
  else mainEl.setAttribute('data-viewport-filter', mode);
  vpBtns.forEach((b) => b.setAttribute('aria-pressed', String((b.dataset.vp || 'all') === (mode || 'all'))));
}
if (vpBtns.length) {
  try {
    const saved = sessionStorage.getItem('boutday_help_vp');
    if (saved) applyViewportFilter(saved);
  } catch {}
  vpBtns.forEach((btn) => {
    btn.addEventListener('click', () => {
      const mode = btn.dataset.vp || 'all';
      applyViewportFilter(mode);
      try { sessionStorage.setItem('boutday_help_vp', mode); } catch {}
    });
  });
}

document.addEventListener('click', (e) => {
  const img = e.target.closest('figure img');
  if (!img) return;
  gallery = [...document.querySelectorAll('figure img')].filter((el) => el.offsetParent !== null);
  show(gallery.indexOf(img));
  dlg.showModal();
});
`;
}

function renderPager(prev, next) {
  if (!prev && !next) return '';
  return `<nav class="pager" aria-label="Chapter navigation">
    ${prev ? `<a class="pager-link prev" href="${prev.href}"><span class="pager-dir">← Previous</span><span class="pager-title">${escapeHtml(prev.label)}</span></a>` : ''}
    ${next ? `<a class="pager-link next" href="${next.href}"><span class="pager-dir">Next →</span><span class="pager-title">${escapeHtml(next.label)}</span></a>` : ''}
  </nav>`;
}

function renderViewportBar() {
  return `<div class="viewport-bar" role="group" aria-label="Filter screenshots by device">
    <span class="viewport-bar-label">Viewports:</span>
    <button type="button" class="viewport-btn" data-vp="all" aria-pressed="true">All (Desktop · Tablet · Phone)</button>
    <button type="button" class="viewport-btn" data-vp="desktop" aria-pressed="false">Desktop</button>
    <button type="button" class="viewport-btn" data-vp="tablet" aria-pressed="false">Tablet</button>
    <button type="button" class="viewport-btn" data-vp="phone" aria-pressed="false">Phone</button>
  </div>`;
}

function renderShots(shots) {
  const groups = [];
  for (const x of shots) {
    const key = x.group ?? x.name;
    const prev = groups.at(-1);
    if (prev && prev.key === key && x.variant && x.variant !== 'fixed') {
      prev.items.push(x);
    } else {
      groups.push({ key, name: x.group ?? x.name, route: x.route, items: [x] });
    }
  }
  return `<div class="shots">
    ${groups
      .map((g) => {
        const isResponsive = g.items.some((x) => x.variant && x.variant !== 'fixed');
        return `<div class="shot-group${isResponsive ? '' : ' shot-group-fixed'}">
          <div class="shot-group-head">
            <span class="pill">${escapeHtml(g.name)}</span>
            ${g.route ? `<span class="route-tag">${escapeHtml(g.route)}</span>` : ''}
          </div>
          <div class="shot-group-grid">
            ${g.items
              .map((x) => {
                const variant = x.variant || 'fixed';
                const label = x.variantLabel || (variant === 'fixed' ? x.name : variant);
                const altText = x.variantLabel ? `${g.name} (${x.variantLabel})` : g.name;
                return `<figure data-variant="${escapeHtml(variant)}">
                  <img src="${escapeHtml(x.relPath)}" alt="${escapeHtml(altText)}" loading="lazy" />
                  <figcaption>
                    <span class="pill">${escapeHtml(label)}</span>
                  </figcaption>
                </figure>`;
              })
              .join('\n')}
          </div>
        </div>`;
      })
      .join('\n')}
  </div>`;
}

function renderShell({ activeSlug, title, chapters, roleGuides, content }) {
  const walkLinks = chapters
    .map(
      (c, i) =>
        `<a class="nav-link ${activeSlug === c.slug ? 'active' : ''}" href="${c.slug}.html"><span class="nav-num">${i + 1}.</span><span>${escapeHtml(c.shortTitle || c.title)}</span></a>`,
    )
    .join('\n');
  const roleLinks = roleGuides
    .map(
      (r) =>
        `<a class="nav-link ${activeSlug === r.slug ? 'active' : ''}" href="${r.slug}.html">${escapeHtml(r.shortTitle)}</a>`,
    )
    .join('\n');
  const guideLinks = REFERENCE_GUIDES.map(
    (g) => `<a class="nav-link ${activeSlug === g.slug ? 'active' : ''}" href="${g.slug}.html">${escapeHtml(g.title)}</a>`,
  ).join('\n');

  return `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>${escapeHtml(title)} — bout.day Help</title>
  <link rel="canonical" href="${helpPageUrl(activeSlug)}" />
  <link rel="stylesheet" href="walkthrough.css" />
</head>
<body>
  <div class="layout">
    <aside class="sidebar">
      <a class="brand" href="index.html"><strong>bout.day Help</strong></a>
      <details class="sidebar-nav" open>
        <summary class="sidebar-toggle">Browse chapters &amp; roles</summary>
        <div class="sidebar-nav-body">
          <a class="nav-link" href="/">← Back to bout.day</a>
          <a class="nav-link ${activeSlug === 'index' ? 'active' : ''}" href="index.html">Help Center Hub</a>
          <nav class="nav-group" aria-label="Bout-Night Walkthrough">
            <span class="nav-label">Bout-Night Walkthrough</span>
            ${walkLinks}
          </nav>
          <nav class="nav-group" aria-label="Station Guides by Role">
            <span class="nav-label">By Officiating Role</span>
            ${roleLinks}
          </nav>
          <nav class="nav-group" aria-label="Reference Guides">
            <span class="nav-label">Reference Guides</span>
            ${guideLinks}
          </nav>
        </div>
      </details>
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

  // Collect steps per role across all chapters in chronological order.
  const roleBuckets = new Map(ROLE_GUIDES.map((r) => [r.id, []]));
  for (const c of chapters) {
    c.steps.forEach((s, idx) => {
      for (const roleId of s.roles ?? []) {
        if (roleBuckets.has(roleId)) {
          roleBuckets.get(roleId).push({ chapter: c, stepIndex: idx + 1, step: s });
        }
      }
    });
  }
  const activeRoleGuides = ROLE_GUIDES.filter((r) => (roleBuckets.get(r.id)?.length ?? 0) > 0);
  const roleNavList = activeRoleGuides.length ? activeRoleGuides : ROLE_GUIDES;

  // 1. Reference guide pages
  REFERENCE_GUIDES.forEach((g, idx) => {
    const prev = idx > 0 ? { href: `${REFERENCE_GUIDES[idx - 1].slug}.html`, label: REFERENCE_GUIDES[idx - 1].title } : null;
    const next = idx < REFERENCE_GUIDES.length - 1 ? { href: `${REFERENCE_GUIDES[idx + 1].slug}.html`, label: REFERENCE_GUIDES[idx + 1].title } : null;
    const extra = typeof g.renderExtra === 'function' ? g.renderExtra(chapters) : '';
    const content = `
      <header class="page-head">
        <span class="page-kicker">Reference Guide</span>
        <h1>${escapeHtml(g.title)}</h1>
        <p>${escapeHtml(g.summary)}</p>
      </header>
      <article class="guide-body">${g.body}</article>
      ${extra}
      ${renderPager(prev, next)}
    `;
    writeFileSync(
      join(outDir, `${g.slug}.html`),
      renderShell({ activeSlug: g.slug, title: g.title, chapters, roleGuides: roleNavList, content }),
    );
  });

  // 2. Bout-Night Walkthrough chapter pages
  chapters.forEach((c, cIdx) => {
    const stepsHtml = c.steps
      .map((s, idx) => {
        const rolePills = (s.roles ?? [])
          .map((id) => ROLE_BY_ID.get(id))
          .filter(Boolean)
          .map((r) => `<a class="role-tag" href="${r.slug}.html">${escapeHtml(r.shortTitle)}</a>`)
          .join('');
        return `
      <section class="step-card" id="step-${idx + 1}">
        <div class="step-head">
          <h2>${idx + 1}. ${escapeHtml(s.title)}</h2>
          ${rolePills ? `<div class="step-tags">${rolePills}</div>` : ''}
        </div>
        ${s.summary ? `<p class="step-summary">${escapeHtml(s.summary)}</p>` : ''}
        ${renderShots(s.shots)}
      </section>`;
      })
      .join('\n');

    const prev = cIdx > 0 ? { href: `${chapters[cIdx - 1].slug}.html`, label: `${cIdx}. ${chapters[cIdx - 1].shortTitle || chapters[cIdx - 1].title}` } : null;
    const next =
      cIdx < chapters.length - 1
        ? { href: `${chapters[cIdx + 1].slug}.html`, label: `${cIdx + 2}. ${chapters[cIdx + 1].shortTitle || chapters[cIdx + 1].title}` }
        : { href: `${roleNavList[0].slug}.html`, label: `Station Guides: ${roleNavList[0].shortTitle}` };

    const phaseSuffix = c.phase ? ` · ${escapeHtml(c.phase)}` : '';
    const content = `
      <header class="page-head">
        <span class="page-kicker">Chapter ${cIdx + 1} of ${chapters.length}${phaseSuffix}</span>
        <h1>${escapeHtml(c.title)}</h1>
        <p>${escapeHtml(c.summary)}</p>
      </header>
      ${renderViewportBar()}
      ${stepsHtml}
      ${renderPager(prev, next)}
    `;
    writeFileSync(
      join(outDir, `${c.slug}.html`),
      renderShell({ activeSlug: c.slug, title: c.title, chapters, roleGuides: roleNavList, content }),
    );
  });

  // 3. Role-by-Role Station Guide pages
  roleNavList.forEach((r, rIdx) => {
    const items = roleBuckets.get(r.id) ?? [];
    let introHtml = '';
    if (r.intro?.length) {
      const deviceRecHtml = r.deviceRec
        ? `<p class="device-rec"><strong>Recommended device:</strong> ${escapeHtml(r.deviceRec)}</p>`
        : '';
      const introItems = r.intro.map((line) => `<li>${escapeHtml(line)}</li>`).join('');
      introHtml = `<section class="role-intro">
          <h2>Station Overview</h2>
          ${deviceRecHtml}
          <ul class="guide-list">${introItems}</ul>
        </section>`;
    }
    let playbookHtml = '';
    if (r.playbook?.length) {
      const playbookItems = r.playbook.map((line) => `<li>${escapeHtml(line)}</li>`).join('');
      playbookHtml = `<section class="role-intro">
          <h2>Click-by-Click Instructions</h2>
          <ol class="guide-list">${playbookItems}</ol>
        </section>`;
    }
    const stepsHtml = items
      .map(
        ({ chapter, stepIndex, step }, idx) => `
      <section class="step-card" id="step-${idx + 1}">
        <div class="step-head">
          <h2>${idx + 1}. ${escapeHtml(step.title)}</h2>
          <a class="source-link" href="${chapter.slug}.html#step-${stepIndex}">In Bout-Night: ${escapeHtml(chapter.shortTitle || chapter.title)} →</a>
        </div>
        ${step.summary ? `<p class="step-summary">${escapeHtml(step.summary)}</p>` : ''}
        ${renderShots(step.shots)}
      </section>`,
      )
      .join('\n');

    const prev = rIdx > 0 ? { href: `${roleNavList[rIdx - 1].slug}.html`, label: roleNavList[rIdx - 1].shortTitle } : null;
    const next = rIdx < roleNavList.length - 1 ? { href: `${roleNavList[rIdx + 1].slug}.html`, label: roleNavList[rIdx + 1].shortTitle } : null;

    const content = `
      <header class="page-head">
        <span class="page-kicker">Station Guide · ${r.codes.map((c) => `<code>${escapeHtml(c)}</code>`).join(' ')}</span>
        <h1>${escapeHtml(r.title)}</h1>
        <p>${escapeHtml(r.summary)}</p>
      </header>
      ${introHtml}
      ${playbookHtml}
      ${renderViewportBar()}
      ${stepsHtml}
      ${renderPager(prev, next)}
    `;
    writeFileSync(
      join(outDir, `${r.slug}.html`),
      renderShell({ activeSlug: r.slug, title: r.title, chapters, roleGuides: roleNavList, content }),
    );
  });

  // 4. Help Center Hub (index.html)
  const walkCards = chapters
    .map((c, i) => {
      const thumb = c.steps.flatMap((s) => s.shots).find((x) => x.variant === 'desktop' || x.variant === 'fixed') ?? c.steps[0]?.shots[0];
      return `<a class="hub-card" href="${c.slug}.html">
        ${thumb ? `<img src="${escapeHtml(thumb.relPath)}" alt="${escapeHtml(c.title)}" loading="lazy" />` : ''}
        <div class="hub-card-body">
          <div class="hub-card-meta">
            <span class="pill">Chapter ${i + 1}</span>
            <span>${c.steps.length} ${c.steps.length === 1 ? 'step' : 'steps'}</span>
          </div>
          <h3>${escapeHtml(c.shortTitle || c.title)}</h3>
          <p>${escapeHtml(c.summary)}</p>
        </div>
      </a>`;
    })
    .join('\n');

  const roleCards = roleNavList
    .map((r) => {
      const items = roleBuckets.get(r.id) ?? [];
      const thumb = items.flatMap((x) => x.step.shots).find((x) => x.variant === 'desktop' || x.variant === 'fixed') ?? items[0]?.step.shots[0];
      return `<a class="hub-card" href="${r.slug}.html">
        ${thumb ? `<img src="${escapeHtml(thumb.relPath)}" alt="${escapeHtml(r.title)}" loading="lazy" />` : ''}
        <div class="hub-card-body">
          <div class="hub-card-meta">
            <span class="pill">${escapeHtml(r.codes.join(' · '))}</span>
            <span>${items.length} ${items.length === 1 ? 'walkthrough' : 'walkthroughs'}</span>
          </div>
          <h3>${escapeHtml(r.shortTitle)}</h3>
          <p>${escapeHtml(r.summary)}</p>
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
      <p>Visual walkthroughs for Head NSOs evaluating bout.day from setup to StatsBook export, plus role-specific station guides for every volunteer official.</p>
    </header>
    <section class="stack">
      <div class="section-head">
        <h2>Bout-Night Walkthrough</h2>
        <p>Follow a complete bout in chronological order—every screenshot is captured automatically from live multi-device runs.</p>
      </div>
      <div class="card-grid">${walkCards}</div>
    </section>
    <section class="stack">
      <div class="section-head">
        <h2>Station Guides by Role</h2>
        <p>Share a single station link with each volunteer lead so they only see the screens and controls for their position.</p>
      </div>
      <div class="card-grid">${roleCards}</div>
    </section>
    <section class="stack">
      <div class="section-head">
        <h2>Reference Guides</h2>
        <p>Quick-start setup, role mappings, display URLs, offline failover details, and common questions.</p>
      </div>
      <div class="card-grid">${guideCards}</div>
    </section>
  `;
  writeFileSync(
    join(outDir, 'index.html'),
    renderShell({ activeSlug: 'index', title: 'Help Center', chapters, roleGuides: roleNavList, content: hubContent }),
  );
  // Published under /docs/help/ separately from the SPA, so robots.txt lists this sitemap beside the homepage one.
  const pageSlugs = ['index', ...REFERENCE_GUIDES.map((g) => g.slug), ...chapters.map((c) => c.slug), ...roleNavList.map((r) => r.slug)];
  writeFileSync(
    join(outDir, 'sitemap.xml'),
    `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
${pageSlugs.map((slug) => `  <url>\n    <loc>${escapeHtml(helpPageUrl(slug))}</loc>\n  </url>`).join('\n')}
</urlset>
`,
  );
  writeFileSync(
    join(outDir, 'manifest.json'),
    JSON.stringify(
      {
        chapters: chapters.map((c) => ({ slug: c.slug, title: c.title, steps: c.steps.length })),
        roles: roleNavList.map((r) => ({ slug: r.slug, title: r.title, steps: (roleBuckets.get(r.id) ?? []).length })),
        findings,
      },
      null,
      2,
    ),
  );
}
