export function JamReports({ state }) {
  if (state.phase !== 'jam') return null;
  return <>
    {state.no_opposing_jammer && <output class="eligibility-warning">Jammer seated with no opposing jammer. Check with officials.</output>}
    {state.injury_reported && <output class="eligibility-warning">Injury reported. SBO/JT ends the jam on the whistle.</output>}
  </>;
}
