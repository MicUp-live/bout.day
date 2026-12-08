export class ApiError extends Error {
  constructor(status, code, message) {
    super(message || code || `HTTP ${status}`);
    this.status = status;
    this.code = code;
  }
}

// Cookie-authenticated calls rely on same-origin + JSON for CSRF, so every body goes out as application/json.
export async function api(path, { method = 'GET', body, token, headers = {}, signal } = {}) {
  const init = { method, headers: { ...headers }, credentials: 'same-origin' };
  if (signal) init.signal = signal;
  if (body !== undefined) {
    init.headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  if (token) {
    init.headers.Authorization = `Bearer ${token}`;
  }
  const res = await fetch(path, init);
  const text = await res.text();
  const data = text ? JSON.parse(text) : null;
  if (!res.ok) {
    throw new ApiError(res.status, data?.error, data?.message);
  }
  return { status: res.status, data };
}

export const get = (path, opts) => api(path, opts).then((r) => r.data);
export const post = (path, body, opts = {}) => api(path, { ...opts, method: 'POST', body: body ?? {} }).then((r) => r.data);
export const put = (path, body, opts = {}) => api(path, { ...opts, method: 'PUT', body: body ?? {} }).then((r) => r.data);

// crypto.randomUUID requires a secure context (HTTPS/localhost); fall back to getRandomValues on plain-HTTP venue LANs.
export function randomId() {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  const bytes = new Uint8Array(16);
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
  }
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

export function deviceId() {
  let id = localStorage.getItem('jamline.device');
  if (!id) {
    id = randomId();
    localStorage.setItem('jamline.device', id);
  }
  return id;
}

const TOKEN_PREFIX = 'jamline.token.';

function isTokenExpired(token) {
  try {
    const payload = token.split('.')[1];
    if (!payload) return false;
    const json = atob(payload.replace(/-/g, '+').replace(/_/g, '/'));
    const { exp } = JSON.parse(json);
    return typeof exp === 'number' && exp * 1000 <= Date.now();
  } catch {
    return false;
  }
}

function pruneExpiredRoleTokens() {
  for (let i = localStorage.length - 1; i >= 0; i--) {
    const k = localStorage.key(i);
    if (!k || !k.startsWith(TOKEN_PREFIX)) continue;
    const v = localStorage.getItem(k);
    if (v && isTokenExpired(v)) {
      localStorage.removeItem(k);
    }
  }
}

// Role tokens persist in localStorage keyed by (boutId, role) so mobile tab eviction or accidental tab closes do not
// drop an NSO or coach mid-bout, while still keeping multiple stations on one device independent.
export const roleToken = {
  get: (boutId, role) => {
    const key = `${TOKEN_PREFIX}${boutId}.${role}`;
    const token = localStorage.getItem(key);
    if (!token) return null;
    if (isTokenExpired(token)) {
      localStorage.removeItem(key);
      return null;
    }
    return token;
  },
  set: (boutId, role, token) => {
    pruneExpiredRoleTokens();
    localStorage.setItem(`${TOKEN_PREFIX}${boutId}.${role}`, token);
  },
  clear: (boutId, role) => localStorage.removeItem(`${TOKEN_PREFIX}${boutId}.${role}`),
};
