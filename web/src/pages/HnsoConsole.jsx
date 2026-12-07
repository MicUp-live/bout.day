import { useEffect, useRef } from 'preact/hooks';
import { useSignal, useSignalEffect } from '@preact/signals';
import { get, post } from '../state/api.js';
import { navigate } from '../main.jsx';
import { panels, StationFrame, useStation } from './nso/Station.jsx';
import { penaltyCodes } from './nso/Pt.jsx';
import { roleNames, stationGroups } from './nso/roles.js';
import { QrCode } from '../components/QrCode.jsx';
import { onDialogLightDismiss } from '../components/dialogLightDismiss.js';

function PenaltyAudit({ ctx, onBack }) {
  const filter = useSignal('all');
  useEffect(() => {
    ctx.refresh?.();
  }, [ctx]);
  const editing = useSignal(null);
  const deleting = useSignal(null);
  const dialog = useRef(null);
  const deleteDialog = useRef(null);
  const nso = ctx.nso.value;
  if (!nso) return null;

  const rosterOf = (t) => nso.teams[t]?.roster ?? [];
  const numberOf = (t, id) => rosterOf(t).find((r) => r.id === id)?.number ?? '?';
  const list = (nso.penalties ?? [])
    .toReversed()
    .filter((p) => filter.value === 'all' || p.team === filter.value);

  const openEdit = (pen) => {
    editing.value = { ...pen };
    dialog.current?.showModal();
  };

  const saveEdit = (e) => {
    e.preventDefault();
    const cur = editing.value;
    if (!cur) return;
    ctx.send({
      type: 'edit_penalty',
      penalty_id: cur.penalty_id,
      team: cur.team,
      skater_id: cur.skater_id,
      code: cur.code,
      period: Number(cur.period),
      jam: Number(cur.jam),
    });
    dialog.current?.close();
  };

  const remove = (pen) => {
    deleting.value = pen;
    deleteDialog.current?.showModal();
  };

  return (
    <section class="card stack" aria-label="all penalties">
      <div class="row crew-head">
        <button class="btn-compact" type="button" onClick={onBack}>← Crew</button>
        <h2>All Penalties ({list.length})</h2>
        <div class="row">
          <button class="btn-compact" type="button" aria-pressed={filter.value === 'all'} onClick={() => (filter.value = 'all')}>All</button>
          <button class="btn-compact" type="button" aria-pressed={filter.value === 'home'} onClick={() => (filter.value = 'home')}>{nso.teams.home.name}</button>
          <button class="btn-compact" type="button" aria-pressed={filter.value === 'away'} onClick={() => (filter.value = 'away')}>{nso.teams.away.name}</button>
        </div>
      </div>

      {list.length === 0 ? (
        <p class="muted">No penalties recorded yet.</p>
      ) : (
        <ul class="stack list-reset penalty-audit-list">
          {list.map((p) => (
            <li key={p.penalty_id} class="row penalty-audit-row" style={{ '--team': nso.teams[p.team]?.color_hex }}>
              <div class="row">
                <strong class="mono">#{numberOf(p.team, p.skater_id)}</strong>
                <span>{nso.teams[p.team]?.name}</span>
                <span class="badge">{p.code}</span>
                <span class="muted">P{p.period} · J{p.jam}</span>
              </div>
              <div class="row">
                <button class="btn-compact" type="button" onClick={() => openEdit(p)}>Edit</button>
                <button class="btn-compact danger" type="button" onClick={() => remove(p)}>Delete</button>
              </div>
            </li>
          ))}
        </ul>
      )}

      <dialog ref={dialog} aria-label="edit penalty" closedby="any" onClick={onDialogLightDismiss}>
        {editing.value && (
          <form class="stack" onSubmit={saveEdit}>
            <h2>Edit Penalty</h2>
            <label class="stack">Team
              <select
                name="team"
                value={editing.value.team}
                onChange={(e) => {
                  const t = e.currentTarget.value;
                  const firstSkater = rosterOf(t)[0]?.id ?? '';
                  editing.value = { ...editing.value, team: t, skater_id: firstSkater };
                }}
              >
                <option value="home" selected={editing.value.team === 'home'}>{nso.teams.home.name}</option>
                <option value="away" selected={editing.value.team === 'away'}>{nso.teams.away.name}</option>
              </select>
            </label>
            <label class="stack">Skater
              <select name="skater_id" value={editing.value.skater_id} onChange={(e) => (editing.value = { ...editing.value, skater_id: e.currentTarget.value })}>
                {rosterOf(editing.value.team).map((sk) => (
                  <option key={sk.id} value={sk.id} selected={sk.id === editing.value.skater_id}>#{sk.number} {sk.name}</option>
                ))}
              </select>
            </label>
            <label class="stack">Penalty code
              <select name="code" value={editing.value.code} onChange={(e) => (editing.value = { ...editing.value, code: e.currentTarget.value })}>
                {penaltyCodes.map(([c, label]) => (
                  <option key={c} value={c} selected={c === editing.value.code}>{c} — {label}</option>
                ))}
              </select>
            </label>
            <div class="row">
              <label class="stack">Period<input name="period" type="number" min={1} max={9} value={editing.value.period} onInput={(e) => (editing.value = { ...editing.value, period: Number(e.currentTarget.value) })} /></label>
              <label class="stack">Jam<input name="jam" type="number" min={1} max={99} value={editing.value.jam} onInput={(e) => (editing.value = { ...editing.value, jam: Number(e.currentTarget.value) })} /></label>
            </div>
            <div class="row">
              <button type="button" onClick={() => dialog.current?.close()}>Cancel</button>
              <button class="primary" type="submit">Save</button>
            </div>
          </form>
        )}
      </dialog>
      <dialog ref={deleteDialog} aria-label="confirm delete penalty">
        {deleting.value && (
          <form method="dialog" class="stack">
            <h2>Delete penalty?</h2>
            <p class="muted">Remove #{numberOf(deleting.value.team, deleting.value.skater_id)} {deleting.value.code} ({nso.teams[deleting.value.team]?.name}, P{deleting.value.period} · J{deleting.value.jam})?</p>
            <div class="row">
              <button type="submit" value="cancel">Cancel</button>
              <button class="danger" type="submit" value="confirm" onClick={() => ctx.send({ type: 'remove_penalty', penalty_id: deleting.value.penalty_id })}>Delete</button>
            </div>
          </form>
        )}
      </dialog>
    </section>
  );
}

function RolePeek({ ctx, role, holder, boutId, onBack, onRefresh }) {
  const locked = useSignal(false);
  const busy = useSignal(false);
  const confirmTake = useRef(null);
  const confirmRevoke = useRef(null);
  const Panel = panels[role];
  const panelCtx = locked.value ? ctx : { ...ctx, send: () => Promise.resolve() };

  const executeTake = async () => {
    busy.value = true;
    try {
      if (holder) {
        await post(`/api/bouts/${boutId}/role-locks/revoke`, { role });
        await onRefresh();
      }
      locked.value = true;
    } finally {
      busy.value = false;
    }
  };

  const executeRevoke = async () => {
    busy.value = true;
    try {
      await post(`/api/bouts/${boutId}/role-locks/revoke`, { role });
      await onRefresh();
    } finally {
      busy.value = false;
    }
  };

  const toggleLock = () => {
    if (locked.value) {
      locked.value = false;
      return;
    }
    if (holder) {
      confirmTake.current?.showModal();
      return;
    }
    void executeTake();
  };

  return (
    <section class="stack" aria-label={`peek ${role}`}>
      <div class="card peek-bar row">
        <button class="btn-compact" type="button" onClick={onBack}>← Crew</button>
        <div class="peek-title">
          <strong>{roleNames[role] ?? role}</strong>
          <span class="muted">{locked.value ? 'Control active (station locked out)' : holder ? `Read-only · held by ${holder}` : 'Read-only · station open'}</span>
        </div>
        <div class="row">
          {holder && !locked.value && (
            <button
              type="button"
              class="btn-compact danger"
              disabled={busy.value}
              onClick={() => confirmRevoke.current?.showModal()}
            >
              Revoke
            </button>
          )}
          <button
            type="button"
            role="switch"
            aria-checked={locked.value}
            class={locked.value ? 'btn-compact danger' : 'btn-compact primary'}
            disabled={busy.value}
            onClick={toggleLock}
          >
            {locked.value ? 'Release control' : 'Take control'}
          </button>
        </div>
      </div>
      <fieldset class="peek-fieldset" disabled={!locked.value}>
        <Panel ctx={panelCtx} role={role} readOnly={!locked.value} />
      </fieldset>
      <dialog ref={confirmRevoke} aria-label="confirm revoke station">
        {holder && (
          <form method="dialog" class="stack">
            <h2>Revoke {holder}?</h2>
            <p class="muted">{holder} will lose control of {roleNames[role] ?? role}.</p>
            <div class="row">
              <button type="submit" value="cancel">Cancel</button>
              <button class="danger" type="submit" value="confirm" onClick={() => void executeRevoke()}>Revoke</button>
            </div>
          </form>
        )}
      </dialog>
      <dialog ref={confirmTake} aria-label="confirm take control">
        <form method="dialog" class="stack">
          <h2>Take control from {holder}?</h2>
          <p class="muted">{holder} will be moved to read-only Standby on {roleNames[role] ?? role}.</p>
          <div class="row">
            <button type="submit" value="cancel">Cancel</button>
            <button class="danger" type="submit" value="confirm" onClick={() => void executeTake()}>Take control</button>
          </div>
        </form>
      </dialog>
    </section>
  );
}

function CrewHub({ ctx, boutId, code }) {
  const locks = useSignal(null);
  const statsbook = useSignal(null);
  const error = useSignal('');
  const view = useSignal('hub'); // 'hub' | 'penalties' | <role>
  const copied = useSignal(false);
  const copyTimer = useRef(null);
  const confirmFinal = useRef(null);
  const confirmPin = useRef(null);
  const qrDialog = useRef(null);
  const removeDialog = useRef(null);
  const removeTeam = useSignal('home');
  const rosterDialog = useRef(null);
  const rosterTeam = useSignal('home');
  const rosterText = useSignal('');

  useEffect(() => () => clearTimeout(copyTimer.current), []);

  const load = async () => {
    try {
      locks.value = await get(`/api/bouts/${boutId}/role-locks`);
      ctx.refresh?.();
    } catch (err) {
      error.value = err.message;
    }
  };
  useSignalEffect(() => {
    void load();
    const id = setInterval(() => { void load(); }, 3000);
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

  if (view.value === 'penalties') {
    return <PenaltyAudit ctx={ctx} onBack={() => (view.value = 'hub')} />;
  }

  const byRole = new Map(l.stations.map((st) => [st.role, st]));
  if (view.value !== 'hub' && panels[view.value]) {
    return (
      <RolePeek
        ctx={ctx}
        role={view.value}
        holder={byRole.get(view.value)?.official_name ?? ''}
        boutId={boutId}
        onBack={() => (view.value = 'hub')}
        onRefresh={load}
      />
    );
  }

  const joinUrl = `${location.origin}/b/${code}/nso/join?pin=${l.join_pin}`;
  const pending = l.requests.filter((r) => r.status === 'pending');
  const penCount = ctx.nso.value?.penalties?.length ?? 0;

  return (
    <section class="card stack crew-card" aria-label="crew">
      <div class="row crew-head">
        <h2>Head NSO Hub</h2>
        <div class="pin-box row">
          <span class="muted">PIN</span>
          <strong class="mono pin-code" data-testid="join-pin">{l.join_pin}</strong>
          <button class="btn-compact" type="button" onClick={() => qrDialog.current?.showModal()}>Show QR</button>
          <button class="btn-compact" type="button" onClick={() => confirmPin.current?.showModal()}>New PIN</button>
        </div>
      </div>
      <div class="join-strip row">
        <span class="muted">Crew join link</span>
        <button
          class="btn-compact"
          type="button"
          onClick={async () => {
            if (!navigator.clipboard?.writeText) return;
            try {
              await navigator.clipboard.writeText(joinUrl);
              copied.value = true;
              clearTimeout(copyTimer.current);
              copyTimer.current = setTimeout(() => {
                copied.value = false;
              }, 2000);
            } catch {
              // Clipboard access can be denied outside secure contexts.
            }
          }}
        >
          {copied.value ? 'Copied!' : 'Copy link'}
        </button>
      </div>
      <div class="display-chips row">
        <span class="muted">Displays</span>
        <a class="chip-link" href={`/b/${code}`} target="_blank" rel="noopener">Fans</a>
        <a class="chip-link" href={`/b/${code}?mode=arena`} target="_blank" rel="noopener">Arena TV</a>
        <a class="chip-link" href={`/b/${code}?mode=projector`} target="_blank" rel="noopener">Projector</a>
        <a class="chip-link" href={`/b/${code}?mode=led`} target="_blank" rel="noopener">Low-res LED</a>
        <a class="chip-link" href={`/b/${code}?mode=overlay&sponsors=1&lower-third`} target="_blank" rel="noopener">OBS overlay</a>
      </div>

      {pending.length > 0 && (
        <div class="stack">
          <h3>Waiting for approval</h3>
          <ul class="stack list-reset">
            {pending.map((r) => (
              <li key={r.request_id} class="row approval-item">
                <span>{r.official_name} wants <strong>{roleNames[r.role]}</strong></span>
                <div class="row">
                  <button class="primary btn-compact" type="button" onClick={act(() => post(`/api/bouts/${boutId}/role-locks/approve`, { request_id: r.request_id }))}>Approve</button>
                  <button class="btn-compact" type="button" onClick={act(() => post(`/api/bouts/${boutId}/role-locks/revoke`, { request_id: r.request_id }))}>Decline</button>
                </div>
              </li>
            ))}
          </ul>
        </div>
      )}

      <div class="station-groups stack">
        {stationGroups.map((g) => {
          const items = g.roles.map((r) => byRole.get(r)).filter(Boolean);
          if (!items.length) return null;
          return (
            <div key={g.label} class="station-group stack">
              <span class="station-group-label">{g.label}</span>
              <ul class="station-grid list-reset">
                {items.map((st) => (
                  <li key={st.role} class={`station-tile ${st.official_name ? 'occupied' : 'open'}`}>
                    <button type="button" class="station-jump" onClick={() => (view.value = st.role)}>
                      <span class={`station-dot ${st.official_name ? 'live' : ''}`} aria-hidden="true" />
                      <span class="station-text">
                        <span class="station-role">{roleNames[st.role] ?? st.role}</span>
                        <span class={st.official_name ? 'station-holder' : 'muted'}>{st.official_name || 'open'}</span>
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          );
        })}
      </div>

      <div class="row crew-actions">
        <button class="btn-compact" type="button" onClick={() => (view.value = 'penalties')}>
          All Penalties ({penCount})
        </button>
        {l.status !== 'final' && ctx.store.state.value?.phase !== 'regulation_ended' && (
          <button
            class="btn-compact"
            type="button"
            onClick={() => {
              const t = rosterTeam.value;
              rosterText.value = (ctx.nso.value?.teams?.[t]?.roster ?? []).map((sk) => `${sk.number} ${sk.name}`).join('\n');
              rosterDialog.current?.showModal();
            }}
          >
            Edit rosters
          </button>
        )}
        {l.status !== 'final' && ctx.store.state.value?.phase !== 'scheduled' && ctx.store.state.value?.phase !== 'regulation_ended' && (
          <button class="btn-compact" type="button" onClick={() => removeDialog.current?.showModal()}>Remove skater</button>
        )}
        {l.status !== 'final' && (
          <button class="btn-compact danger crew-finalize" type="button" onClick={() => confirmFinal.current.showModal()}>Finalize bout</button>
        )}
        {l.status === 'final' && (
          <button class="btn-compact primary" type="button" onClick={act(async () => (statsbook.value = await post(`/api/bouts/${boutId}/statsbook`)))}>Export StatsBook</button>
        )}
        {statsbook.value && <span class="badge">StatsBook {statsbook.value.status}</span>}
        {statsbook.value?.url && <a class="chip-link" href={statsbook.value.url}>Download StatsBook</a>}
      </div>
      {error.value && <p class="error" role="alert">{error.value}</p>}
      <dialog ref={qrDialog} class="qr-dialog" aria-label="crew join qr" closedby="any" onClick={onDialogLightDismiss}>
        <div class="stack qr-dialog-body">
          <h2>Join NSO Crew</h2>
          <QrCode value={joinUrl} size={240} label="NSO crew join QR code" />
          <p class="mono pin-code">PIN {l.join_pin}</p>
          <p class="muted qr-url">{joinUrl}</p>
          <button class="primary" type="button" onClick={() => qrDialog.current?.close()}>Done</button>
        </div>
      </dialog>
      <dialog ref={rosterDialog} aria-label="edit bout rosters" closedby="any" onClick={onDialogLightDismiss}>
        {ctx.nso.value && (
          <form
            class="stack"
            onSubmit={(e) => {
              e.preventDefault();
              const t = rosterTeam.value;
              const existing = ctx.nso.value.teams[t]?.roster ?? [];
              const byNum = new Map(existing.map((sk) => [sk.number, sk]));
              const roster = rosterText.value
                .split('\n')
                .map((line) => line.trim())
                .filter(Boolean)
                .map((line) => {
                  const [number, ...rest] = line.split(/\s+/);
                  const prev = byNum.get(number);
                  return {
                    id: prev?.id ?? `sk_${crypto.randomUUID().slice(0, 8)}`,
                    number,
                    name: rest.join(' ') || number,
                    captain: !!prev?.captain,
                    alternate: !!prev?.alternate,
                  };
                });
              ctx.send({ type: 'set_team_roster', team: t, roster }).then(() => ctx.refresh?.());
              rosterDialog.current?.close();
            }}
          >
            <h2>Edit Bout Roster</h2>
            <label class="stack">Team
              <select
                name="team"
                value={rosterTeam.value}
                onChange={(e) => {
                  const t = e.currentTarget.value;
                  rosterTeam.value = t;
                  rosterText.value = (ctx.nso.value?.teams?.[t]?.roster ?? []).map((sk) => `${sk.number} ${sk.name}`).join('\n');
                }}
              >
                <option value="home">{ctx.nso.value.teams.home.name}</option>
                <option value="away">{ctx.nso.value.teams.away.name}</option>
              </select>
            </label>
            <label class="stack">Roster (one skater per line: number name)
              <textarea
                name="roster"
                rows={9}
                value={rosterText.value}
                onInput={(e) => (rosterText.value = e.currentTarget.value)}
              />
            </label>
            <div class="row">
              <button type="button" onClick={() => rosterDialog.current?.close()}>Cancel</button>
              <button class="primary" type="submit">Save roster</button>
            </div>
          </form>
        )}
      </dialog>
      <dialog ref={removeDialog} aria-label="remove skater from play">
        {ctx.nso.value && (
          <form
            class="stack"
            onSubmit={(e) => {
              e.preventDefault();
              const f = new FormData(e.currentTarget);
              ctx.send({
                type: 'remove_skater_from_play',
                team: f.get('team'),
                skater_id: f.get('skater_id'),
                reason: f.get('reason'),
              });
              removeDialog.current?.close();
            }}
          >
            <h2>Remove Skater from Play</h2>
            <label class="stack">Team
              <select name="team" value={removeTeam.value} onChange={(e) => (removeTeam.value = e.currentTarget.value)}>
                <option value="home">{ctx.nso.value.teams.home.name}</option>
                <option value="away">{ctx.nso.value.teams.away.name}</option>
              </select>
            </label>
            <label class="stack">Skater
              <select name="skater_id">
                {(ctx.nso.value.teams[removeTeam.value]?.roster ?? []).map((sk) => (
                  <option key={sk.id} value={sk.id}>#{sk.number} {sk.name}</option>
                ))}
              </select>
            </label>
            <label class="stack">Reason
              <select name="reason" defaultValue="expulsion">
                <option value="expulsion">Expulsion (Gross Misconduct)</option>
                <option value="safety">Safety / Medical removal</option>
                <option value="foul_out">Foul-out</option>
              </select>
            </label>
            <div class="row">
              <button type="button" onClick={() => removeDialog.current?.close()}>Cancel</button>
              <button class="danger" type="submit">Remove skater</button>
            </div>
          </form>
        )}
      </dialog>
      <dialog ref={confirmPin} aria-label="confirm new pin">
        <form method="dialog" class="stack">
          <h2>Generate a new PIN?</h2>
          <p class="muted">Anyone still typing the old PIN will need the new code. Already-approved officials stay connected.</p>
          <div class="row">
            <button type="submit" value="cancel">Cancel</button>
            <button class="primary" type="submit" value="confirm" onClick={act(() => post(`/api/bouts/${boutId}/rotate-pin`))}>Generate new PIN</button>
          </div>
        </form>
      </dialog>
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
      <CrewHub ctx={ctx} boutId={boutId} code={code} />
    </StationFrame>
  );
}

// HnsoConsole signs the owner's session into a bout-scoped hnso token, then shows the zero-scroll HNSO Mission Control hub.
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
