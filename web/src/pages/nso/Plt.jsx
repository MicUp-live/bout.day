import { useId, useRef } from 'preact/hooks';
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

export function lineupTarget(s) {
  if (s.phase === 'scheduled') return { period: 1, jam: 1 };
  if (s.phase === 'jam') return { period: s.period, jam: s.jam };
  if (s.phase === 'between_periods') return { period: s.period + 1, jam: 1 };
  return { period: s.period, jam: s.jam + 1 };
}

const modeChoices = [
  ['jammer', 'Jammer'],
  ['pivot', 'Pivot'],
  ['blocker', 'Blocker'],
];

function TeamLineupPanel({
  ctx,
  s,
  nso,
  team,
  teamPick,
  mode,
  onSetMode,
  onTapSkater,
  onSubmit,
  onOpenInjury,
  canRecordInjury,
  dual,
  tabId,
  panelId,
}) {
  const teamInfo = nso.teams[team];
  const roster = teamInfo?.roster ?? [];
  const ineligible = new Set(s.teams?.[team]?.ineligible_skater_ids ?? []);
  const forfeitWarning = !!s.teams?.[team]?.forfeit_warning;
  const byRole = (r) => Object.keys(teamPick).filter((k) => teamPick[k] === r);
  const numOf = (id) => roster.find((r) => r.id === id)?.number ?? '?';
  const jammerId = byRole('jammer')[0] ?? '';
  const pivotId = byRole('pivot')[0] ?? '';
  const blockerIds = byRole('blocker');
  const count = Object.keys(teamPick).length;

  const modeMeta = (pos) => {
    if (pos === 'jammer') return jammerId ? `#${numOf(jammerId)}` : '—';
    if (pos === 'pivot') return pivotId ? `#${numOf(pivotId)}` : 'optional';
    return `${blockerIds.length}`;
  };

  return (
    <div
      id={panelId}
      role={tabId ? 'tabpanel' : undefined}
      aria-labelledby={tabId}
      class={dual ? `card plt-team-card ${team} stack` : 'stack'}
      style={dual ? { '--team': teamInfo?.color_hex } : undefined}
    >
      {dual && (
        <div class="row plt-card-head">
          <h3>{teamInfo?.name ?? team}</h3>
          <div class="row">
            <span class="badge">{count}/5</span>
            {canRecordInjury && (
              <button type="button" class="btn-compact danger" onClick={() => onOpenInjury(team)}>{injuryLabel(rulesOf(s))}</button>
            )}
          </div>
        </div>
      )}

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
          return (
            <button
              key={sk.id}
              type="button"
              class="plt-skater-btn"
              data-pos={assigned}
              disabled={ineligible.has(sk.id)}
              aria-pressed={!!assigned}
              onClick={() => onTapSkater(sk.id)}
            >
              <strong>{sk.number}</strong>{' '}
              <small>{assigned || sk.name}</small>
            </button>
          );
        })}
      </div>

      <button class="primary tap-lg" type="button" disabled={!jammerId} onClick={() => onSubmit(jammerId, pivotId, blockerIds)}>
        Save {dual ? `${teamInfo?.name ?? team} ` : ''}lineup ({count}/5)
      </button>
    </div>
  );
}

function applyLineupPick(cur, skaterId, pos) {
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
  const picks = useSignal({ home: {}, away: {} });
  const modes = useSignal({ home: 'jammer', away: 'jammer' });
  const injuryTeam = useSignal(lockedTeam ?? 'home');
  const injuryDialog = useRef(null);

  const s = ctx.store.state.value;
  const nso = ctx.nso.value;
  const id = useId();
  const tabs = useResponsiveTablist(Boolean(s && nso && !lockedTeam));
  if (!s || !nso) return null;

  const target = lineupTarget(s);
  const rules = rulesOf(s);
  const sitOut = rules.injury_sit_out_jams;
  const canRecordInjury = s.jam > 0 && s.phase !== 'scheduled' && s.phase !== 'regulation_ended';
  const countOf = (t) => Object.keys(picks.value[t] ?? {}).length;

  const setTeamMode = (t, pos) => {
    modes.value = { ...modes.value, [t]: pos };
  };

  const tapSkater = (t, skaterId) => {
    const ineligible = new Set(s.teams?.[t]?.ineligible_skater_ids ?? []);
    if (ineligible.has(skaterId)) return;
    const { next, nextMode } = applyLineupPick(picks.value[t], skaterId, modes.value[t] ?? 'jammer');
    if (nextMode) setTeamMode(t, nextMode);
    picks.value = { ...picks.value, [t]: next };
  };

  const submitTeam = (t, jammerId, pivotId, blockerIds) => {
    ctx.send({
      type: 'set_jam_lineup',
      team: t,
      ...target,
      lineup: { jammer: jammerId, pivot: pivotId, blockers: blockerIds },
    });
    picks.value = { ...picks.value, [t]: {} };
    setTeamMode(t, 'jammer');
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

  return (
    <section class="stack plt-console" aria-label="lineup">
      <div class="row" style={{ justifyContent: 'space-between' }}>
        <h2>Lineup · P{target.period} J{target.jam}</h2>
        {lockedTeam && canRecordInjury && (
          <button type="button" class="btn-compact danger" onClick={() => openInjury(lockedTeam)}>{injuryLabel(rules)}</button>
        )}
      </div>

      {lockedTeam ? (
        <TeamLineupPanel
          ctx={ctx}
          s={s}
          nso={nso}
          team={lockedTeam}
          teamPick={picks.value[lockedTeam] ?? {}}
          mode={modes.value[lockedTeam] ?? 'jammer'}
          onSetMode={(pos) => setTeamMode(lockedTeam, pos)}
          onTapSkater={(id) => tapSkater(lockedTeam, id)}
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
                ctx={ctx}
                s={s}
                nso={nso}
                team={t}
                teamPick={picks.value[t] ?? {}}
                mode={modes.value[t] ?? 'jammer'}
                onSetMode={(pos) => setTeamMode(t, pos)}
                onTapSkater={(id) => tapSkater(t, id)}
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
