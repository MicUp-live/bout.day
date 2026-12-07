export class ApiError extends Error {
  constructor(status, code, message) {
    super(message || code || `HTTP ${status}`);
    this.status = status;
    this.code = code;
  }
}

// Cookie-authenticated calls rely on same-origin + JSON for CSRF, so every body goes out as application/json.
export async function api(path, { method = 'GET', body, token, headers = {} } = {}) {
  const init = { method, headers: { ...headers }, credentials: 'same-origin' };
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

export function deviceId() {
  let id = localStorage.getItem('jamline.device');
  if (!id) {
    id = crypto.randomUUID();
    localStorage.setItem('jamline.device', id);
  }
  return id;
}

// Role tokens live per tab so two stations on one laptop (or a spare) never share a lease.
export const roleToken = {
  get: (boutId, role) => sessionStorage.getItem(`jamline.token.${boutId}.${role}`),
  set: (boutId, role, token) => sessionStorage.setItem(`jamline.token.${boutId}.${role}`, token),
  clear: (boutId, role) => sessionStorage.removeItem(`jamline.token.${boutId}.${role}`),
};
