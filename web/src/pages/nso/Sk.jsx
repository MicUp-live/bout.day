import { useEffect, useId, useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { pinnedTeam } from './roles.js';
import { useResponsiveTablist } from './useResponsiveTablist.js';
import { ariaShortcuts, SCORE_GROUP, useKeymap } from '../../state/keybindings.js';
import { ShortcutsButton } from '../../components/KeybindingsDialog.jsx';
import { maxTripPoints, rulesOf } from '../../state/rules.js';

function formatTripCell(t, tripNum, tripsLen, starPassTrip, immediate) {
  const before = t.before_star_pass ?? 0;
  const after = t.after_star_pass ?? 0;
  const pts = before + after;
  const isSP = starPassTrip === tripNum;
  if (tripNum === 1 && !immediate && pts === 0) {
    if (isSP) return '★';
    return tripsLen > 1 ? '✓' : '·';
  }
  if (isSP && before > 0 && after > 0) return `${before}/${after}★`;
  return isSP ? `${pts}★` : String(pts);
}

function TripTable({ s, teams, team }) {
  const wrapRef = useRef(null);
  const sides = team ? [team] : ['home', 'away'];
  const rows = sides.map((side) => {
    const jam = s.teams?.[side]?.jam;
    return { side, info: teams?.[side], jam, trips: jam?.trips ?? [] };
  });
  const maxTrips = Math.max(...rows.map((r) => r.trips.length), 1);
  const rowKeys = rows.map((r) => `${r.trips.length}:${r.jam?.points ?? 0}`).join('|');
  const scrollKey = `${s.period}:${s.jam}:${rowKeys}`;

  useEffect(() => {
    const el = wrapRef.current;
    if (el) el.scrollLeft = el.scrollWidth;
  }, [scrollKey]);

  if (!s.jam || rows.every((r) => !r.jam)) return null;
  const immediate = Boolean(s.in_overtime || s.in_sudden_scoring);

  return (
    <section ref={wrapRef} aria-label="Jam scoring trips" class="trip-table-wrap">
      <table class="trip-table">
        <thead>
          <tr>
            <th scope="col" class="trip-team-col">Team</th>
            {Array.from({ length: maxTrips }, (_, i) => (
              <th key={i} scope="col">{i === 0 && !immediate ? 'Init' : `T${i + 1}`}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map(({ side, info, jam, trips }) => (
            <tr key={side} style={{ '--team': info?.color_hex }}>
              <th scope="row" class="trip-team-col">{info?.name ?? side}</th>
              {Array.from({ length: maxTrips }, (_, i) => {
                const tripNum = i + 1;
                const active = i === trips.length - 1;
                const hasTrip = i < trips.length;
                const isSP = (jam?.star_pass_trip ?? 0) === tripNum;
                let cellClass = 'trip-cell is-empty';
                if (active) cellClass = 'trip-cell is-active';
                else if (hasTrip) cellClass = 'trip-cell';
                return (
                  <td
                    key={i}
                    class={cellClass}
                    data-star-pass={isSP ? 'true' : undefined}
                  >
                    {hasTrip ? formatTripCell(trips[i], tripNum, trips.length, jam?.star_pass_trip ?? 0, immediate) : '—'}
                  </td>
                );
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  );
}

// tripControls is shared by the buttons and the keyboard so a shortcut always does exactly what its button does.
function tripControls(ctx, s, team) {
  const jam = s.teams?.[team]?.jam;
  const trips = jam?.trips ?? [];
  const trip = Math.max(1, trips.length);
  const afterStar = jam?.star_pass_trip > 0 && trip >= jam.star_pass_trip;
  const current = trips[trip - 1] ?? { before_star_pass: 0, after_star_pass: 0 };
  const tripPts = (current.before_star_pass ?? 0) + (current.after_star_pass ?? 0);
  const segmentPts = (afterStar ? current.after_star_pass : current.before_star_pass) ?? 0;
  const send = (type, extra = {}) => ctx.send({ type, team, period: s.period, jam: s.jam, ...extra });
  const setPoints = (n) =>
    send('set_trip_score', {
      trip,
      points: afterStar
        ? { before_star_pass: current.before_star_pass, after_star_pass: n }
        : { before_star_pass: n, after_star_pass: current.after_star_pass },
    });
  return { jam, trip, afterStar, tripPts, segmentPts, send, setPoints };
}

function teamKeyHandlers(ctx, team) {
  const act = (fn) => () => {
    const s = ctx.store.state.value;
    const c = s && tripControls(ctx, s, team);
    if (!c?.jam || s.jam === 0) return false;
    return fn({ ...c, cap: maxTripPoints(rulesOf(s)) });
  };
  return {
    [`sk.${team}_lead`]: act(({ jam, send }) => send('set_lead', { value: !jam.lead })),
    [`sk.${team}_lost`]: act(({ jam, send }) => send('set_lost', { value: !jam.lost })),
    [`sk.${team}_calloff`]: act(({ jam, send }) => send('set_calloff', { value: !jam.calloff })),
    [`sk.${team}_star_pass`]: act(({ jam, trip, send }) => (jam.star_pass_trip > 0 ? send('clear_star_pass') : send('record_star_pass', { trip }))),
    [`sk.${team}_plus_1`]: act(({ segmentPts, setPoints, cap }) => setPoints(Math.min(cap, segmentPts + 1))),
    [`sk.${team}_minus_1`]: act(({ segmentPts, setPoints }) => setPoints(Math.max(0, segmentPts - 1))),
    [`sk.${team}_trip_4`]: act(({ setPoints, cap }) => setPoints(cap)),
    [`sk.${team}_next_trip`]: act(({ trip, send }) => send('advance_trip', { trip })),
  };
}

function TeamScorer({ ctx, s, team, info, compact, tabId, panelId }) {
  const jam = s.teams?.[team]?.jam;
  if (!jam || s.jam === 0) {
    return (
      <div
        id={panelId}
        role={tabId ? 'tabpanel' : undefined}
        aria-labelledby={tabId}
        tabIndex={tabId ? 0 : undefined}
        class={`card scorer-card ${team}`}
        style={{ '--team': info?.color_hex }}
      >
        <div class="scorer-head row">
          <h2>{info?.name ?? team}</h2>
          <span class="muted">Waiting for the first jam.</span>
        </div>
      </div>
    );
  }
  const { trip, afterStar, tripPts, send, setPoints } = tripControls(ctx, s, team);
  const toggle = (type, value) => send(type, { value: !value });
  const cap = maxTripPoints(rulesOf(s));

  return (
    <div
      id={panelId}
      role={tabId ? 'tabpanel' : undefined}
      aria-labelledby={tabId}
      class={compact ? `card scorer-card ${team}` : 'stack'}
      style={compact ? { '--team': info?.color_hex } : undefined}
    >
      {compact ? (
        <div class="scorer-head row">
          <h2>{info?.name ?? team}</h2>
          <span class="badge">Trip {trip}{afterStar ? ' ★' : ''}: {tripPts} pts</span>
          <span class="badge jam-pts" aria-label={`${jam.points} points this jam`}>+{jam.points} pts</span>
        </div>
      ) : (
        <h2>Trip {trip}{afterStar ? ' (after star pass)' : ''}: {tripPts} pts</h2>
      )}
      <div class="nso-grid scorer-flags">
        <button type="button" aria-pressed={jam.lead} aria-keyshortcuts={ariaShortcuts(`sk.${team}_lead`)} onClick={() => toggle('set_lead', jam.lead)}>Lead</button>
        <button type="button" aria-pressed={jam.lost} aria-keyshortcuts={ariaShortcuts(`sk.${team}_lost`)} onClick={() => toggle('set_lost', jam.lost)}>Lost</button>
        <button type="button" aria-pressed={jam.calloff} aria-keyshortcuts={ariaShortcuts(`sk.${team}_calloff`)} onClick={() => toggle('set_calloff', jam.calloff)}>Call off</button>
        <button type="button" aria-pressed={jam.injury} onClick={() => toggle('set_scoresheet_injury', jam.injury)}>Injury</button>
      </div>
      <div class="nso-grid points" style={{ '--trip-cols': cap + 1 }}>
        {Array.from({ length: cap + 1 }, (_, n) => (
          <button key={n} type="button" aria-pressed={tripPts === n} aria-keyshortcuts={n === cap ? ariaShortcuts(`sk.${team}_trip_4`) : undefined}
            onClick={() => setPoints(n)}>{n}</button>
        ))}
      </div>
      <div class="nso-grid scorer-actions">
        <button class="primary" type="button" aria-keyshortcuts={ariaShortcuts(`sk.${team}_next_trip`)}
          onClick={() => send('advance_trip', { trip })}>Next trip</button>
        <button class="btn-remove-trip" type="button" onClick={() => send('remove_scoring_trip', { trip })}>Remove trip</button>
        {jam.star_pass_trip > 0
          ? <button type="button" aria-keyshortcuts={ariaShortcuts(`sk.${team}_star_pass`)} onClick={() => send('clear_star_pass')}>Clear star pass</button>
          : <button type="button" aria-keyshortcuts={ariaShortcuts(`sk.${team}_star_pass`)} onClick={() => send('record_star_pass', { trip })}>Star pass</button>}
      </div>
      {!compact && <p class="muted">Jam total {jam.points}</p>}
    </div>
  );
}

// Sk handles either a single-team scoresheet (sk1/sk2) or a dual-team quick-score console (sk) for solo scorekeepers.
export function Sk({ ctx, role, readOnly = false, embedded = false }) {
  const activeTeam = useSignal('home');
  const s = ctx.store.state.value;
  const team = pinnedTeam[role];
  const id = useId();
  const tabs = useResponsiveTablist(Boolean(s && !team));
  useKeymap(team ? teamKeyHandlers(ctx, team) : { ...teamKeyHandlers(ctx, 'home'), ...teamKeyHandlers(ctx, 'away') }, { enabled: !readOnly });
  if (!s) return null;
  const shortcuts = !embedded && <div key="shortcuts" class="row sk-shortcuts"><ShortcutsButton groups={[SCORE_GROUP]} /></div>;
  const teams = ctx.nso.value?.teams;
  if (team) {
    const jam = s.teams?.[team]?.jam;
    if (!jam || s.jam === 0) {
      return (
        <section class="stack" aria-label="scoring">
          <p class="muted">Waiting for the first jam.</p>
          {shortcuts}
        </section>
      );
    }
    return (
      <section class="stack" aria-label="scoring">
        <TripTable s={s} teams={teams} team={team} />
        <TeamScorer ctx={ctx} s={s} team={team} info={teams?.[team]} compact={false} />
        {shortcuts}
      </section>
    );
  }
  const sideOrder = ['home', 'away'];
  const onTabKeyDown = (e) => {
    const idx = sideOrder.indexOf(activeTeam.value);
    let nextIdx = -1;
    if (e.key === 'ArrowRight') nextIdx = (idx + 1) % sideOrder.length;
    else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + sideOrder.length) % sideOrder.length;
    else if (e.key === 'Home') nextIdx = 0;
    else if (e.key === 'End') nextIdx = sideOrder.length - 1;
    if (nextIdx < 0) return;
    e.preventDefault();
    activeTeam.value = sideOrder[nextIdx];
    e.currentTarget.querySelectorAll('[role="tab"]')[nextIdx]?.focus();
  };
  return (
    <div class="stack">
      <TripTable s={s} teams={teams} />
      <section class="dual-scorer" aria-label="scoring" data-active-team={activeTeam.value}>
      <div ref={tabs.ref} class="sk-team-tabs" role="tablist" tabIndex={-1} aria-label="scorekeeper team" onKeyDown={onTabKeyDown}>
        {sideOrder.map((t) => (
          <button
            key={t}
            id={`${id}-tab-${t}`}
            type="button"
            role="tab"
            class="sk-team-tab"
            style={{ '--team': teams?.[t]?.color_hex }}
            aria-selected={activeTeam.value === t}
            aria-controls={`${id}-panel-${t}`}
            tabIndex={activeTeam.value === t ? 0 : -1}
            onClick={() => {
              activeTeam.value = t;
            }}
          >
            <span>{teams?.[t]?.name ?? t}</span>
            <span class="badge">{s.score?.[t] ?? 0}</span>
          </button>
        ))}
      </div>
      {sideOrder.map((t) => (
        <TeamScorer key={t} ctx={ctx} s={s} team={t} info={teams?.[t]} compact
          panelId={`${id}-panel-${t}`} tabId={tabs.visible ? `${id}-tab-${t}` : undefined} />
      ))}
      </section>
      {shortcuts}
    </div>
  );
}
