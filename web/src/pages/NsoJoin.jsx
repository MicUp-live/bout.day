import { useSignal, useSignalEffect } from '@preact/signals';
import { deviceId, get, post, api, roleToken } from '../state/api.js';
import { navigate } from '../main.jsx';
import { roleNames, stationGroups } from './nso/roles.js';

// NsoJoin requests a station with the bout PIN, then polls with the claim secret until the Head NSO approves.
export function NsoJoin({ code, query }) {
  const bout = useSignal(null);
  const waiting = useSignal(null);
  const error = useSignal('');

  useSignalEffect(() => {
    get(`/api/bouts/${code}/public-snapshot`).then((b) => (bout.value = b)).catch((err) => (error.value = err.message));
  });

  useSignalEffect(() => {
    const w = waiting.value;
    if (!w) return;
    const id = setInterval(async () => {
      try {
        const { status, data } = await api(`/api/bouts/${w.boutId}/role-requests/${w.request_id}`, { headers: { 'X-Claim-Secret': w.claim_secret } });
        if (status === 200 && data.token) {
          clearInterval(id);
          roleToken.set(w.boutId, w.role, data.token);
          navigate(`/b/${code}/nso/${w.role}`);
        }
      } catch (err) {
        clearInterval(id);
        waiting.value = null;
        error.value = err.status === 410 ? 'The Head NSO declined or revoked this request.' : err.message;
      }
    }, 2000);
    return () => clearInterval(id);
  });

  const submit = async (e) => {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    error.value = '';
    try {
      const role = f.get('role');
      const created = await post(`/api/bouts/${bout.value.bout_id}/role-requests`, {
        role, device_id: deviceId(), official_name: f.get('name'), join_pin: f.get('pin'),
      });
      localStorage.setItem('jamline.official', f.get('name'));
      waiting.value = { ...created, role, boutId: bout.value.bout_id };
    } catch (err) {
      error.value = err.code === 'INVALID_JOIN_PIN' ? 'That PIN is not right. Ask the Head NSO.' : `${err.code ?? 'ERROR'}: ${err.message}`;
    }
  };

  if (!bout.value) return <main class="page">{error.value ? <p class="error">{error.value}</p> : <p class="muted">Loading…</p>}</main>;
  return (
    <main class="page">
      <h1>Join the NSO crew</h1>
      <p class="muted">{bout.value.teams.home.name} vs {bout.value.teams.away.name}</p>
      {waiting.value ? (
        <div class="card" role="status">
          <p>Waiting for the Head NSO to approve <strong>{roleNames[waiting.value.role]}</strong>…</p>
          <button type="button" onClick={() => (waiting.value = null)}>Cancel</button>
        </div>
      ) : (
        <form class="card stack" onSubmit={submit}>
          <label class="stack">Station
            <select name="role" value={query.get('role') ?? 'sbo'}>
              {stationGroups.map((g) => <optgroup key={g.label} label={g.label}>{g.roles.map((r) => <option key={r} value={r}>{roleNames[r]}</option>)}</optgroup>)}
            </select>
          </label>
          <label class="stack">Your name<input name="name" required maxLength={64} value={localStorage.getItem('jamline.official') ?? ''} autocomplete="nickname" /></label>
          <label class="stack">Bout PIN<input name="pin" required inputMode="numeric" autocomplete="off" value={query.get('pin') ?? ''} /></label>
          <button class="primary" type="submit">Request station</button>
        </form>
      )}
      {error.value && <p class="error" role="alert">{error.value}</p>}
    </main>
  );
}
