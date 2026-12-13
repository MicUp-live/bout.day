import { useComputed, useSignal } from '@preact/signals';
import { useEffect, useMemo, useRef } from 'preact/hooks';
import { get, put, roleToken } from '../state/api.js';
import { boutStore, connectBout, ingest } from '../state/boutStore.js';
import { now, startTicker, syncClock } from '../state/clockSync.js';
import { formatClock } from '../state/optimisticReducer.js';
import { ClockText } from '../components/Scoreboard.jsx';
import { useWakeLock } from '../components/wakeLock.js';
import { copySorted } from '../state/compat.js';
import { rulesOf } from '../state/rules.js';
import { coachRoles, roleNames } from './nso/roles.js';
import '../styles/layout.css';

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

function boxCue(sec, standCueSec) {
  if (sec === 0) return 'done';
  if (sec <= standCueSec) return 'stand';
  return '';
}

function BoxCountdown({ trip, standCueSec }) {
  const sec = useComputed(() => {
    const raw = trip.running ? Math.max(0, trip.remaining_ms - (now.value - trip.as_of_server_ms)) : trip.remaining_ms;
    return Math.ceil(raw / 1000);
  });
  const cue = useComputed(() => boxCue(sec.value, standCueSec));
  const text = useComputed(() => formatClock(sec.value * 1000));
  return (
    <span class="coach-box-timer mono" data-cue={cue.value}>
      {text}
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

function buildJamIndex(jams, state, lineups) {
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
  return { jamIndex, orderedKeys };
}

function accumulateLineups(lineups, jamIndex, inJam, curKey, nextKey) {
  const counts = new Map();
  const lastIdx = new Map();
  const onNow = new Set();
  const recordPos = (id, field, idx, isCurrent) => {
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
  for (const lu of lineups) {
    const key = `${lu.period}:${lu.jam}`;
    const idx = jamIndex.get(key) ?? -1;
    const isCurrent = (inJam && key === curKey) || (!inJam && key === nextKey);
    recordPos(lu.lineup?.jammer, 'j', idx, isCurrent);
    recordPos(lu.lineup?.pivot, 'p', idx, isCurrent);
    for (const bid of lu.lineup?.blockers ?? []) recordPos(bid, 'b', idx, isCurrent);
  }
  return { counts, lastIdx, onNow };
}

function computeRestValue(isOn, last, refIdx) {
  if (isOn) return 0;
  if (last === undefined) return null;
  return Math.max(1, refIdx - last);
}

function computeRosterMetrics(snap, liveState) {
  const roster = snap?.roster ?? [];
  const lineups = snap?.lineups ?? [];
  const penalties = snap?.penalties ?? [];
  const state = liveState ?? snap?.state;
  const jams = snap?.jams ?? [];

  // Build sequential jam index across P1 -> P2 -> OT so rest count spans periods accurately.
  const { jamIndex, orderedKeys } = buildJamIndex(jams, state, lineups);
  const inJam = state?.phase === 'jam';
  const curKey = state && state.phase !== 'scheduled' && state.period > 0 && state.jam > 0 ? `${state.period}:${state.jam}` : '';
  const nextKey = snap?.next_period && snap?.next_jam ? `${snap.next_period}:${snap.next_jam}` : '';

  const { counts, lastIdx, onNow } = accumulateLineups(lineups, jamIndex, inJam, curKey, nextKey);
  const penCounts = new Map();
  for (const p of penalties) {
    if (p.skater_id) penCounts.set(p.skater_id, (penCounts.get(p.skater_id) ?? 0) + 1);
  }

  // Reference jam index for "jams since last jam":
  // during a jam, count back from the current jam; between jams, count back from the upcoming jam.
  let refIdx;
  if (inJam) refIdx = jamIndex.get(curKey) ?? orderedKeys.length - 1;
  else refIdx = jamIndex.has(nextKey) ? jamIndex.get(nextKey) : orderedKeys.length;

  return roster.map((sk) => {
    const c = counts.get(sk.id) ?? { j: 0, p: 0, b: 0, total: 0 };
    const isOn = onNow.has(sk.id);
    return {
      ...sk,
      j: c.j,
      p: c.p,
      b: c.b,
      total: c.total,
      penalties: penCounts.get(sk.id) ?? 0,
      isOn,
      restValue: computeRestValue(isOn, lastIdx.get(sk.id), refIdx), // null = never skated, 0 = On, >=1 = jams since last
      ineligibleReason: skaterIneligibleReason(sk),
    };
  });
}

function computePlanChange(pos, id, current, curJ, curP, curB) {
  let nextJ = curJ;
  let nextP = curP;
  let nextB = [...curB];
  let nextMode = null;

  if (current === pos) {
    if (pos === 'jammer') nextJ = '';
    else if (pos === 'pivot') nextP = '';
    else nextB = nextB.filter((b) => b !== id);
    return { nextJ, nextP, nextB, nextMode };
  }
  if (pos === 'blocker' && current !== 'blocker' && nextB.length >= 3) return null;
  if (nextJ === id) nextJ = '';
  if (nextP === id) nextP = '';
  nextB = nextB.filter((b) => b !== id);
  if (pos === 'jammer') {
    nextJ = id;
    nextMode = nextP ? 'blocker' : 'pivot';
  } else if (pos === 'pivot') {
    nextP = id;
    nextMode = 'blocker';
  } else {
    nextB.push(id);
  }
  return { nextJ, nextP, nextB, nextMode };
}

// The warning steps count down from the ruleset's foul-out limit: one away is danger, two away is a warning.
function penaltyBadgeClass(sk, foulOutLimit) {
  if (sk.ineligible || (foulOutLimit > 0 && sk.penalties >= foulOutLimit - 1)) return 'coach-pen-danger';
  if (foulOutLimit > 1 && sk.penalties === foulOutLimit - 2) return 'coach-pen-warn';
  return '';
}

function restCellContent(sk) {
  if (sk.isOn) return <span class="badge coach-on-badge">On</span>;
  return sk.restValue === null ? '—' : sk.restValue;
}

function collectPlanWarnings(pickedIds, byId, inBoxIds, foulOutLimit) {
  const warnings = [];
  for (const id of pickedIds) {
    const sk = byId.get(id);
    if (!sk) continue;
    if (sk.ineligible) {
      warnings.push(`#${sk.number} ${sk.name} is ineligible (${sk.ineligibleReason})`);
    } else if (foulOutLimit > 0 && sk.penalties >= foulOutLimit - 1) {
      warnings.push(`#${sk.number} ${sk.name} has ${sk.penalties} penalties (1 from fouling out)`);
    } else if (foulOutLimit > 1 && sk.penalties === foulOutLimit - 2) {
      warnings.push(`#${sk.number} ${sk.name} has ${sk.penalties} penalties`);
    }
    if (inBoxIds.has(id)) {
      warnings.push(`#${sk.number} ${sk.name} is currently in the penalty box`);
    }
  }
  return warnings;
}

function sortRosterList(rosterMetrics, mode) {
  return copySorted(rosterMetrics, (a, b) => {
    if (mode === 'rest') {
      if (a.ineligible !== b.ineligible) return a.ineligible ? 1 : -1;
      const ra = a.restValue === null ? Number.POSITIVE_INFINITY : a.restValue;
      const rb = b.restValue === null ? Number.POSITIVE_INFINITY : b.restValue;
      if (ra !== rb) return rb - ra;
    } else if (mode === 'penalties' && a.penalties !== b.penalties) {
      return b.penalties - a.penalties;
    }
    return compareSkaterNum(a, b);
  });
}

function CoachStatusScreen({ role, code, statusVal, noticeVal }) {
  if (statusVal === 'loading') {
    return <main class="page"><p class="muted">Connecting to bench…</p></main>;
  }
  if (statusVal === 'unclaimed' || statusVal === 'revoked') {
    return (
      <main class="page stack">
        <h1>{roleNames[role]}</h1>
        <output class="card stack">
          <p>{statusVal === 'revoked' ? noticeVal : 'This device needs Head NSO approval to open the Bench Coach view.'}</p>
          <a class="chip-link" href={`/b/${code}/coach/join?role=${role}`}>Request bench access</a>
        </output>
      </main>
    );
  }
  if (statusVal === 'final') {
    return (
      <main class="page stack">
        <h1>{roleNames[role]}</h1>
        <output class="card stack">
          <p>This bout is final. Bench Coach access is closed.</p>
          <a class="chip-link" href={`/b/${code}`}>View final scoreboard</a>
        </output>
      </main>
    );
  }
  return (
    <main class="page stack">
      <h1>{roleNames[role]}</h1>
      <p class="error" role="alert">{noticeVal || 'Unable to load bench view.'}</p>
    </main>
  );
}

function CoachTopStrip({ data, side, ownMeta, liveState, ownTeamState, store }) {
  const inJam = liveState.phase === 'jam';
  const inLineup = liveState.phase === 'lineup' || liveState.phase === 'after_timeout';
  const inTimeout = liveState.phase === 'official_timeout';
  return (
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
  );
}

function CoachRosterRow({ sk, assignedPos, boxTrip, onTap, rules }) {
  return (
    <tr
      class={`coach-roster-row ${sk.ineligible ? 'coach-row-ineligible' : ''}`}
      data-skater-num={sk.number}
      data-plan-pos={assignedPos || undefined}
      data-in-box={boxTrip ? 'true' : undefined}
      onClick={(e) => {
        if (e.target.closest('button')) return;
        onTap(sk.id);
      }}
    >
      <th scope="row" class="coach-skater-cell">
        <button
          type="button"
          class="coach-skater-btn"
          aria-pressed={!!assignedPos}
          data-plan-pos={assignedPos || undefined}
          onClick={() => onTap(sk.id)}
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
      <td class="mono" data-testid={`rest-${sk.number}`}>{restCellContent(sk)}</td>
      <td>
        <div class="row coach-pen-cell">
          <span class={`badge mono ${penaltyBadgeClass(sk, rules.foul_out_limit)}`} data-testid={`pen-${sk.number}`}>{sk.penalties}</span>
          {sk.ineligibleReason && <span class="badge coach-pen-danger">{sk.ineligibleReason}</span>}
          {boxTrip && (
            <span class="coach-box-inline-wrap row" data-testid={`box-${sk.number}`}>
              <span class="badge coach-box-inline">{boxTripStatus(boxTrip)}</span>
              {!boxTrip.in_queue && <BoxCountdown trip={boxTrip} standCueSec={rules.penalty_standing_cue_ms / 1000} />}
            </span>
          )}
        </div>
      </td>
    </tr>
  );
}

// CoachView is the ad-free, read-only Bench Coach screen with a team-synced Next Jam planner.
export function CoachView({ code, role }) {
  const validRole = coachRoles.includes(role);
  const store = useMemo(() => boutStore(`coach:${code}:${role}`), [code, role]);
  const snap = useSignal(null);
  const status = useSignal(validRole ? 'loading' : 'invalid');
  const notice = useSignal('');
  const sortBy = useSignal('number');
  const sortAnnouncement = useSignal('');
  const savingPlan = useSignal(false);
  const planError = useSignal('');

  useWakeLock(status.value === 'ready' && !store.final.value);

  // Controlled Next Jam plan synced to server; highlights skaters directly in the Roster Tracker.
  const planJammer = useSignal('');
  const planPivot = useSignal('');
  const planBlockers = useSignal([]);
  const planMode = useSignal('jammer');
  const lastPlanSig = useRef('');
  const boutIdRef = useRef('');
  const tokenRef = useRef('');
  const pendingPlanRef = useRef(null);
  const flushingPlanRef = useRef(false);

  const applyServerPlan = (data) => {
    const p = data.next_jam_plan;
    const planDesc = p ? `${p.updated_at_ms}:${p.jammer_id}:${p.pivot_id}:${(p.blocker_ids ?? []).join(',')}` : 'none';
    const sig = `${data.next_period}:${data.next_jam}:${planDesc}`;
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
    let removeVisibilityListener = () => {};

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
            removeVisibilityListener();
            stopRealtime();
          } else if (err.code === 'BOUT_FINAL' || err.status === 410) {
            store.final.value = true;
            status.value = 'final';
            notice.value = 'This bout is final.';
            clearInterval(pollId);
            removeVisibilityListener();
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
      // Lightweight 2.5 s poll syncs Next Jam edits across all approved coaches on the same team. A hidden tab skips it
      // and catches up the moment it is shown again.
      const refresh = () => {
        if (!document.hidden && !savingPlan.value) void hydrate();
      };
      pollId = setInterval(refresh, 2500);
      document.addEventListener('visibilitychange', refresh);
      removeVisibilityListener = () => document.removeEventListener('visibilitychange', refresh);
    })().catch((err) => {
      if (!cancelled) {
        status.value = 'error';
        notice.value = err.message;
      }
    });

    return () => {
      cancelled = true;
      clearInterval(pollId);
      removeVisibilityListener();
      stopRealtime();
    };
  }, [code, role, validRole, store]);

  // Immediately refresh coach-snapshot when a public delta indicates jam/lineup/roster/penalty/box changes.
  const lastEvt = store.lastEvent.value;
  useEffect(() => {
    if (!lastEvt || !refreshEvents.has(lastEvt.type)) return undefined;
    if (!boutIdRef.current || !tokenRef.current || status.value !== 'ready') return undefined;
    let cancelled = false;
    get(`/api/bouts/${boutIdRef.current}/coach-snapshot`, { token: tokenRef.current })
      .then((data) => {
        if (cancelled) return;
        snap.value = data;
        if (!savingPlan.value) applyServerPlan(data);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [lastEvt]);

  if (!validRole) {
    return (
      <main class="page">
        <h1>Unknown coach role</h1>
        <a href={`/b/${code}/coach/join`}>Join as Bench Coach</a>
      </main>
    );
  }

  if (status.value !== 'ready' || !snap.value) {
    return <CoachStatusScreen role={role} code={code} statusVal={status.value} noticeVal={notice.value} />;
  }

  const data = snap.value;
  const side = data.side;
  const ownMeta = data.teams[side];
  const liveState = store.state.value ?? data.state;
  const ownTeamState = liveState.teams?.[side];
  const rules = rulesOf(liveState);
  const activeBox = data.box ?? [];
  const rosterMetrics = computeRosterMetrics(data, liveState);
  const byId = new Map(rosterMetrics.map((sk) => [sk.id, sk]));
  const boxBySkater = new Map();
  for (const trip of activeBox) {
    if (trip.skater_id) boxBySkater.set(trip.skater_id, trip);
    if (trip.substituted_by) boxBySkater.set(trip.substituted_by, trip);
  }
  const inBoxIds = new Set(boxBySkater.keys());
  const sortedRoster = sortRosterList(rosterMetrics, sortBy.value);

  const setSort = (mode) => {
    sortBy.value = mode;
    const labels = {
      number: `Sorted by skater number, ${sortedRoster.length} skaters`,
      rest: `Sorted by rest, most jams since last first, ${sortedRoster.length} skaters`,
      penalties: `Sorted by penalties, highest first, ${sortedRoster.length} skaters`,
    };
    sortAnnouncement.value = labels[mode];
  };

  const flushPlanQueue = async () => {
    if (flushingPlanRef.current) return;
    flushingPlanRef.current = true;
    savingPlan.value = true;
    try {
      while (pendingPlanRef.current) {
        const next = pendingPlanRef.current;
        pendingPlanRef.current = null;
        const saved = await put(
          `/api/bouts/${boutIdRef.current}/coach-plan`,
          { jammer_id: next.jammer, pivot_id: next.pivot, blocker_ids: next.blockers },
          { token: tokenRef.current },
        );
        lastPlanSig.current = `${saved.target_period}:${saved.target_jam}:${saved.updated_at_ms}:${saved.jammer_id}:${saved.pivot_id}:${(saved.blocker_ids ?? []).join(',')}`;
        if (!pendingPlanRef.current) {
          snap.value = { ...snap.value, next_jam_plan: saved };
        }
      }
    } catch (err) {
      pendingPlanRef.current = null;
      if (err.code === 'LEASE_STALE' || err.status === 401) {
        roleToken.clear(boutIdRef.current, role);
        status.value = 'revoked';
        notice.value = 'Your bench coach access was revoked by the Head NSO.';
      } else {
        planError.value = err.message;
      }
    } finally {
      flushingPlanRef.current = false;
      savingPlan.value = false;
    }
  };

  const savePlan = (nextJammer, nextPivot, nextBlockers) => {
    const cleanBlockers = nextBlockers.filter(Boolean).slice(0, 3);
    planJammer.value = nextJammer;
    planPivot.value = nextPivot;
    planBlockers.value = cleanBlockers;
    planError.value = '';
    pendingPlanRef.current = { jammer: nextJammer, pivot: nextPivot, blockers: cleanBlockers };
    return flushPlanQueue();
  };

  const assignedPosOf = (id) => {
    if (planJammer.value === id) return 'jammer';
    if (planPivot.value === id) return 'pivot';
    if (planBlockers.value.includes(id)) return 'blocker';
    return '';
  };

  const tapSkater = (id) => {
    const res = computePlanChange(planMode.value, id, assignedPosOf(id), planJammer.value, planPivot.value, planBlockers.value);
    if (!res) return;
    if (res.nextMode) planMode.value = res.nextMode;
    void savePlan(res.nextJ, res.nextP, res.nextB);
  };

  const pickedIds = [planJammer.value, planPivot.value, ...planBlockers.value].filter(Boolean);
  const planWarnings = collectPlanWarnings(pickedIds, byId, inBoxIds, rules.foul_out_limit);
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

      <CoachTopStrip data={data} side={side} ownMeta={ownMeta} liveState={liveState} ownTeamState={ownTeamState} store={store} />

      <section class="card coach-roster stack" aria-labelledby="coach-roster-heading" data-testid="coach-next-jam">
        <div class="row coach-section-head">
          <div class="row coach-roster-title">
            <h2 id="coach-roster-heading">Roster &amp; Next Jam — P{data.next_period} · J{data.next_jam}</h2>
            <span class="badge">{pickedIds.length}/5</span>
          </div>
          <div class="row coach-roster-controls">
            <fieldset class="row coach-sort-group" aria-label="Sort roster">
              <button type="button" class="btn-compact" aria-pressed={sortBy.value === 'number'} onClick={() => setSort('number')}>#</button>
              <button type="button" class="btn-compact" aria-pressed={sortBy.value === 'rest'} onClick={() => setSort('rest')}>Rest</button>
              <button type="button" class="btn-compact" aria-pressed={sortBy.value === 'penalties'} onClick={() => setSort('penalties')}>Penalties</button>
            </fieldset>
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
          <output class="coach-plan-warnings stack">
            {planWarnings.map((w) => (
              <span key={w} class="coach-warning-item">{w}</span>
            ))}
          </output>
        )}
        {planError.value && <p class="error" role="alert">{planError.value}</p>}

        <output class="visually-hidden">{sortAnnouncement.value}</output>
        <section aria-labelledby="coach-roster-heading" class="coach-table-wrap">
          <table class="coach-table" data-testid="coach-roster-table">
            <thead>
              <tr>
                <th scope="col">Skater</th>
                <th scope="col">J</th>
                <th scope="col">P</th>
                <th scope="col">B</th>
                <th scope="col">Total</th>
                <th scope="col">Rest</th>
                <th scope="col">Penalties / Box</th>
              </tr>
            </thead>
            <tbody>
              {sortedRoster.map((sk) => (
                <CoachRosterRow
                  key={sk.id}
                  sk={sk}
                  assignedPos={assignedPosOf(sk.id)}
                  boxTrip={boxBySkater.get(sk.id)}
                  onTap={tapSkater}
                  rules={rules}
                />
              ))}
            </tbody>
          </table>
        </section>
      </section>
    </main>
  );
}
