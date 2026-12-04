import { mkdirSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

// Walkthrough collects one screenshot per device per story step and writes a single HTML page at the end.
export class Walkthrough {
  constructor(dir) {
    this.dir = dir;
    this.steps = [];
    mkdirSync(dir, { recursive: true });
    for (const f of readdirSync(dir)) {
      if (f.endsWith('.png') || f === 'index.html') rmSync(join(dir, f), { force: true });
    }
  }

  async step(title, devices) {
    const n = this.steps.length + 1;
    const shots = [];
    for (const [name, page] of Object.entries(devices)) {
      const file = `${String(n).padStart(2, '0')}-${name}.png`;
      await page.screenshot({ path: join(this.dir, file), omitBackground: name === 'obs' });
      shots.push({ name, file });
    }
    this.steps.push({ n, title, shots });
  }

  write() {
    const esc = (s) => s.replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c]);
    const body = this.steps
      .map((s) => `<section><h2>${s.n}. ${esc(s.title)}</h2><div class="shots">${s.shots
        .map((x) => `<figure><img src="${x.file}" alt="${esc(x.name)}" loading="lazy"><figcaption>${esc(x.name)}</figcaption></figure>`)
        .join('')}</div></section>`)
      .join('\n');
    writeFileSync(
      join(this.dir, 'index.html'),
      `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>JamLine Bout-Night Walkthrough</title><style>body{font-family:system-ui,sans-serif;background:#111;color:#eee;margin:1.5rem;line-height:1.5}header{display:flex;justify-content:space-between;align-items:baseline;gap:1rem;flex-wrap:wrap;border-bottom:1px solid #333;padding-bottom:.75rem;margin-bottom:1.5rem}a{color:#7dd3fc}section{margin-bottom:2rem}.shots{display:flex;gap:1rem;overflow-x:auto;padding-bottom:.5rem}figure{margin:0;flex:0 0 auto}img{max-block-size:420px;border:1px solid #444;background:repeating-conic-gradient(#333 0 25%,#222 0 50%) 0 0/16px 16px}figcaption{font-size:.85rem;color:#aaa;margin-top:.35rem}</style><header><h1>JamLine Bout-Night Walkthrough</h1><a href="/">Back to JamLine</a></header>\n${body}</html>\n`,
    );
  }
}
