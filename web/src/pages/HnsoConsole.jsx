import { useEffect, useRef } from 'preact/hooks';
import { useSignal, useSignalEffect } from '@preact/signals';
import { api, get, post, randomId } from '../state/api.js';
import { navigate } from '../state/navigation.js';
import { panels, StationFrame, useStation } from './nso/Station.jsx';
import { penaltyCodes } from './nso/Pt.jsx';
import { roleNames, stationGroups } from './nso/roles.js';
import { ScoreAudit } from './ScoreAudit.jsx';
import { BoutActivity } from './BoutActivity.jsx';
import { QrCode } from '../components/QrCode.jsx';
import { copyReversed } from '../state/compat.js';
import { bindDialogLightDismiss } from '../components/dialogLightDismiss.js';
import { ShortcutsButton } from '../components/KeybindingsDialog.jsx';
import { releaseAccountKeybindings, syncAccountKeybindings } from '../state/keybindings.js';
import '../styles/layout.css';

function PenaltyAudit({ ctx, onBack, boutId, token }) {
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
  const list = copyReversed(nso.penalties ?? [])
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

      <BoutActivity boutId={boutId} token={token} numberOf={numberOf} penaltyHistory penalties={nso.penalties} />
      <dialog ref={bindDialogLightDismiss(dialog)} aria-label="edit penalty" closedby="any">
        {editing.value && (
          <form class="stack" onSubmit={saveEdit}>
            <h2>Edit Penalty</h2>
            <label class="stack">
              <span>Team</span>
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
            <label class="stack">
              <span>Skater</span>
              <select name="skater_id" value={editing.value.skater_id} onChange={(e) => (editing.value = { ...editing.value, skater_id: e.currentTarget.value })}>
                {rosterOf(editing.value.team).map((sk) => (
                  <option key={sk.id} value={sk.id} selected={sk.id === editing.value.skater_id}>#{sk.number} {sk.name}</option>
                ))}
              </select>
            </label>
            <label class="stack">
              <span>Penalty code</span>
              <select name="code" value={editing.value.code} onChange={(e) => (editing.value = { ...editing.value, code: e.currentTarget.value })}>
                {[...penaltyCodes, ['?', 'Unknown']].map(([c, label]) => (
                  <option key={c} value={c} selected={c === editing.value.code}>{c} — {label}</option>
                ))}
              </select>
            </label>
            <div class="row">
              <label class="stack"><span>Period</span><input name="period" type="number" min={1} max={9} value={editing.value.period} onInput={(e) => (editing.value = { ...editing.value, period: Number(e.currentTarget.value) })} /></label>
              <label class="stack"><span>Jam</span><input name="jam" type="number" min={1} max={99} value={editing.value.jam} onInput={(e) => (editing.value = { ...editing.value, jam: Number(e.currentTarget.value) })} /></label>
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

function peekStatusLabel(locked, holder) {
  if (locked) return 'Control active (station locked out)';
  if (holder) return `Read-only · held by ${holder}`;
  return 'Read-only · station open';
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
    } catch (err) {
      ctx.notice.value = `${err.code ?? 'ERROR'}: ${err.message}`;
    } finally {
      busy.value = false;
    }
  };

  const executeRevoke = async () => {
    busy.value = true;
    try {
      await post(`/api/bouts/${boutId}/role-locks/revoke`, { role });
      await onRefresh();
    } catch (err) {
      ctx.notice.value = `${err.code ?? 'ERROR'}: ${err.message}`;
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
          <span class="muted">{peekStatusLabel(locked.value, holder)}</span>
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

const masterPanels = [
  { id: 'sbo', label: 'Clocks', roles: ['sbo'], panelRole: 'sbo' },
  { id: 'sk', label: 'Scoring', roles: ['sk', 'sk1', 'sk2'], panelRole: 'sk' },
  { id: 'pt', label: 'Penalties', roles: ['pt', 'pt1', 'pt2'], panelRole: 'pt' },
  { id: 'plt', label: 'Lineups', roles: ['plt', 'plt1', 'plt2'], panelRole: 'plt' },
  { id: 'pbt', label: 'Penalty Box', roles: ['pbt'], panelRole: 'pbt' },
];
const validMasterIds = new Set(masterPanels.map((p) => p.id));

function readInitialView(search = window.location.search) {
  const v = new URLSearchParams(search).get('view');
  if (v === 'master' || v === 'penalties' || v === 'audit' || (v && panels[v])) return v;
  return 'hub';
}

function readInitialPanels(search = window.location.search) {
  const raw = new URLSearchParams(search).get('panels');
  if (raw === null) return { sbo: true, sk: true, pt: false, plt: false, pbt: false };
  const chosen = new Set(raw.split(',').map((s) => s.trim()).filter((id) => validMasterIds.has(id)));
  return Object.fromEntries(masterPanels.map((p) => [p.id, chosen.has(p.id)]));
}

function syncViewUrl(nextView, nextPanels) {
  const url = new URL(window.location.href);
  if (!nextView || nextView === 'hub') {
    url.searchParams.delete('view');
    url.searchParams.delete('panels');
  } else {
    url.searchParams.set('view', nextView);
    if (nextView === 'master') {
      const active = masterPanels.filter((p) => nextPanels?.[p.id]).map((p) => p.id);
      url.searchParams.set('panels', active.join(','));
    } else {
      url.searchParams.delete('panels');
    }
  }
  history.replaceState(null, '', url.pathname + url.search);
}

function MasterControl({ ctx, byRole, boutId, search, onBack, onRefresh }) {
  const enabled = useSignal(readInitialPanels(search));
  const overrides = useSignal({});
  const busy = useSignal(false);
  const pendingTake = useSignal(null);
  const confirmTake = useRef(null);

  useEffect(() => {
    enabled.value = readInitialPanels(search);
  }, [search]);

  useSignalEffect(() => {
    syncViewUrl('master', enabled.value);
  });

  const holdersOf = (p) =>
    p.roles
      .map((r) => byRole.get(r))
      .filter((st) => st?.official_name);

  const togglePanel = (id) => {
    enabled.value = { ...enabled.value, [id]: !enabled.value[id] };
  };

  const executeTake = async (p) => {
    busy.value = true;
    try {
      for (const st of holdersOf(p)) {
        await post(`/api/bouts/${boutId}/role-locks/revoke`, { role: st.role });
      }
      if (await onRefresh()) overrides.value = { ...overrides.value, [p.id]: true };
    } catch (err) {
      ctx.notice.value = `${err.code ?? 'ERROR'}: ${err.message}`;
      await onRefresh();
    } finally {
      busy.value = false;
      pendingTake.value = null;
    }
  };

  const requestTake = (p) => {
    const holders = holdersOf(p);
    if (!holders.length) {
      overrides.value = { ...overrides.value, [p.id]: true };
      return;
    }
    pendingTake.value = { panel: p, holders };
    confirmTake.current?.showModal();
  };

  const activePanels = masterPanels.filter((p) => enabled.value[p.id]);

  return (
    <section class="stack master-desk" aria-label="master control">
      <div class="card row master-bar">
        <button class="btn-compact" type="button" onClick={onBack}>← Crew</button>
        <strong>Master Control</strong>
        <ShortcutsButton />
        <fieldset class="row master-toggles" aria-label="desk panels">
          {masterPanels.map((p) => {
            const holders = holdersOf(p);
            const isOn = !!enabled.value[p.id];
            return (
              <button
                key={p.id}
                type="button"
                class="btn-compact master-toggle"
                aria-pressed={isOn}
                onClick={() => togglePanel(p.id)}
              >
                <span class={`station-dot ${holders.length ? 'live' : ''}`} aria-hidden="true" />
                <span>{p.label}</span>
                {holders.length > 0 && <small class="muted">· {holders.map((h) => h.official_name).join(', ')}</small>}
              </button>
            );
          })}
        </fieldset>
      </div>

      {activePanels.length === 0 ? (
        <p class="muted">Toggle one or more station panels above to build your operator desk.</p>
      ) : (
        <div class="master-grid">
          {activePanels.map((p) => {
            const Panel = panels[p.panelRole];
            const holders = holdersOf(p);
            const readOnly = holders.length > 0 && !overrides.value[p.id];
            const panelCtx = readOnly ? { ...ctx, send: () => Promise.resolve() } : ctx;
            return (
              <section key={p.id} class={`card stack master-panel master-panel-${p.id}`} aria-label={`master ${p.label}`}>
                <div class="row master-panel-head">
                  <h2>{p.label}</h2>
                  {readOnly ? (
                    <div class="row">
                      <span class="muted">Held by {holders.map((h) => h.official_name).join(', ')}</span>
                      <button
                        type="button"
                        class="btn-compact primary"
                        disabled={busy.value}
                        onClick={() => requestTake(p)}
                      >
                        Take control
                      </button>
                    </div>
                  ) : (
                    <span class="badge">{holders.length ? 'Control active' : 'Open · Ready'}</span>
                  )}
                </div>
                <fieldset class="peek-fieldset" disabled={readOnly}>
                  <Panel ctx={panelCtx} role={p.panelRole} readOnly={readOnly} embedded />
                </fieldset>
              </section>
            );
          })}
        </div>
      )}

      <dialog ref={confirmTake} aria-label="confirm master take control">
        {pendingTake.value && (
          <form method="dialog" class="stack">
            <h2>Take control of {pendingTake.value.panel.label}?</h2>
            <p class="muted">
              {pendingTake.value.holders.map((h) => h.official_name).join(', ')} will be moved to read-only Standby.
            </p>
            <div class="row">
              <button type="submit" value="cancel">Cancel</button>
              <button class="danger" type="submit" value="confirm" onClick={() => void executeTake(pendingTake.value.panel)}>
                Take control
              </button>
            </div>
          </form>
        )}
      </dialog>
    </section>
  );
}

function rosterRowsFromTeam(nso, team) {
  return (nso?.teams?.[team]?.roster ?? []).map((sk) => ({
    id: sk.id,
    number: sk.number ?? '',
    name: sk.name ?? '',
    captain: Boolean(sk.captain),
    alternate: Boolean(sk.alternate),
  }));
}

function BoutRosterDialog({ dialogRef, nso, team, rows, onSubmit }) {
  if (!nso) return null;
  const updateRow = (id, patch) => {
    rows.value = rows.value.map((r) => (r.id === id ? { ...r, ...patch } : r));
  };
  const removeRow = (id) => {
    rows.value = rows.value.filter((r) => r.id !== id);
  };
  const addRow = () => {
    rows.value = [...rows.value, { id: `sk_${randomId().slice(0, 8)}`, number: '', name: '', captain: false, alternate: false }];
  };

  return (
    <form class="stack" onSubmit={onSubmit}>
      <h2>Edit Bout Roster</h2>
      <label class="stack">
        <span>Team</span>
        <select
          name="team"
          value={team.value}
          onChange={(e) => {
            const t = e.currentTarget.value;
            team.value = t;
            rows.value = rosterRowsFromTeam(nso, t);
          }}
        >
          <option value="home">{nso.teams.home.name}</option>
          <option value="away">{nso.teams.away.name}</option>
        </select>
      </label>
      <div class="roster-editor-rows stack" aria-label="skater roster rows">
        {rows.value.map((sk, idx) => (
          <div key={sk.id} class="roster-editor-row" data-skater-id={sk.id}>
            <input
              type="text"
              required
              maxLength={12}
              placeholder="#"
              aria-label={`Skater ${idx + 1} number`}
              value={sk.number}
              onInput={(e) => updateRow(sk.id, { number: e.currentTarget.value })}
            />
            <input
              type="text"
              maxLength={64}
              placeholder="Skater name"
              aria-label={`Skater ${idx + 1} name`}
              value={sk.name}
              onInput={(e) => updateRow(sk.id, { name: e.currentTarget.value })}
            />
            <button
              type="button"
              class="btn-compact danger"
              aria-label={`Remove skater ${sk.number || idx + 1}`}
              onClick={() => removeRow(sk.id)}
            >
              Remove
            </button>
          </div>
        ))}
      </div>
      <div class="row">
        <button type="button" class="btn-compact" onClick={addRow}>Add skater</button>
      </div>
      <div class="row">
        <button type="button" onClick={() => dialogRef.current?.close()}>Cancel</button>
        <button class="primary" type="submit">Save roster</button>
      </div>
    </form>
  );
}

function CrewHub({ ctx, boutId, code, token, search, onMasterChange }) {
  const locks = useSignal(null);
  const statsbook = useSignal(null);
  const exportingStatsbook = useSignal(false);
  const auditFormat = useSignal('json');
  const exportingAudit = useSignal(false);
  const statsbookPath = `/api/bouts/${boutId}/statsbook`;
  const error = useSignal('');
  const view = useSignal(readInitialView(search));
  useEffect(() => {
    view.value = readInitialView(search);
  }, [search]);
  useSignalEffect(() => {
    onMasterChange?.(view.value === 'master');
  });
  const setView = (next) => {
    view.value = next;
    if (next !== 'master') syncViewUrl(next);
  };
  const copied = useSignal(false);
  const copyTimer = useRef(null);
  const copiedCoach = useSignal(false);
  const copyCoachTimer = useRef(null);
  const confirmFinal = useRef(null);
  const corrections = useRef(null);
  const review = useSignal('');
  const confirmPin = useRef(null);
  const qrDialog = useRef(null);
  const coachQrDialog = useRef(null);
  const confirmRevokeCoach = useRef(null);
  const revokingCoach = useSignal(null);
  const removeDialog = useRef(null);
  const removeTeam = useSignal('home');
  const rosterDialog = useRef(null);
  const rosterTeam = useSignal('home');
  const rosterRows = useSignal([]);
  const shareDialog = useRef(null);
  const coHnsos = useSignal([]);
  const shareUsername = useSignal('');
  const shareError = useSignal('');
  const loadCoHnsos = async () => {
    try {
      const res = await get(`/api/bouts/${boutId}/co-hnsos`);
      coHnsos.value = res.co_hnsos ?? [];
    } catch (err) {
      shareError.value = err.message;
    }
  };

  const copyJoinLink = async (url, flag, timer) => {
    if (!navigator.clipboard?.writeText) return;
    try {
      await navigator.clipboard.writeText(url);
      flag.value = true;
      clearTimeout(timer.current);
      timer.current = setTimeout(() => {
        flag.value = false;
      }, 2000);
    } catch {
      // Clipboard access can be denied outside secure contexts.
    }
  };

  useEffect(() => () => {
    clearTimeout(copyTimer.current);
    clearTimeout(copyCoachTimer.current);
  }, []);

  const load = async ({ refreshSnapshot = false } = {}) => {
    try {
      const next = await get(`/api/bouts/${boutId}/role-locks`);
      locks.value = next;
      if (next.status === 'final' && !statsbook.value && !exportingStatsbook.value) {
        get(statsbookPath).then((sb) => {
          if (!statsbook.value && !exportingStatsbook.value) statsbook.value = sb;
        }).catch(() => {});
      }
      if (refreshSnapshot) ctx.refresh?.();
      return true;
    } catch (err) {
      error.value = err.message;
      return false;
    }
  };
  useSignalEffect(() => {
    void load({ refreshSnapshot: true });
    const id = setInterval(() => {
      if (!document.hidden) void load();
    }, 8000);
    const onVisible = () => {
      if (!document.hidden) void load({ refreshSnapshot: true });
    };
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      clearInterval(id);
      document.removeEventListener('visibilitychange', onVisible);
    };
  });
  useSignalEffect(() => {
    if (exportingStatsbook.value || statsbook.value?.status !== 'queued') return;
    let cancelled = false;
    const id = setInterval(async () => {
      if (document.hidden) return;
      try {
        const next = await get(statsbookPath);
        if (!cancelled) statsbook.value = next;
      } catch (err) {
        if (!cancelled) error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
      }
    }, 3000);
    return () => {
      cancelled = true;
      clearInterval(id);
    };
  });
  const act = (fn) => async () => {
    error.value = '';
    try {
      await fn();
      await load({ refreshSnapshot: true });
    } catch (err) {
      error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
    }
  };
  const exportAudit = async () => {
    const format = auditFormat.value;
    exportingAudit.value = true;
    error.value = '';
    try {
      const res = await fetch(`/api/bouts/${boutId}/audit/export?format=${format}`, { headers: { Authorization: `Bearer ${token}` } });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const link = document.createElement('a');
      link.href = URL.createObjectURL(await res.blob());
      link.download = `bout-${boutId}-audit.${format}`;
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 30000);
    } catch (err) {
      error.value = `Could not export audit trail: ${err.message}`;
    } finally {
      exportingAudit.value = false;
    }
  };
  const exportStatsbook = act(async () => {
    exportingStatsbook.value = true;
    try {
      statsbook.value = await post(statsbookPath);
    } catch (err) {
      if (!err.status || err.status >= 500) {
        // The POST may have committed, and another official may already have retried it.
        statsbook.value = await get(statsbookPath).catch(() => null);
      }
      throw err;
    } finally {
      exportingStatsbook.value = false;
    }
  });

  const l = locks.value;
  const early = ctx.store.state.value?.phase !== 'regulation_ended';
  if (!l) return null;

  if (view.value === 'penalties') {
    return <PenaltyAudit ctx={ctx} boutId={boutId} token={token} onBack={() => setView('hub')} />;
  }
  if (view.value === 'audit') {
    return <BoutActivity boutId={boutId} token={token} onBack={() => setView('hub')}
      numberOf={(team, id) => ctx.nso.value?.teams[team]?.roster?.find((sk) => sk.id === id)?.number ?? id} />;
  }

  const byRole = new Map(l.stations.map((st) => [st.role, st]));
  if (view.value === 'master') {
    return <MasterControl ctx={ctx} byRole={byRole} boutId={boutId} search={search} onBack={() => setView('hub')} onRefresh={load} />;
  }
  if (view.value !== 'hub' && panels[view.value]) {
    return (
      <RolePeek
        ctx={ctx}
        role={view.value}
        holder={byRole.get(view.value)?.official_name ?? ''}
        boutId={boutId}
        onBack={() => setView('hub')}
        onRefresh={load}
      />
    );
  }

  const joinUrl = `${location.origin}/b/${code}/nso/join?pin=${l.join_pin}`;
  const coachJoinUrl = `${location.origin}/b/${code}/coach/join?pin=${l.join_pin}`;
  const pending = l.requests.filter((r) => r.status === 'pending');
  const homeCoaches = l.requests.filter((r) => r.status === 'locked' && r.role === 'coach1');
  const awayCoaches = l.requests.filter((r) => r.status === 'locked' && r.role === 'coach2');
  const homeName = ctx.nso.value?.teams?.home?.name ?? 'Home';
  const awayName = ctx.nso.value?.teams?.away?.name ?? 'Away';
  const penCount = ctx.nso.value?.penalties?.length ?? 0;

  return (
    <section class="card stack crew-card" aria-label="crew">
      <div class="row crew-head">
        <div class="row">
          <h2>Head NSO Hub</h2>
          <a class="chip-link" href="/dashboard">← Dashboard</a>
        </div>
        <div class="pin-box row">
          {l.status === 'final' ? (
            <span class="badge">Finalized · Read-only stats</span>
          ) : (
            <>
              <span class="muted">PIN</span>
              <strong class="mono pin-code" data-testid="join-pin">{l.join_pin}</strong>
              <button class="btn-compact" type="button" onClick={() => confirmPin.current?.showModal()}>New PIN</button>
            </>
          )}
        </div>
      </div>
      <div class="join-strip row" aria-label="crew join">
        <span class="muted">Crew join</span>
        <button class="btn-compact" type="button" onClick={() => copyJoinLink(joinUrl, copied, copyTimer)}>
          {copied.value ? 'Copied!' : 'Copy link'}
        </button>
        <button class="btn-compact" type="button" onClick={() => qrDialog.current?.showModal()}>Show QR</button>
      </div>
      <div class="display-chips row">
        <span class="muted">Displays</span>
        <a class="chip-link" href={`/b/${code}`} target="_blank" rel="noopener">Fans</a>
        <a class="chip-link" href={`/b/${code}?mode=arena`} target="_blank" rel="noopener">Arena TV</a>
        <a class="chip-link" href={`/b/${code}?mode=projector`} target="_blank" rel="noopener">Projector (Dark)</a>
        <a class="chip-link" href={`/b/${code}?mode=projector&light`} target="_blank" rel="noopener">Projector (Bright gym)</a>
        <a class="chip-link" href={`/b/${code}?mode=projector&classic`} target="_blank" rel="noopener">Projector (4:3)</a>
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
                    <button type="button" class="station-jump" onClick={() => setView(st.role)}>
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

      <div class="join-strip row" aria-label="coach join">
        <span class="muted">Coach join</span>
        <button class="btn-compact" type="button" onClick={() => copyJoinLink(coachJoinUrl, copiedCoach, copyCoachTimer)}>
          {copiedCoach.value ? 'Copied!' : 'Copy coach link'}
        </button>
        <button class="btn-compact" type="button" onClick={() => coachQrDialog.current?.showModal()}>Coach QR</button>
      </div>
      <div class="bench-coaches stack" aria-label="bench coaches">
        <span class="station-group-label">Bench Coaches</span>
        <div class="bench-coaches-grid">
          {[
            { role: 'coach1', label: `${homeName} (Home)`, list: homeCoaches },
            { role: 'coach2', label: `${awayName} (Away)`, list: awayCoaches },
          ].map((group) => (
            <div key={group.role} class="bench-coach-group stack">
              <strong class="bench-coach-team">{group.label}</strong>
              {group.list.length === 0 ? (
                <span class="muted">No coaches connected</span>
              ) : (
                <ul class="stack list-reset">
                  {group.list.map((c) => (
                    <li key={c.request_id} class="row bench-coach-row">
                      <span>{c.official_name}</span>
                      <button
                        type="button"
                        class="btn-compact danger"
                        onClick={() => {
                          revokingCoach.value = c;
                          confirmRevokeCoach.current?.showModal();
                        }}
                      >
                        Revoke
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          ))}
        </div>
      </div>

      <div class="row crew-actions">
        <button class="btn-compact primary" type="button" onClick={() => setView('master')}>
          Master Control
        </button>
        <button class="btn-compact" type="button" onClick={() => setView('penalties')}>
          All Penalties ({penCount})
        </button>
        <button class="btn-compact" type="button" onClick={() => setView('audit')}>Activity / Audit Log</button>
        <button class="btn-compact" type="button" onClick={() => {
          review.value = 'all';
          corrections.current.showModal();
        }}>Score corrections</button>
        <button
          class="btn-compact"
          type="button"
          onClick={() => {
            shareError.value = '';
            void loadCoHnsos();
            shareDialog.current?.showModal();
          }}
        >
          Share HNSO
        </button>
        {l.status !== 'final' && ctx.store.state.value?.phase !== 'regulation_ended' && (
          <button
            class="btn-compact"
            type="button"
            onClick={() => {
              rosterRows.value = rosterRowsFromTeam(ctx.nso.value, rosterTeam.value);
              rosterDialog.current?.showModal();
            }}
          >
            Edit rosters
          </button>
        )}
        {l.status !== 'final' && (
          <button class="btn-compact" type="button" onClick={() => removeDialog.current?.showModal()}>Remove skater</button>
        )}
        {l.status !== 'final' && (
          <button class="btn-compact danger crew-finalize" type="button" onClick={() => {
            review.value = 'flagged';
            confirmFinal.current.showModal();
          }}>Finalize bout</button>
        )}
        {l.status === 'final' && (
          <button class="btn-compact primary" type="button" onClick={exportStatsbook} disabled={exportingStatsbook.value}>
            {statsbook.value?.status === 'failed' ? 'Retry StatsBook export' : 'Export StatsBook'}
          </button>
        )}
        <div class="row">
          <select aria-label="Audit format" value={auditFormat.value} onChange={(e) => { auditFormat.value = e.currentTarget.value; }}>
            <option value="json">JSON</option>
            <option value="csv">CSV</option>
          </select>
          <button class="btn-compact" type="button" disabled={exportingAudit.value} onClick={exportAudit}>Export Audit Trail</button>
        </div>
        {l.status === 'final' && <a class="chip-link" href="/profile#statsbook-template">Manage StatsBook template</a>}
        {statsbook.value && statsbook.value.status !== 'none' && (
          <span class="badge">{statsbook.value.status === 'expired' ? 'StatsBook link expired, export again' : `StatsBook ${statsbook.value.status}`}</span>
        )}
        {statsbook.value?.url && <a class="chip-link" href={statsbook.value.url}>Download StatsBook</a>}
      </div>
      {error.value && <p class="error" role="alert">{error.value}</p>}
      <dialog ref={bindDialogLightDismiss(qrDialog)} class="qr-dialog" aria-label="crew join qr" closedby="any">
        <div class="stack qr-dialog-body">
          <h2>Join NSO Crew</h2>
          <QrCode value={joinUrl} size={240} label="NSO crew join QR code" />
          <p class="mono pin-code">PIN {l.join_pin}</p>
          <p class="muted qr-url">{joinUrl}</p>
          <button class="primary" type="button" onClick={() => qrDialog.current?.close()}>Done</button>
        </div>
      </dialog>
      <dialog ref={bindDialogLightDismiss(coachQrDialog)} class="qr-dialog" aria-labelledby="coach-qr-title" closedby="any">
        <div class="stack qr-dialog-body">
          <h2 id="coach-qr-title">Join as Bench Coach</h2>
          <QrCode value={coachJoinUrl} size={240} label="Bench coach join QR code" />
          <p class="mono pin-code">PIN {l.join_pin}</p>
          <p class="muted qr-url">{coachJoinUrl}</p>
          <button class="primary" type="button" autofocus onClick={() => coachQrDialog.current?.close()}>Done</button>
        </div>
      </dialog>
      <dialog ref={confirmRevokeCoach} aria-labelledby="revoke-coach-title">
        {revokingCoach.value && (
          <form method="dialog" class="stack">
            <h2 id="revoke-coach-title">Revoke bench coach?</h2>
            <p class="muted">
              Remove <strong>{revokingCoach.value.official_name}</strong> ({roleNames[revokingCoach.value.role]}) from this bout?
              Other coaches on the same team stay connected.
            </p>
            <div class="row">
              <button type="submit" value="cancel" autofocus>Cancel</button>
              <button
                class="danger"
                type="submit"
                value="confirm"
                onClick={act(() => post(`/api/bouts/${boutId}/role-locks/revoke`, { request_id: revokingCoach.value.request_id }))}
              >
                Revoke
              </button>
            </div>
          </form>
        )}
      </dialog>
      <dialog ref={bindDialogLightDismiss(rosterDialog)} aria-label="edit bout rosters" closedby="any">
        <BoutRosterDialog
          dialogRef={rosterDialog}
          nso={ctx.nso.value}
          team={rosterTeam}
          rows={rosterRows}
          onSubmit={async (e) => {
            e.preventDefault();
            // Key edits by sk.id so mid-bout jersey number fixes preserve recorded penalties, lineups, and box trips.
            const roster = rosterRows.value
              .map((sk) => {
                const number = sk.number.trim();
                if (!number) return null;
                return {
                  id: sk.id,
                  number,
                  name: sk.name.trim() || number,
                  captain: Boolean(sk.captain),
                  alternate: Boolean(sk.alternate),
                };
              })
              .filter(Boolean);
            error.value = '';
            try {
              await ctx.send({ type: 'set_team_roster', team: rosterTeam.value, roster });
              await ctx.refresh?.();
              rosterDialog.current?.close();
            } catch (err) {
              error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
            }
          }}
        />
      </dialog>
      <dialog ref={removeDialog} aria-label="remove skater from play">
        {ctx.nso.value && (
          <form
            class="stack"
            onSubmit={(e) => {
              e.preventDefault();
              const f = new FormData(e.currentTarget);
              const restore = e.submitter?.value === 'restore';
              ctx.send({
                type: restore ? 'restore_skater_to_play' : 'remove_skater_from_play',
                team: f.get('team'),
                skater_id: f.get('skater_id'),
                reason: restore ? undefined : f.get('reason'),
              });
              removeDialog.current?.close();
            }}
          >
            <h2>Remove Skater from Play</h2>
            <label class="stack">
              <span>Team</span>
              <select name="team" value={removeTeam.value} onChange={(e) => (removeTeam.value = e.currentTarget.value)}>
                <option value="home">{ctx.nso.value.teams.home.name}</option>
                <option value="away">{ctx.nso.value.teams.away.name}</option>
              </select>
            </label>
            <label class="stack">
              <span>Skater</span>
              <select name="skater_id">
                {(ctx.nso.value.teams[removeTeam.value]?.roster ?? []).map((sk) => (
                  <option key={sk.id} value={sk.id}>#{sk.number} {sk.name}</option>
                ))}
              </select>
            </label>
            <label class="stack">
              <span>Reason</span>
              <select name="reason">
                <option value="expulsion" selected>Expulsion (Gross Misconduct)</option>
                <option value="safety">Safety / Medical removal</option>
                <option value="foul_out">Foul-out</option>
              </select>
            </label>
            <div class="row">
              <button type="button" onClick={() => removeDialog.current?.close()}>Cancel</button>
              <button class="danger" type="submit">Remove skater</button>
              <button type="submit" value="restore">Restore to play (clear expulsion and safety removal)</button>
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
      <dialog ref={corrections} aria-label="Score corrections" onClose={() => (review.value = '')}>
        <div class="stack">
          <div class="row">
            <h2>Score corrections</h2>
            <button type="button" onClick={() => corrections.current.close()}>Close</button>
          </div>
          {review.value === 'all' && <ScoreAudit boutId={boutId} token={token} teams={{ home: homeName, away: awayName }} />}
        </div>
      </dialog>
      <dialog ref={confirmFinal} aria-label="finalize bout" onClose={() => (review.value = '')}>
        <form method="dialog" class="stack">
          <h2>Finalize the bout?</h2>
          <p>Every station is closed and the score is locked. This cannot be undone.</p>
          {early && <p class="error" role="alert">Regulation has not ended. Finalize early only for an official early end or forfeit.</p>}
          {review.value === 'flagged' && <ScoreAudit boutId={boutId} token={token} teams={{ home: homeName, away: awayName }} flaggedOnly />}
          {(() => {
            const unknownCount = (ctx.nso.value?.penalties ?? []).filter((p) => p.code === '?').length;
            return unknownCount > 0 ? (
              <p class="error" role="alert">
                {unknownCount} {unknownCount === 1 ? 'penalty still has' : 'penalties still have'} an unknown (?) code. You can resolve them in All Penalties first or finalize anyway.
              </p>
            ) : null;
          })()}
          <div class="row">
            <button type="submit" value="cancel">Cancel</button>
            <button class="danger" type="submit" value="final" onClick={act(() => post(`/api/bouts/${boutId}/finalize`, { force: early }))}>{early ? 'Finalize early' : 'Finalize'}</button>
          </div>
        </form>
      </dialog>
      <dialog ref={bindDialogLightDismiss(shareDialog)} aria-labelledby="share-hnso-title" closedby="any">
        <div class="stack">
          <h2 id="share-hnso-title">Share Head NSO Access</h2>
          <p class="muted">
            Add another bout.day account as a Co-HNSO. They will see this bout on their Dashboard and have full Head NSO Hub access to approve crew, run Master Control, finalize, and export the StatsBook.
          </p>
          <form
            class="row"
            onSubmit={async (e) => {
              e.preventDefault();
              shareError.value = '';
              try {
                await post(`/api/bouts/${boutId}/co-hnsos`, { username: shareUsername.value.trim() });
                shareUsername.value = '';
                await loadCoHnsos();
              } catch (err) {
                shareError.value = err.status === 404
                  ? 'No bout.day account found for that username — ask them to sign up first.'
                  : `${err.code ?? 'ERROR'}: ${err.message}`;
              }
            }}
          >
            <input
              type="text"
              required
              minLength={3}
              maxLength={254}
              aria-label="Co-HNSO username"
              placeholder="DerbyName@League"
              value={shareUsername.value}
              onInput={(e) => { shareUsername.value = e.currentTarget.value; }}
            />
            <button class="primary" type="submit">Add Co-HNSO</button>
          </form>
          {shareError.value && <p class="error" role="alert">{shareError.value}</p>}
          {coHnsos.value.length > 0 ? (
            <ul class="stack list-reset">
              {coHnsos.value.map((c) => (
                <li key={c.user_id} class="row dash-row">
                  <span>{c.username}</span>
                  <button
                    class="btn-compact danger"
                    type="button"
                    onClick={async () => {
                      shareError.value = '';
                      try {
                        await api(`/api/bouts/${boutId}/co-hnsos/${c.user_id}`, { method: 'DELETE' });
                        await loadCoHnsos();
                      } catch (err) {
                        shareError.value = `${err.code ?? 'ERROR'}: ${err.message}`;
                      }
                    }}
                  >
                    Remove
                  </button>
                </li>
              ))}
            </ul>
          ) : (
            <p class="muted">No Co-HNSOs added yet.</p>
          )}
          <div class="row">
            <button type="button" onClick={() => shareDialog.current?.close()}>Done</button>
          </div>
        </div>
      </dialog>
    </section>
  );
}

function Console({ code, boutId, token, search }) {
  const ctx = useStation(code, 'hnso', token);
  const masterDesk = useSignal(readInitialView(search) === 'master');
  return (
    <StationFrame ctx={ctx} role="hnso" className={masterDesk.value ? 'has-master-desk' : ''}>
      <CrewHub ctx={ctx} boutId={boutId} code={code} token={token} search={search} onMasterChange={(on) => (masterDesk.value = on)} />
    </StationFrame>
  );
}

// HnsoConsole signs the owner's session into a bout-scoped hnso token, then shows the zero-scroll HNSO Mission Control hub.
export function HnsoConsole({ code, search = '' }) {
  const grant = useSignal(null);
  const error = useSignal('');
  useSignalEffect(() => {
    let cancelled = false;
    (async () => {
      const pub = await get(`/api/bouts/${code}/public-snapshot`);
      if (cancelled) return;
      const g = await post(`/api/bouts/${pub.bout_id}/hnso-token`);
      if (cancelled) return;
      grant.value = { boutId: pub.bout_id, token: g.token };
      void syncAccountKeybindings();
    })().catch((err) => {
      if (cancelled) return;
      if (err.status === 401) {
        releaseAccountKeybindings();
        navigate('/login');
      } else error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
    });
    return () => {
      cancelled = true;
    };
  });
  if (!grant.value) return <main class="page">{error.value ? <p class="error">{error.value}</p> : <p class="muted">Loading…</p>}</main>;
  return <Console code={code} boutId={grant.value.boutId} token={grant.value.token} search={search} />;
}
