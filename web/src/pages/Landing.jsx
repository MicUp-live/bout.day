import { navigate } from '../main.jsx';

function TrackMark() {
  return (
    <svg class="brand-mark" viewBox="0 0 48 36" width="44" height="33" aria-hidden="true">
      <rect x="3" y="3" width="42" height="30" rx="15" fill="none" stroke="currentColor" stroke-width="4" />
      <path d="M24 3v30" stroke="#f43f5e" stroke-width="3.5" />
      <circle cx="33" cy="18" r="3.5" fill="currentColor" />
    </svg>
  );
}

export function Landing() {
  const go = (e) => {
    e.preventDefault();
    const code = new FormData(e.currentTarget).get('code').trim().toUpperCase();
    if (code) navigate(`/b/${code}`);
  };
  return (
    <main class="page landing">
      <header class="hero">
        <div class="brand-lockup">
          <TrackMark />
          <h1>JamLine</h1>
        </div>
        <p class="hero-sub">Live roller derby scoreboards, run by your NSO crew from any browser.</p>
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
            placeholder="e.g. K7Q2MD"
          />
        </label>
        <button class="primary tap-lg" type="submit">Watch bout</button>
      </form>
      <p class="landing-foot muted">
        Head NSO? <a href="/login">Sign in</a> to set up teams and bouts, or read the <a href="/docs/walkthrough/">bout-night walkthrough</a>.
      </p>
    </main>
  );
}
