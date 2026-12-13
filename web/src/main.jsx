import { render } from 'preact';
import { lazy, Suspense } from 'preact/compat';
import { useEffect, useErrorBoundary, useState } from 'preact/hooks';
import './styles/tokens.css';
import './styles/base.css';
import { Landing } from './pages/Landing.jsx';
import { BoutView } from './pages/BoutView.jsx';
import { roleNames } from './pages/nso/roles.js';
import { routeLocation } from './state/navigation.js';

function lazyPage(load, name) {
  let route;
  return function LazyRoute(props) {
    const [Page] = useState(() => {
      route ??= lazy(() => load().then((module) => ({ default: module[name] })).catch((error) => {
        // Preact keeps a rejected loader for the lifetime of its lazy component.
        route = undefined;
        throw error;
      }));
      return route;
    });
    return <Page {...props} />;
  };
}
const Login = lazyPage(() => import('./pages/Login.jsx'), 'Login');
const Dashboard = lazyPage(() => import('./pages/Dashboard.jsx'), 'Dashboard');
const Profile = lazyPage(() => import('./pages/Profile.jsx'), 'Profile');
const NsoJoin = lazyPage(() => import('./pages/NsoJoin.jsx'), 'NsoJoin');
const CoachJoin = lazyPage(() => import('./pages/CoachJoin.jsx'), 'CoachJoin');
const CoachView = lazyPage(() => import('./pages/CoachView.jsx'), 'CoachView');
const HnsoConsole = lazyPage(() => import('./pages/HnsoConsole.jsx'), 'HnsoConsole');
const Station = lazyPage(() => import('./pages/nso/Station.jsx'), 'Station');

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

function PageRoute({ parts, url }) {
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

function RouteBoundary({ children }) {
  const [error] = useErrorBoundary();
  if (error) {
    return (
      <main class="page">
        <p role="alert" class="error">This page couldn’t load.</p>
        <div class="row">
          <button type="button" onClick={() => window.location.reload()}>Reload page</button>
          <a href="/">Go to bout.day</a>
        </div>
      </main>
    );
  }
  return <Suspense fallback={<main class="page"><output>Loading…</output></main>}>{children}</Suspense>;
}

function App() {
  const url = routeLocation.value;
  const parts = url.pathname.split('/').filter(Boolean);
  useEffect(() => {
    document.title = routeTitle(parts);
  }, [url.pathname]);
  return <RouteBoundary key={url.pathname}><PageRoute parts={parts} url={url} /></RouteBoundary>;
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
