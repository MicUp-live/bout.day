import { useEffect, useId, useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { pinnedTeam } from './roles.js';
import { bindDialogLightDismiss } from '../../components/dialogLightDismiss.js';
import { useResponsiveTablist } from './useResponsiveTablist.js';
import { rulesOf } from '../../state/rules.js';

function injuryDescription(teamName, sitOut) {
  if (sitOut <= 0) return `Records the ${teamName} skater's injury (and stops the jam if currently running).`;
  return `Marks the ${teamName} skater ineligible for the next ${sitOut} ${sitOut === 1 ? 'jam' : 'jams'} (and stops the jam if currently running).`;
}

function injuryLabel(rules) {
  return rules.injury_sit_out_jams > 0 ? `Injury (Sit ${rules.injury_sit_out_jams})` : 'Injury';
}

export function eligibilityWarnings(s, team) {
  const state = s.teams?.[team];
  const limit = rulesOf(s).foul_out_limit;
  // NSO snapshots expose flagged IDs and penalty counts, not injury or removal reasons.
  return new Map((state?.ineligible_skater_ids ?? []).map((id) => {
    const count = state.penalty_counts?.[id] ?? 0;
    return [id, limit > 0 && count >= limit ? `Foul-out limit reached (${count})` : 'Marked ineligible'];
  }));
}

export function lineupTarget(s) {
  if (s.phase === 'scheduled') return { period: 1, jam: 1 };
  if (s.phase === 'jam') return { period: s.period, jam: s.jam };
  if (s.phase === 'between_periods') return { period: s.period + 1, jam: 1 };
  return { period: s.period, jam: s.jam + 1 };
}

export function previousLineupTarget(s, target, lineups) {
  if (target.jam > 1) return { period: target.period, jam: target.jam - 1 };
  if (target.period > 1) {
    if (s.period === target.period - 1 && s.jam > 0) return { period: s.period, jam: s.jam };
    let maxJam = 0;
    for (const l of lineups ?? []) {
      if (l.period === target.period - 1 && l.jam > maxJam) maxJam = l.jam;
    }
    if (maxJam > 0) return { period: target.period - 1, jam: maxJam };
  }
  return null;
}

function findSavedLineup(lineups, team, period, jam) {
  return (lineups ?? []).find((l) => l.team === team && l.period === period && l.jam === jam)?.lineup ?? null;
}

function lineupToPick(lineup) {
  if (!lineup) return {};
  const pick = {};
  if (lineup.jammer) pick[lineup.jammer] = 'jammer';
  if (lineup.pivot) pick[lineup.pivot] = 'pivot';
  for (const id of lineup.blockers ?? []) {
    if (id) pick[id] = 'blocker';
  }
  return pick;
}

function picksEqual(a, b) {
  const ak = Object.keys(a);
  const bk = Object.keys(b);
  return ak.length === bk.length && ak.every((k) => a[k] === b[k]);
}

function defaultModeForPick(pick) {
  const vals = Object.values(pick);
  if (!vals.includes('jammer')) return 'jammer';
  if (!vals.includes('pivot')) return 'pivot';
  return 'blocker';
}

function canAssignSkater(cur, skaterId, pos) {
  if (cur[skaterId] === pos) return true;
  const next = { ...cur };
  if (pos !== 'blocker') {
    for (const k of Object.keys(next)) if (next[k] === pos) delete next[k];
  }
  next[skaterId] = pos;
  const vals = Object.values(next);
  const blockers = vals.filter((v) => v === 'blocker').length;
  const hasPivot = vals.includes('pivot');
  return vals.length <= 5 && blockers <= (hasPivot ? 3 : 4);
}

const modeChoices = [
  ['jammer', 'Jammer'],
  ['pivot', 'Pivot'],
  ['blocker', 'Blocker'],
];

function TeamLineupPanel({
  s,
  nso,
  team,
  teamPick,
  savedLineup,
  canCopyPrev,
  mode,
  onSetMode,
  onTapSkater,
  onCopyPrev,
  onSubmit,
  onOpenInjury,
  canRecordInjury,
  dual,
  tabId,
  panelId,
}) {
  const teamInfo = nso.teams[team];
  const roster = teamInfo?.roster ?? [];
  const warnings = eligibilityWarnings(s, team);
  const forfeitWarning = !!s.teams?.[team]?.forfeit_warning;
  const byRole = (r) => Object.keys(teamPick).filter((k) => teamPick[k] === r);
  const numOf = (id) => roster.find((r) => r.id === id)?.number ?? '?';
  const jammerId = byRole('jammer')[0] ?? '';
  const pivotId = byRole('pivot')[0] ?? '';
  const blockerIds = byRole('blocker');
  const maxBlockers = pivotId ? 3 : 4;
  const count = Object.keys(teamPick).length;
  const savedPick = lineupToPick(savedLineup);
  const hasSaved = Boolean(savedLineup);
  const isSaved = hasSaved && picksEqual(teamPick, savedPick);
  const flagged = Object.keys(teamPick).filter((id) => warnings.has(id));

  const modeMeta = (pos) => {
    if (pos === 'jammer') return jammerId ? `#${numOf(jammerId)}` : '—';
    if (pos === 'pivot') return pivotId ? `#${numOf(pivotId)}` : 'optional';
    return `${blockerIds.length}/${maxBlockers}`;
  };

  return (
    <div
      id={panelId}
      role={tabId ? 'tabpanel' : undefined}
      aria-labelledby={tabId}
      class={dual ? `card plt-team-card ${team} stack` : 'stack'}
      style={dual ? { '--team': teamInfo?.color_hex } : undefined}
    >
      <div class="row plt-card-head">
        {dual ? <h3>{teamInfo?.name ?? team}</h3> : <span class="badge">{count}/5</span>}
        <div class="row">
          {isSaved && <span class="badge">Saved</span>}
          {hasSaved && !isSaved && <span class="badge">Unsaved</span>}
          {canCopyPrev && (
            <button type="button" class="btn-compact" onClick={onCopyPrev}>Copy prev jam</button>
          )}
          {dual && <span class="badge">{count}/5</span>}
          {dual && canRecordInjury && (
            <button type="button" class="btn-compact danger" onClick={() => onOpenInjury(team)}>{injuryLabel(rulesOf(s))}</button>
          )}
        </div>
      </div>

      {forfeitWarning && (
        <p class="error" role="alert">Forfeit warning: fewer than {rulesOf(s).min_eligible_skaters} eligible skaters remaining.</p>
      )}

      <div class="plt-modes" role="radiogroup" aria-label={`${teamInfo?.name ?? team} lineup position`}>
        {modeChoices.map(([pos, label]) => (
          <button
            key={pos}
            type="button"
            role="radio"
            aria-checked={mode === pos}
            class="plt-mode-btn"
            data-pos={pos}
            onClick={() => onSetMode(pos)}
          >
            <strong>{label}</strong>
            <small>{modeMeta(pos)}</small>
          </button>
        ))}
      </div>

      <div class="nso-grid skaters plt-grid">
        {roster.map((sk) => {
          const assigned = teamPick[sk.id] ?? '';
          const warning = warnings.get(sk.id);
          return (
            <button
              key={sk.id}
              type="button"
              class="plt-skater-btn"
              data-pos={assigned}
              disabled={!canAssignSkater(teamPick, sk.id, mode)}
              aria-pressed={!!assigned}
              onClick={() => onTapSkater(sk.id)}
            >
              <strong>{sk.number}</strong>{' '}
              <small>{assigned || sk.name}</small>
              {warning && <small class="eligibility-flag" title={warning}>Flagged</small>}
            </button>
          );
        })}
      </div>

      {flagged.length > 0 && (
        <p class="eligibility-warning" role="alert">
          <strong>Check eligibility:</strong>{' '}
          {flagged.map((id) => `#${numOf(id)}: ${warnings.get(id)}`).join('; ')}. Follow the officials’ decision.
        </p>
      )}
      <button class="primary tap-lg" type="button" disabled={!jammerId} onClick={() => onSubmit(jammerId, pivotId, blockerIds)}>
        {isSaved ? 'Saved' : 'Save'} {dual ? `${teamInfo?.name ?? team} ` : ''}lineup{!isSaved && flagged.length > 0 && ' anyway'} ({count}/5)
      </button>
    </div>
  );
}

function applyLineupPick(cur, skaterId, pos) {
  if (!canAssignSkater(cur, skaterId, pos)) return { next: cur, nextMode: null };
  const next = { ...cur };
  if (next[skaterId] === pos) {
    delete next[skaterId];
    return { next, nextMode: null };
  }
  if (pos !== 'blocker') {
    for (const k of Object.keys(next)) if (next[k] === pos) delete next[k];
  }
  next[skaterId] = pos;
  let nextMode = null;
  if (pos === 'jammer') nextMode = Object.values(next).includes('pivot') ? 'blocker' : 'pivot';
  else if (pos === 'pivot') nextMode = 'blocker';
  return { next, nextMode };
}

// Plt records jam lineups (one team on plt1/plt2 or both teams on plt) via a 1-tap position brush that
// auto-advances Jammer -> Pivot -> Blocker per team, plus jam-stopping injuries with the ruleset's sit-out.
export function Plt({ ctx, role }) {
  const lockedTeam = pinnedTeam[role] ?? null;
  const activeTeam = useSignal(lockedTeam ?? 'home');
  const jamView = useSignal('target');
  const picks = useSignal({ home: {}, away: {} });
  const dirty = useSignal({ home: false, away: false });
  const modes = useSignal({ home: 'jammer', away: 'jammer' });
  const injuryTeam = useSignal(lockedTeam ?? 'home');
  const injuryDialog = useRef(null);
  const lastViewKey = useRef('');

  const s = ctx.store.state.value;
  const nso = ctx.nso.value;
  const id = useId();
  const tabs = useResponsiveTablist(Boolean(s && nso && !lockedTeam));

  const target = s ? lineupTarget(s) : { period: 1, jam: 1 };
  const prevTarget = s && nso ? previousLineupTarget(s, target, nso.lineups) : null;
  const showingPrev = jamView.value === 'prev' && Boolean(prevTarget);
  const viewJam = showingPrev ? prevTarget : target;
  const viewKey = `${viewJam.period}:${viewJam.jam}`;
  const savedHome = nso ? findSavedLineup(nso.lineups, 'home', viewJam.period, viewJam.jam) : null;
  const savedAway = nso ? findSavedLineup(nso.lineups, 'away', viewJam.period, viewJam.jam) : null;
  const savedSig = JSON.stringify([savedHome, savedAway]);

  useEffect(() => {
    if (!nso) return;
    const savedByTeam = { home: lineupToPick(savedHome), away: lineupToPick(savedAway) };
    if (lastViewKey.current !== viewKey) {
      lastViewKey.current = viewKey;
      picks.value = savedByTeam;
      dirty.value = { home: false, away: false };
      modes.value = { home: defaultModeForPick(savedByTeam.home), away: defaultModeForPick(savedByTeam.away) };
      return;
    }
    const nextPicks = { ...picks.value };
    const nextDirty = { ...dirty.value };
    const nextModes = { ...modes.value };
    let changed = false;
    for (const t of ['home', 'away']) {
      if (!nextDirty[t] || picksEqual(nextPicks[t], savedByTeam[t])) {
        if (!picksEqual(nextPicks[t], savedByTeam[t])) {
          nextPicks[t] = savedByTeam[t];
          nextModes[t] = defaultModeForPick(savedByTeam[t]);
          changed = true;
        }
        if (nextDirty[t]) {
          nextDirty[t] = false;
          changed = true;
        }
      }
    }
    if (changed) {
      picks.value = nextPicks;
      dirty.value = nextDirty;
      modes.value = nextModes;
    }
  }, [Boolean(nso), viewKey, savedSig]);

  if (!s || !nso) return null;

  const rules = rulesOf(s);
  const sitOut = rules.injury_sit_out_jams;
  const canRecordInjury = s.jam > 0 && s.phase !== 'scheduled' && s.phase !== 'regulation_ended';
  const countOf = (t) => Object.keys(picks.value[t] ?? {}).length;

  const setTeamMode = (t, pos) => {
    modes.value = { ...modes.value, [t]: pos };
  };

  const tapSkater = (t, skaterId) => {
    const cur = picks.value[t] ?? {};
    const { next, nextMode } = applyLineupPick(cur, skaterId, modes.value[t] ?? 'jammer');
    if (next === cur) return;
    if (nextMode) setTeamMode(t, nextMode);
    picks.value = { ...picks.value, [t]: next };
    dirty.value = { ...dirty.value, [t]: true };
  };

  const copyPrevTeam = (t) => {
    if (!prevTarget) return;
    const prevSaved = findSavedLineup(nso.lineups, t, prevTarget.period, prevTarget.jam);
    if (!prevSaved) return;
    const next = lineupToPick(prevSaved);
    picks.value = { ...picks.value, [t]: next };
    dirty.value = { ...dirty.value, [t]: true };
    setTeamMode(t, defaultModeForPick(next));
  };

  const submitTeam = (t, jammerId, pivotId, blockerIds) => {
    // Keep picks intact until the server snapshot confirms the save so rejected or offline lineups never wipe selections.
    ctx.send({
      type: 'set_jam_lineup',
      team: t,
      period: viewJam.period,
      jam: viewJam.jam,
      lineup: { jammer: jammerId, pivot: pivotId, blockers: blockerIds },
    });
  };

  const openInjury = (t) => {
    injuryTeam.value = t;
    injuryDialog.current?.showModal();
  };

  const recordInjury = (e) => {
    e.preventDefault();
    const skaterId = new FormData(e.currentTarget).get('skater_id');
    if (skaterId) {
      ctx.send({ type: 'record_skater_injury', team: injuryTeam.value, period: s.period, jam: s.jam, skater_id: skaterId, value: true });
    }
    injuryDialog.current?.close();
  };

  const injuryRoster = nso.teams[injuryTeam.value]?.roster ?? [];
  const savedFor = (t) => (t === 'home' ? savedHome : savedAway);
  const canCopyPrevFor = (t) => !showingPrev && Boolean(prevTarget && findSavedLineup(nso.lineups, t, prevTarget.period, prevTarget.jam));

  return (
    <section class="stack plt-console" aria-label="lineup">
      <div class="row" style={{ justifyContent: 'space-between', flexWrap: 'wrap', gap: '0.5rem' }}>
        <h2>Lineup · P{viewJam.period} J{viewJam.jam}</h2>
        <div class="row">
          {prevTarget && (
            <fieldset class="row" aria-label="lineup jam" style={{ border: 0, margin: 0, padding: 0 }}>
              <button
                type="button"
                class="btn-compact"
                aria-pressed={showingPrev}
                onClick={() => (jamView.value = 'prev')}
              >
                P{prevTarget.period} J{prevTarget.jam} (prev)
              </button>
              <button
                type="button"
                class="btn-compact"
                aria-pressed={!showingPrev}
                onClick={() => (jamView.value = 'target')}
              >
                P{target.period} J{target.jam}
              </button>
            </fieldset>
          )}
          {lockedTeam && canRecordInjury && (
            <button type="button" class="btn-compact danger" onClick={() => openInjury(lockedTeam)}>{injuryLabel(rules)}</button>
          )}
        </div>
      </div>

      {lockedTeam ? (
        <TeamLineupPanel
          s={s}
          nso={nso}
          team={lockedTeam}
          teamPick={picks.value[lockedTeam] ?? {}}
          savedLineup={savedFor(lockedTeam)}
          canCopyPrev={canCopyPrevFor(lockedTeam)}
          mode={modes.value[lockedTeam] ?? 'jammer'}
          onSetMode={(pos) => setTeamMode(lockedTeam, pos)}
          onTapSkater={(skId) => tapSkater(lockedTeam, skId)}
          onCopyPrev={() => copyPrevTeam(lockedTeam)}
          onSubmit={(j, p, b) => submitTeam(lockedTeam, j, p, b)}
          onOpenInjury={openInjury}
          canRecordInjury={canRecordInjury}
          dual={false}
        />
      ) : (
        <div class="dual-plt stack" data-active-team={activeTeam.value}>
          <div
            ref={tabs.ref}
            class="plt-team-tabs"
            role="tablist"
            tabIndex={-1}
            aria-label="lineup team"
            onKeyDown={(e) => {
              const teamIds = ['home', 'away'];
              const idx = teamIds.indexOf(activeTeam.value);
              let nextIdx = -1;
              if (e.key === 'ArrowRight') nextIdx = (idx + 1) % teamIds.length;
              else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + teamIds.length) % teamIds.length;
              else if (e.key === 'Home') nextIdx = 0;
              else if (e.key === 'End') nextIdx = teamIds.length - 1;
              if (nextIdx === -1) return;
              e.preventDefault();
              activeTeam.value = teamIds[nextIdx];
              e.currentTarget.querySelectorAll('[role="tab"]')[nextIdx]?.focus();
            }}
          >
            {['home', 'away'].map((t) => (
              <button
                key={t}
                id={`${id}-tab-${t}`}
                type="button"
                role="tab"
                aria-selected={activeTeam.value === t}
                aria-controls={`${id}-panel-${t}`}
                tabIndex={activeTeam.value === t ? 0 : -1}
                class="plt-team-tab"
                style={{ '--team': nso.teams[t].color_hex }}
                onClick={() => (activeTeam.value = t)}
              >
                <span>{nso.teams[t].name}</span>
                <span class="badge">{countOf(t)}/5</span>
              </button>
            ))}
          </div>

          <div class="dual-plt-panels">
            {['home', 'away'].map((t) => (
              <TeamLineupPanel
                key={t}
                s={s}
                nso={nso}
                team={t}
                teamPick={picks.value[t] ?? {}}
                savedLineup={savedFor(t)}
                canCopyPrev={canCopyPrevFor(t)}
                mode={modes.value[t] ?? 'jammer'}
                onSetMode={(pos) => setTeamMode(t, pos)}
                onTapSkater={(skId) => tapSkater(t, skId)}
                onCopyPrev={() => copyPrevTeam(t)}
                onSubmit={(j, p, b) => submitTeam(t, j, p, b)}
                onOpenInjury={openInjury}
                canRecordInjury={canRecordInjury}
                panelId={`${id}-panel-${t}`}
                tabId={tabs.visible ? `${id}-tab-${t}` : undefined}
                dual
              />
            ))}
          </div>
        </div>
      )}

      <dialog ref={bindDialogLightDismiss(injuryDialog)} aria-label="record skater injury" closedby="any">
        <form class="stack" onSubmit={recordInjury}>
          <h2>{sitOut > 0 ? `Record Injury (${sitOut}-Jam Sit-Out)` : 'Record Injury'}</h2>
          <p class="muted">
            {injuryDescription(nso.teams[injuryTeam.value]?.name ?? injuryTeam.value, sitOut)}
          </p>
          <label class="stack">
            <span>Injured skater</span>
            <select name="skater_id">
              {injuryRoster.map((sk) => (
                <option key={sk.id} value={sk.id}>#{sk.number} {sk.name}</option>
              ))}
            </select>
          </label>
          <div class="row">
            <button type="button" onClick={() => injuryDialog.current?.close()}>Cancel</button>
            <button class="danger" type="submit">Record injury</button>
          </div>
        </form>
      </dialog>
    </section>
  );
}
