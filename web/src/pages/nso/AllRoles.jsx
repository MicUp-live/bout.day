import { useSignal } from '@preact/signals';
import { panels } from './Station.jsx';
import { roleNames, stationGroups } from './roles.js';

// AllRoles lets the Head NSO cover any station from one console; the hnso token is authorized in every domain.
export function AllRoles({ ctx }) {
  const tab = useSignal('sbo');
  const Panel = panels[tab.value];
  return (
    <section class="stack">
      <button type="button" popovertarget="station-menu">Station: {roleNames[tab.value]}</button>
      <div id="station-menu" popover="auto" class="card stack" role="menu" aria-label="station">
        {stationGroups.map((g) => (
          <div key={g.label} class="stack" role="group" aria-label={g.label}>
            <span class="station-group-label">{g.label}</span>
            {g.roles.map((r) => (
              <button
                key={r}
                type="button"
                role="menuitemradio"
                aria-checked={tab.value === r}
                popovertarget="station-menu"
                popovertargetaction="hide"
                onClick={() => (tab.value = r)}
              >
                {roleNames[r]}
              </button>
            ))}
          </div>
        ))}
      </div>
      <div>
        <Panel ctx={ctx} role={tab.value} />
      </div>
    </section>
  );
}
