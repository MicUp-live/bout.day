import { useEffect } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { navigate } from '../main.jsx';
import { get } from '../state/api.js';

// The server sets the secret-free signed_in cookie alongside the session cookie, so signed-out visitors skip /api/auth/me.
const hasSignedInHint = () => document.cookie.split(';').some((c) => c.trim() === 'signed_in=1');

const features = [
  ['Live scoreboard', 'Jam and period clocks, scores, timeouts and penalties on any phone, tablet or laptop, followed with a 6-character bout code.'],
  ['Venue displays', 'Arena TV, gym projector, LED wall and OBS overlay modes.'],
  ['NSO crew stations', 'Scoreboard operator, jam timer, scorekeepers, penalty and lineup trackers, and penalty box timer. Volunteers join with a code, no account.'],
  ['Bench coach view', 'Live penalty box countdowns and a next-jam lineup planner.'],
  ['Head NSO tools', 'Manage teams, rosters, sponsors and bouts, and share a bout with a co-Head NSO.'],
  ['Built for bout night', 'Keeps working through brief Wi-Fi drops, and collects no personal information.'],
];

function TrackMark() {
  return (
    <svg class="brand-mark" viewBox="0 0 512 380" width="56" height="42" aria-hidden="true">
      <rect width="512" height="380" rx="72" fill="#0b0b10" />
      <g transform="translate(256, 190) rotate(-35)">
      <path d="M -76.05 -101.83 L 63.95 -109.83 A 106.00 106.00 0 0 1 76.05 101.83 L -63.95 109.83 A 106.00 106.00 0 0 1 -76.05 -101.83 Z" fill="#14141f"/>
      <path d="M -70.00 -50.00 L 70.00 -50.00 A 50.00 50.00 0 0 1 70.00 50.00 L -70.00 50.00 A 50.00 50.00 0 0 1 -70.00 -50.00 Z" fill="#ff4d4d"/>
      <polygon points="0.00,-34.00 8.23,-11.33 32.34,-10.51 13.31,4.33 19.98,27.51 0.00,14.00 -19.98,27.51 -13.31,4.33 -32.34,-10.51 -8.23,-11.33" fill="#0b0b10"/>
      <line x1="70.00" y1="50.00" x2="70.00" y2="100.00" stroke="#ffb800" stroke-width="8" stroke-linecap="butt"/>
      <line x1="-50.00" y1="50.00" x2="-50.00" y2="106.50" stroke="#f8fafc" stroke-width="6" stroke-linecap="butt"/>
      <path d="M 66.00 102.40 L -63.95 109.83 A 106.00 106.00 0 0 1 -76.05 -101.83 L -66.00 -102.40" fill="none" stroke="#f8fafc" stroke-width="11" stroke-linecap="butt" stroke-linejoin="round"/>
      <path d="M -66.00 -102.40 L 63.95 -109.83 A 106.00 106.00 0 0 1 76.05 101.83 L 66.00 102.40" fill="none" stroke="#ffb800" stroke-width="11" stroke-linecap="butt" stroke-linejoin="round"/>
      </g>
    </svg>
  );
}

export function Landing() {
  const checking = useSignal(hasSignedInHint());
  useEffect(() => {
    if (!checking.value) return undefined;
    let active = true;
    get('/api/auth/me')
      .then(() => {
        if (active) navigate('/dashboard', { replace: true });
      })
      .catch((err) => {
        // Only a 401 proves the hint is stale; an offline or network failure keeps it so the next visit can retry.
        if (err.status === 401) document.cookie = 'signed_in=; Path=/; Max-Age=0';
        if (active) checking.value = false;
      });
    return () => {
      active = false;
    };
  }, []);
  const go = (e) => {
    e.preventDefault();
    const code = new FormData(e.currentTarget).get('code').trim().toUpperCase();
    if (code) navigate(`/b/${code}`);
  };
  if (checking.value) return <main class="page"><p class="muted">Loading…</p></main>;
  return (
    <main class="page landing">
      <header class="hero">
        <div class="brand-lockup">
          <TrackMark />
          <h1>
            <span>bout<span style={{ color: '#ff4d4d' }}>.</span>day</span>
            <span class="hero-kicker">Free roller derby scoreboard</span>
          </h1>
        </div>
        <p class="hero-sub">A free flat track roller derby scoreboard and NSO tools, run by your crew from any browser.</p>
      </header>
      <form class="card hero-card" onSubmit={go}>
        <label class="stack">
          <span class="field-label">Bout code</span>
          <input
            class="code-input mono"
            name="code"
            required
            minLength={6}
            maxLength={6}
            pattern="[2-9A-HJ-NP-Za-hj-np-z]{6}"
            autocomplete="off"
            placeholder="K7Q2MD"
          />
        </label>
        <button class="primary tap-lg" type="submit">Watch bout</button>
      </form>
      <section class="landing-features" aria-labelledby="landing-features-title">
        <h2 id="landing-features-title">Everything for bout night</h2>
        <ul class="list-reset">
          {features.map(([name, text]) => (
            <li key={name}><strong>{name}</strong><span>{text}</span></li>
          ))}
        </ul>
      </section>
      <p class="landing-foot muted">
        Head NSO? <a href="/login">Sign in</a> to set up teams and bouts, or read the <a href="/docs/help/">help &amp; walkthroughs</a>.
      </p>
    </main>
  );
}
