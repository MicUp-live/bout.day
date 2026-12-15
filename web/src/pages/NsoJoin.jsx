import { useRoleJoin } from '../state/useRoleJoin.js';
import { roleNames, stationGroups } from './nso/roles.js';
import '../styles/layout.css';

// NsoJoin requests a station with the bout PIN, then polls with the claim secret until the Head NSO approves.
export function NsoJoin({ code, query }) {
  const { bout, waiting, reconnecting, error, submit } = useRoleJoin({
    code,
    pollMs: 2000,
    storageKey: 'jamline.official',
    targetUrl: (role) => `/b/${code}/nso/${role}`,
  });

  if (!bout.value) return <main class="page">{error.value ? <p class="error">{error.value}</p> : <p class="muted">Loading…</p>}</main>;
  return (
    <main class="page">
      <h1>Join the NSO crew</h1>
      <p class="muted">{bout.value.teams.home.name} vs {bout.value.teams.away.name}</p>
      {waiting.value ? (
        <output class="card stack">
          <p>Waiting for the Head NSO to approve <strong>{roleNames[waiting.value.role]}</strong>…</p>
          {reconnecting.value && <p class="muted">Connection interrupted — reconnecting to check approval…</p>}
          <button type="button" onClick={() => (waiting.value = null)}>Cancel</button>
        </output>
      ) : (
        <form class="card stack" onSubmit={submit}>
          <label class="stack">
            <span>Station</span>
            <select name="role">
              {stationGroups.map((g) => <optgroup key={g.label} label={g.label}>{g.roles.map((r) => <option key={r} value={r} selected={r === (query.get('role') ?? 'sbo')}>{roleNames[r]}</option>)}</optgroup>)}
            </select>
          </label>
          <label class="stack">
            <span>Your name</span>
            <input name="name" required maxLength={64} defaultValue={localStorage.getItem('jamline.official') ?? ''} autocomplete="nickname" />
          </label>
          <label class="stack">
            <span>Bout PIN</span>
            <input name="pin" required inputMode="numeric" autocomplete="off" defaultValue={query.get('pin') ?? ''} />
          </label>
          <button class="primary" type="submit">Request station</button>
        </form>
      )}
      {error.value && <p class="error" role="alert">{error.value}</p>}
    </main>
  );
}
