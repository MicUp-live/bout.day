import { useSignal, useSignalEffect } from '@preact/signals';
import { api, ApiError, deviceId, formString, get, post, roleToken, TRANSIENT_HTTP_CODES } from './api.js';
import { navigate } from './navigation.js';

function isTerminalPollError(err) {
  return (
    err instanceof ApiError &&
    err.status >= 400 &&
    err.status < 500 &&
    err.status !== 429 &&
    !TRANSIENT_HTTP_CODES.has(err.code)
  );
}

function terminalPollMessage(err) {
  if (err.status === 404 || err.status === 410) return 'The Head NSO declined or revoked this request.';
  if (err.status === 401 || err.status === 403) return 'This join request is no longer valid. Please request the station again.';
  return err.message;
}

export function useRoleJoin({ code, pollMs, storageKey, targetUrl }) {
  const bout = useSignal(null);
  const waiting = useSignal(null);
  const reconnecting = useSignal(false);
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
    if (!w) {
      reconnecting.value = false;
      return;
    }
    let cancelled = false;
    const id = setInterval(async () => {
      try {
        const { status, data } = await api(`/api/bouts/${w.boutId}/role-requests/${w.request_id}`, {
          headers: { 'X-Claim-Secret': w.claim_secret },
        });
        if (cancelled) return;
        reconnecting.value = false;
        if (status === 200 && data.token) {
          clearInterval(id);
          roleToken.set(w.boutId, w.role, data.token);
          navigate(targetUrl(w.role));
        }
      } catch (err) {
        if (cancelled) return;
        if (isTerminalPollError(err)) {
          clearInterval(id);
          waiting.value = null;
          reconnecting.value = false;
          error.value = terminalPollMessage(err);
          return;
        }
        // Keep waiting (and claim_secret) across venue Wi-Fi drops, 5xx, or captive portals.
        reconnecting.value = true;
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
    reconnecting.value = false;
    try {
      const role = formString(f, 'role');
      const name = formString(f, 'name');
      const pin = formString(f, 'pin');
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

  return { bout, waiting, reconnecting, error, submit };
}
