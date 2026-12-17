import { useEffect, useId, useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { pinnedTeam } from './roles.js';
import { useResponsiveTablist } from './useResponsiveTablist.js';
import { ariaShortcuts, SCORE_GROUP, useKeymap } from '../../state/keybindings.js';
import { ShortcutsButton } from '../../components/KeybindingsDialog.jsx';
import { bindDialogLightDismiss } from '../../components/dialogLightDismiss.js';
import { ConfirmAction } from './ConfirmAction.jsx';
import { copyReversed } from '../../state/compat.js';
import { maxTripPoints, rulesOf } from '../../state/rules.js';

function tripHeaderLabel(tripNum, immediate) {
  return tripNum === 1 && !immediate ? 'Init' : `T${tripNum}`;
}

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

function TripTable({ s, teams, team, onCorrectTrip }) {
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
              <th key={i} scope="col">{tripHeaderLabel(i + 1, immediate)}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map(({ side, info, jam, trips }) => (
            <tr key={side} style={{ '--team': info?.color_hex }}>
              <th scope="row" class="trip-team-col">{info?.name ?? side}</th>
              {Array.from({ length: maxTrips }, (_, i) => {
                const tripNum = i + 1;
                const firstTrip = jam?.first_trip || 1;
                const active = i === trips.length - 1;
                const hasTrip = i < trips.length && tripNum >= firstTrip;
                const isSP = (jam?.star_pass_trip ?? 0) === tripNum;
                const editable = Boolean(onCorrectTrip && hasTrip && !active);
                let cellClass = 'trip-cell is-empty';
                if (active) cellClass = 'trip-cell is-active';
                else if (editable) cellClass = 'trip-cell is-editable';
                else if (hasTrip) cellClass = 'trip-cell';
                const text = hasTrip ? formatTripCell(trips[i], tripNum, trips.length, jam?.star_pass_trip ?? 0, immediate) : '—';
                return (
                  <td
                    key={i}
                    class={cellClass}
                    data-star-pass={isSP ? 'true' : undefined}
                  >
                    {editable ? (
                      <button
                        type="button"
                        class="trip-cell-btn"
                        aria-label={`Correct ${info?.name ?? side} ${tripHeaderLabel(tripNum, immediate)}`}
                        onClick={() => onCorrectTrip(side, tripNum)}
                      >
                        {text}
                      </button>
                    ) : (
                      text
                    )}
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
    [`sk.${team}_plus_1`]: act(({ segmentPts, setPoints }) => setPoints(segmentPts + 1)),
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
  const { trip, afterStar, tripPts, segmentPts, send, setPoints } = tripControls(ctx, s, team);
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
      <ExtraPoints points={segmentPts} onSelect={setPoints} />
      <TripWarning total={tripPts} cap={rulesOf(s).max_points_per_trip} />
      <div class="nso-grid scorer-actions">
        <button class="primary" type="button" aria-keyshortcuts={ariaShortcuts(`sk.${team}_next_trip`)}
          onClick={() => send('advance_trip', { trip })}>Next trip</button>
        <ConfirmAction key={`${s.period}:${s.jam}:${trip}:${tripPts}`} className="btn-remove-trip" label="Remove trip"
          question={`Remove ${info?.name ?? team} trip ${trip} (${tripPts} pts) from P${s.period} J${s.jam}?`}
          onConfirm={() => send('remove_scoring_trip', { trip })} />
        {jam.star_pass_trip > 0
          ? <button type="button" aria-keyshortcuts={ariaShortcuts(`sk.${team}_star_pass`)} onClick={() => send('clear_star_pass')}>Clear star pass</button>
          : <button type="button" aria-keyshortcuts={ariaShortcuts(`sk.${team}_star_pass`)} onClick={() => send('record_star_pass', { trip })}>Star pass</button>}
      </div>
      {!compact && <p class="muted">Jam total {jam.points}</p>}
    </div>
  );
}

function buildJamHistory(s, nso) {
  const list = (nso?.jam_scores ?? []).map((j) => ({ ...j }));
  if (s.jam > 0 && (s.teams?.home?.jam || s.teams?.away?.jam)) {
    const live = {
      period: s.period,
      jam: s.jam,
      immediate_scoring: Boolean(s.in_overtime || s.in_sudden_scoring),
      home: s.teams?.home?.jam ?? { trips: [], points: 0 },
      away: s.teams?.away?.jam ?? { trips: [], points: 0 },
    };
    const idx = list.findIndex((j) => j.period === s.period && j.jam === s.jam);
    if (idx >= 0) list[idx] = live;
    else list.push(live);
  }
  return copyReversed(list);
}

function defaultCorrectionTarget(jams, team) {
  const [current, previous] = jams;
  const score = current[team];
  const last = score?.trips?.length ?? 0;
  const first = score?.first_trip || 1;
  if (last > first) {
    return { period: current.period, jam: current.jam, team, trip: last - 1 };
  }
  const target = previous ?? current;
  return { period: target.period, jam: target.jam, team, trip: target[team]?.trips?.length };
}

function ExtraPoints({ points, onSelect }) {
  return <div class="row">
    <label>Enter points <input type="number" min="0" inputMode="numeric" value={points} style={{ width: '6em' }}
      onChange={({ currentTarget: input }) => {
        if (input.checkValidity() && Number.isSafeInteger(input.valueAsNumber)) onSelect(input.valueAsNumber);
        else input.value = String(points);
      }} /></label>
    <button type="button" class="btn-compact" onClick={() => onSelect(points + 1)}>+1 point</button>
  </div>;
}

function TripWarning({ total, cap }) {
  return cap > 0 && total > cap && <output class="eligibility-warning">{total} points exceeds the usual {cap}. Check with officials.</output>;
}

function CorrectionPoints({ label, points, cap, onSelect }) {
  return (
    <div class="stack" role="group" aria-label={label}>
      <span>{label}</span>
      <ExtraPoints points={points} onSelect={onSelect} />
      <div class="nso-grid points" style={{ '--trip-cols': cap + 1 }}>
        {Array.from({ length: cap + 1 }, (_, n) => (
          <button key={n} type="button" aria-pressed={points === n} onClick={() => onSelect(n)}>{n}</button>
        ))}
      </div>
    </div>
  );
}

function TripCorrectionDialog({ id, dialogRef, ctx, s, jams, teams, pinnedSide, draft }) {
  const d = draft.value;
  const selected = jams.find((j) => j.period === d?.period && j.jam === d?.jam);
  const side = pinnedSide ?? d?.team;
  const teamJam = selected?.[side];
  const trips = teamJam?.trips ?? [];
  const first = teamJam?.first_trip || 1;
  const trip = d?.trip ?? trips.length;
  const saved = trip >= first ? trips[trip - 1] : undefined;
  const points = d?.points ?? saved;
  const starPass = teamJam?.star_pass_trip ?? 0;
  const beforePass = !starPass || trip <= starPass;
  const afterPass = starPass > 0 && trip >= starPass;
  const cap = maxTripPoints(rulesOf(s));
  const updatePoints = (field, n) => {
    draft.value = { ...d, trip, points: { ...points, [field]: n } };
  };
  const submit = (e) => {
    e.preventDefault();
    if (!saved || !d.points) return;
    void ctx.send({
      type: 'correct_trip_score', team: side, period: d.period, jam: d.jam, trip, points,
    }).then(() => ctx.refresh());
    dialogRef.current?.close();
  };

  return (
    <dialog ref={bindDialogLightDismiss(dialogRef)} class="sk-correct-dialog" aria-labelledby={`${id}-correct-title`} closedby="any">
      <form class="stack" onSubmit={submit}>
        <h2 id={`${id}-correct-title`}>Correct trip score</h2>
        <div class="stack">
          <label for={`${id}-correct-jam`}>Jam</label>
          <select id={`${id}-correct-jam`} value={selected ? `${selected.period}:${selected.jam}` : ''} onChange={(e) => {
            const [period, jam] = e.currentTarget.value.split(':').map(Number);
            draft.value = { period, jam, team: side };
          }}>
            <option value="" disabled>Choose a jam</option>
            {jams.map((j) => (
              <option key={`${j.period}:${j.jam}`} value={`${j.period}:${j.jam}`}>
                Period {j.period} · Jam {j.jam}{j.period === s.period && j.jam === s.jam ? ' (current)' : ''}
              </option>
            ))}
          </select>
        </div>
        {!pinnedSide && (
          <div class="stack">
            <label for={`${id}-correct-team`}>Team</label>
            <select id={`${id}-correct-team`} value={side ?? ''} onChange={(e) => {
              draft.value = { period: d.period, jam: d.jam, team: e.currentTarget.value };
            }}>
              {['home', 'away'].map((t) => <option key={t} value={t}>{teams?.[t]?.name ?? t}</option>)}
            </select>
          </div>
        )}
        {trips.length >= first ? (
          <div class="stack">
            <label for={`${id}-correct-trip`}>Trip</label>
            <select id={`${id}-correct-trip`} value={saved ? String(trip) : ''} onChange={(e) => {
              draft.value = { period: d.period, jam: d.jam, team: side, trip: Number(e.currentTarget.value) };
            }}>
              <option value="" disabled>Choose a trip</option>
              {trips.slice(first - 1).map((score, i) => {
                const n = first + i;
                return (
                  <option key={n} value={n}>
                    {tripHeaderLabel(n, selected.immediate_scoring)} · {formatTripCell(score, n, trips.length, starPass, selected.immediate_scoring)}
                  </option>
                );
              })}
            </select>
          </div>
        ) : (
          selected && <p class="muted">No recorded trips for this jam.</p>
        )}
        {saved && beforePass && (
          <CorrectionPoints label={afterPass ? 'Before star pass' : 'Trip points'} points={points.before_star_pass} cap={cap}
            onSelect={(n) => updatePoints('before_star_pass', n)} />
        )}
        {saved && afterPass && (
          <CorrectionPoints label="After star pass" points={points.after_star_pass} cap={cap}
            onSelect={(n) => updatePoints('after_star_pass', n)} />
        )}
        {points && <TripWarning total={points.before_star_pass + points.after_star_pass} cap={rulesOf(s).max_points_per_trip} />}
        <div class="row sk-correct-actions">
          <button type="button" class="btn-compact" onClick={() => dialogRef.current?.close()}>Cancel</button>
          <button type="submit" class="primary btn-compact" disabled={!saved || !d?.points}>Save correction</button>
        </div>
      </form>
    </dialog>
  );
}

// Sk handles either a single-team scoresheet (sk1/sk2) or a dual-team quick-score console (sk) for solo scorekeepers.
export function Sk({ ctx, role, readOnly = false, embedded = false }) {
  const activeTeam = useSignal('home');
  const correctDialog = useRef(null);
  const correctDraft = useSignal(null);
  const s = ctx.store.state.value;
  const team = pinnedTeam[role];
  const id = useId();
  const tabs = useResponsiveTablist(Boolean(s && !team));
  useKeymap(team ? teamKeyHandlers(ctx, team) : { ...teamKeyHandlers(ctx, 'home'), ...teamKeyHandlers(ctx, 'away') }, { enabled: !readOnly });
  if (!s) return null;
  const nso = ctx.nso.value;
  const teams = nso?.teams;
  const jams = readOnly ? [] : buildJamHistory(s, nso);
  const canCorrect = !readOnly && jams.length > 0;

  const openCorrect = (target) => {
    void ctx.refresh?.();
    correctDraft.value = target ?? defaultCorrectionTarget(jams, team ?? activeTeam.value);
    correctDialog.current?.showModal();
  };

  const openCurrentJamTrip = !readOnly
    ? (side, tripNum) => openCorrect({ period: s.period, jam: s.jam, team: side, trip: tripNum })
    : undefined;

  const tools = (canCorrect || !embedded) && (
    <div key="shortcuts" class="row sk-shortcuts">
      {canCorrect && (
        <button type="button" class="btn-compact" aria-haspopup="dialog" onClick={() => openCorrect()}>
          Correct trip
        </button>
      )}
      {!embedded && <ShortcutsButton groups={[SCORE_GROUP]} />}
    </div>
  );
  const dialog = canCorrect && (
    <TripCorrectionDialog
      id={id}
      dialogRef={correctDialog}
      ctx={ctx}
      s={s}
      jams={jams}
      teams={teams}
      pinnedSide={team}
      draft={correctDraft}
    />
  );

  if (team) {
    const jam = s.teams?.[team]?.jam;
    if (!jam || s.jam === 0) {
      return (
        <section class="stack" aria-label="scoring">
          <p class="muted">Waiting for the first jam.</p>
          {tools}
          {dialog}
        </section>
      );
    }
    return (
      <section class="stack" aria-label="scoring">
        <TripTable s={s} teams={teams} team={team} onCorrectTrip={openCurrentJamTrip} />
        <TeamScorer ctx={ctx} s={s} team={team} info={teams?.[team]} compact={false} />
        {tools}
        {dialog}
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
      <TripTable s={s} teams={teams} onCorrectTrip={openCurrentJamTrip} />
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
      {tools}
      {dialog}
    </div>
  );
}
