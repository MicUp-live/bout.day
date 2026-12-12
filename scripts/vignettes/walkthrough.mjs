import { execFileSync } from 'node:child_process';
import { mkdirSync, readdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { sanitizeDisplayUrl, writeHelpCenter } from './lib/help-center.mjs';

export const WALKTHROUGH_DIR =
  process.env.JAMLINE_WALKTHROUGH_DIR || fileURLToPath(new URL('../../web/test-results/help/', import.meta.url));

export const CHAPTER_ORDER = [
  'pre-bout-setup',
  'crew-onboarding',
  'clocks-and-scoring',
  'penalties-and-lineups',
  'penalty-box',
  'bench-coach',
  'displays-and-broadcast',
  'failover-and-recovery',
  'overtime-and-statsbook',
];

let hasCwebp;
function maybeWebp(pngPath, relPng) {
  if (hasCwebp === undefined) {
    try {
      execFileSync('cwebp', ['-version'], { stdio: 'ignore' });
      hasCwebp = true;
    } catch {
      hasCwebp = false;
    }
  }
  if (!hasCwebp) return relPng;
  const webpPath = pngPath.replace(/\.png$/, '.webp');
  try {
    execFileSync('cwebp', ['-quiet', '-q', '84', pngPath, '-o', webpPath], { stdio: 'ignore' });
    rmSync(pngPath, { force: true });
    return relPng.replace(/\.png$/, '.webp');
  } catch {
    return relPng;
  }
}

const fixedModes = new Set(['obs', 'arena', 'projector', 'led']);

const RESPONSIVE_VARIANTS = [
  { id: 'desktop', label: 'Desktop', viewport: { width: 1280, height: 800 } },
  { id: 'tablet', label: 'Tablet', viewport: { width: 768, height: 1024 } },
  { id: 'phone', label: 'Phone', viewport: { width: 375, height: 812 } },
];

function isFixedDisplay(name, route) {
  if (fixedModes.has(name) || name.startsWith('obs')) return true;
  return /[?&]mode=(arena|projector|led|overlay)\b/.test(route);
}

async function settleAnimations(page) {
  try {
    await page.evaluate(() => {
      const finite = document.getAnimations().filter((a) => {
        const t = a.effect?.getComputedTiming?.();
        return a.playState === 'running' && t && Number.isFinite(t.endTime);
      });
      if (!finite.length) return null;
      return Promise.race([Promise.allSettled(finite.map((a) => a.finished)), new Promise((r) => setTimeout(r, 1000))]);
    });
  } catch {
    // Ignore if navigating.
  }
}

// Walkthrough collects screenshots across named chapters, runs QA checks on every beat, and merges all specs into one Help Center.
export class Walkthrough {
  constructor(dir) {
    this.dir = dir;
    this.chapters = [];
    this.current = null;
    this.findings = [];
    this.watchedPages = new WeakSet();
    mkdirSync(join(dir, 'shots'), { recursive: true });
    mkdirSync(join(dir, 'chapters'), { recursive: true });
  }

  chapter(slug, { title, shortTitle, phase, summary }) {
    this.current = { slug, title, shortTitle: shortTitle ?? title, phase: phase ?? '', summary: summary ?? '', steps: [] };
    this.chapters.push(this.current);
    const shotDir = join(this.dir, 'shots', slug);
    rmSync(shotDir, { recursive: true, force: true });
    mkdirSync(shotDir, { recursive: true });
  }

  watch(page, label) {
    if (this.watchedPages.has(page)) return;
    this.watchedPages.add(page);
    page.on('pageerror', (err) => {
      this.findings.push({ severity: 'high', type: 'pageerror', label, message: err.message });
    });
    page.on('console', (msg) => {
      if (msg.type() !== 'error') return;
      const text = msg.text();
      // Ignore expected browser network logs from intentional offline, lease-handoff (409), lineup-wait (422), and post-final (410) steps.
      if (/Failed to load resource:.*(ERR_INTERNET_DISCONNECTED|409|410|422)/.test(text)) return;
      this.findings.push({ severity: 'medium', type: 'console.error', label, message: text });
    });
  }

  async inspectPage(page, label, stepTitle) {
    try {
      const audit = await page.evaluate(() => {
        const overflowX = document.documentElement.scrollWidth - window.innerWidth;
        const brokenImgs = [...document.querySelectorAll('img')]
          .filter((img) => img.complete && img.naturalWidth === 0)
          .map((img) => img.getAttribute('src') || img.alt || 'img');
        return { overflowX, brokenImgs };
      });
      if (audit.overflowX > 4) {
        this.findings.push({ severity: 'medium', type: 'horizontal_overflow', label, step: stepTitle, overflowPx: audit.overflowX });
      }
      if (audit.brokenImgs.length > 0) {
        this.findings.push({ severity: 'high', type: 'broken_image', label, step: stepTitle, srcs: audit.brokenImgs });
      }
    } catch {
      // Ignore closed/navigating page.
    }
  }

  async step(title, devices, { summary = '', roles = [], fullPage = false } = {}) {
    if (!this.current) this.chapter('walkthrough', { title: 'Bout-Night Walkthrough', summary: '' });
    const slug = this.current.slug;
    mkdirSync(join(this.dir, 'shots', slug), { recursive: true });
    const n = this.current.steps.length + 1;
    const prefix = String(n).padStart(2, '0');
    const shots = [];

    for (const [name, page] of Object.entries(devices)) {
      this.watch(page, name);
      const route = sanitizeDisplayUrl(page.url());
      const isObs = name === 'obs' || name.startsWith('obs-');

      if (isFixedDisplay(name, route)) {
        await settleAnimations(page);
        await this.inspectPage(page, name, title);
        const file = `${prefix}-${name}.png`;
        const relPath = `shots/${slug}/${file}`;
        await page.screenshot({ path: join(this.dir, relPath), omitBackground: isObs, fullPage });
        const finalRel = maybeWebp(join(this.dir, relPath), relPath);
        shots.push({ name, group: name, variant: 'fixed', variantLabel: '', relPath: finalRel, route });
        continue;
      }

      const origViewport = page.viewportSize();
      try {
        for (const v of RESPONSIVE_VARIANTS) {
          await page.setViewportSize(v.viewport);
          await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
          await settleAnimations(page);
          await this.inspectPage(page, `${name} (${v.label})`, title);
          const hasOpenDialog = await page.evaluate(() => !!document.querySelector('dialog[open]')).catch(() => false);
          const file = `${prefix}-${name}-${v.id}.png`;
          const relPath = `shots/${slug}/${file}`;
          await page.screenshot({ path: join(this.dir, relPath), fullPage: !hasOpenDialog });
          const finalRel = maybeWebp(join(this.dir, relPath), relPath);
          shots.push({ name, group: name, variant: v.id, variantLabel: v.label, relPath: finalRel, route });
        }
      } finally {
        if (origViewport) {
          await page.setViewportSize(origViewport);
          await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))).catch(() => {});
        }
      }
    }
    this.current.steps.push({ n, title, summary, roles, shots });
  }

  // Stories run in parallel workers, so each only saves its own chapters and findings; finalize-help.mjs merges them once
  // every story has finished.
  write() {
    for (const c of this.chapters) {
      writeJsonAtomically(join(this.dir, 'chapters', `${c.slug}.json`), c);
    }
    if (this.chapters.length > 0) {
      writeJsonAtomically(join(this.dir, 'findings', `${this.chapters[0].slug}.json`), this.findings);
    }
  }
}

function writeJsonAtomically(file, value) {
  mkdirSync(join(file, '..'), { recursive: true });
  const tmp = `${file}.${process.pid}.tmp`;
  writeFileSync(tmp, JSON.stringify(value, null, 2));
  renameSync(tmp, file);
}

function readJsonDir(dir) {
  try {
    return readdirSync(dir)
      .filter((f) => f.endsWith('.json'))
      .map((f) => JSON.parse(readFileSync(join(dir, f), 'utf8')));
  } catch (err) {
    if (err.code === 'ENOENT') return [];
    throw err;
  }
}

// Builds the Help Center from every chapter the stories saved; a run that saved none leaves the directory untouched.
export function writeMergedHelpCenter(dir) {
  const chapters = readJsonDir(join(dir, 'chapters')).sort((a, b) => {
    const ia = CHAPTER_ORDER.indexOf(a.slug);
    const ib = CHAPTER_ORDER.indexOf(b.slug);
    return (ia === -1 ? 999 : ia) - (ib === -1 ? 999 : ib) || a.slug.localeCompare(b.slug);
  });
  if (chapters.length === 0) return;
  writeHelpCenter(dir, chapters, readJsonDir(join(dir, 'findings')).flat());
  // Findings describe this run only and are not part of the published Help Center.
  rmSync(join(dir, 'findings'), { recursive: true, force: true });
}
