import { defineConfig } from 'vite';
import preact from '@preact/preset-vite';
import { fileURLToPath } from 'node:url';

const page = (name) => fileURLToPath(new URL(name, import.meta.url));

// The Go API serves /api locally on 8080 (go run ./cmd/api); Vite proxies so cookies stay same-origin in dev.
export default defineConfig({
  plugins: [preact()],
  // index.html is the crawlable homepage; app.html is the noindex shell for every other route, so none of them flash homepage markup.
  build: {
    target: ['safari15.4', 'chrome100'],
    cssTarget: ['safari15.4', 'chrome100'],
    sourcemap: false,
    rollupOptions: { input: { index: page('index.html'), app: page('app.html') } },
  },
  server: { proxy: { '/api': 'http://127.0.0.1:8080', '/sponsors': 'http://127.0.0.1:8080', '/_local': 'http://127.0.0.1:8080' } },
});
