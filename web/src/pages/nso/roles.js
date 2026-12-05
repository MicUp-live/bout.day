export const roleNames = {
  sbo: 'Scoreboard Operator', sk: 'Scorekeeper (Both Teams)', sk1: 'Home Scorekeeper', sk2: 'Away Scorekeeper',
  plt1: 'Home Penalty Lineup Tracker', plt2: 'Away Penalty Lineup Tracker', pt: 'Penalty Tracker',
  pbt: 'Penalty Box Timer', jt: 'Jam Timer', hnso: 'Head NSO',
};

export const stationGroups = [
  { label: 'Score & Clocks', roles: ['sbo', 'sk', 'sk1', 'sk2'] },
  { label: 'Penalties & Lineup', roles: ['pt', 'plt1', 'plt2'] },
  { label: 'Penalty Box', roles: ['pbt'] },
];

export const stationRoles = stationGroups.flatMap((g) => g.roles);
export const pinnedTeam = { sk1: 'home', sk2: 'away', plt1: 'home', plt2: 'away' };
