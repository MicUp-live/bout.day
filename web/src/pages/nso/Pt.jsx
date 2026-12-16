import { useEffect, useId, useRef } from 'preact/hooks';
import { formString } from '../../state/api.js';
import { useSignal } from '@preact/signals';
import { pinnedTeam } from './roles.js';
import { bindDialogLightDismiss } from '../../components/dialogLightDismiss.js';
import { usePenaltyCountSync } from './usePenaltyCountSync.js';

export const penaltyCodes = [
  ['B', 'Back block'], ['A', 'High block'], ['L', 'Low block'], ['E', 'Leg block'],
  ['F', 'Forearm'], ['H', 'Head block'], ['X', 'Cut'], ['D', 'Direction'],
  ['M', 'Multiplayer'], ['U', 'Out of play'], ['I', 'Illegal proc.'], ['P', 'Illegal pos.'],
  ['C', 'Illegal contact'], ['N', 'Interference'], ['G', 'Gross misc.'],
];

const EDIT_WINDOW_MS = 20_000;
const tabLabels = { team: 'By Team', number: 'By Number', penalty: 'By Penalty' };

function resolveStep(isResolving, currentTab, activeTeam, pickedNumber, pickedCode) {
  if (isResolving) return 'penalty';
  if (currentTab === 'team') {
    if (!activeTeam) return 'team';
    return pickedNumber ? 'penalty' : 'number';
  }
  if (currentTab === 'number') {
    if (!pickedNumber) return 'number';
    return activeTeam ? 'penalty' : 'team';
  }
  if (!pickedCode) return 'penalty';
  return pickedNumber ? 'team' : 'number';
}

function stepPrompt(step) {
  if (step === 'team') return 'Select team';
  if (step === 'number') return 'Select skater number';
  return 'Select penalty';
}

function PtTeamStep({ nso, candidateTeams, lockedTeam, currentTab, allSkaters, onSelectTeam, onPickSkater }) {
  const showDualPanels = !lockedTeam && currentTab === 'team';
  return (
    <>
      <div class={showDualPanels ? 'pt-teams has-dual-panels' : 'pt-teams'}>
        {candidateTeams.map((t) => (
          <button
            key={t}
            type="button"
            class="pt-team-btn"
            style={{ '--team': nso.teams[t].color_hex }}
            onClick={() => onSelectTeam(t)}
          >
            <strong>{nso.teams[t].name}</strong>
            <small class="muted">{t === 'home' ? 'Home' : 'Away'}</small>
          </button>
        ))}
      </div>
      {showDualPanels && (
        <div class="dual-pt-panels">
          {['home', 'away'].map((t) => {
            const teamSkaters = allSkaters
              .filter((sk) => sk.team === t)
              .sort((a, b) => a.number.localeCompare(b.number, undefined, { numeric: true }));
            return (
              <div key={t} class={`card pt-team-card ${t} stack`} style={{ '--team': nso.teams[t].color_hex }}>
                <h3>{nso.teams[t].name}</h3>
                <div class="nso-grid skaters pt-numbers">
                  {teamSkaters.map((sk) => (
                    <button key={sk.id} type="button" onClick={() => onPickSkater(t, sk.number)}>
                      <strong>{sk.number}</strong>
                      <span class="pt-num-dots">
                        <span class="pt-dot-pill" style={{ '--team': sk.color }}>
                          {sk.count > 0 ? sk.count : ''}
                        </span>
                      </span>
                    </button>
                  ))}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </>
  );
}

function PtNumberStep({ uniqueNumbers, scopedSkaters, onSelectNumber }) {
  return (
    <div class="nso-grid skaters pt-numbers">
      {uniqueNumbers.map((num) => {
        const matches = scopedSkaters.filter((sk) => sk.number === num);
        return (
          <button key={num} type="button" onClick={() => onSelectNumber(num)}>
            <strong>{num}</strong>
            <span class="pt-num-dots">
              {matches.map((m) => (
                <span key={m.team} class="pt-dot-pill" style={{ '--team': m.color }}>
                  {m.count > 0 ? m.count : ''}
                </span>
              ))}
            </span>
          </button>
        );
      })}
    </div>
  );
}

function PtPendingUnknown({ pendingUnknown, nso, resolvingId, numberOf, onPickPending }) {
  if (pendingUnknown.length === 0) return null;
  return (
    <section class="card stack pt-pending" aria-label="penalties needing code">
      <div class="row crew-head">
        <h3>Needs code ({pendingUnknown.length})</h3>
        <span class="muted">Tap to assign code</span>
      </div>
      <div class="row pt-pending-list">
        {pendingUnknown.map((p) => (
          <button
            key={p.penalty_id}
            type="button"
            class="btn-compact pt-pending-chip"
            style={{ '--team': nso.teams[p.team]?.color_hex }}
            aria-pressed={resolvingId === p.penalty_id}
            onClick={() => onPickPending(p)}
          >
            <strong class="mono">#{numberOf(p.team, p.skater_id)}</strong>
            <span>?</span>
            <small class="muted">P{p.period}·J{p.jam}</small>
          </button>
        ))}
      </div>
    </section>
  );
}

// Pt supports zero-scroll ref-call-order entry: By Team (Team->#->Code), By Number (#->Team->Code), By Penalty (Code->#->Team),
// an explicit '?' (Unknown) code with a persistent Needs-Code resolver list, plus a 20-second quick Undo / Edit window.
export function Pt({ ctx, role }) {
  const lockedTeam = pinnedTeam[role] ?? null;
  const id = useId();
  const panelId = `${id}-panel`;
  const tab = useSignal(lockedTeam ? 'number' : 'team');
  const pickedTeam = useSignal(lockedTeam);
  const pickedNumber = useSignal(null);
  const pickedCode = useSignal(null);
  const pickedJam = useSignal(null);
  const lastLocal = useSignal(null);
  const resolving = useSignal(null);
  const statusMsg = useSignal('');
  const editDialog = useRef(null);

  const { s, nso } = usePenaltyCountSync(ctx);
  const numberOf = (t, id) => (nso?.teams[t]?.roster ?? []).find((r) => r.id === id)?.number ?? '?';
  const waiting = ctx.queuedCommands.value.filter((cmd) =>
    ['record_penalty', 'edit_penalty', 'remove_penalty'].includes(cmd.type) && (!lockedTeam || (cmd.team ?? cmd.feedback?.team) === lockedTeam));
  const confirmed = ctx.lastPenalty.value;
  const available = confirmed && nso?.penalties?.some((p) => p.penalty_id === confirmed.penalty_id &&
    p.team === confirmed.team && p.skater_id === confirmed.skater_id && p.code === confirmed.code &&
    p.period === confirmed.period && p.jam === confirmed.jam);
  useEffect(() => {
    if (confirmed?.type === 'remove_penalty') {
      const { team, action, label } = confirmed.feedback ?? {};
      if (!lockedTeam || team === lockedTeam) statusMsg.value = label ? `${action}: ${label}` : 'Penalty removed';
      return;
    }
    if (!available || (lockedTeam && confirmed.team !== lockedTeam)) return;
    const { team, skater_id: skaterId, code, period, jam, penalty_id: penaltyId } = confirmed;
    const number = numberOf(team, skaterId);
    lastLocal.value = { team, skaterId, number, code, period, jam, penaltyId, at: Date.now() };
    const action = confirmed.feedback?.action ?? (confirmed.type === 'edit_penalty' ? 'Updated' : 'Recorded');
    statusMsg.value = `${action}: ${nso.teams[team].name} #${number} ${code} · P${period} J${jam}`;
  }, [confirmed, available]);

  useEffect(() => {
    const cur = lastLocal.value;
    if (!cur) return;
    const id = setTimeout(() => {
      if (lastLocal.value?.at === cur.at && !editDialog.current?.open) lastLocal.value = null;
    }, EDIT_WINDOW_MS);
    return () => clearTimeout(id);
  }, [lastLocal.value?.at]);

  if (!s || !nso) return null;

  const inProgress = pickedNumber.value || pickedCode.value || (!lockedTeam && pickedTeam.value);
  const jam = (inProgress && pickedJam.value) || (s.jam > 0 ? { period: s.period, jam: s.jam } : { period: 1, jam: 1 });
  const activeTeam = lockedTeam ?? pickedTeam.value;

  const reset = () => {
    pickedTeam.value = lockedTeam;
    pickedNumber.value = null;
    pickedCode.value = null;
    pickedJam.value = null;
  };

  const switchTab = (next) => {
    tab.value = next;
    resolving.value = null;
    reset();
  };

  const allSkaters = ['home', 'away'].flatMap((t) =>
    (nso.teams[t].roster ?? []).map((sk) => ({
      ...sk,
      team: t,
      teamName: nso.teams[t].name,
      color: nso.teams[t].color_hex,
      count: s.teams?.[t]?.penalty_counts?.[sk.id] ?? 0,
    })),
  );

  const scopedSkaters = activeTeam ? allSkaters.filter((sk) => sk.team === activeTeam) : allSkaters;
  const uniqueNumbers = [...new Set(scopedSkaters.map((sk) => sk.number))].sort((a, b) =>
    a.localeCompare(b, undefined, { numeric: true }),
  );

  const pendingUnknown = (nso.penalties ?? [])
    .filter((p) => p.code === '?' && (!lockedTeam || p.team === lockedTeam));

  const commit = (team, skater, code) => {
    ctx.send({ type: 'record_penalty', team, skater_id: skater.id, code, ...jam });
    lastLocal.value = null;
    statusMsg.value = '';
    reset();
  };

  const resolvePending = (code) => {
    const p = resolving.value;
    if (!p) return;
    ctx
      .send({
        type: 'edit_penalty',
        penalty_id: p.penalty_id,
        team: p.team,
        skater_id: p.skater_id,
        code,
        period: p.period,
        jam: p.jam,
      }, { action: 'Resolved' })
      .then(() => ctx.refresh?.());
    resolving.value = null;
  };

  const deletePending = () => {
    const p = resolving.value;
    if (!p) return;
    const num = numberOf(p.team, p.skater_id);
    ctx.send({ type: 'remove_penalty', penalty_id: p.penalty_id },
      { team: p.team, action: 'Removed', label: `${nso.teams[p.team].name} #${num} ?` });
    statusMsg.value = '';
    lastLocal.value = null;
    resolving.value = null;
  };

  const recent = lastLocal.value;
  const recentMatch = recent && nso.penalties?.find((p) => p.penalty_id === recent.penaltyId);

  const undoRecent = () => {
    if (!recentMatch) return;
    ctx.send({ type: 'remove_penalty', penalty_id: recentMatch.penalty_id },
      { team: recent.team, action: 'Undone', label: `${nso.teams[recent.team].name} #${recent.number} ${recent.code}` });
    statusMsg.value = '';
    lastLocal.value = null;
  };

  const saveEdit = (e) => {
    e.preventDefault();
    if (!recentMatch || !recent) return;
    const f = new FormData(e.currentTarget);
    const skaterId = formString(f, 'skater_id');
    const code = formString(f, 'code');
    const period = Number(formString(f, 'period'));
    const jamNumber = Number(formString(f, 'jam'));
    ctx
      .send({
        type: 'edit_penalty',
        penalty_id: recentMatch.penalty_id,
        team: recent.team,
        skater_id: skaterId,
        code,
        period,
        jam: jamNumber,
      })
      .then(() => ctx.refresh?.());
    editDialog.current?.close();
  };

  const selectTeam = (t) => {
    pickedJam.value = jam;
    pickedTeam.value = t;
    if (pickedNumber.value && pickedCode.value) {
      const sk = allSkaters.find((x) => x.team === t && x.number === pickedNumber.value);
      if (sk) commit(t, sk, pickedCode.value);
    }
  };

  const selectNumber = (num) => {
    pickedJam.value = jam;
    const matches = (activeTeam ? allSkaters.filter((x) => x.team === activeTeam) : allSkaters).filter((x) => x.number === num);
    if (matches.length === 1) {
      const sk = matches[0];
      pickedTeam.value = sk.team;
      pickedNumber.value = num;
      if (pickedCode.value) commit(sk.team, sk, pickedCode.value);
      return;
    }
    pickedNumber.value = num;
  };

  const selectCode = (code) => {
    if (resolving.value) {
      resolvePending(code);
      return;
    }
    if (activeTeam && pickedNumber.value) {
      const sk = allSkaters.find((x) => x.team === activeTeam && x.number === pickedNumber.value);
      if (sk) {
        commit(activeTeam, sk, code);
        return;
      }
    }
    pickedJam.value = jam;
    pickedCode.value = code;
  };

  const step = resolveStep(!!resolving.value, tab.value, activeTeam, pickedNumber.value, pickedCode.value);
  const candidateTeams = pickedNumber.value
    ? ['home', 'away'].filter((t) => (nso.teams[t].roster ?? []).some((sk) => sk.number === pickedNumber.value))
    : ['home', 'away'];
  const tabIds = lockedTeam ? ['number', 'penalty'] : ['team', 'number', 'penalty'];

  const onTabKeyDown = (e) => {
    const idx = tabIds.indexOf(tab.value);
    let nextIdx = -1;
    if (e.key === 'ArrowRight') nextIdx = (idx + 1) % tabIds.length;
    else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + tabIds.length) % tabIds.length;
    else if (e.key === 'Home') nextIdx = 0;
    else if (e.key === 'End') nextIdx = tabIds.length - 1;
    if (nextIdx === -1) return;
    e.preventDefault();
    const nextTab = tabIds[nextIdx];
    switchTab(nextTab);
    e.currentTarget.querySelectorAll('[role="tab"]')[nextIdx]?.focus();
  };

  return (
    <section class="stack pt-console" aria-label="penalties">
      <div class="pt-tabs" role="tablist" tabIndex={-1} aria-label="penalty entry order" onKeyDown={onTabKeyDown}>
        {tabIds.map((mode) => (
          <button key={mode} id={`${id}-tab-${mode}`} type="button" role="tab"
            aria-selected={tab.value === mode} aria-controls={panelId}
            tabIndex={tab.value === mode ? 0 : -1} onClick={() => switchTab(mode)}>
            {tabLabels[mode]}
          </button>
        ))}
      </div>

      {resolving.value ? (
        <output class="row pt-resolving">
          <span>
            Resolving <strong>{nso.teams[resolving.value.team]?.name} #{numberOf(resolving.value.team, resolving.value.skater_id)}</strong>{' '}
            <small class="muted">P{resolving.value.period}·J{resolving.value.jam}</small> — pick penalty code
          </span>
          <span class="row">
            <button type="button" class="btn-compact danger" onClick={deletePending}>Delete</button>
            <button type="button" class="btn-compact" onClick={() => (resolving.value = null)}>Cancel</button>
          </span>
        </output>
      ) : (
        <div class="pt-crumbs row">
          {pickedTeam.value && !lockedTeam && (
            <button type="button" class="btn-compact" onClick={() => { pickedTeam.value = null; }}>
              {nso.teams[pickedTeam.value].name} ×
            </button>
          )}
          {pickedNumber.value && (
            <button type="button" class="btn-compact" onClick={() => { pickedNumber.value = null; if (!lockedTeam && tab.value !== 'team') pickedTeam.value = null; }}>
              #{pickedNumber.value} ×
            </button>
          )}
          {pickedCode.value && (
            <button type="button" class="btn-compact" onClick={() => { pickedCode.value = null; }}>
              {pickedCode.value} ×
            </button>
          )}
          <span class="muted pt-prompt">{stepPrompt(step)}</span>
          {inProgress && <button type="button" class="btn-compact" onClick={reset}>P{jam.period} J{jam.jam} · Reset</button>}
        </div>
      )}

      <div id={panelId} role="tabpanel" aria-labelledby={`${id}-tab-${tab.value}`} class="stack dual-pt">
        {step === 'team' && (
          <PtTeamStep
            nso={nso}
            candidateTeams={candidateTeams}
            lockedTeam={lockedTeam}
            currentTab={tab.value}
            allSkaters={allSkaters}
            onSelectTeam={selectTeam}
            onPickSkater={(t, num) => {
              pickedJam.value = jam;
              pickedTeam.value = t;
              pickedNumber.value = num;
            }}
          />
        )}

        {step === 'number' && (
          <PtNumberStep uniqueNumbers={uniqueNumbers} scopedSkaters={scopedSkaters} onSelectNumber={selectNumber} />
        )}

        {step === 'penalty' && (
          <>
            <div class="pt-codes">
              {penaltyCodes.map(([code, label]) => (
                <button key={code} type="button" class="pt-code-btn" onClick={() => selectCode(code)} aria-label={`${code} ${label}`}>
                  <strong>{code}</strong>
                  <small>{label}</small>
                </button>
              ))}
            </div>
            {!resolving.value && (
              <button
                type="button"
                class="pt-unknown-btn"
                aria-label="? Unknown"
                onClick={() => selectCode('?')}
              >
                <strong>?</strong> Unknown code — log now, resolve later
              </button>
            )}
          </>
        )}
      </div>

      <PtPendingUnknown
        pendingUnknown={pendingUnknown}
        nso={nso}
        resolvingId={resolving.value?.penalty_id}
        numberOf={numberOf}
        onPickPending={(p) => {
          resolving.value = p;
          reset();
        }}
      />

      {waiting.map((cmd) => (
        <output key={cmd.queueKey} class="pt-resolving">
          {cmd.type === 'remove_penalty'
            ? `Removal pending: ${cmd.feedback?.label ?? 'penalty'}`
            : `Pending: ${nso.teams[cmd.team].name} #${numberOf(cmd.team, cmd.skater_id)} ${cmd.code} · P${cmd.period} J${cmd.jam}`}
        </output>
      ))}
      {!waiting.length && statusMsg.value && (
        <output class="pt-recorded row">
          <span>{statusMsg.value}</span>
          {recent && (
            <span class="row">
              <button type="button" class="btn-compact" disabled={!recentMatch} onClick={() => editDialog.current?.showModal()}>Edit</button>
              <button type="button" class="btn-compact danger" disabled={!recentMatch} onClick={undoRecent}>Undo</button>
            </span>
          )}
        </output>
      )}

      <dialog ref={bindDialogLightDismiss(editDialog)} aria-label="edit recent penalty" closedby="any"
        onClose={() => {
          if (recent && Date.now() - recent.at >= EDIT_WINDOW_MS) lastLocal.value = null;
        }}>
        {recent && (
          <form key={recent.at} class="stack" onSubmit={saveEdit}>
            <h2>Edit Penalty</h2>
            <label class="stack">Period<input name="period" type="number" min="1" required defaultValue={recent.period} /></label>
            <label class="stack">Jam<input name="jam" type="number" min="1" required defaultValue={recent.jam} /></label>
            <label class="stack">
              <span>Skater</span>
              <select name="skater_id">
                {(nso.teams[recent.team].roster ?? []).map((sk) => (
                  <option key={sk.id} value={sk.id} selected={sk.id === recent.skaterId}>#{sk.number} {sk.name}</option>
                ))}
              </select>
            </label>
            <label class="stack">
              <span>Penalty code</span>
              <select name="code">
                {[...penaltyCodes, ['?', 'Unknown']].map(([c, label]) => (
                  <option key={c} value={c} selected={c === recent.code}>{c} — {label}</option>
                ))}
              </select>
            </label>
            <div class="row">
              <button type="button" onClick={() => editDialog.current?.close()}>Cancel</button>
              <button class="primary" type="submit">Save</button>
            </div>
          </form>
        )}
      </dialog>
    </section>
  );
}
