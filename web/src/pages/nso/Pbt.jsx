import { useEffect, useRef } from 'preact/hooks';
import { useComputed, useSignal } from '@preact/signals';
import { now } from '../../state/clockSync.js';
import { formatClock } from '../../state/optimisticReducer.js';
import { onDialogLightDismiss } from '../../components/dialogLightDismiss.js';

let audio;
// A short square-wave chirp carries over crowd noise better than a sine; the context is created on the first toggle tap.
function beep() {
  audio ??= new AudioContext();
  const osc = audio.createOscillator();
  osc.type = 'square';
  osc.frequency.value = 880;
  osc.connect(audio.destination);
  osc.start();
  osc.stop(audio.currentTime + 0.15);
}

function Remaining({ trip, sound }) {
  const ms = useComputed(() => (trip.running ? Math.max(0, trip.remaining_ms - (now.value - trip.as_of_server_ms)) : trip.remaining_ms));
  const cue = useComputed(() => (ms.value === 0 ? 'done' : ms.value <= 10000 ? 'stand' : ''));
  useEffect(() => {
    if (sound && cue.value) beep();
  }, [cue.value, sound]);
  return (
    <span class="box-timer mono" data-cue={cue.value}>
      {formatClock(ms.value)}
      <span aria-live="polite">
        {cue.value === 'stand' && <strong> STAND</strong>}
        {cue.value === 'done' && <strong> DONE</strong>}
      </span>
    </span>
  );
}

// Pbt seats skaters directly inside each team's box card, adds served penalties, pauses/substitutes trips, and releases skaters.
export function Pbt({ ctx }) {
  const sound = useSignal(false);
  const subTrip = useSignal(null);
  const subDialog = useRef(null);
  const s = ctx.store.state.value;
  const nso = ctx.nso.value;
  if (!s || !nso) return null;

  const roster = (t) => nso.teams[t].roster ?? [];
  const number = (t, id) => roster(t).find((r) => r.id === id)?.number ?? '?';
  const seated = new Set(['home', 'away'].flatMap((t) => (s.teams?.[t]?.box ?? []).flatMap((b) => [b.skater_id, b.substituted_by].filter(Boolean))));
  const ineligible = (t) => new Set(s.teams?.[t]?.ineligible_skater_ids ?? []);
  const send = (type, extra) => ctx.send({ type, ...extra });
  const canSub = s.phase !== 'jam' && s.phase !== 'scheduled' && s.phase !== 'regulation_ended';

  const openSub = (t, trip) => {
    subTrip.value = { team: t, trip };
    subDialog.current?.showModal();
  };

  const confirmSub = (e) => {
    e.preventDefault();
    const cur = subTrip.value;
    if (!cur) return;
    const skaterId = new FormData(e.currentTarget).get('skater_id');
    if (skaterId) send('substitute_box_trip', { box_trip_id: cur.trip.box_trip_id, skater_id: skaterId });
    subDialog.current?.close();
    subTrip.value = null;
  };

  const subCandidates = subTrip.value
    ? roster(subTrip.value.team).filter(
        (sk) => !seated.has(sk.id) && !ineligible(subTrip.value.team).has(sk.id) && sk.id !== subTrip.value.trip.skater_id,
      )
    : [];

  return (
    <section class="stack" aria-label="penalty box">
      <label class="row pbt-beep-toggle">
        <input type="checkbox" checked={sound.value} onChange={(e) => (sound.value = e.currentTarget.checked)} /> Beep at Stand and Done
      </label>
      <div class="box-pair">
        {['home', 'away'].map((t) => {
          const trips = s.teams?.[t]?.box ?? [];
          return (
            <div key={t} class={`card box-card ${t} stack`} style={{ '--team': nso.teams[t].color_hex }}>
              <h2>{nso.teams[t].name} box</h2>
              {trips.map((b) => (
                <div key={b.box_trip_id} class="stack box-trip">
                  <div class="row box-trip-head">
                    <div class="row">
                      <strong class="box-skater">#{number(t, b.skater_id)}{b.substituted_by ? ` (sub #${number(t, b.substituted_by)})` : ''}</strong>
                      <span class="badge">{b.role || 'skater'}</span>
                    </div>
                    {b.in_queue ? <span class="badge">Queued</span> : <Remaining trip={b} sound={sound.value} />}
                  </div>
                  <div class="row box-trip-actions">
                    <button class="btn-compact" type="button" onClick={() => send('add_box_trip_penalty', { box_trip_id: b.box_trip_id })}>+1 pen</button>
                    <button class="btn-compact" type="button" onClick={() => send('remove_box_trip_penalty', { box_trip_id: b.box_trip_id })}>−1 pen</button>
                    {!b.in_queue && (
                      <button class="btn-compact" type="button" aria-pressed={!!b.timing_stopped} onClick={() => send('set_box_trip_timing_stopped', { box_trip_id: b.box_trip_id, value: !b.timing_stopped })}>
                        {b.timing_stopped ? 'Resume' : 'Pause'}
                      </button>
                    )}
                    <button class="btn-compact" type="button" disabled={!canSub} onClick={() => openSub(t, b)}>Sub</button>
                    <button class="btn-compact" type="button" aria-pressed={!!b.standing} onClick={() => send('set_box_trip_standing', { box_trip_id: b.box_trip_id, value: !b.standing })}>Stand</button>
                    <button class="btn-compact" type="button" onClick={() => send('end_box_trip', { box_trip_id: b.box_trip_id })}>Release</button>
                  </div>
                </div>
              ))}
              <div class="pbt-seat-inline stack">
                <span class="pbt-seat-label">Seat {nso.teams[t].name} skater</span>
                <div class="nso-grid skaters pbt-roster">
                  {roster(t).map((sk) => (
                    <button
                      key={sk.id}
                      type="button"
                      disabled={seated.has(sk.id)}
                      onClick={() => send('start_box_trip', { team: t, skater_id: sk.id, penalties: 1 })}
                    >
                      <strong>{sk.number}</strong>
                    </button>
                  ))}
                </div>
              </div>
            </div>
          );
        })}
      </div>
      <dialog ref={subDialog} aria-label="substitute box skater" closedby="any" onClick={onDialogLightDismiss}>
        {subTrip.value && (
          <form class="stack" onSubmit={confirmSub}>
            <h2>Substitute #{number(subTrip.value.team, subTrip.value.trip.skater_id)}</h2>
            {subCandidates.length === 0 ? (
              <p class="muted">No eligible unseated teammates available.</p>
            ) : (
              <label class="stack">Substitute skater
                <select name="skater_id">
                  {subCandidates.map((sk) => (
                    <option key={sk.id} value={sk.id}>#{sk.number} {sk.name}</option>
                  ))}
                </select>
              </label>
            )}
            <div class="row">
              <button type="button" onClick={() => subDialog.current?.close()}>Cancel</button>
              <button class="primary" type="submit" disabled={subCandidates.length === 0}>Substitute</button>
            </div>
          </form>
        )}
      </dialog>
    </section>
  );
}
