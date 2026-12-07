import { useComputed, useSignal } from '@preact/signals';
import { useEffect, useMemo, useRef } from 'preact/hooks';
import { get, put, roleToken } from '../state/api.js';
import { boutStore, connectBout, ingest } from '../state/boutStore.js';
import { now, startTicker, syncClock } from '../state/clockSync.js';
import { formatClock } from '../state/optimisticReducer.js';
import { ClockText } from '../components/Scoreboard.jsx';
import { useWakeLock } from '../components/wakeLock.js';
import { coachRoles, roleNames } from './nso/roles.js';

const refreshEvents = new Set([
  'start_jam', 'end_jam', 'end_period', 'start_overtime', 'start_additional_jam', 'clock_undo',
  'set_jam_lineup', 'set_team_roster', 'record_skater_injury', 'remove_skater_from_play',
  'record_penalty', 'edit_penalty', 'remove_penalty',
  'start_box_trip', 'end_box_trip', 'add_box_trip_penalty', 'remove_box_trip_penalty',
  'set_box_trip_standing', 'set_box_trip_timing_stopped', 'substitute_box_trip',
]);

const phaseLabel = {
  scheduled: 'Pre-game',
  jam: 'Jam',
  lineup: 'Lineup',
  official_timeout: 'Timeout',
  after_timeout: 'Lineup',
  between_periods: 'Intermission',
  regulation_ended: 'Final',
};

const planModeChoices = [
  ['jammer', 'Jammer'],
  ['pivot', 'Pivot'],
  ['blocker', 'Blocker'],
];

const planPosBadge = {
  jammer: 'J',
  pivot: 'P',
  blocker: 'B',
};

function compareSkaterNum(a, b) {
  return a.number.localeCompare(b.number, undefined, { numeric: true, sensitivity: 'base' });
}

function BoxCountdown({ trip }) {
  const ms = useComputed(() =>
    trip.running ? Math.max(0, trip.remaining_ms - (now.value - trip.as_of_server_ms)) : trip.remaining_ms,
  );
  const cue = useComputed(() => (ms.value === 0 ? 'done' : ms.value <= 10000 ? 'stand' : ''));
  return (
    <span class="coach-box-timer mono" data-cue={cue.value}>
      {formatClock(ms.value)}
      {cue.value === 'stand' && <small> STAND</small>}
      {cue.value === 'done' && <small> DONE</small>}
    </span>
  );
}

function boxTripStatus(trip) {
  if (trip.in_queue) return 'Queued';
  if (trip.standing || trip.standing_beside_box) return 'Standing';
  if (trip.timing_stopped) return 'Paused';
  return 'Seated';
}

function skaterIneligibleReason(sk) {
  if (sk.expelled) return 'Expelled';
  if (sk.fouled_out) return 'Fouled out';
  if (sk.injury_sit_out > 0) return `Sit-${sk.injury_sit_out}`;
  if (sk.safety_removed) return 'Removed';
  if (sk.ineligible) return 'Ineligible';
  return '';
}

function computeRosterMetrics(snap, liveState) {
  const roster = snap?.roster ?? [];
  const lineups = snap?.lineups ?? [];
  const penalties = snap?.penalties ?? [];
  const state = liveState ?? snap?.state;
  const jams = snap?.jams ?? [];

  // Build sequential jam index across P1 -> P2 -> OT so rest count spans periods accurately.
  const jamIndex = new Map();
  const orderedKeys = [];
  const addJamKey = (p, j) => {
    if (!p || !j) return;
    const k = `${p}:${j}`;
    if (!jamIndex.has(k)) {
      jamIndex.set(k, orderedKeys.length);
      orderedKeys.push(k);
    }
  };
  for (const jm of jams) addJamKey(jm.period, jm.jam);
  if (state && state.phase !== 'scheduled' && state.period > 0 && state.jam > 0) {
    addJamKey(state.period, state.jam);
  }
  for (const lu of lineups) addJamKey(lu.period, lu.jam);

  const inJam = state?.phase === 'jam';
  const curKey = state && state.phase !== 'scheduled' && state.period > 0 && state.jam > 0
    ? `${state.period}:${state.jam}`
    : '';
  const nextKey = snap?.next_period && snap?.next_jam ? `${snap.next_period}:${snap.next_jam}` : '';

  const counts = new Map();
  const lastIdx = new Map();
  const onNow = new Set();

  for (const lu of lineups) {
    const key = `${lu.period}:${lu.jam}`;
    const idx = jamIndex.get(key) ?? -1;
    const isCurrent = (inJam && key === curKey) || (!inJam && key === nextKey);
    const recordPos = (id, field) => {
      if (!id) return;
      let c = counts.get(id);
      if (!c) {
        c = { j: 0, p: 0, b: 0, total: 0 };
        counts.set(id, c);
      }
      c[field]++;
      c.total++;
      if (idx > (lastIdx.get(id) ?? -1)) lastIdx.set(id, idx);
      if (isCurrent) onNow.add(id);
    };
    recordPos(lu.lineup?.jammer, 'j');
    recordPos(lu.lineup?.pivot, 'p');
    for (const bid of lu.lineup?.blockers ?? []) recordPos(bid, 'b');
  }

  const penCounts = new Map();
  for (const p of penalties) {
    if (p.skater_id) penCounts.set(p.skater_id, (penCounts.get(p.skater_id) ?? 0) + 1);
  }

  // Reference jam index for "jams since last jam":
  // during a jam, count back from the current jam; between jams, count back from the upcoming jam.
  const refIdx = inJam
    ? (jamIndex.get(curKey) ?? orderedKeys.length - 1)
    : (jamIndex.has(nextKey) ? jamIndex.get(nextKey) : orderedKeys.length);

  return roster.map((sk) => {
    const c = counts.get(sk.id) ?? { j: 0, p: 0, b: 0, total: 0 };
    const pen = penCounts.get(sk.id) ?? 0;
    const isOn = onNow.has(sk.id);
    const last = lastIdx.get(sk.id);
    let restValue = null;
    if (isOn) {
      restValue = 0;
    } else if (last !== undefined) {
      restValue = Math.max(1, refIdx - last);
    }
    return {
      ...sk,
      j: c.j,
      p: c.p,
      b: c.b,
      total: c.total,
      penalties: pen,
      isOn,
      restValue, // null = never skated, 0 = On, >=1 = jams since last
      ineligibleReason: skaterIneligibleReason(sk),
    };
  });
}

// CoachView is the ad-free, read-only Bench Coach screen with a team-synced Next Jam planner.
export function CoachView({ code, role }) {
  useWakeLock();
  const validRole = coachRoles.includes(role);
  const store = useMemo(() => boutStore(`coach:${code}:${role}`), [code, role]);
  const snap = useSignal(null);
  const status = useSignal(validRole ? 'loading' : 'invalid');
  const notice = useSignal('');
  const sortBy = useSignal('number');
  const sortAnnouncement = useSignal('');
  const savingPlan = useSignal(false);
  const planError = useSignal('');

  // Controlled Next Jam plan synced to server; highlights skaters directly in the Roster Tracker.
  const planJammer = useSignal('');
  const planPivot = useSignal('');
  const planBlockers = useSignal([]);
  const planMode = useSignal('jammer');
  const lastPlanSig = useRef('');
  const boutIdRef = useRef('');
  const tokenRef = useRef('');

  const applyServerPlan = (data) => {
    const p = data.next_jam_plan;
    const sig = `${data.next_period}:${data.next_jam}:${p ? `${p.updated_at_ms}:${p.jammer_id}:${p.pivot_id}:${(p.blocker_ids ?? []).join(',')}` : 'none'}`;
    if (sig === lastPlanSig.current) return;
    lastPlanSig.current = sig;
    if (!p) {
      planJammer.value = '';
      planPivot.value = '';
      planBlockers.value = [];
      planMode.value = 'jammer';
      return;
    }
    planJammer.value = p.jammer_id ?? '';
    planPivot.value = p.pivot_id ?? '';
    planBlockers.value = (p.blocker_ids ?? []).filter(Boolean).slice(0, 3);
  };

  useEffect(() => {
    if (!validRole) return undefined;
    let cancelled = false;
    let stopRealtime = () => {};
    let pollId = null;

    (async () => {
      startTicker();
      await syncClock().catch(() => {});
      const pub = await get(`/api/bouts/${code}/public-snapshot`);
      if (cancelled) return;
      boutIdRef.current = pub.bout_id;
      const token = roleToken.get(pub.bout_id, role);
      if (!token) {
        status.value = 'unclaimed';
        return;
      }
      tokenRef.current = token;

      const hydrate = async () => {
        try {
          const data = await get(`/api/bouts/${pub.bout_id}/coach-snapshot`, { token });
          if (cancelled) return;
          snap.value = data;
          applyServerPlan(data);
          ingest(store, { state: data.state, last_event_ts: data.last_event_ts });
          if (data.status === 'final') store.final.value = true;
          status.value = 'ready';
        } catch (err) {
          if (cancelled) return;
          if (err.code === 'LEASE_STALE' || err.status === 401) {
            roleToken.clear(pub.bout_id, role);
            status.value = 'revoked';
            notice.value = 'Your bench coach access was revoked by the Head NSO.';
            clearInterval(pollId);
            stopRealtime();
          } else if (err.code === 'BOUT_FINAL' || err.status === 410) {
            store.final.value = true;
            status.value = 'final';
            notice.value = 'This bout is final.';
            clearInterval(pollId);
            stopRealtime();
          } else if (status.value === 'loading') {
            status.value = 'error';
            notice.value = err.message;
          }
        }
      };

      await hydrate();
      if (cancelled || status.value !== 'ready') return;
      stopRealtime = connectBout({ boutId: pub.bout_id, code, realtime: snap.value?.realtime ?? pub.realtime, store });
      // Lightweight 2.5 s poll syncs Next Jam edits across all approved coaches on the same team.
      pollId = setInterval(() => {
        if (!savingPlan.value) void hydrate();
      }, 2500);
    })().catch((err) => {
      if (!cancelled) {
        status.value = 'error';
        notice.value = err.message;
      }
    });

    return () => {
      cancelled = true;
      clearInterval(pollId);
      stopRealtime();
    };
  }, [code, role, validRole, store]);

  // Immediately refresh coach-snapshot when a public delta indicates jam/lineup/roster/penalty/box changes.
  const lastEvt = store.lastEvent.value;
  useEffect(() => {
    if (!lastEvt || !refreshEvents.has(lastEvt.type)) return;
    if (!boutIdRef.current || !tokenRef.current || status.value !== 'ready') return;
    get(`/api/bouts/${boutIdRef.current}/coach-snapshot`, { token: tokenRef.current })
      .then((data) => {
        snap.value = data;
        applyServerPlan(data);
      })
      .catch(() => {});
  }, [lastEvt]);

  if (!validRole) {
    return (
      <main class="page">
        <h1>Unknown coach role</h1>
        <a href={`/b/${code}/coach/join`}>Join as Bench Coach</a>
      </main>
    );
  }

  if (status.value === 'loading') {
    return <main class="page"><p class="muted">Connecting to bench…</p></main>;
  }

  if (status.value === 'unclaimed' || status.value === 'revoked') {
    return (
      <main class="page stack">
        <h1>{roleNames[role]}</h1>
        <div class="card stack" role="status">
          <p>{status.value === 'revoked' ? notice.value : 'This device needs Head NSO approval to open the Bench Coach view.'}</p>
          <a class="chip-link" href={`/b/${code}/coach/join?role=${role}`}>Request bench access</a>
        </div>
      </main>
    );
  }

  if (status.value === 'final') {
    return (
      <main class="page stack">
        <h1>{roleNames[role]}</h1>
        <div class="card stack" role="status">
          <p>This bout is final. Bench Coach access is closed.</p>
          <a class="chip-link" href={`/b/${code}`}>View final scoreboard</a>
        </div>
      </main>
    );
  }

  if (status.value === 'error' || !snap.value) {
    return (
      <main class="page stack">
        <h1>{roleNames[role]}</h1>
        <p class="error" role="alert">{notice.value || 'Unable to load bench view.'}</p>
      </main>
    );
  }

  const data = snap.value;
  const side = data.side;
  const ownMeta = data.teams[side];
  const liveState = store.state.value ?? data.state;
  const ownTeamState = liveState.teams?.[side];
  const activeBox = data.box ?? [];
  const rosterMetrics = computeRosterMetrics(data, liveState);
  const byId = new Map(rosterMetrics.map((sk) => [sk.id, sk]));
  const inBoxIds = new Set(activeBox.flatMap((b) => [b.skater_id, b.substituted_by].filter(Boolean)));

  const sortedRoster = rosterMetrics.toSorted((a, b) => {
    if (sortBy.value === 'rest') {
      if (a.ineligible !== b.ineligible) return a.ineligible ? 1 : -1;
      const ra = a.restValue === null ? Number.POSITIVE_INFINITY : a.restValue;
      const rb = b.restValue === null ? Number.POSITIVE_INFINITY : b.restValue;
      if (ra !== rb) return rb - ra;
      return compareSkaterNum(a, b);
    }
    if (sortBy.value === 'penalties') {
      if (a.penalties !== b.penalties) return b.penalties - a.penalties;
      return compareSkaterNum(a, b);
    }
    return compareSkaterNum(a, b);
  });

  const setSort = (mode) => {
    sortBy.value = mode;
    const labels = {
      number: `Sorted by skater number, ${sortedRoster.length} skaters`,
      rest: `Sorted by rest, most jams since last first, ${sortedRoster.length} skaters`,
      penalties: `Sorted by penalties, highest first, ${sortedRoster.length} skaters`,
    };
    sortAnnouncement.value = labels[mode];
  };

  const savePlan = async (nextJammer, nextPivot, nextBlockers) => {
    const cleanBlockers = nextBlockers.filter(Boolean).slice(0, 3);
    planJammer.value = nextJammer;
    planPivot.value = nextPivot;
    planBlockers.value = cleanBlockers;
    planError.value = '';
    savingPlan.value = true;
    try {
      const saved = await put(
        `/api/bouts/${data.bout_id}/coach-plan`,
        { jammer_id: nextJammer, pivot_id: nextPivot, blocker_ids: cleanBlockers },
        { token: tokenRef.current },
      );
      lastPlanSig.current = `${saved.target_period}:${saved.target_jam}:${saved.updated_at_ms}:${saved.jammer_id}:${saved.pivot_id}:${(saved.blocker_ids ?? []).join(',')}`;
      snap.value = { ...snap.value, next_jam_plan: saved };
    } catch (err) {
      if (err.code === 'LEASE_STALE' || err.status === 401) {
        roleToken.clear(data.bout_id, role);
        status.value = 'revoked';
        notice.value = 'Your bench coach access was revoked by the Head NSO.';
      } else {
        planError.value = err.message;
      }
    } finally {
      savingPlan.value = false;
    }
  };

  const assignedPosOf = (id) => {
    if (planJammer.value === id) return 'jammer';
    if (planPivot.value === id) return 'pivot';
    if (planBlockers.value.includes(id)) return 'blocker';
    return '';
  };

  const tapSkater = (id) => {
    const pos = planMode.value;
    let nextJ = planJammer.value;
    let nextP = planPivot.value;
    let nextB = [...planBlockers.value];
    const current = assignedPosOf(id);

    if (current === pos) {
      if (pos === 'jammer') nextJ = '';
      else if (pos === 'pivot') nextP = '';
      else nextB = nextB.filter((b) => b !== id);
    } else {
      if (pos === 'blocker' && current !== 'blocker' && nextB.length >= 3) {
        return;
      }
      if (nextJ === id) nextJ = '';
      if (nextP === id) nextP = '';
      nextB = nextB.filter((b) => b !== id);
      if (pos === 'jammer') {
        nextJ = id;
        planMode.value = nextP ? 'blocker' : 'pivot';
      } else if (pos === 'pivot') {
        nextP = id;
        planMode.value = 'blocker';
      } else {
        nextB.push(id);
      }
    }
    void savePlan(nextJ, nextP, nextB);
  };

  const pickedIds = [planJammer.value, planPivot.value, ...planBlockers.value].filter(Boolean);
  const planWarnings = [];
  for (const id of pickedIds) {
    const sk = byId.get(id);
    if (!sk) continue;
    if (sk.ineligible) {
      planWarnings.push(`#${sk.number} ${sk.name} is ineligible (${sk.ineligibleReason})`);
    } else if (sk.penalties >= 6) {
      planWarnings.push(`#${sk.number} ${sk.name} has ${sk.penalties} penalties (1 from fouling out)`);
    } else if (sk.penalties === 5) {
      planWarnings.push(`#${sk.number} ${sk.name} has 5 penalties`);
    }
    if (inBoxIds.has(id)) {
      planWarnings.push(`#${sk.number} ${sk.name} is currently in the penalty box`);
    }
  }

  const inJam = liveState.phase === 'jam';
  const inLineup = liveState.phase === 'lineup' || liveState.phase === 'after_timeout';
  const inTimeout = liveState.phase === 'official_timeout';
  const numOf = (id) => (id ? `#${byId.get(id)?.number ?? '?'}` : '');
  const modeMeta = (pos) => {
    if (pos === 'jammer') return planJammer.value ? numOf(planJammer.value) : '—';
    if (pos === 'pivot') return planPivot.value ? numOf(planPivot.value) : 'optional';
    return `${planBlockers.value.length}/3`;
  };

  return (
    <main class="page coach-view stack" data-role={role} style={{ '--team': ownMeta.color_hex }}>
      <header class="coach-bar row">
        <div class="row coach-bar-title">
          <span class="coach-team-swatch" aria-hidden="true" />
          <h1>{ownMeta.name} Bench</h1>
          <span class="badge">{data.official_name}</span>
        </div>
        <span class="badge" data-connection={store.connection.value}>{store.connection.value}</span>
      </header>

      <section class="card coach-top-strip" aria-label="scoreboard and clocks">
        <div class="coach-score-row">
          <div class={`coach-team-pill ${side === 'home' ? 'own' : ''}`} style={{ '--pill-team': data.teams.home.color_hex }}>
            <span class="coach-team-name">{data.teams.home.name}</span>
            <strong class="coach-team-score mono" data-testid="coach-score-home">{liveState.score?.home ?? 0}</strong>
          </div>
          <div class="coach-clock-center">
            <div class="phase-line">
              P{liveState.period || 1} · J{liveState.jam || 0} · {phaseLabel[liveState.phase] ?? liveState.phase}
            </div>
            <div class="coach-clocks-inline">
              <div class="coach-clock-item">
                <span class="clock-label">Period</span>
                <ClockText state={store.state} clock="period_clock" />
              </div>
              {inJam && (
                <div class="coach-clock-item">
                  <span class="clock-label">Jam</span>
                  <ClockText state={store.state} clock="jam_clock" />
                </div>
              )}
              {inLineup && (
                <div class="coach-clock-item">
                  <span class="clock-label">Lineup</span>
                  <ClockText state={store.state} clock="lineup_clock" />
                </div>
              )}
              {inTimeout && (
                <div class="coach-clock-item">
                  <span class="clock-label">Timeout</span>
                  <ClockText state={store.state} clock="timeout_clock" />
                </div>
              )}
            </div>
          </div>
          <div class={`coach-team-pill ${side === 'away' ? 'own' : ''}`} style={{ '--pill-team': data.teams.away.color_hex }}>
            <span class="coach-team-name">{data.teams.away.name}</span>
            <strong class="coach-team-score mono" data-testid="coach-score-away">{liveState.score?.away ?? 0}</strong>
          </div>
        </div>
        <div class="coach-timeouts-row row">
          <span class="muted">{ownMeta.name} remaining:</span>
          <span class="badge" data-testid="coach-timeouts">TO {ownTeamState?.timeouts_left ?? 0}</span>
          <span class="badge" data-testid="coach-reviews">OR {ownTeamState?.reviews_left ?? 0}</span>
          {ownTeamState?.review_retained && <span class="badge">OR retained</span>}
        </div>
      </section>

      {activeBox.length > 0 && (
        <section class="card coach-box-strip stack" aria-label="active penalty box" data-testid="coach-active-box">
          <div class="row coach-section-head">
            <h2>Active Penalty Box ({activeBox.length})</h2>
          </div>
          <div class="coach-box-list">
            {activeBox.map((trip) => {
              const sk = byId.get(trip.skater_id);
              const sub = trip.substituted_by ? byId.get(trip.substituted_by) : null;
              return (
                <div key={trip.box_trip_id} class="coach-box-card row">
                  <div class="row">
                    <strong class="coach-box-num mono">
                      #{sk?.number ?? '?'}
                      {sub ? ` (sub #${sub.number})` : ''}
                    </strong>
                    <span class="badge">{trip.role || 'blocker'}</span>
                    <span class="badge coach-box-state">{boxTripStatus(trip)}</span>
                  </div>
                  {trip.in_queue ? <span class="badge">Queued</span> : <BoxCountdown trip={trip} />}
                </div>
              );
            })}
          </div>
        </section>
      )}

      <section class="card coach-roster stack" aria-labelledby="coach-roster-heading" data-testid="coach-next-jam">
        <div class="row coach-section-head">
          <div class="row coach-roster-title">
            <h2 id="coach-roster-heading">Roster &amp; Next Jam — P{data.next_period} · J{data.next_jam}</h2>
            <span class="badge">{pickedIds.length}/5</span>
          </div>
          <div class="row coach-roster-controls">
            <div class="row coach-sort-group" role="group" aria-label="Sort roster">
              <button
                type="button"
                class="btn-compact"
                aria-pressed={sortBy.value === 'number'}
                onClick={() => setSort('number')}
              >
                #
              </button>
              <button
                type="button"
                class="btn-compact"
                aria-pressed={sortBy.value === 'rest'}
                onClick={() => setSort('rest')}
              >
                Rest
              </button>
              <button
                type="button"
                class="btn-compact"
                aria-pressed={sortBy.value === 'penalties'}
                onClick={() => setSort('penalties')}
              >
                Penalties
              </button>
            </div>
            <button
              type="button"
              class="btn-compact"
              disabled={savingPlan.value || pickedIds.length === 0}
              onClick={() => {
                planMode.value = 'jammer';
                void savePlan('', '', []);
              }}
            >
              Clear
            </button>
          </div>
        </div>

        <div class="plt-modes coach-plan-modes" role="radiogroup" aria-label="Next jam position">
          {planModeChoices.map(([pos, label]) => (
            <button
              key={pos}
              type="button"
              role="radio"
              aria-checked={planMode.value === pos}
              class="plt-mode-btn"
              data-pos={pos}
              onClick={() => (planMode.value = pos)}
            >
              <strong>{label}</strong>
              <small>{modeMeta(pos)}</small>
            </button>
          ))}
        </div>

        {planWarnings.length > 0 && (
          <ul class="coach-plan-warnings stack list-reset" role="status">
            {planWarnings.map((w) => (
              <li key={w} class="coach-warning-item">{w}</li>
            ))}
          </ul>
        )}
        {planError.value && <p class="error" role="alert">{planError.value}</p>}

        <p role="status" class="visually-hidden">{sortAnnouncement.value}</p>
        <div tabindex={0} role="region" aria-labelledby="coach-roster-heading" class="coach-table-wrap">
          <table class="coach-table" data-testid="coach-roster-table">
            <thead>
              <tr>
                <th scope="col">Skater</th>
                <th scope="col">J</th>
                <th scope="col">P</th>
                <th scope="col">B</th>
                <th scope="col">Total</th>
                <th scope="col">Rest</th>
                <th scope="col">Penalties</th>
              </tr>
            </thead>
            <tbody>
              {sortedRoster.map((sk) => {
                const assignedPos = assignedPosOf(sk.id);
                const penClass = sk.ineligible || sk.penalties >= 6
                  ? 'coach-pen-danger'
                  : sk.penalties === 5
                    ? 'coach-pen-warn'
                    : '';
                return (
                  <tr
                    key={sk.id}
                    class={`coach-roster-row ${sk.ineligible ? 'coach-row-ineligible' : ''}`}
                    data-skater-num={sk.number}
                    data-plan-pos={assignedPos || undefined}
                    onClick={(e) => {
                      if (e.target.closest('button')) return;
                      tapSkater(sk.id);
                    }}
                  >
                    <th scope="row" class="coach-skater-cell">
                      <button
                        type="button"
                        class="coach-skater-btn"
                        aria-pressed={!!assignedPos}
                        data-plan-pos={assignedPos || undefined}
                        onClick={() => tapSkater(sk.id)}
                      >
                        {assignedPos && (
                          <span class="badge coach-plan-pill" data-plan-pos={assignedPos}>
                            {planPosBadge[assignedPos]}
                          </span>
                        )}
                        <span class="mono coach-skater-num">#{sk.number}</span>
                        <span class="coach-skater-name">{sk.name}</span>
                        {sk.captain && <span class="badge">C</span>}
                        {sk.alternate && <span class="badge">A</span>}
                      </button>
                    </th>
                    <td class="mono">{sk.j}</td>
                    <td class="mono">{sk.p}</td>
                    <td class="mono">{sk.b}</td>
                    <td class="mono">{sk.total}</td>
                    <td class="mono" data-testid={`rest-${sk.number}`}>
                      {sk.isOn ? <span class="badge coach-on-badge">On</span> : sk.restValue === null ? '—' : sk.restValue}
                    </td>
                    <td>
                      <div class="row coach-pen-cell">
                        <span class={`badge mono ${penClass}`} data-testid={`pen-${sk.number}`}>{sk.penalties}</span>
                        {sk.ineligibleReason && <span class="badge coach-pen-danger">{sk.ineligibleReason}</span>}
                        {inBoxIds.has(sk.id) && <span class="badge coach-box-inline">Box</span>}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </section>
    </main>
  );
}
