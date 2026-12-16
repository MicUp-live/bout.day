export class ApiError extends Error {
  constructor(status, code, message) {
    super(message || code || `HTTP ${status}`);
    this.status = status;
    this.code = code;
  }
}

// Cookie-authenticated calls rely on same-origin + JSON for CSRF, so every body goes out as application/json.
export async function api(path, { method = 'GET', body, token, headers = {}, signal, timeoutMs = method === 'GET' ? 8000 : 0 } = {}) {
  const init = { method, headers: { ...headers }, credentials: 'same-origin' };
  if (signal) init.signal = signal;
  if (body !== undefined) {
    init.headers['Content-Type'] = 'application/json';
    init.body = JSON.stringify(body);
  }
  if (token) {
    init.headers.Authorization = `Bearer ${token}`;
  }
  if (!timeoutMs || signal?.aborted) return request(path, init);
  // Older tablets lack AbortSignal.any. Keep the deadline through the response body, not just headers.
  const controller = new AbortController();
  const abort = () => controller.abort();
  signal?.addEventListener('abort', abort, { once: true });
  const timer = setTimeout(abort, timeoutMs);
  try {
    return await request(path, { ...init, signal: controller.signal });
  } catch (err) {
    if (controller.signal.aborted && !signal?.aborted) throw new Error('Request timed out.', { cause: err });
    throw err;
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener('abort', abort);
  }
}

async function request(path, init) {
  const res = await fetch(path, init);
  const text = await res.text();
  let data = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      // A proxy error page or a captive portal answers in HTML; surface it as an ApiError, never a SyntaxError.
      throw nonJsonError(res);
    }
  }
  if (!res.ok) {
    throw new ApiError(res.status, data?.error, data?.message);
  }
  return { status: res.status, data };
}

// The API only ever answers in JSON, so anything else came from a gateway or a Wi-Fi login page. Callers that retry
// (the NSO outbox) treat both codes as transient.
export const TRANSIENT_HTTP_CODES = new Set(['HTTP_ERROR', 'NON_JSON_RESPONSE']);

// Spread reconnects ±30% so a venue's tablets do not all retry in the same instant after a Wi-Fi outage.
export const reconnectDelay = (attempt) => Math.round(Math.min(15000, 500 * 2 ** attempt) * (0.7 + Math.random() * 0.6));

function nonJsonError(res) {
  if (!res.ok) return new ApiError(res.status, 'HTTP_ERROR', `HTTP ${res.status}`);
  return new ApiError(res.status, 'NON_JSON_RESPONSE', 'The server sent an unexpected reply. Check the network (a Wi-Fi sign-in page can cause this) and try again.');
}

export const get = (path, opts) => api(path, opts).then((r) => r.data);
export const post = (path, body, opts = {}) => api(path, { ...opts, method: 'POST', body: body ?? {} }).then((r) => r.data);
export const put = (path, body, opts = {}) => api(path, { ...opts, method: 'PUT', body: body ?? {} }).then((r) => r.data);

// crypto.randomUUID requires a secure context (HTTPS/localhost); fall back to getRandomValues on plain-HTTP venue LANs.
export function randomId() {
  if (typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  const bytes = crypto.getRandomValues(new Uint8Array(16));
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

export function formString(formData, name) {
  const v = formData.get(name);
  return typeof v === 'string' ? v : '';
}

function isTokenExpired(token) {
  try {
    const payload = token.split('.')[1];
    if (!payload) return false;
    const json = atob(payload.replaceAll('-', '+').replaceAll('_', '/'));
    const { exp } = JSON.parse(json);
    return typeof exp === 'number' && exp * 1000 <= Date.now();
  } catch {
    return false;
  }
}

function pruneExpiredRoleTokens() {
  for (let i = localStorage.length - 1; i >= 0; i--) {
    const k = localStorage.key(i);
    if (!k?.startsWith(TOKEN_PREFIX)) continue;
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
