import { useSignal, useSignalEffect } from '@preact/signals';
import { api, deviceId, get, post, roleToken } from './api.js';
import { navigate } from '../main.jsx';

export function useRoleJoin({ code, pollMs, storageKey, targetUrl }) {
  const bout = useSignal(null);
  const waiting = useSignal(null);
  const error = useSignal('');

  useSignalEffect(() => {
    let cancelled = false;
    get(`/api/bouts/${code}/public-snapshot`)
      .then((b) => {
        if (!cancelled) bout.value = b;
      })
      .catch((err) => {
        if (!cancelled) error.value = err.message;
      });
    return () => {
      cancelled = true;
    };
  });

  useSignalEffect(() => {
    const w = waiting.value;
    if (!w) return;
    let cancelled = false;
    const id = setInterval(async () => {
      try {
        const { status, data } = await api(`/api/bouts/${w.boutId}/role-requests/${w.request_id}`, {
          headers: { 'X-Claim-Secret': w.claim_secret },
        });
        if (cancelled) return;
        if (status === 200 && data.token) {
          clearInterval(id);
          roleToken.set(w.boutId, w.role, data.token);
          navigate(targetUrl(w.role));
        }
      } catch (err) {
        if (cancelled) return;
        clearInterval(id);
        waiting.value = null;
        error.value = err.status === 410 ? 'The Head NSO declined or revoked this request.' : err.message;
      }
    }, pollMs);
    return () => {
      cancelled = true;
      clearInterval(id);
    };
  });

  const submit = async (e) => {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    error.value = '';
    try {
      const role = String(f.get('role') ?? '');
      const name = String(f.get('name') ?? '');
      const pin = String(f.get('pin') ?? '');
      const created = await post(`/api/bouts/${bout.value.bout_id}/role-requests`, {
        role,
        device_id: deviceId(),
        official_name: name,
        join_pin: pin,
      });
      localStorage.setItem(storageKey, name);
      waiting.value = { ...created, role, boutId: bout.value.bout_id };
    } catch (err) {
      error.value = err.code === 'INVALID_JOIN_PIN' ? 'That PIN is not right. Ask the Head NSO.' : `${err.code ?? 'ERROR'}: ${err.message}`;
    }
  };

  return { bout, waiting, error, submit };
}
