import { defineConfig } from 'vite';
import preact from '@preact/preset-vite';

// The Go API serves /api locally on 8080 (go run ./cmd/api); Vite proxies so cookies stay same-origin in dev.
export default defineConfig({
  plugins: [preact()],
  build: { target: ['safari15.4', 'chrome100'], cssTarget: ['safari15.4', 'chrome100'], sourcemap: false },
  server: { proxy: { '/api': 'http://127.0.0.1:8080', '/sponsors': 'http://127.0.0.1:8080', '/_local': 'http://127.0.0.1:8080' } },
});
