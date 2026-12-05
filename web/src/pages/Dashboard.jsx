import { useRef } from 'preact/hooks';
import { useSignal, useSignalEffect } from '@preact/signals';
import { get, post, api } from '../state/api.js';
import { navigate } from '../main.jsx';

const tiers = ['presenting', 'intermission', 'banner', 'ticker'];

// parseRoster accepts one skater per line as "number name", the way rosters arrive from league spreadsheets.
function parseRoster(text) {
  return text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)
    .map((l) => {
      const [number, ...name] = l.split(/\s+/);
      return { number, name: name.join(' ') || number };
    });
}

function useLoad(path, key) {
  const value = useSignal([]);
  const reload = async () => {
    value.value = (await get(path))[key];
  };
  return [value, reload];
}

export function Dashboard() {
  const me = useSignal(null);
  const error = useSignal('');
  const [teams, reloadTeams] = useLoad('/api/teams', 'teams');
  const [bouts, reloadBouts] = useLoad('/api/bouts', 'bouts');
  const [sponsors, reloadSponsors] = useLoad('/api/sponsors', 'sponsors');
  const editingTeam = useSignal(null);
  const editRosterText = useSignal('');
  const editTeamDialog = useRef(null);

  useSignalEffect(() => {
    get('/api/auth/me')
      .then((u) => {
        me.value = u;
        return Promise.all([reloadTeams(), reloadBouts(), reloadSponsors()]);
      })
      .catch((err) => (err.status === 401 ? navigate('/login') : (error.value = err.message)));
  });

  const guard = (fn) => async (e) => {
    e.preventDefault();
    const form = e.currentTarget;
    error.value = '';
    try {
      await fn(new FormData(form));
      form.reset();
    } catch (err) {
      error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
    }
  };

  const createTeam = guard(async (f) => {
    await post('/api/teams', { name: f.get('name'), color_hex: f.get('color'), skaters: parseRoster(f.get('roster')) });
    await reloadTeams();
  });

  const openEditTeam = (t) => {
    editingTeam.value = t;
    editRosterText.value = (t.skaters ?? []).map((sk) => `${sk.number} ${sk.name}`).join('\n');
    editTeamDialog.current?.showModal();
  };

  const saveTeamRoster = async (e) => {
    e.preventDefault();
    const t = editingTeam.value;
    if (!t) return;
    error.value = '';
    try {
      await api(`/api/teams/${t.team_id}/roster`, { method: 'PUT', body: { skaters: parseRoster(editRosterText.value) } });
      await reloadTeams();
      editTeamDialog.current?.close();
    } catch (err) {
      error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
    }
  };

  const createBout = guard(async (f) => {
    await post('/api/bouts', {
      home_team_id: f.get('home'), away_team_id: f.get('away'), title: f.get('title'), venue: f.get('venue'),
      event_date: f.get('date'), sanctioning_body: f.get('body'), sponsor_ids: f.getAll('sponsor'),
    });
    await reloadBouts();
  });

  const createSponsor = guard(async (f) => {
    const file = f.get('asset');
    const presign = await post('/api/sponsors/upload-url', { content_type: file.type, content_length: file.size });
    const upload = new FormData();
    for (const [k, v] of Object.entries(presign.fields)) upload.append(k, v);
    upload.append('file', file);
    const res = await fetch(presign.url, { method: 'POST', body: upload });
    if (!res.ok) throw new Error(`upload failed (${res.status})`);
    await post('/api/sponsors', {
      name: f.get('name'), tier: f.get('tier'), asset_key: presign.asset_key, click_url: f.get('click') || undefined, active: true,
    });
    await reloadSponsors();
  });

  const deleteSponsor = async (id) => {
    await api(`/api/sponsors/${id}`, { method: 'DELETE' });
    await reloadSponsors();
  };

  const logout = async () => {
    await post('/api/auth/logout');
    navigate('/login');
  };

  if (!me.value) return <main class="page"><p class="muted">Loading…</p>{error.value && <p class="error">{error.value}</p>}</main>;
  const teamName = (id) => teams.value.find((t) => t.team_id === id)?.name ?? id;

  return (
    <main class="page">
      <header class="row">
        <h1>Dashboard</h1>
        <span class="muted">{me.value.email}</span>
        <button type="button" onClick={logout}>Sign out</button>
      </header>
      {error.value && <p class="error" role="alert">{error.value}</p>}

      <section class="card">
        <h2>Bouts</h2>
        <ul class="stack">
          {bouts.value.map((b) => (
            <li key={b.bout_id} class="row">
              <strong>{b.title || `${teamName(b.home_team_id)} vs ${teamName(b.away_team_id)}`}</strong>
              <span class="badge">{b.short_code}</span>
              <span class="badge">{b.status}</span>
              <a href={`/b/${b.short_code}/nso/hnso`}>Head NSO console</a>
              <a href={`/b/${b.short_code}`}>Scoreboard</a>
            </li>
          ))}
        </ul>
        <form class="stack" onSubmit={createBout}>
          <h3>New bout</h3>
          <div class="row">
            <label class="stack">Home<select name="home" required>{teams.value.map((t) => <option key={t.team_id} value={t.team_id}>{t.name}</option>)}</select></label>
            <label class="stack">Away<select name="away" required>{teams.value.map((t) => <option key={t.team_id} value={t.team_id}>{t.name}</option>)}</select></label>
          </div>
          <label class="stack">Title<input name="title" maxLength={120} /></label>
          <label class="stack">Venue<input name="venue" maxLength={120} /></label>
          <label class="stack">Date<input name="date" type="date" /></label>
          <label class="stack">Sanctioning body<select name="body"><option value="">None</option><option>WFTDA</option><option>MRDA</option><option>JRDA</option></select></label>
          {sponsors.value.length > 0 && (
            <fieldset class="stack">
              <legend>Sponsors</legend>
              {sponsors.value.map((s) => <label key={s.sponsor_id}><input type="checkbox" name="sponsor" value={s.sponsor_id} /> {s.name} ({s.tier})</label>)}
            </fieldset>
          )}
          <button class="primary" type="submit" disabled={teams.value.length < 2}>Create bout</button>
        </form>
      </section>

      <section class="card">
        <h2>Teams</h2>
        <ul class="stack">
          {teams.value.map((t) => (
            <li key={t.team_id} class="row">
              <span><span class="swatch" style={{ background: t.color_hex }} /> {t.name} · {t.skaters?.length ?? 0} skaters</span>
              <button class="btn-compact" type="button" onClick={() => openEditTeam(t)}>Edit roster</button>
            </li>
          ))}
        </ul>
        <form class="stack" onSubmit={createTeam}>
          <h3>New team</h3>
          <label class="stack">Name<input name="name" required maxLength={60} /></label>
          <label class="stack">Color<input name="color" type="color" value="#d33f49" /></label>
          <label class="stack">Roster (one skater per line: number name)<textarea name="roster" rows={6} placeholder={'12 Jamma Lamma\n404 Not Found'} /></label>
          <button class="primary" type="submit">Create team</button>
        </form>
      </section>

      <section class="card">
        <h2>Sponsors</h2>
        <ul class="stack">
          {sponsors.value.map((s) => (
            <li key={s.sponsor_id} class="row">
              <img src={s.asset_url} alt="" width={64} height={32} style={{ objectFit: 'contain' }} />
              {s.name} <span class="badge">{s.tier}</span>
              <button type="button" onClick={() => deleteSponsor(s.sponsor_id)}>Delete</button>
            </li>
          ))}
        </ul>
        <form class="stack" onSubmit={createSponsor}>
          <h3>New sponsor</h3>
          <label class="stack">Name<input name="name" required maxLength={80} /></label>
          <label class="stack">Tier<select name="tier">{tiers.map((t) => <option key={t}>{t}</option>)}</select></label>
          <label class="stack">Image (PNG, JPEG or WebP, up to 2 MB)<input name="asset" type="file" required accept="image/png,image/jpeg,image/webp" /></label>
          <label class="stack">Link<input name="click" type="url" /></label>
          <button class="primary" type="submit">Add sponsor</button>
        </form>
      </section>
      <dialog ref={editTeamDialog} aria-label="edit team roster">
        {editingTeam.value && (
          <form class="stack" onSubmit={saveTeamRoster}>
            <h2>Edit {editingTeam.value.name} Roster</h2>
            <label class="stack">Roster (one skater per line: number name)
              <textarea
                name="roster"
                rows={8}
                value={editRosterText.value}
                onInput={(e) => (editRosterText.value = e.currentTarget.value)}
              />
            </label>
            <div class="row">
              <button type="button" onClick={() => editTeamDialog.current?.close()}>Cancel</button>
              <button class="primary" type="submit">Save roster</button>
            </div>
          </form>
        )}
      </dialog>
    </main>
  );
}
