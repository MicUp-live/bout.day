import { useSignal } from '@preact/signals';
import { pinnedTeam } from './roles.js';

export const penaltyCodes = [
  ['B', 'Back block'], ['A', 'High block'], ['L', 'Low block'], ['E', 'Leg block'],
  ['F', 'Forearm'], ['H', 'Head block'], ['X', 'Cut'], ['D', 'Direction'],
  ['M', 'Multiplayer'], ['U', 'Out of play'], ['4.1.5', 'Illegal proc.'], ['P', 'Illegal pos.'],
  ['C', 'Illegal contact'], ['N', 'Insubord.'], ['I', 'Interference'], ['G', 'Gross misc.'],
];

// Pt supports zero-scroll ref-call-order entry: By Team (Team->#->Code), By Number (#->Team->Code), By Penalty (Code->#->Team).
export function Pt({ ctx, role }) {
  const lockedTeam = pinnedTeam[role] ?? null;
  const tab = useSignal(lockedTeam ? 'number' : 'team');
  const pickedTeam = useSignal(lockedTeam);
  const pickedNumber = useSignal(null);
  const pickedCode = useSignal(null);
  const lastRecorded = useSignal('');

  const s = ctx.store.state.value;
  const nso = ctx.nso.value;
  if (!s || !nso) return null;

  const jam = s.jam > 0 ? { period: s.period, jam: s.jam } : { period: 1, jam: 1 };
  const activeTeam = lockedTeam ?? pickedTeam.value;

  const reset = () => {
    pickedTeam.value = lockedTeam;
    pickedNumber.value = null;
    pickedCode.value = null;
  };

  const switchTab = (next) => {
    tab.value = next;
    reset();
  };

  const allSkaters = ['home', 'away'].flatMap((t) =>
    (nso.teams[t].roster ?? []).map((sk) => ({
      ...sk,
      team: t,
      teamName: nso.teams[t].name,
      color: nso.teams[t].color_hex,
      count: s.teams?.[t]?.penalty_counts?.[sk.id] ?? 0,
    })),
  );

  // Deduplicated sorted jersey numbers across both teams (or pinned team)
  const scopedSkaters = activeTeam ? allSkaters.filter((sk) => sk.team === activeTeam) : allSkaters;
  const uniqueNumbers = [...new Set(scopedSkaters.map((sk) => sk.number))].sort((a, b) =>
    a.localeCompare(b, undefined, { numeric: true }),
  );

  const commit = (team, skater, code) => {
    ctx.send({ type: 'record_penalty', team, skater_id: skater.id, code, ...jam });
    lastRecorded.value = `${nso.teams[team].name} #${skater.number} ${code} · P${jam.period} J${jam.jam}`;
    reset();
  };

  const selectTeam = (t) => {
    pickedTeam.value = t;
    if (pickedNumber.value && pickedCode.value) {
      const sk = allSkaters.find((x) => x.team === t && x.number === pickedNumber.value);
      if (sk) commit(t, sk, pickedCode.value);
    }
  };

  const selectNumber = (num) => {
    const matches = (activeTeam ? allSkaters.filter((x) => x.team === activeTeam) : allSkaters).filter((x) => x.number === num);
    if (matches.length === 1) {
      const sk = matches[0];
      pickedTeam.value = sk.team;
      pickedNumber.value = num;
      if (pickedCode.value) {
        commit(sk.team, sk, pickedCode.value);
      }
      return;
    }
    pickedNumber.value = num;
  };

  const selectCode = (code) => {
    if (activeTeam && pickedNumber.value) {
      const sk = allSkaters.find((x) => x.team === activeTeam && x.number === pickedNumber.value);
      if (sk) {
        commit(activeTeam, sk, code);
        return;
      }
    }
    pickedCode.value = code;
  };

  // Determine which step to render right now based on active tab & what's already picked
  let step = 'team';
  if (tab.value === 'team') {
    if (!activeTeam) step = 'team';
    else if (!pickedNumber.value) step = 'number';
    else step = 'penalty';
  } else if (tab.value === 'number') {
    if (!pickedNumber.value) step = 'number';
    else if (!activeTeam) step = 'team';
    else step = 'penalty';
  } else {
    if (!pickedCode.value) step = 'penalty';
    else if (!pickedNumber.value) step = 'number';
    else step = 'team';
  }

  const candidateTeams = pickedNumber.value
    ? ['home', 'away'].filter((t) => (nso.teams[t].roster ?? []).some((sk) => sk.number === pickedNumber.value))
    : ['home', 'away'];

  return (
    <section class="stack pt-console" aria-label="penalties">
      <div class="pt-tabs" role="tablist" aria-label="penalty entry order">
        {!lockedTeam && (
          <button type="button" role="tab" aria-selected={tab.value === 'team'} onClick={() => switchTab('team')}>By Team</button>
        )}
        <button type="button" role="tab" aria-selected={tab.value === 'number'} onClick={() => switchTab('number')}>By Number</button>
        <button type="button" role="tab" aria-selected={tab.value === 'penalty'} onClick={() => switchTab('penalty')}>By Penalty</button>
      </div>

      <div class="pt-crumbs row">
        {pickedTeam.value && !lockedTeam && (
          <button type="button" class="btn-compact" onClick={() => { pickedTeam.value = null; }}>
            {nso.teams[pickedTeam.value].name} ×
          </button>
        )}
        {pickedNumber.value && (
          <button type="button" class="btn-compact" onClick={() => { pickedNumber.value = null; if (!lockedTeam && tab.value !== 'team') pickedTeam.value = null; }}>
            #{pickedNumber.value} ×
          </button>
        )}
        {pickedCode.value && (
          <button type="button" class="btn-compact" onClick={() => { pickedCode.value = null; }}>
            {pickedCode.value} ×
          </button>
        )}
        <span class="muted pt-prompt">
          {step === 'team' ? 'Select team' : step === 'number' ? 'Select skater number' : 'Select penalty'}
        </span>
      </div>

      {step === 'team' && (
        <div class="pt-teams">
          {candidateTeams.map((t) => (
            <button
              key={t}
              type="button"
              class="pt-team-btn"
              style={{ '--team': nso.teams[t].color_hex }}
              onClick={() => selectTeam(t)}
            >
              <strong>{nso.teams[t].name}</strong>
              <small class="muted">{t === 'home' ? 'Home' : 'Away'}</small>
            </button>
          ))}
        </div>
      )}

      {step === 'number' && (
        <div class="nso-grid skaters pt-numbers">
          {uniqueNumbers.map((num) => {
            const matches = scopedSkaters.filter((sk) => sk.number === num);
            return (
              <button key={num} type="button" onClick={() => selectNumber(num)}>
                <strong>{num}</strong>
                <span class="pt-num-dots">
                  {matches.map((m) => (
                    <span key={m.team} class="pt-dot-pill" style={{ '--team': m.color }}>
                      {m.count > 0 ? m.count : ''}
                    </span>
                  ))}
                </span>
              </button>
            );
          })}
        </div>
      )}

      {step === 'penalty' && (
        <div class="pt-codes">
          {penaltyCodes.map(([code, label]) => (
            <button key={code} type="button" class="pt-code-btn" onClick={() => selectCode(code)} aria-label={`${code} ${label}`}>
              <strong>{code}</strong>
              <small>{label}</small>
            </button>
          ))}
        </div>
      )}

      {lastRecorded.value && (
        <p class="pt-recorded" role="status">Recorded: {lastRecorded.value}</p>
      )}
    </section>
  );
}
