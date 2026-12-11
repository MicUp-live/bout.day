import { render } from 'preact';
import { useEffect } from 'preact/hooks';
import { signal } from '@preact/signals';
import './styles/tokens.css';
import './styles/layout.css';
import { Landing } from './pages/Landing.jsx';
import { Login } from './pages/Login.jsx';
import { Dashboard } from './pages/Dashboard.jsx';
import { Profile } from './pages/Profile.jsx';
import { BoutView } from './pages/BoutView.jsx';
import { NsoJoin } from './pages/NsoJoin.jsx';
import { CoachJoin } from './pages/CoachJoin.jsx';
import { CoachView } from './pages/CoachView.jsx';
import { HnsoConsole } from './pages/HnsoConsole.jsx';
import { Station } from './pages/nso/Station.jsx';
import { roleNames } from './pages/nso/roles.js';

const location = signal(new URL(window.location.href));
addEventListener('popstate', () => {
  location.value = new URL(window.location.href);
});

export function navigate(to, { replace = false } = {}) {
  if (replace) history.replaceState(null, '', to);
  else history.pushState(null, '', to);
  location.value = new URL(window.location.href);
  scrollTo(0, 0);
}

// Links stay real <a href> for accessibility; same-origin clicks are routed without a reload.
addEventListener('click', (e) => {
  const a = e.target.closest?.('a[href]');
  if (!a || a.target || e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
  const url = new URL(a.href);
  if (url.origin !== window.location.origin || url.pathname.startsWith('/api/') || url.pathname.startsWith('/_local/') || url.pathname.startsWith('/docs/')) return;
  e.preventDefault();
  navigate(url.pathname + url.search);
});

const STATIC_ROUTE_TITLES = {
  login: 'Sign In — bout.day',
  dashboard: 'Dashboard — bout.day',
  profile: 'Account & Security — bout.day',
};

function boutRouteTitle(parts) {
  const code = parts[1].toUpperCase();
  if (parts[2] === 'coach') {
    const label = parts[3] === 'join' || !parts[3] ? 'Join Bench Coach' : (roleNames[parts[3]] ?? 'Bench Coach');
    return `${label} (${code}) — bout.day`;
  }
  if (parts[2] === 'nso') {
    if (parts[3] === 'join' || !parts[3]) return `Join NSO Crew (${code}) — bout.day`;
    if (parts[3] === 'hnso') return `Head NSO (${code}) — bout.day`;
    return `${roleNames[parts[3]] ?? parts[3]} (${code}) — bout.day`;
  }
  return `${code} Scoreboard — bout.day`;
}

function routeTitle(parts) {
  if (parts.length === 0) return 'bout.day: free roller derby scoreboard and NSO tools';
  if (STATIC_ROUTE_TITLES[parts[0]]) return STATIC_ROUTE_TITLES[parts[0]];
  if (parts[0] === 'b' && parts[1]) return boutRouteTitle(parts);
  return 'Not Found — bout.day';
}

function BoutRoute({ code, parts, url }) {
  const query = url.searchParams;
  if (parts[2] === 'coach') {
    if (parts[3] === 'join' || !parts[3]) return <CoachJoin key={code} code={code} query={query} />;
    return <CoachView key={`${code}/${parts[3]}`} code={code} role={parts[3]} />;
  }
  if (parts[2] !== 'nso') return <BoutView key={code} code={code} mode={query.get('mode') ?? 'auto'} query={query} />;
  if (parts[3] === 'join' || !parts[3]) return <NsoJoin key={code} code={code} query={query} />;
  if (parts[3] === 'hnso') return <HnsoConsole key={code} code={code} search={url.search} />;
  return <Station key={`${code}/${parts[3]}`} code={code} role={parts[3]} />;
}

function App() {
  const url = location.value;
  const parts = url.pathname.split('/').filter(Boolean);
  useEffect(() => {
    document.title = routeTitle(parts);
  }, [url.pathname]);

  if (parts.length === 0) return <Landing />;
  if (parts[0] === 'login') return <Login />;
  if (parts[0] === 'dashboard') return <Dashboard />;
  if (parts[0] === 'profile') return <Profile />;
  if (parts[0] === 'b' && parts[1]) {
    return <BoutRoute code={parts[1].toUpperCase()} parts={parts} url={url} />;
  }
  return (
    <main class="page">
      <h1>Not found</h1>
      <a href="/">Go to bout.day</a>
    </main>
  );
}

render(<App />, document.getElementById('app'));

async function registerServiceWorker() {
  if (!import.meta.env.PROD || !('serviceWorker' in navigator)) return;
  try {
    await navigator.serviceWorker.register('/sw.js');
  } catch {
    // Service worker registration failure is non-fatal.
  }
}
await registerServiceWorker();
