import { render } from 'preact';
import { signal } from '@preact/signals';
import './styles/tokens.css';
import './styles/layout.css';
import { Landing } from './pages/Landing.jsx';
import { Login } from './pages/Login.jsx';
import { Dashboard } from './pages/Dashboard.jsx';
import { BoutView } from './pages/BoutView.jsx';
import { NsoJoin } from './pages/NsoJoin.jsx';
import { CoachJoin } from './pages/CoachJoin.jsx';
import { CoachView } from './pages/CoachView.jsx';
import { HnsoConsole } from './pages/HnsoConsole.jsx';
import { Station } from './pages/nso/Station.jsx';

const location = signal(new URL(window.location.href));
addEventListener('popstate', () => {
  location.value = new URL(window.location.href);
});

export function navigate(to) {
  history.pushState(null, '', to);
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

function App() {
  const url = location.value;
  const parts = url.pathname.split('/').filter(Boolean);
  const query = url.searchParams;
  if (parts.length === 0) return <Landing />;
  if (parts[0] === 'login') return <Login />;
  if (parts[0] === 'dashboard') return <Dashboard />;
  if (parts[0] === 'b' && parts[1]) {
    const code = parts[1].toUpperCase();
    if (parts[2] === 'coach') {
      if (parts[3] === 'join' || !parts[3]) return <CoachJoin key={code} code={code} query={query} />;
      return <CoachView key={`${code}/${parts[3]}`} code={code} role={parts[3]} />;
    }
    if (parts[2] !== 'nso') return <BoutView key={code} code={code} mode={query.get('mode') ?? 'auto'} query={query} />;
    if (parts[3] === 'join' || !parts[3]) return <NsoJoin key={code} code={code} query={query} />;
    if (parts[3] === 'hnso') return <HnsoConsole key={code} code={code} />;
    return <Station key={`${code}/${parts[3]}`} code={code} role={parts[3]} />;
  }
  return (
    <main class="page">
      <h1>Not found</h1>
      <a href="/">Go to bout.day</a>
    </main>
  );
}

render(<App />, document.getElementById('app'));

if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  void navigator.serviceWorker.register('/sw.js').catch(() => {});
}
