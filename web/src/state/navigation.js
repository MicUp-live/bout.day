import { signal } from '@preact/signals';

export const routeLocation = signal(new URL(window.location.href));
addEventListener('popstate', () => {
  routeLocation.value = new URL(window.location.href);
});

export function navigate(to, { replace = false } = {}) {
  if (replace) history.replaceState(null, '', to);
  else history.pushState(null, '', to);
  routeLocation.value = new URL(window.location.href);
  scrollTo(0, 0);
}

// Keep real links for accessibility and alternate click actions.
addEventListener('click', (e) => {
  const a = e.target.closest?.('a[href]');
  if (!a || a.target || e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
  const url = new URL(a.href);
  if (url.origin !== window.location.origin || url.pathname.startsWith('/api/') || url.pathname.startsWith('/_local/') || url.pathname.startsWith('/docs/')) return;
  e.preventDefault();
  navigate(url.pathname + url.search);
});
