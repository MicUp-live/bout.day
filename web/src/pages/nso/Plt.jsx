import { useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { onDialogLightDismiss } from '../../components/dialogLightDismiss.js';
import { pinnedTeam } from './roles.js';

export function lineupTarget(s) {
  if (s.phase === 'scheduled') return { period: 1, jam: 1 };
  if (s.phase === 'jam') return { period: s.period, jam: s.jam };
  if (s.phase === 'between_periods') return { period: s.period + 1, jam: 1 };
  return { period: s.period, jam: s.jam + 1 };
}

const SLIDE_THRESHOLD_PX = 28;
const HOLD_MS = 180;
const roleChoices = [
  ['jammer', 'Jammer'],
  ['blocker', 'Blocker'],
  ['pivot', 'Pivot'],
];

// Plt records jam lineups (for one team on plt1/plt2 or both teams on plt) via tap-to-open or press-slide-release
// [Blocker | Pivot | Jammer] picker, plus jam-stopping skater injuries (3-jam sit-out).
export function Plt({ ctx, role }) {
  const lockedTeam = pinnedTeam[role] ?? null;
  const activeTeam = useSignal(lockedTeam ?? 'home');
  const picks = useSignal({ home: {}, away: {} });
  const openSkater = useSignal(null); // { id, align: 'left' | 'center' | 'right' }
  const slideChoice = useSignal(null); // highlighted choice during press-hold-slide
  const holdTimer = useRef(null);
  const gesture = useRef({ id: null, startX: 0, held: false, moved: false });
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

  const setRole = (skaterId, pos) => {
    const cur = { ...(picks.value[team] ?? {}) };
    if (!pos) {
      delete cur[skaterId];
    } else {
      if (pos !== 'blocker') {
        for (const k of Object.keys(cur)) if (cur[k] === pos) delete cur[k];
      }
      cur[skaterId] = pos;
    }
    picks.value = { ...picks.value, [team]: cur };
    openSkater.value = null;
    slideChoice.value = null;
  };

  const computeAlign = (el) => {
    const r = el?.getBoundingClientRect?.();
    if (!r) return 'center';
    if (r.left < 110) return 'left';
    if (window.innerWidth - r.right < 110) return 'right';
    return 'center';
  };

  const onSkaterDown = (skaterId, e) => {
    if (ineligible.has(skaterId)) return;
    clearTimeout(holdTimer.current);
    const align = computeAlign(e.currentTarget);
    gesture.current = { id: skaterId, align, startX: e.clientX, held: false, moved: false };
    holdTimer.current = setTimeout(() => {
      if (gesture.current.id !== skaterId) return;
      gesture.current.held = true;
      openSkater.value = { id: skaterId, align };
      slideChoice.value = 'blocker';
    }, HOLD_MS);
  };

  const onSkaterMove = (skaterId, e) => {
    const g = gesture.current;
    if (g.id !== skaterId) return;
    const dx = e.clientX - g.startX;
    if (Math.abs(dx) > 10) {
      g.moved = true;
      if (!g.held) {
        clearTimeout(holdTimer.current);
        g.held = true;
        openSkater.value = { id: skaterId, align: g.align };
      }
    }
    if (g.held) {
      const hit = document.elementFromPoint(e.clientX, e.clientY)?.closest?.('.plt-pos-btn');
      if (hit?.dataset?.pos) {
        slideChoice.value = hit.dataset.pos;
      } else if (dx < -SLIDE_THRESHOLD_PX) {
        slideChoice.value = 'jammer';
      } else if (dx > SLIDE_THRESHOLD_PX) {
        slideChoice.value = 'pivot';
      } else {
        slideChoice.value = 'blocker';
      }
    }
  };

  const onSkaterUp = (skaterId) => {
    clearTimeout(holdTimer.current);
    const g = gesture.current;
    gesture.current = { id: null, align: 'center', startX: 0, held: false, moved: false };
    if (g.id !== skaterId) return;
    if (g.held && slideChoice.value) {
      setRole(skaterId, slideChoice.value);
      return;
    }
    // Quick tap toggles the 3-way picker open/closed directly over this skater.
    openSkater.value = openSkater.value?.id === skaterId ? null : { id: skaterId, align: g.align };
    slideChoice.value = null;
  };

  const onSkaterCancel = () => {
    clearTimeout(holdTimer.current);
    gesture.current = { id: null, startX: 0, held: false, moved: false };
    slideChoice.value = null;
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
    openSkater.value = null;
  };

  const recordInjury = (e) => {
    e.preventDefault();
    const skaterId = new FormData(e.currentTarget).get('skater_id');
    if (skaterId) {
      ctx.send({ type: 'record_skater_injury', team, period: s.period, jam: s.jam, skater_id: skaterId, value: true });
    }
    injuryDialog.current?.close();
  };

  const onTeamTabKeyDown = (e) => {
    const teams = ['home', 'away'];
    const idx = teams.indexOf(team);
    let nextIdx = -1;
    if (e.key === 'ArrowRight') nextIdx = (idx + 1) % teams.length;
    else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + teams.length) % teams.length;
    else if (e.key === 'Home') nextIdx = 0;
    else if (e.key === 'End') nextIdx = teams.length - 1;
    if (nextIdx < 0) return;
    e.preventDefault();
    activeTeam.value = teams[nextIdx];
    openSkater.value = null;
    e.currentTarget.querySelectorAll('[role="tab"]')[nextIdx]?.focus();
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
        <div class="plt-team-tabs" role="tablist" aria-label="lineup team" onKeyDown={onTeamTabKeyDown}>
          {['home', 'away'].map((t) => (
            <button
              key={t}
              type="button"
              role="tab"
              aria-selected={team === t}
              tabIndex={team === t ? 0 : -1}
              class="plt-team-tab"
              style={{ '--team': nso.teams[t].color_hex }}
              onClick={() => {
                activeTeam.value = t;
                openSkater.value = null;
              }}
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

      <div class="row plt-summary" role="status">
        <span class="badge">Jammer: {jammerId ? `#${numOf(jammerId)}` : '—'}</span>
        <span class="badge">Pivot: {pivotId ? `#${numOf(pivotId)}` : '—'}</span>
        <span class="badge">Blockers ({blockerIds.length}): {blockerIds.length ? blockerIds.map((id) => `#${numOf(id)}`).join(', ') : '—'}</span>
      </div>

      <p class="muted plt-hint">Tap a skater (or press &amp; release for Blocker, slide left for Jammer, right for Pivot).</p>

      <div class="nso-grid skaters plt-grid">
        {roster.map((sk) => {
          const assigned = teamPick[sk.id];
          const isOpen = openSkater.value?.id === sk.id;
          const align = isOpen ? openSkater.value.align : 'center';
          return (
            <div key={sk.id} class={`plt-tile ${isOpen ? 'is-open' : ''}`}>
              {isOpen && (
                <div class="plt-popover" data-align={align} role="group" aria-label={`position for #${sk.number}`}>
                  {roleChoices.map(([pos, label]) => (
                    <button
                      key={pos}
                      type="button"
                      class="btn-compact plt-pos-btn"
                      data-pos={pos}
                      data-active={slideChoice.value === pos || (!slideChoice.value && assigned === pos)}
                      onClick={(e) => {
                        e.stopPropagation();
                        setRole(sk.id, pos);
                      }}
                    >
                      {label}
                    </button>
                  ))}
                  {assigned && (
                    <button
                      type="button"
                      class="btn-compact danger plt-pos-btn"
                      onClick={(e) => {
                        e.stopPropagation();
                        setRole(sk.id, null);
                      }}
                    >
                      Clear
                    </button>
                  )}
                </div>
              )}
              <button
                type="button"
                class="plt-skater-btn"
                disabled={ineligible.has(sk.id)}
                aria-pressed={!!assigned}
                aria-expanded={isOpen}
                onPointerDown={(e) => onSkaterDown(sk.id, e)}
                onPointerMove={(e) => onSkaterMove(sk.id, e)}
                onPointerUp={() => onSkaterUp(sk.id)}
                onPointerCancel={onSkaterCancel}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    openSkater.value = isOpen ? null : { id: sk.id, align: computeAlign(e.currentTarget) };
                  }
                }}
              >
                <strong>{sk.number}</strong>{' '}
                <small>{assigned ?? sk.name}</small>
              </button>
            </div>
          );
        })}
      </div>

      <button class="primary tap-lg" type="button" disabled={!jammerId} onClick={submit}>
        Save {!lockedTeam ? `${teamInfo?.name ?? team} ` : ''}lineup ({countOf(team)}/5)
      </button>

      <dialog ref={injuryDialog} closedby="any" onClick={onDialogLightDismiss} aria-label="record skater injury">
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
