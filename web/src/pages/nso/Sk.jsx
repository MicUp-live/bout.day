import { pinnedTeam } from './roles.js';

// Sk is one team's scoresheet for the current jam: lead/lost/call, trip points, and star pass.
export function Sk({ ctx, role }) {
  const s = ctx.store.state.value;
  if (!s) return null;
  const team = pinnedTeam[role];
  const jam = s.teams?.[team]?.jam;
  if (!jam || s.jam === 0) return <p class="muted">Waiting for the first jam.</p>;
  const trips = jam.trips ?? [];
  const trip = Math.max(1, trips.length);
  const at = { team, period: s.period, jam: s.jam };
  const send = (type, extra = {}) => ctx.send({ type, ...at, ...extra });
  const afterStar = jam.star_pass_trip > 0 && trip >= jam.star_pass_trip;
  const current = trips[trip - 1] ?? { before_star_pass: 0, after_star_pass: 0 };
  const setPoints = (n) =>
    send('set_trip_score', {
      trip,
      points: afterStar ? { before_star_pass: current.before_star_pass, after_star_pass: n } : { before_star_pass: n, after_star_pass: current.after_star_pass },
    });
  const toggle = (type, value) => send(type, { value: !value });
  return (
    <section class="stack" aria-label="scoring">
      <div class="nso-grid">
        <button type="button" aria-pressed={jam.lead} onClick={() => toggle('set_lead', jam.lead)}>Lead</button>
        <button type="button" aria-pressed={jam.lost} onClick={() => toggle('set_lost', jam.lost)}>Lost</button>
        <button type="button" aria-pressed={jam.calloff} onClick={() => toggle('set_calloff', jam.calloff)}>Call off</button>
        <button type="button" aria-pressed={jam.injury} onClick={() => toggle('set_scoresheet_injury', jam.injury)}>Injury</button>
      </div>
      <h2>Trip {trip}{afterStar ? ' (after star pass)' : ''}: {(current.before_star_pass ?? 0) + (current.after_star_pass ?? 0)} pts</h2>
      <div class="nso-grid points">
        {[0, 1, 2, 3, 4].map((n) => (
          <button key={n} type="button" onClick={() => setPoints(n)}>{n}</button>
        ))}
      </div>
      <div class="nso-grid">
        <button class="primary" type="button" onClick={() => send('advance_trip', { trip })}>Next trip</button>
        <button type="button" onClick={() => send('remove_scoring_trip', { trip })}>Remove trip</button>
        {jam.star_pass_trip > 0
          ? <button type="button" onClick={() => send('clear_star_pass')}>Clear star pass</button>
          : <button type="button" onClick={() => send('record_star_pass', { trip })}>Star pass</button>}
      </div>
      <p class="muted">Jam total {jam.points}</p>
    </section>
  );
}
