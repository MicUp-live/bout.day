import { useEffect } from 'preact/hooks';
import { useComputed, useSignal } from '@preact/signals';
import { now } from '../../state/clockSync.js';
import { formatClock } from '../../state/optimisticReducer.js';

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
    <span class="box-timer mono" data-cue={cue.value} aria-live="polite">
      {formatClock(ms.value)}
      {cue.value === 'stand' && <strong> STAND</strong>}
      {cue.value === 'done' && <strong> DONE</strong>}
    </span>
  );
}

// Pbt seats skaters, adds served penalties, and ends trips. Remaining time interpolates from the server anchor.
export function Pbt({ ctx }) {
  const team = useSignal('home');
  const sound = useSignal(false);
  const s = ctx.store.state.value;
  const nso = ctx.nso.value;
  if (!s || !nso) return null;
  const roster = (t) => nso.teams[t].roster ?? [];
  const number = (t, id) => roster(t).find((r) => r.id === id)?.number ?? '?';
  const seated = new Set(['home', 'away'].flatMap((t) => (s.teams?.[t]?.box ?? []).map((b) => b.skater_id)));
  const send = (type, extra) => ctx.send({ type, ...extra });

  return (
    <section class="stack" aria-label="penalty box">
      <label class="row"><input type="checkbox" checked={sound.value} onChange={(e) => (sound.value = e.currentTarget.checked)} /> Beep at Stand and Done</label>
      <div class="box-pair">
      {['home', 'away'].map((t) => (
        <div key={t} class="card box-card" style={{ '--team': nso.teams[t].color_hex }}>
          <h2>{nso.teams[t].name} box</h2>
          {(s.teams?.[t]?.box ?? []).map((b) => (
            <div key={b.box_trip_id} class="row box-trip">
              <strong>#{number(t, b.skater_id)}</strong>
              <span class="badge">{b.role || 'skater'}</span>
              <Remaining trip={b} sound={sound.value} />
              <button type="button" onClick={() => send('add_box_trip_penalty', { box_trip_id: b.box_trip_id })}>+1 pen</button>
              <button type="button" onClick={() => send('remove_box_trip_penalty', { box_trip_id: b.box_trip_id })}>−1 pen</button>
              <button type="button" aria-pressed={!!b.standing} onClick={() => send('set_box_trip_standing', { box_trip_id: b.box_trip_id, value: !b.standing })}>Stand</button>
              <button class="primary" type="button" onClick={() => send('end_box_trip', { box_trip_id: b.box_trip_id })}>Release</button>
            </div>
          ))}
        </div>
      ))}
      </div>
      <h2>Seat a skater</h2>
      <div class="row" role="radiogroup" aria-label="team">
        {['home', 'away'].map((t) => (
          <button key={t} type="button" role="radio" aria-checked={team.value === t} onClick={() => (team.value = t)}>{nso.teams[t].name}</button>
        ))}
      </div>
      <div class="nso-grid skaters">
        {roster(team.value).map((sk) => (
          <button key={sk.id} type="button" disabled={seated.has(sk.id)} onClick={() => send('start_box_trip', { team: team.value, skater_id: sk.id, penalties: 1 })}>
            <strong>{sk.number}</strong>
          </button>
        ))}
      </div>
    </section>
  );
}
