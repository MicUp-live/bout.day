export const roleNames = {
  sbo: 'Scoreboard Operator',
  sk: 'Scorekeeper (Both Teams)',
  sk1: 'Home Scorekeeper',
  sk2: 'Away Scorekeeper',
  pt: 'Penalty Tracker (Both Teams)',
  pt1: 'Home Penalty Tracker',
  pt2: 'Away Penalty Tracker',
  plt: 'Lineup Tracker (Both Teams)',
  plt1: 'Home Penalty Lineup Tracker',
  plt2: 'Away Penalty Lineup Tracker',
  pbt: 'Penalty Box Timer',
  jt: 'Jam Timer (eJT)',
  hnso: 'Head NSO',
  coach1: 'Home Bench Coach',
  coach2: 'Away Bench Coach',
};

export const coachRoles = ['coach1', 'coach2'];

export const stationGroups = [
  { label: 'Score & Clocks', roles: ['sbo', 'jt', 'sk', 'sk1', 'sk2'] },
  { label: 'Penalties & Lineup', roles: ['pt', 'pt1', 'pt2', 'plt', 'plt1', 'plt2'] },
  { label: 'Penalty Box', roles: ['pbt'] },
];

export const stationRoles = stationGroups.flatMap((g) => g.roles);
export const pinnedTeam = { sk1: 'home', sk2: 'away', pt1: 'home', pt2: 'away', plt1: 'home', plt2: 'away' };
