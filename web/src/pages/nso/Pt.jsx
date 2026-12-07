import { useEffect, useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { onDialogLightDismiss } from '../../components/dialogLightDismiss.js';
import { pinnedTeam } from './roles.js';

export const penaltyCodes = [
  ['B', 'Back block'], ['A', 'High block'], ['L', 'Low block'], ['E', 'Leg block'],
  ['F', 'Forearm'], ['H', 'Head block'], ['X', 'Cut'], ['D', 'Direction'],
  ['M', 'Multiplayer'], ['U', 'Out of play'], ['4.1.5', 'Illegal proc.'], ['P', 'Illegal pos.'],
  ['C', 'Illegal contact'], ['N', 'Insubord.'], ['I', 'Interference'], ['G', 'Gross misc.'],
];

const EDIT_WINDOW_MS = 20_000;

// Pt supports zero-scroll ref-call-order entry: By Team (Team->#->Code), By Number (#->Team->Code), By Penalty (Code->#->Team),
// plus a 20-second quick Undo / Edit window on the penalty just entered.
export function Pt({ ctx, role }) {
  const lockedTeam = pinnedTeam[role] ?? null;
  const tab = useSignal(lockedTeam ? 'number' : 'team');
  const pickedTeam = useSignal(lockedTeam);
  const pickedNumber = useSignal(null);
  const pickedCode = useSignal(null);
  const lastLocal = useSignal(null);
  const statusMsg = useSignal('');
  const editDialog = useRef(null);

  useEffect(() => {
    const cur = lastLocal.value;
    if (!cur) return;
    const id = setTimeout(() => {
      if (lastLocal.value?.at === cur.at) lastLocal.value = null;
    }, EDIT_WINDOW_MS);
    return () => clearTimeout(id);
  }, [lastLocal.value?.at]);

  const s = ctx.store.state.value;
  const nso = ctx.nso.value;
  if (!s || !nso) return null;

  const jam = s.jam > 0 ? { period: s.period, jam: s.jam } : { period: 1, jam: 1 };
  const activeTeam = lockedTeam ?? pickedTeam.value;

  const reset = () => {
    pickedTeam.value = lockedTeam;
    pickedNumber.value = null;
    pickedCode.value = null;
  };

  const switchTab = (next) => {
    tab.value = next;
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

  const commit = (team, skater, code) => {
    ctx.send({ type: 'record_penalty', team, skater_id: skater.id, code, ...jam });
    const text = `${nso.teams[team].name} #${skater.number} ${code} · P${jam.period} J${jam.jam}`;
    lastLocal.value = { team, skaterId: skater.id, number: skater.number, code, period: jam.period, jam: jam.jam, at: Date.now() };
    statusMsg.value = `Recorded: ${text}`;
    reset();
  };

  // Resolve the server-assigned penalty_id for the just-recorded penalty once nso-snapshot hydrates.
  const recent = lastLocal.value;
  const recentMatch = recent
    ? (nso.penalties ?? [])
        .toReversed()
        .find(
          (p) =>
            p.team === recent.team &&
            p.skater_id === recent.skaterId &&
            p.code === recent.code &&
            p.period === recent.period &&
            p.jam === recent.jam,
        )
    : null;

  const undoRecent = () => {
    if (!recentMatch) return;
    ctx.send({ type: 'remove_penalty', penalty_id: recentMatch.penalty_id });
    statusMsg.value = `Undone: ${nso.teams[recent.team].name} #${recent.number} ${recent.code}`;
    lastLocal.value = null;
  };

  const saveEdit = (e) => {
    e.preventDefault();
    if (!recentMatch || !recent) return;
    const f = new FormData(e.currentTarget);
    const skaterId = f.get('skater_id');
    const code = f.get('code');
    const sk = (nso.teams[recent.team].roster ?? []).find((r) => r.id === skaterId);
    ctx.send({
      type: 'edit_penalty',
      penalty_id: recentMatch.penalty_id,
      team: recent.team,
      skater_id: skaterId,
      code,
      period: recent.period,
      jam: recent.jam,
    });
    const num = sk?.number ?? recent.number;
    lastLocal.value = { ...recent, skaterId, number: num, code, at: Date.now() };
    statusMsg.value = `Recorded: ${nso.teams[recent.team].name} #${num} ${code} · P${recent.period} J${recent.jam}`;
    editDialog.current?.close();
  };

  const selectTeam = (t) => {
    pickedTeam.value = t;
    if (pickedNumber.value && pickedCode.value) {
      const sk = allSkaters.find((x) => x.team === t && x.number === pickedNumber.value);
      if (sk) commit(t, sk, pickedCode.value);
    }
  };

  const selectNumber = (num) => {
    const matches = (activeTeam ? allSkaters.filter((x) => x.team === activeTeam) : allSkaters).filter((x) => x.number === num);
    if (matches.length === 1) {
      const sk = matches[0];
      pickedTeam.value = sk.team;
      pickedNumber.value = num;
      if (pickedCode.value) {
        commit(sk.team, sk, pickedCode.value);
      }
      return;
    }
    pickedNumber.value = num;
  };

  const selectCode = (code) => {
    if (activeTeam && pickedNumber.value) {
      const sk = allSkaters.find((x) => x.team === activeTeam && x.number === pickedNumber.value);
      if (sk) {
        commit(activeTeam, sk, code);
        return;
      }
    }
    pickedCode.value = code;
  };

  let step = 'team';
  if (tab.value === 'team') {
    if (!activeTeam) step = 'team';
    else if (!pickedNumber.value) step = 'number';
    else step = 'penalty';
  } else if (tab.value === 'number') {
    if (!pickedNumber.value) step = 'number';
    else if (!activeTeam) step = 'team';
    else step = 'penalty';
  } else {
    if (!pickedCode.value) step = 'penalty';
    else if (!pickedNumber.value) step = 'number';
    else step = 'team';
  }

  const candidateTeams = pickedNumber.value
    ? ['home', 'away'].filter((t) => (nso.teams[t].roster ?? []).some((sk) => sk.number === pickedNumber.value))
    : ['home', 'away'];

  const tabDefs = lockedTeam
    ? [['number', 'pt-tab-number', 'By Number'], ['penalty', 'pt-tab-penalty', 'By Penalty']]
    : [['team', 'pt-tab-team', 'By Team'], ['number', 'pt-tab-number', 'By Number'], ['penalty', 'pt-tab-penalty', 'By Penalty']];

  const onTabKeyDown = (e) => {
    const ids = tabDefs.map(([id]) => id);
    const idx = ids.indexOf(tab.value);
    let nextIdx = -1;
    if (e.key === 'ArrowRight') nextIdx = (idx + 1) % ids.length;
    else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + ids.length) % ids.length;
    else if (e.key === 'Home') nextIdx = 0;
    else if (e.key === 'End') nextIdx = ids.length - 1;
    if (nextIdx < 0) return;
    e.preventDefault();
    switchTab(ids[nextIdx]);
    e.currentTarget.querySelectorAll('[role="tab"]')[nextIdx]?.focus();
  };

  return (
    <section class="stack pt-console" aria-label="penalties">
      <div class="pt-tabs" role="tablist" aria-label="penalty entry order" onKeyDown={onTabKeyDown}>
        {tabDefs.map(([id, domId, label]) => (
          <button
            key={id}
            id={domId}
            type="button"
            role="tab"
            aria-selected={tab.value === id}
            aria-controls="pt-panel"
            tabIndex={tab.value === id ? 0 : -1}
            onClick={() => switchTab(id)}
          >
            {label}
          </button>
        ))}
      </div>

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
        <span class="muted pt-prompt">
          {step === 'team' ? 'Select team' : step === 'number' ? 'Select skater number' : 'Select penalty'}
        </span>
      </div>

      <div id="pt-panel" role="tabpanel" class="stack dual-pt">
      {step === 'team' && (
        <>
          <div class="pt-teams">
            {candidateTeams.map((t) => (
              <button
                key={t}
                type="button"
                class="pt-team-btn"
                style={{ '--team': nso.teams[t].color_hex }}
                onClick={() => selectTeam(t)}
              >
                <strong>{nso.teams[t].name}</strong>
                <small class="muted">{t === 'home' ? 'Home' : 'Away'}</small>
              </button>
            ))}
          </div>
          {!lockedTeam && tab.value === 'team' && (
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
                        <button
                          key={sk.id}
                          type="button"
                          onClick={() => {
                            pickedTeam.value = t;
                            pickedNumber.value = sk.number;
                          }}
                        >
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
      )}

      {step === 'number' && (
        <div class="nso-grid skaters pt-numbers">
          {uniqueNumbers.map((num) => {
            const matches = scopedSkaters.filter((sk) => sk.number === num);
            return (
              <button key={num} type="button" onClick={() => selectNumber(num)}>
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
      )}

      {step === 'penalty' && (
        <div class="pt-codes">
          {penaltyCodes.map(([code, label]) => (
            <button key={code} type="button" class="pt-code-btn" onClick={() => selectCode(code)} aria-label={`${code} ${label}`}>
              <strong>{code}</strong>
              <small>{label}</small>
            </button>
          ))}
        </div>
      )}

      </div>

      {statusMsg.value && (
        <div class="pt-recorded row" role="status">
          <span>{statusMsg.value}</span>
          {recent && (
            <span class="row">
              <button type="button" class="btn-compact" disabled={!recentMatch} onClick={() => editDialog.current?.showModal()}>Edit</button>
              <button type="button" class="btn-compact danger" disabled={!recentMatch} onClick={undoRecent}>Undo</button>
            </span>
          )}
        </div>
      )}

      <dialog ref={editDialog} closedby="any" onClick={onDialogLightDismiss} aria-label="edit recent penalty">
        {recent && (
          <form class="stack" onSubmit={saveEdit}>
            <h2>Edit Penalty</h2>
            <label class="stack">Skater
              <select name="skater_id" value={recent.skaterId}>
                {(nso.teams[recent.team].roster ?? []).map((sk) => (
                  <option key={sk.id} value={sk.id}>#{sk.number} {sk.name}</option>
                ))}
              </select>
            </label>
            <label class="stack">Penalty code
              <select name="code" value={recent.code}>
                {penaltyCodes.map(([c, label]) => (
                  <option key={c} value={c}>{c} — {label}</option>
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
