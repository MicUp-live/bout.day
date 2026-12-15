import { useRoleJoin } from '../state/useRoleJoin.js';
import { roleNames } from './nso/roles.js';
import '../styles/layout.css';

// CoachJoin lets bench staff request Home or Away coach access with the bout PIN and polls until HNSO approves.
export function CoachJoin({ code, query }) {
  const { bout, waiting, reconnecting, error, submit } = useRoleJoin({
    code,
    pollMs: 1500,
    storageKey: 'jamline.coach',
    targetUrl: (role) => `/b/${code}/coach/${role}`,
  });

  if (!bout.value) return <main class="page">{error.value ? <p class="error">{error.value}</p> : <p class="muted">Loading…</p>}</main>;
  const initialRole = query.get('role') === 'coach2' ? 'coach2' : 'coach1';
  const homeName = bout.value.teams.home.name;
  const awayName = bout.value.teams.away.name;

  return (
    <main class="page">
      <h1>Join as Bench Coach</h1>
      <p class="muted">{homeName} vs {awayName}</p>
      {waiting.value ? (
        <output class="card stack">
          <p>
            Waiting for the Head NSO to approve <strong>{roleNames[waiting.value.role]}</strong> (
            {waiting.value.role === 'coach1' ? homeName : awayName})…
          </p>
          {reconnecting.value && <p class="muted">Connection interrupted — reconnecting to check approval…</p>}
          <button type="button" onClick={() => (waiting.value = null)}>Cancel</button>
        </output>
      ) : (
        <form class="card stack" onSubmit={submit}>
          <label class="stack">
            <span>Team Bench</span>
            <select name="role">
              <option value="coach1" selected={initialRole === 'coach1'}>Home Coach — {homeName}</option>
              <option value="coach2" selected={initialRole === 'coach2'}>Away Coach — {awayName}</option>
            </select>
          </label>
          <label class="stack">
            <span>Your name</span>
            <input name="name" required maxLength={64} defaultValue={localStorage.getItem('jamline.coach') ?? ''} autocomplete="nickname" />
          </label>
          <label class="stack">
            <span>Bout PIN</span>
            <input name="pin" required inputMode="numeric" autocomplete="off" defaultValue={query.get('pin') ?? ''} />
          </label>
          <button class="primary" type="submit">Request bench access</button>
        </form>
      )}
      {error.value && <p class="error" role="alert">{error.value}</p>}
    </main>
  );
}
