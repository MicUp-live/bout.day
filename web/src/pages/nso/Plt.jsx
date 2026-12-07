import { useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { pinnedTeam } from './roles.js';
import { onDialogLightDismiss } from '../../components/dialogLightDismiss.js';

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

// Plt records jam lineups (one team on plt1/plt2 or both teams on plt) via a 1-tap position brush that
// auto-advances Jammer -> Pivot -> Blocker per team, plus jam-stopping Injury (Sit 3).
export function Plt({ ctx, role }) {
  const lockedTeam = pinnedTeam[role] ?? null;
  const activeTeam = useSignal(lockedTeam ?? 'home');
  const picks = useSignal({ home: {}, away: {} });
  const mode = useSignal('jammer');
  const injuryDialog = useRef(null);

  const s = ctx.store.state.value;
  const nso = ctx.nso.value;
  if (!s || !nso) return null;

  const team = lockedTeam ?? activeTeam.value;
  const teamInfo = nso.teams[team];
  const roster = teamInfo?.roster ?? [];
  const ineligible = new Set(s.teams?.[team]?.ineligible_skater_ids ?? []);
  const forfeitWarning = !!s.teams?.[team]?.forfeit_warning;
  const target = lineupTarget(s);
  const canRecordInjury = s.jam > 0 && s.phase !== 'scheduled' && s.phase !== 'regulation_ended';

  const teamPick = picks.value[team] ?? {};
  const countOf = (t) => Object.keys(picks.value[t] ?? {}).length;
  const nextModeFor = (pick) => {
    const vals = Object.values(pick ?? {});
    if (!vals.includes('jammer')) return 'jammer';
    if (!vals.includes('pivot')) return 'pivot';
    return 'blocker';
  };

  const switchTeam = (next) => {
    activeTeam.value = next;
    mode.value = nextModeFor(picks.value[next]);
  };

  const tapSkater = (skaterId) => {
    if (ineligible.has(skaterId)) return;
    const cur = { ...(picks.value[team] ?? {}) };
    const pos = mode.value;
    if (cur[skaterId] === pos) {
      delete cur[skaterId];
    } else {
      if (pos !== 'blocker') {
        for (const k of Object.keys(cur)) if (cur[k] === pos) delete cur[k];
      }
      cur[skaterId] = pos;
      if (pos === 'jammer') {
        mode.value = Object.values(cur).includes('pivot') ? 'blocker' : 'pivot';
      } else if (pos === 'pivot') {
        mode.value = 'blocker';
      }
    }
    picks.value = { ...picks.value, [team]: cur };
  };

  const byRole = (r) => Object.keys(teamPick).filter((k) => teamPick[k] === r);
  const numOf = (id) => roster.find((r) => r.id === id)?.number ?? '?';
  const jammerId = byRole('jammer')[0] ?? '';
  const pivotId = byRole('pivot')[0] ?? '';
  const blockerIds = byRole('blocker');

  const submit = () => {
    ctx.send({
      type: 'set_jam_lineup',
      team,
      ...target,
      lineup: { jammer: jammerId, pivot: pivotId, blockers: blockerIds },
    });
    picks.value = { ...picks.value, [team]: {} };
    mode.value = 'jammer';
  };

  const recordInjury = (e) => {
    e.preventDefault();
    const skaterId = new FormData(e.currentTarget).get('skater_id');
    if (skaterId) {
      ctx.send({ type: 'record_skater_injury', team, period: s.period, jam: s.jam, skater_id: skaterId, value: true });
    }
    injuryDialog.current?.close();
  };

  const modeMeta = (pos) => {
    if (pos === 'jammer') return jammerId ? `#${numOf(jammerId)}` : '—';
    if (pos === 'pivot') return pivotId ? `#${numOf(pivotId)}` : 'optional';
    return `${blockerIds.length}`;
  };

  return (
    <section class="stack plt-console" aria-label="lineup">
      <div class="row" style={{ justifyContent: 'space-between' }}>
        <h2>Lineup · P{target.period} J{target.jam}</h2>
        {canRecordInjury && (
          <button type="button" class="btn-compact danger" onClick={() => injuryDialog.current?.showModal()}>Injury (Sit 3)</button>
        )}
      </div>

      {!lockedTeam && (
        <div
          class="plt-team-tabs"
          role="tablist"
          aria-label="lineup team"
          onKeyDown={(e) => {
            const teamIds = ['home', 'away'];
            const idx = teamIds.indexOf(team);
            let nextIdx = -1;
            if (e.key === 'ArrowRight') nextIdx = (idx + 1) % teamIds.length;
            else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + teamIds.length) % teamIds.length;
            else if (e.key === 'Home') nextIdx = 0;
            else if (e.key === 'End') nextIdx = teamIds.length - 1;
            if (nextIdx === -1) return;
            e.preventDefault();
            switchTeam(teamIds[nextIdx]);
            e.currentTarget.querySelectorAll('[role="tab"]')[nextIdx]?.focus();
          }}
        >
          {['home', 'away'].map((t) => (
            <button
              key={t}
              type="button"
              role="tab"
              aria-selected={team === t}
              tabIndex={team === t ? 0 : -1}
              class="plt-team-tab"
              style={{ '--team': nso.teams[t].color_hex }}
              onClick={() => switchTeam(t)}
            >
              <span>{nso.teams[t].name}</span>
              <span class="badge">{countOf(t)}/5</span>
            </button>
          ))}
        </div>
      )}

      {forfeitWarning && (
        <p class="error" role="alert">Forfeit warning: fewer than 6 eligible skaters remaining.</p>
      )}

      <div class="plt-modes" role="radiogroup" aria-label="lineup position">
        {modeChoices.map(([pos, label]) => (
          <button
            key={pos}
            type="button"
            role="radio"
            aria-checked={mode.value === pos}
            class="plt-mode-btn"
            data-pos={pos}
            onClick={() => (mode.value = pos)}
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
              onClick={() => tapSkater(sk.id)}
            >
              <strong>{sk.number}</strong>{' '}
              <small>{assigned || sk.name}</small>
            </button>
          );
        })}
      </div>

      <button class="primary tap-lg" type="button" disabled={!jammerId} onClick={submit}>
        Save {!lockedTeam ? `${teamInfo?.name ?? team} ` : ''}lineup ({countOf(team)}/5)
      </button>

      <dialog ref={injuryDialog} aria-label="record skater injury" closedby="any" onClick={onDialogLightDismiss}>
        <form class="stack" onSubmit={recordInjury}>
          <h2>Record Injury (3-Jam Sit-Out)</h2>
          <p class="muted">Marks the skater ineligible for the next 3 jams (and stops the jam if currently running).</p>
          <label class="stack">Injured skater
            <select name="skater_id">
              {roster.map((sk) => (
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
