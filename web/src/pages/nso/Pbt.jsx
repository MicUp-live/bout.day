import { JamReports } from './JamReports.jsx';
import { useEffect, useMemo, useRef } from 'preact/hooks';
import { computed, useSignal } from '@preact/signals';
import { playAudioCue, unlockAudioCue } from '../../state/audioCue.js';
import { now } from '../../state/clockSync.js';
import { formatClock } from '../../state/optimisticReducer.js';
import { bindDialogLightDismiss } from '../../components/dialogLightDismiss.js';
import { usePenaltyCountSync } from './usePenaltyCountSync.js';
import { copyReversed } from '../../state/compat.js';
import { rulesOf } from '../../state/rules.js';
import { eligibilityWarnings } from './Plt.jsx';
import { ConfirmAction } from './ConfirmAction.jsx';

function remainingCue(sec, standCueSec) {
  if (sec === 0) return 'done';
  if (sec <= standCueSec) return 'stand';
  return '';
}

function secondsLeft(trip) {
  const raw = trip.running ? Math.max(0, trip.remaining_ms - (now.value - trip.as_of_server_ms)) : trip.remaining_ms;
  return Math.ceil(raw / 1000);
}

function Release({ trip, skater, onRelease }) {
  const done = useMemo(() => computed(() => !trip.in_queue && secondsLeft(trip) === 0), [trip]);
  return done.value
    ? <button type="button" onClick={onRelease}>Release</button>
    : <ConfirmAction className="danger" label="Release" question={`Release ${skater} early?`} onConfirm={onRelease} />;
}

function Remaining({ trip, sound, standCueSec }) {
  const sec = useMemo(() => computed(() => secondsLeft(trip)), [trip]);
  const cue = remainingCue(sec.value, standCueSec);
  useEffect(() => {
    if (!sound) return;
    if (cue === 'stand') playAudioCue(660, 150);
    if (cue === 'done') playAudioCue(1100, 350);
  }, [cue, sound]);
  return (
    <span class="box-timer mono" data-cue={cue}>
      {formatClock(sec.value * 1000)}
      <span aria-live="polite">
        {cue === 'stand' && <strong> STAND</strong>}
        {cue === 'done' && <strong> DONE</strong>}
      </span>
    </span>
  );
}

function RosterSkaterMeta({ calledUnseated, jamCodes, total, foulOutLimit }) {
  if (calledUnseated) return <small class="pbt-called-code">{jamCodes.join('+')}</small>;
  if (total > 0) return <small class="muted">{foulOutLimit > 0 && total >= foulOutLimit ? 'FO' : `${total}p`}</small>;
  return null;
}

// Pbt seats skaters directly inside each team's box card, adds served penalties, pauses/substitutes trips,
// releases skaters, and surfaces a read-only feed of PT-recorded penalties as a soft cue.
export function Pbt({ ctx }) {
  const sound = useSignal(false);
  const seatAsJammer = useSignal('');
  const subTrip = useSignal(null);
  const subId = useSignal('');
  const subDialog = useRef(null);
  const seating = useRef(new Set());
  const { s, nso } = usePenaltyCountSync(ctx);
  if (!s || !nso) return null;

  const roster = (t) => nso.teams[t].roster ?? [];
  const number = (t, id) => roster(t).find((r) => r.id === id)?.number ?? '?';
  const seated = new Set(['home', 'away'].flatMap((t) => (s.teams?.[t]?.box ?? []).flatMap((b) => [b.skater_id, b.substituted_by].filter(Boolean))));
  const pendingSeats = new Set(ctx.queuedCommands.value.filter((cmd) => cmd.type === 'start_box_trip').map((cmd) => cmd.skater_id));
  const send = (type, extra) => ctx.send({ type, ...extra });
  const seat = (team, id) => {
    // A second touch can arrive before IndexedDB has committed the first one.
    if (seating.current.has(id) || pendingSeats.has(id) || seated.has(id)) return;
    seating.current.add(id);
    const jammer = seatAsJammer.value === team;
    if (jammer) seatAsJammer.value = '';
    void send('start_box_trip', { team, skater_id: id, penalties: 1, ...(jammer ? { role: 'jammer' } : {}) })
      .finally(() => seating.current.delete(id));
  };
  const rules = rulesOf(s);
  const standCueSec = rules.penalty_standing_cue_ms / 1000;
  const canSub = s.phase !== 'scheduled' && s.phase !== 'regulation_ended';

  const allPenalties = nso.penalties ?? [];
  const recentPenalties = copyReversed(allPenalties).slice(0, 12);
  const jamCodesBySkater = new Map();
  for (const p of allPenalties) {
    if (p.period === s.period && p.jam === s.jam) {
      const key = `${p.team}:${p.skater_id}`;
      const list = jamCodesBySkater.get(key) ?? [];
      list.push(p.code);
      jamCodesBySkater.set(key, list);
    }
  }

  const openSub = (t, trip) => {
    subId.value = '';
    subTrip.value = { team: t, trip };
    subDialog.current?.showModal();
  };

  const subCandidates = subTrip.value
    ? roster(subTrip.value.team).filter((sk) => !seated.has(sk.id) && !pendingSeats.has(sk.id) && sk.id !== subTrip.value.trip.skater_id)
    : [];
  const warnings = subTrip.value && eligibilityWarnings(s, subTrip.value.team);
  const selected = subCandidates.find((sk) => sk.id === subId.value);
  const warning = selected && warnings.get(selected.id);

  const confirmSub = (e) => {
    e.preventDefault();
    const cur = subTrip.value;
    if (!cur || !selected || !canSub) return;
    send('substitute_box_trip', { box_trip_id: cur.trip.box_trip_id, skater_id: selected.id });
    subDialog.current?.close();
    subTrip.value = null;
  };

  return (
    <section class="stack" aria-label="penalty box">
      <JamReports state={s} />
      <label class="row pbt-beep-toggle">
        <input
          type="checkbox"
          checked={sound.value}
          onChange={(e) => {
            const on = e.currentTarget.checked;
            if (on) unlockAudioCue();
            sound.value = on;
          }}
        />
        <span>Beep at Stand and Done</span>
      </label>
      {pendingSeats.size > 0 && <output class="eligibility-warning">Seat pending — time manually until the box timer appears.</output>}
      <div class="box-pair">
        {['home', 'away'].map((t) => {
          const trips = s.teams?.[t]?.box ?? [];
          const counts = s.teams?.[t]?.penalty_counts ?? {};
          return (
            <div key={t} class={`card box-card ${t} stack`} style={{ '--team': nso.teams[t].color_hex }}>
              <h2>{nso.teams[t].name} box</h2>
              {trips.map((b) => {
                const jamCodes = jamCodesBySkater.get(`${t}:${b.skater_id}`) ?? [];
                return (
                  <div key={b.box_trip_id} class="stack box-trip">
                    <div class="row box-trip-head">
                      <div class="row">
                        <strong class="box-skater">#{number(t, b.skater_id)}{b.substituted_by ? ` (sub #${number(t, b.substituted_by)})` : ''}</strong>
                        <span class="badge">{b.role || 'skater'}</span>
                        {jamCodes.length > 0 && <span class="badge pbt-code-badge">{jamCodes.join(' + ')}</span>}
                      </div>
                      {b.in_queue ? <span class="badge">Queued</span> : <Remaining trip={b} sound={sound.value} standCueSec={standCueSec} />}
                    </div>
                    <div class="row box-trip-actions">
                      {b.in_queue && <button type="button" class="btn-compact" onClick={() => send('force_seat_box_trip', { box_trip_id: b.box_trip_id })}>Force seat</button>}
                      <button type="button" class="btn-compact" onClick={() => send('set_box_trip_role', { box_trip_id: b.box_trip_id, role: b.role === 'jammer' ? 'blocker' : 'jammer' })}>
                        Switch to {b.role === 'jammer' ? 'blocker' : 'jammer'}
                      </button>
                      <button class="btn-compact" type="button" onClick={() => send('add_box_trip_penalty', { box_trip_id: b.box_trip_id })}>+1 pen</button>
                      <button class="btn-compact" type="button" onClick={() => send('remove_box_trip_penalty', { box_trip_id: b.box_trip_id })}>−1 pen</button>
                      {!b.in_queue && (
                        <button class="btn-compact" type="button" aria-pressed={!!b.timing_stopped} onClick={() => send('set_box_trip_timing_stopped', { box_trip_id: b.box_trip_id, value: !b.timing_stopped })}>
                          {b.timing_stopped ? 'Resume' : 'Pause'}
                        </button>
                      )}
                      <button class="btn-compact" type="button" disabled={!canSub} onClick={() => openSub(t, b)}>Sub</button>
                      <button class="btn-compact" type="button" aria-pressed={!!b.standing} onClick={() => send('set_box_trip_standing', { box_trip_id: b.box_trip_id, value: !b.standing })}>Stand</button>
                      <Release trip={b} skater={`${nso.teams[t].name} #${number(t, b.substituted_by || b.skater_id)}`}
                        onRelease={() => send('end_box_trip', { box_trip_id: b.box_trip_id })} />
                    </div>
                  </div>
                );
              })}
              <details onToggle={(e) => { if (e.currentTarget.open) ctx.refresh(); }}>
                <summary>Expired trips</summary>
                {!nso.expired_box?.[t]?.length && <p>No expired trips.</p>}
                {copyReversed(nso.expired_box?.[t] ?? []).map((b) => (
                  <button key={b.box_trip_id} type="button" onClick={() => send('add_box_trip_penalty', { box_trip_id: b.box_trip_id })}>
                    Reopen #{number(t, b.skater_id)} (trip {b.box_trip_id}) +1 pen
                  </button>
                ))}
              </details>
              <div class="pbt-seat-inline stack">
                <div class="row crew-head">
                  <span class="pbt-seat-label">Seat {nso.teams[t].name} skater</span>
                  <button
                    type="button"
                    class="btn-compact"
                    aria-pressed={seatAsJammer.value === t}
                    onClick={() => (seatAsJammer.value = seatAsJammer.value === t ? '' : t)}
                  >
                    {seatAsJammer.value === t ? 'Jammer ✓' : 'Seat as Jammer'}
                  </button>
                </div>
                <div class="nso-grid skaters pbt-roster">
                  {roster(t).map((sk) => {
                    const isSeated = seated.has(sk.id);
                    const pending = pendingSeats.has(sk.id);
                    const total = counts[sk.id] ?? 0;
                    const jamCodes = jamCodesBySkater.get(`${t}:${sk.id}`) ?? [];
                    const calledUnseated = !isSeated && jamCodes.length > 0;
                    return (
                      <button
                        key={sk.id}
                        type="button"
                        disabled={isSeated || pending}
                        data-called={calledUnseated && !pending ? 'true' : undefined}
                        onClick={() => seat(t, sk.id)}
                      >
                        <strong>{sk.number}</strong>
                        {pending ? <small>Pending</small> :
                          <RosterSkaterMeta calledUnseated={calledUnseated} jamCodes={jamCodes} total={total} foulOutLimit={rules.foul_out_limit} />}
                      </button>
                    );
                  })}
                </div>
              </div>
            </div>
          );
        })}
      </div>

      <section class="card stack pbt-penalties" aria-label="called penalties">
        <div class="row crew-head">
          <h3>Called Penalties (Read-Only · PT)</h3>
          <span class="muted">{allPenalties.length} total</span>
        </div>
        {recentPenalties.length === 0 ? (
          <p class="muted pbt-pen-empty">No penalties logged by PT yet.</p>
        ) : (
          <div class="row pbt-pen-list">
            {recentPenalties.map((p) => (
              <span key={p.penalty_id} class="pbt-pen-chip" style={{ '--team': nso.teams[p.team]?.color_hex }}>
                <strong class="mono">#{number(p.team, p.skater_id)}</strong>
                <span>{p.code}</span>
                <small class="muted">P{p.period}·J{p.jam}</small>
              </span>
            ))}
          </div>
        )}
      </section>

      <dialog ref={bindDialogLightDismiss(subDialog)} aria-label="substitute box skater" closedby="any">
        {subTrip.value && (
          <form class="stack" onSubmit={confirmSub}>
            {s.phase === 'jam' && <p class="eligibility-warning">Mid-jam substitution — follow officials' decision</p>}
            <h2>Substitute #{number(subTrip.value.team, subTrip.value.trip.skater_id)}</h2>
            {subCandidates.length === 0 ? (
              <p class="muted">No unseated teammates available.</p>
            ) : (
              <label class="stack">
                <span>Substitute skater</span>
                <select name="skater_id" value={selected?.id ?? ''} onChange={(e) => (subId.value = e.currentTarget.value)}>
                  <option value="" disabled>Choose a teammate</option>
                  {subCandidates.map((sk) => (
                    <option key={sk.id} value={sk.id}>#{sk.number} {sk.name}{warnings.has(sk.id) && ' · Flagged'}</option>
                  ))}
                </select>
              </label>
            )}
            {warning && (
              <p class="eligibility-warning" role="alert">
                <strong>Check eligibility:</strong> #{selected.number}: {warning}. Follow the officials’ decision.
              </p>
            )}
            <div class="row">
              <button type="button" onClick={() => subDialog.current?.close()}>Cancel</button>
              <button class="primary" type="submit" disabled={!selected || !canSub}>{warning ? 'Substitute anyway' : 'Substitute'}</button>
            </div>
          </form>
        )}
      </dialog>
    </section>
  );
}
