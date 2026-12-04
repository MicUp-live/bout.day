import { navigate } from '../main.jsx';

export function Landing() {
  const go = (e) => {
    e.preventDefault();
    const code = new FormData(e.currentTarget).get('code').trim().toUpperCase();
    if (code) navigate(`/b/${code}`);
  };
  return (
    <main class="page">
      <h1>JamLine</h1>
      <p class="muted">Live roller derby scoreboards, run by your NSO crew from any browser.</p>
      <form class="card" onSubmit={go}>
        <label class="stack">
          Bout code
          <input name="code" required minLength={6} maxLength={6} pattern="[2-9A-HJ-NP-Za-hj-np-z]{6}" autocomplete="off" placeholder="e.g. K7Q2MD" />
        </label>
        <button class="primary" type="submit">Watch bout</button>
      </form>
      <p>
        Head NSO? <a href="/login">Sign in</a> to set up teams and bouts, or read the <a href="/docs/walkthrough/">bout-night walkthrough</a>.
      </p>
    </main>
  );
}
