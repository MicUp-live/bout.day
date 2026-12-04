import { useRef } from 'preact/hooks';
import { useSignal, useSignalEffect } from '@preact/signals';
import { get, post } from '../state/api.js';
import { navigate } from '../main.jsx';
import { StationFrame, useStation } from './nso/Station.jsx';
import { AllRoles } from './nso/AllRoles.jsx';
import { roleNames } from './nso/roles.js';

function Crew({ boutId, code }) {
  const locks = useSignal(null);
  const statsbook = useSignal(null);
  const error = useSignal('');
  const confirmFinal = useRef(null);
  const load = async () => {
    try {
      locks.value = await get(`/api/bouts/${boutId}/role-locks`);
    } catch (err) {
      error.value = err.message;
    }
  };
  useSignalEffect(() => {
    load();
    const id = setInterval(load, 3000);
    return () => clearInterval(id);
  });
  useSignalEffect(() => {
    if (statsbook.value?.status !== 'queued') return;
    const id = setInterval(async () => (statsbook.value = await get(`/api/bouts/${boutId}/statsbook`)), 3000);
    return () => clearInterval(id);
  });
  const act = (fn) => async () => {
    error.value = '';
    try {
      await fn();
      await load();
    } catch (err) {
      error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
    }
  };
  const l = locks.value;
  if (!l) return null;
  const joinUrl = `${location.origin}/b/${code}/nso/join?pin=${l.join_pin}`;
  const pending = l.requests.filter((r) => r.status === 'pending');
  return (
    <section class="card stack" aria-label="crew">
      <h2>Crew</h2>
      <p>
        Join at <a href={joinUrl}>{joinUrl}</a> · PIN <strong data-testid="join-pin">{l.join_pin}</strong>{' '}
        <button type="button" onClick={act(() => post(`/api/bouts/${boutId}/rotate-pin`))}>New PIN</button>
      </p>
      <p class="row">
        <span class="muted">Displays:</span>
        <a href={`/b/${code}`} target="_blank" rel="noopener">Fans</a>
        <a href={`/b/${code}?mode=arena`} target="_blank" rel="noopener">Arena TV</a>
        <a href={`/b/${code}?mode=projector`} target="_blank" rel="noopener">Projector</a>
        <a href={`/b/${code}?mode=led`} target="_blank" rel="noopener">Low-res LED</a>
        <a href={`/b/${code}?mode=overlay&sponsors=1&lower-third`} target="_blank" rel="noopener">OBS overlay</a>
      </p>
      {pending.length > 0 && <h3>Waiting for approval</h3>}
      <ul class="stack">
        {pending.map((r) => (
          <li key={r.request_id} class="row">
            {r.official_name} wants <strong>{roleNames[r.role]}</strong>
            <button class="primary" type="button" onClick={act(() => post(`/api/bouts/${boutId}/role-locks/approve`, { request_id: r.request_id }))}>Approve</button>
            <button type="button" onClick={act(() => post(`/api/bouts/${boutId}/role-locks/revoke`, { request_id: r.request_id }))}>Decline</button>
          </li>
        ))}
      </ul>
      <h3>Stations</h3>
      <ul class="stack">
        {l.stations.map((st) => (
          <li key={st.role} class="row">
            {roleNames[st.role]}: {st.official_name || <span class="muted">open</span>}
            {st.official_name && <button type="button" onClick={act(() => post(`/api/bouts/${boutId}/role-locks/revoke`, { role: st.role }))}>Revoke</button>}
          </li>
        ))}
      </ul>
      <div class="row">
        {l.status !== 'final' && (
          <button class="danger" type="button" onClick={() => confirmFinal.current.showModal()}>Finalize bout</button>
        )}
        {l.status === 'final' && (
          <button type="button" onClick={act(async () => (statsbook.value = await post(`/api/bouts/${boutId}/statsbook`)))}>Export StatsBook</button>
        )}
        {statsbook.value && <span class="badge">StatsBook {statsbook.value.status}</span>}
        {statsbook.value?.url && <a href={statsbook.value.url}>Download StatsBook</a>}
      </div>
      {error.value && <p class="error" role="alert">{error.value}</p>}
      <dialog ref={confirmFinal} aria-label="finalize bout">
        <form method="dialog" class="stack">
          <h2>Finalize the bout?</h2>
          <p>Every station is closed and the score is locked. This cannot be undone.</p>
          <div class="row">
            <button type="submit" value="cancel">Cancel</button>
            <button class="danger" type="submit" value="final" onClick={act(() => post(`/api/bouts/${boutId}/finalize`))}>Finalize</button>
          </div>
        </form>
      </dialog>
    </section>
  );
}

function Console({ code, boutId, token }) {
  const ctx = useStation(code, 'hnso', token);
  return (
    <StationFrame ctx={ctx} role="hnso">
      <Crew boutId={boutId} code={code} />
      <AllRoles ctx={ctx} />
    </StationFrame>
  );
}

// HnsoConsole signs the owner's session into a bout-scoped hnso token, then runs every station plus crew management.
export function HnsoConsole({ code }) {
  const grant = useSignal(null);
  const error = useSignal('');
  useSignalEffect(() => {
    (async () => {
      const pub = await get(`/api/bouts/${code}/public-snapshot`);
      const g = await post(`/api/bouts/${pub.bout_id}/hnso-token`);
      grant.value = { boutId: pub.bout_id, token: g.token };
    })().catch((err) => (err.status === 401 ? navigate('/login') : (error.value = `${err.code ?? 'ERROR'}: ${err.message}`)));
  });
  if (!grant.value) return <main class="page">{error.value ? <p class="error">{error.value}</p> : <p class="muted">Loading…</p>}</main>;
  return <Console code={code} boutId={grant.value.boutId} token={grant.value.token} />;
}
