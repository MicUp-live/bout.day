import { computed, signal } from '@preact/signals';
import { useEffect, useRef } from 'preact/hooks';
import { get, put } from './api.js';

// Embedded verbatim from service.KeyModifierPattern, KeyCodePatterns and KeyNamedCodes; tests/contracts fails when they drift.
const modifierPrefix = /^(Ctrl[+])?(Alt[+])?(Shift[+])?(Meta[+])?/;
const codePatterns = [/^Key[A-Z]$/, /^Digit\d$/, /^F([1-9]|1\d|2[0-4])$/, /^Numpad\d$/];
const namedCodes = new Set('NumpadAdd NumpadSubtract NumpadMultiply NumpadDivide NumpadDecimal NumpadEnter ArrowUp ArrowDown ArrowLeft ArrowRight Space Enter Backspace Delete Insert Home End PageUp PageDown Minus Equal BracketLeft BracketRight Backslash Semicolon Quote Backquote Comma Period Slash IntlBackslash'.split(' '));
export const MAX_BINDINGS_BYTES = 4096;
export const CLOCKS_GROUP = 'Clocks (SBO)';
export const SCORE_GROUP = 'Score (SK)';

const modifierCode = /^(Control|Shift|Alt|Meta|OS|AltGraph)(Left|Right)?$/;
const STORAGE_KEY = 'jamline.keybindings';
const API_PATH = '/api/auth/keybindings';

// Ids are wire format (saved per HNSO and in exported files); rename a label freely, never an id.
export const keyActions = [
  { id: 'sbo.toggle_jam', group: CLOCKS_GROUP, label: 'Start / end jam', defaultCombo: 'Space' },
  { id: 'sbo.toggle_official_timeout', group: CLOCKS_GROUP, label: 'Official timeout / end timeout', defaultCombo: 'KeyT' },
  { id: 'sbo.undo', group: CLOCKS_GROUP, label: 'Undo clock action', defaultCombo: 'KeyZ' },
  { id: 'sbo.period_plus_1s', group: CLOCKS_GROUP, label: 'Period clock +1s (while stopped)', defaultCombo: 'ArrowUp' },
  { id: 'sbo.period_minus_1s', group: CLOCKS_GROUP, label: 'Period clock −1s (while stopped)', defaultCombo: 'ArrowDown' },
  { id: 'sbo.start_jam', group: CLOCKS_GROUP, label: 'Start jam' },
  { id: 'sbo.end_jam', group: CLOCKS_GROUP, label: 'End jam' },
  { id: 'sbo.official_timeout', group: CLOCKS_GROUP, label: 'Official timeout' },
  { id: 'sbo.end_timeout', group: CLOCKS_GROUP, label: 'End timeout' },
  { id: 'sbo.home_timeout', group: CLOCKS_GROUP, label: 'Home team timeout' },
  { id: 'sbo.away_timeout', group: CLOCKS_GROUP, label: 'Away team timeout' },
  { id: 'sbo.home_review', group: CLOCKS_GROUP, label: 'Home official review' },
  { id: 'sbo.away_review', group: CLOCKS_GROUP, label: 'Away official review' },
  { id: 'sk.home_lead', group: SCORE_GROUP, team: 'home', label: 'Home lead', preset: 'KeyQ' },
  { id: 'sk.home_lost', group: SCORE_GROUP, team: 'home', label: 'Home lost', preset: 'KeyW' },
  { id: 'sk.home_calloff', group: SCORE_GROUP, team: 'home', label: 'Home call off', preset: 'KeyE' },
  { id: 'sk.home_star_pass', group: SCORE_GROUP, team: 'home', label: 'Home star pass / clear', preset: 'KeyR' },
  { id: 'sk.home_plus_1', group: SCORE_GROUP, team: 'home', label: 'Home trip points +1', preset: 'KeyA' },
  { id: 'sk.home_minus_1', group: SCORE_GROUP, team: 'home', label: 'Home trip points −1', preset: 'KeyS' },
  { id: 'sk.home_trip_4', group: SCORE_GROUP, team: 'home', label: 'Home trip = max points', preset: 'KeyD' },
  { id: 'sk.home_next_trip', group: SCORE_GROUP, team: 'home', label: 'Home next trip', preset: 'KeyF' },
  { id: 'sk.away_lead', group: SCORE_GROUP, team: 'away', label: 'Away lead', preset: 'KeyU' },
  { id: 'sk.away_lost', group: SCORE_GROUP, team: 'away', label: 'Away lost', preset: 'KeyI' },
  { id: 'sk.away_calloff', group: SCORE_GROUP, team: 'away', label: 'Away call off', preset: 'KeyO' },
  { id: 'sk.away_star_pass', group: SCORE_GROUP, team: 'away', label: 'Away star pass / clear', preset: 'KeyP' },
  { id: 'sk.away_plus_1', group: SCORE_GROUP, team: 'away', label: 'Away trip points +1', preset: 'KeyJ' },
  { id: 'sk.away_minus_1', group: SCORE_GROUP, team: 'away', label: 'Away trip points −1', preset: 'KeyK' },
  { id: 'sk.away_trip_4', group: SCORE_GROUP, team: 'away', label: 'Away trip = max points', preset: 'KeyL' },
  { id: 'sk.away_next_trip', group: SCORE_GROUP, team: 'away', label: 'Away next trip', preset: 'Semicolon' },
];

const actionById = new Map(keyActions.map((a) => [a.id, a]));
export const actionLabel = (id) => actionById.get(id)?.label ?? id;

const keyNames = { ArrowUp: '↑', ArrowDown: '↓', ArrowLeft: '←', ArrowRight: '→', Backquote: '`', Minus: '-', Equal: '=',
  BracketLeft: '[', BracketRight: ']', Backslash: '\\', Semicolon: ';', Quote: "'", Comma: ',', Period: '.', Slash: '/' };

function keyPart(code) {
  if (/^(Key|Digit)./.test(code)) return code.slice(-1);
  return code;
}

export function formatCombo(combo) {
  if (!combo) return 'Unbound';
  const parts = combo.split('+');
  const code = parts.pop();
  const key = keyNames[code] ?? keyPart(code).replace(/^Numpad/, 'Num ');
  return [...parts, key].join('+');
}

export function comboFromEvent(e) {
  if (!e.code || modifierCode.test(e.code)) return '';
  return `${e.ctrlKey ? 'Ctrl+' : ''}${e.altKey ? 'Alt+' : ''}${e.shiftKey ? 'Shift+' : ''}${e.metaKey ? 'Meta+' : ''}${e.code}`;
}

export function isValidCombo(combo) {
  const code = combo.replace(modifierPrefix, '');
  return namedCodes.has(code) || codePatterns.some((re) => re.test(code));
}

function byteLength(text) {
  return new TextEncoder().encode(text).length;
}

// validateBindings mirrors service.ValidateKeybindings so imports fail with the same rules the API enforces.
export function validateBindings(map) {
  if (!map || typeof map !== 'object' || Array.isArray(map)) return 'Shortcuts must be a JSON object of action id to key combo.';
  if (byteLength(JSON.stringify(map)) > MAX_BINDINGS_BYTES) return 'Shortcuts must be 4 KiB or smaller.';
  const owner = new Map();
  for (const [id, combo] of Object.entries(map)) {
    if (!actionById.has(id)) return `Unknown action "${id}".`;
    if (typeof combo !== 'string') return `${actionLabel(id)} must be a key combo string.`;
    if (!combo) continue;
    if (!isValidCombo(combo)) return `"${combo}" is not a key combo like Ctrl+Shift+KeyT or F13.`;
    if (owner.has(combo)) return `${formatCombo(combo)} is assigned to both ${actionLabel(owner.get(combo))} and ${actionLabel(id)}.`;
    owner.set(combo, id);
  }
  return '';
}

const VOLUNTEER_KEY = STORAGE_KEY;
const ACCOUNT_PREFIX = `${STORAGE_KEY}.account.`;
const ACTIVE_ACCOUNT_KEY = `${STORAGE_KEY}.active-account`;

function readStored(key) {
  try {
    const saved = JSON.parse(localStorage.getItem(key) ?? 'null');
    if (saved && !validateBindings(saved.bindings)) return { bindings: saved.bindings, unsynced: saved.unsynced === true };
  } catch {
    // A corrupt cache falls back to defaults rather than blocking the station.
  }
  return { bindings: {}, unsynced: false };
}

function writeStored(key, value) {
  try {
    if (value) localStorage.setItem(key, JSON.stringify(value));
    else localStorage.removeItem(key);
  } catch {
    // Private-mode storage quotas only cost persistence across reloads.
  }
}

// null means this browser is on the volunteer set; otherwise it is the opaque u_<hex> id of the signed-in HNSO.
function readActiveAccount() {
  try {
    return localStorage.getItem(ACTIVE_ACCOUNT_KEY) || null;
  } catch {
    return null;
  }
}

const accountId = signal(readActiveAccount());
const cacheKey = (id) => (id ? ACCOUNT_PREFIX + id : VOLUNTEER_KEY);
const stored = signal(readStored(cacheKey(accountId.value)));

function useAccount(id) {
  accountId.value = id;
  stored.value = readStored(cacheKey(id));
  try {
    if (id) localStorage.setItem(ACTIVE_ACCOUNT_KEY, id);
    else localStorage.removeItem(ACTIVE_ACCOUNT_KEY);
  } catch {
    // Ignored like writeStored.
  }
}

// Saved maps are partial; actions missing from them use their default unless a saved binding already took that combo.
export const activeBindings = computed(() => {
  const saved = stored.value.bindings;
  const taken = new Set(Object.values(saved).filter(Boolean));
  return Object.fromEntries(keyActions.map((a) => {
    if (Object.hasOwn(saved, a.id)) return [a.id, saved[a.id]];
    return [a.id, a.defaultCombo && !taken.has(a.defaultCombo) ? a.defaultCombo : ''];
  }));
});

const comboToAction = computed(() => {
  const out = {};
  for (const [id, combo] of Object.entries(activeBindings.value)) if (combo) out[combo] = id;
  return out;
});

export function ariaShortcuts(...ids) {
  const list = ids.map((id) => activeBindings.value[id]).filter(Boolean).map((combo) => {
    const parts = combo.split('+');
    const code = parts.pop();
    return [...parts.map((m) => (m === 'Ctrl' ? 'Control' : m)), keyPart(code)].join('+');
  });
  return list.length ? list.join(' ') : undefined;
}

export const keybindingsLinked = computed(() => accountId.value !== null);

let pushAbort = null;

function persist(bindings, unsynced) {
  stored.value = { bindings, unsynced };
  writeStored(cacheKey(accountId.value), stored.value);
}

async function pushToAccount() {
  const id = accountId.value;
  const { bindings, unsynced } = stored.value;
  if (!id || !unsynced) return;
  pushAbort?.abort();
  const abort = new AbortController();
  pushAbort = abort;
  try {
    await put(API_PATH, bindings, { signal: abort.signal });
    if (accountId.value === id && stored.value.bindings === bindings) persist(bindings, false);
  } catch (err) {
    if (err.status === 401 && accountId.value === id) releaseAccountKeybindings();
  }
}

// discardAccount drops one account's cache and, if it is the active one, returns this browser to the volunteer set.
function discardAccount(id) {
  if (!id) return;
  pushAbort?.abort();
  writeStored(ACCOUNT_PREFIX + id, null);
  if (accountId.value === id) useAccount(null);
}

// releaseAccountKeybindings runs on sign-out, account deletion, and any 401 the app treats as signed out.
export function releaseAccountKeybindings() {
  discardAccount(accountId.value ?? readActiveAccount());
}

// syncAccountKeybindings runs once a signed-in HNSO page loads. Only this account's own unsynced edits are pushed; a cache
// left by another account (expired session, closed tab) is deleted, never uploaded.
export async function syncAccountKeybindings() {
  let me;
  try {
    me = await get('/api/auth/me');
  } catch (err) {
    if (err.status === 401) releaseAccountKeybindings();
    return;
  }
  const previous = readActiveAccount();
  if (previous && previous !== me.user_id) discardAccount(previous);
  if (accountId.value !== me.user_id) useAccount(me.user_id);
  if (stored.value.unsynced) {
    await pushToAccount();
    return;
  }
  let remote;
  try {
    remote = await get(API_PATH);
  } catch {
    return;
  }
  if (accountId.value !== me.user_id) return;
  const bindings = Object.fromEntries(Object.entries(remote?.bindings ?? {}).filter(([id]) => actionById.has(id)));
  if (!validateBindings(bindings)) persist(bindings, false);
}

export function saveBindings(next) {
  const error = validateBindings(next);
  if (error) throw new Error(error);
  persist(next, true);
  void pushToAccount();
}

export const resetBindings = () => saveBindings({});

// applyMasterControlPreset binds every SK action to its preset key and unbinds anything else already on those keys.
export function applyMasterControlPreset() {
  const next = { ...activeBindings.value };
  const presetCombos = new Set(keyActions.filter((a) => a.preset).map((a) => a.preset));
  const cleared = Object.keys(next).filter((id) => next[id] && presetCombos.has(next[id]) && !actionById.get(id).preset);
  for (const id of cleared) next[id] = '';
  for (const a of keyActions) if (a.preset) next[a.id] = a.preset;
  saveBindings(next);
  return cleared;
}

if (typeof window !== 'undefined') {
  addEventListener('online', () => void pushToAccount());
  // Another tab signing in or out moves this tab to the same set.
  addEventListener('storage', (e) => {
    if (e.key !== null && e.key !== ACTIVE_ACCOUNT_KEY && e.key !== cacheKey(accountId.value)) return;
    accountId.value = readActiveAccount();
    stored.value = readStored(cacheKey(accountId.value));
  });
}

const mounted = new Set();

function onKeyDown(e) {
  if (e.repeat || e.isComposing || e.defaultPrevented) return;
  const el = e.target instanceof Element ? e.target : null;
  if (el?.closest('input, select, textarea, dialog, [contenteditable]:not([contenteditable="false"])')) return;
  const combo = comboFromEvent(e);
  const id = combo && comboToAction.value[combo];
  if (!id) return;
  if ((e.code === 'Space' || e.code === 'Enter' || e.code === 'NumpadEnter') && el?.closest('button, a, [role="button"], [role="switch"]')) return;
  for (const entry of mounted) {
    const run = entry.enabled && entry.handlers[id];
    if (run) {
      if (run() !== false) e.preventDefault();
      return;
    }
  }
}

// useKeymap registers a station's handlers with one shared document listener, so Master Control can mount Sbo and Sk
// together and each combo still fires exactly one action. A handler returns false to leave the key to the browser.
export function useKeymap(handlers, { enabled = true } = {}) {
  const entry = useRef(null);
  if (!entry.current) entry.current = { handlers, enabled };
  entry.current.handlers = handlers;
  entry.current.enabled = enabled;
  useEffect(() => {
    const me = entry.current;
    if (!mounted.size) {
      document.addEventListener('keydown', onKeyDown);
      // Stations are reached without an HNSO page, so confirm here that a remembered account is still signed in.
      if (accountId.value) void syncAccountKeybindings();
    }
    mounted.add(me);
    return () => {
      mounted.delete(me);
      if (!mounted.size) document.removeEventListener('keydown', onKeyDown);
    };
  }, []);
}
