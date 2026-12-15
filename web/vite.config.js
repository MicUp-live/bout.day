import { defineConfig } from 'vite';
import preact from '@preact/preset-vite';
import { readFileSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const page = (name) => fileURLToPath(new URL(name, import.meta.url));

// Build-only plugin: injects hashed /assets/*.{js,css} into dist/sw.js so offline reloads work even before a second visit.
function precacheSwAssets() {
  return {
    name: 'precache-sw-assets',
    apply: 'build',
    writeBundle(options, bundle) {
      const assets = Object.keys(bundle)
        .filter((f) => f.startsWith('assets/') && (f.endsWith('.js') || f.endsWith('.css')))
        .map((f) => `/${f}`)
        .sort((a, b) => a.localeCompare(b));
      const swPath = resolve(options.dir ?? 'dist', 'sw.js');
      const src = readFileSync(swPath, 'utf8');
      const next = src.replace('/*__PRECACHE_ASSETS__*/ []', JSON.stringify(assets));
      if (next !== src) writeFileSync(swPath, next);
    },
  };
}

// The Go API serves /api locally on 8080 (go run ./cmd/api); Vite proxies so cookies stay same-origin in dev.
export default defineConfig({
  plugins: [preact(), precacheSwAssets()],
  // index.html is the crawlable homepage; app.html is the noindex shell for every other route, so none of them flash homepage markup.
  build: {
    target: ['safari15.4', 'chrome100'],
    cssTarget: ['safari15.4', 'chrome100'],
    sourcemap: false,
    rollupOptions: { input: { index: page('index.html'), app: page('app.html') } },
  },
  server: { proxy: { '/api': 'http://127.0.0.1:8080', '/sponsors': 'http://127.0.0.1:8080', '/_local': 'http://127.0.0.1:8080' } },
});
