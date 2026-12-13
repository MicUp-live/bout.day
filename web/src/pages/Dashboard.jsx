import { useRef } from 'preact/hooks';
import { useSignal, useSignalEffect } from '@preact/signals';
import { get, post, api } from '../state/api.js';
import { navigate } from '../state/navigation.js';
import { releaseAccountKeybindings, syncAccountKeybindings } from '../state/keybindings.js';
import { RulesetEditor, STANDARD_PRESET_ID, rulesetOverrides } from '../components/RulesetEditor.jsx';
import { sameRules } from '../state/rules.js';
import '../styles/layout.css';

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
  const teamColor = useSignal('#d33f49');
  const editingTeam = useSignal(null);
  const editTeamName = useSignal('');
  const editTeamColor = useSignal('#1e293b');
  const editRosterText = useSignal('');
  const editTeamDialog = useRef(null);
  const deletingTeam = useSignal(null);
  const deleteTeamDialog = useRef(null);
  const editingBout = useSignal(null);
  const editBoutTitle = useSignal('');
  const editBoutVenue = useSignal('');
  const editBoutDate = useSignal('');
  const editBoutBody = useSignal('');
  const editBoutSponsors = useSignal([]);
  const editBoutDialog = useRef(null);
  const editBoutRuleset = useSignal({ presetId: STANDARD_PRESET_ID, rules: null });
  const presets = useSignal([]);
  const newRuleset = useSignal({ presetId: STANDARD_PRESET_ID, rules: null });
  const deletingBout = useSignal(null);
  const deleteBoutDialog = useRef(null);
  const editingSponsor = useSignal(null);
  const editSponsorName = useSignal('');
  const editSponsorTier = useSignal('banner');
  const editSponsorClick = useSignal('');
  const editSponsorSec = useSignal('10');
  const editSponsorActive = useSignal(true);
  const editSponsorDialog = useRef(null);
  const deletingSponsor = useSignal(null);
  const deleteSponsorDialog = useRef(null);

  useSignalEffect(() => {
    get('/api/auth/me')
      .then((u) => {
        me.value = u;
        void syncAccountKeybindings();
        return Promise.all([reloadTeams(), reloadBouts(), reloadSponsors(), get('/api/rulesets')]);
      })
      .then(([, , , p]) => {
        presets.value = p;
      })
      .catch((err) => {
        if (err.status === 401) {
          releaseAccountKeybindings();
          navigate('/login');
        }
        else error.value = err.message;
      });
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
    editTeamName.value = t.name ?? '';
    editTeamColor.value = t.color_hex || '#1e293b';
    editRosterText.value = (t.skaters ?? []).map((sk) => `${sk.number} ${sk.name}`).join('\n');
    editTeamDialog.current?.showModal();
  };

  const saveTeam = async (e) => {
    e.preventDefault();
    const t = editingTeam.value;
    if (!t) return;
    error.value = '';
    try {
      await api(`/api/teams/${t.team_id}`, {
        method: 'PUT',
        body: {
          name: editTeamName.value.trim(),
          color_hex: editTeamColor.value,
          skaters: parseRoster(editRosterText.value),
        },
      });
      await reloadTeams();
      editTeamDialog.current?.close();
    } catch (err) {
      error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
    }
  };

  const openEditBout = (b) => {
    editingBout.value = b;
    editBoutTitle.value = b.title ?? '';
    editBoutVenue.value = b.venue ?? '';
    editBoutDate.value = b.event_date ?? '';
    editBoutBody.value = b.sanctioning_body ?? '';
    editBoutSponsors.value = [...(b.sponsor_ids ?? [])];
    editBoutRuleset.value = { presetId: b.ruleset_id || STANDARD_PRESET_ID, rules: b.ruleset ?? null };
    editBoutDialog.current?.showModal();
  };

  const toggleEditBoutSponsor = (id) => {
    const cur = editBoutSponsors.value;
    editBoutSponsors.value = cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id];
  };

  // editedRuleset sends the ruleset only when it changed, so saving a started bout's details never trips the ruleset lock.
  const editedRuleset = (b) => {
    const { presetId, rules } = editBoutRuleset.value;
    if (b.status !== 'scheduled' || !rules) return {};
    const unchanged = presetId === b.ruleset_id && sameRules(rules, b.ruleset);
    return unchanged ? {} : { ruleset_id: presetId, ruleset_overrides: rulesetOverrides(presets.value, presetId, rules) };
  };

  const saveBout = async (e) => {
    e.preventDefault();
    const b = editingBout.value;
    if (!b) return;
    error.value = '';
    try {
      await api(`/api/bouts/${b.bout_id}`, {
        method: 'PUT',
        body: {
          title: editBoutTitle.value.trim(),
          venue: editBoutVenue.value.trim(),
          event_date: editBoutDate.value,
          sanctioning_body: editBoutBody.value.trim(),
          sponsor_ids: editBoutSponsors.value,
          ...editedRuleset(b),
        },
      });
      await reloadBouts();
      editBoutDialog.current?.close();
    } catch (err) {
      error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
    }
  };

  const uploadSponsorFile = async (file) => {
    const presign = await post('/api/sponsors/upload-url', { content_type: file.type, content_length: file.size });
    const upload = new FormData();
    for (const [k, v] of Object.entries(presign.fields)) upload.append(k, v);
    upload.append('file', file);
    const res = await fetch(presign.url, { method: 'POST', body: upload });
    if (!res.ok) throw new Error(`upload failed (${res.status})`);
    return presign.asset_key;
  };

  const openEditSponsor = (s) => {
    editingSponsor.value = s;
    editSponsorName.value = s.name ?? '';
    editSponsorTier.value = s.tier || 'banner';
    editSponsorClick.value = s.click_url ?? '';
    editSponsorSec.value = String(Math.max(1, Math.round((s.display_ms || 10000) / 1000)));
    editSponsorActive.value = s.active !== false;
    editSponsorDialog.current?.showModal();
  };

  const saveSponsor = async (e) => {
    e.preventDefault();
    const s = editingSponsor.value;
    if (!s) return;
    const f = new FormData(e.currentTarget);
    const file = f.get('asset');
    error.value = '';
    try {
      let assetKey = s.asset_key;
      if (file && file.size > 0) {
        assetKey = await uploadSponsorFile(file);
      }
      const sec = Math.min(120, Math.max(1, Number(editSponsorSec.value) || 10));
      await post('/api/sponsors', {
        sponsor_id: s.sponsor_id,
        name: editSponsorName.value.trim(),
        tier: editSponsorTier.value,
        asset_key: assetKey,
        click_url: editSponsorClick.value.trim(),
        display_ms: sec * 1000,
        active: editSponsorActive.value,
      });
      await reloadSponsors();
      editSponsorDialog.current?.close();
    } catch (err) {
      error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
    }
  };

  const createBout = guard(async (f) => {
    await post('/api/bouts', {
      home_team_id: f.get('home'), away_team_id: f.get('away'), title: f.get('title'), venue: f.get('venue'),
      event_date: f.get('date'), sanctioning_body: f.get('body'), sponsor_ids: f.getAll('sponsor'),
      ruleset_id: newRuleset.value.presetId,
      ruleset_overrides: rulesetOverrides(presets.value, newRuleset.value.presetId, newRuleset.value.rules),
    });
    await reloadBouts();
    newRuleset.value = { presetId: STANDARD_PRESET_ID, rules: null };
  });

  const createSponsor = guard(async (f) => {
    const assetKey = await uploadSponsorFile(f.get('asset'));
    await post('/api/sponsors', {
      name: f.get('name'), tier: f.get('tier'), asset_key: assetKey, click_url: f.get('click') || undefined, active: true,
    });
    await reloadSponsors();
  });

  const deleteTeam = async (id) => {
    error.value = '';
    try {
      await api(`/api/teams/${id}`, { method: 'DELETE' });
      await reloadTeams();
    } catch (err) {
      error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
    }
  };

  const deleteBout = async (id) => {
    error.value = '';
    try {
      await api(`/api/bouts/${id}`, { method: 'DELETE' });
      const prefix = `jamline.token.${id}.`;
      for (let i = localStorage.length - 1; i >= 0; i--) {
        const k = localStorage.key(i);
        if (k?.startsWith(prefix)) localStorage.removeItem(k);
      }
      await reloadBouts();
    } catch (err) {
      error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
    }
  };

  const deleteSponsor = async (id) => {
    error.value = '';
    try {
      await api(`/api/sponsors/${id}`, { method: 'DELETE' });
      await reloadSponsors();
    } catch (err) {
      error.value = `${err.code ?? 'ERROR'}: ${err.message}`;
    }
  };

  const watchBout = (e) => {
    e.preventDefault();
    const code = new FormData(e.currentTarget).get('code').trim().toUpperCase();
    if (code) navigate(`/b/${code}`);
  };

  const logout = async () => {
    releaseAccountKeybindings();
    error.value = '';
    try {
      await post('/api/auth/logout');
    } catch {
      error.value = "Couldn't reach the server, so you're still signed in. Try again when you're back online.";
      return;
    }
    navigate('/login');
  };

  if (!me.value) return <main class="page"><p class="muted">Loading…</p>{error.value && <p class="error">{error.value}</p>}</main>;
  const teamName = (id) => teams.value.find((t) => t.team_id === id)?.name ?? id;
  const teamInUse = (id) => bouts.value.some((b) => !b.shared && (b.home_team_id === id || b.away_team_id === id));

  return (
    <main class="page dashboard">
      <header class="row dash-head">
        <div class="row">
          <img src="/icon.svg" alt="" width={34} height={34} style={{ borderRadius: '8px' }} />
          <h1>Dashboard</h1>
        </div>
        <div class="row">
          <a class="chip-link" href="/profile">{me.value.username}</a>
          <a class="chip-link" href="/docs/help/">Help</a>
          <button class="btn-compact" type="button" onClick={logout}>Sign out</button>
        </div>
      </header>
      {error.value && <p class="error" role="alert">{error.value}</p>}

      <form class="card row dash-watch" onSubmit={watchBout}>
        <label class="row">
          <span>Watch a bout</span>
          <input
            class="mono dash-watch-code"
            name="code"
            required
            minLength={6}
            maxLength={6}
            pattern="[2-9A-HJ-NP-Za-hj-np-z]{6}"
            autocomplete="off"
            placeholder="K7Q2MD"
          />
        </label>
        <button class="primary" type="submit">Watch bout</button>
      </form>

      <section class="card stack dash-section">
        <div class="row dash-section-head">
          <h2>Bouts</h2>
          <span class="badge">{bouts.value.length} total</span>
        </div>
        {bouts.value.length > 0 && (
          <ul class="stack list-reset">
            {bouts.value.map((b) => (
              <li key={b.bout_id} class="row dash-row">
                <div class="row">
                  <strong>{b.title || `${teamName(b.home_team_id)} vs ${teamName(b.away_team_id)}`}</strong>
                  <span class="badge mono">{b.short_code}</span>
                  <span class="badge">{b.status}</span>
                  {b.shared && <span class="badge">Shared HNSO</span>}
                </div>
                <div class="row">
                  <a class="chip-link" href={`/b/${b.short_code}/nso/hnso`}>Head NSO console</a>
                  <a class="chip-link" href={`/b/${b.short_code}`}>Scoreboard</a>
                  {!b.shared && (
                    <>
                      <button class="btn-compact" type="button" onClick={() => openEditBout(b)}>Edit</button>
                      <button
                        class="btn-compact danger"
                        type="button"
                        onClick={() => {
                          deletingBout.value = b;
                          deleteBoutDialog.current?.showModal();
                        }}
                      >
                        Delete
                      </button>
                    </>
                  )}
                </div>
              </li>
            ))}
          </ul>
        )}
        <form class="stack dash-form" onSubmit={createBout}>
          <h3>New bout</h3>
          <div class="dash-fields">
            <label class="stack"><span>Home</span><select name="home" required>{teams.value.map((t) => <option key={t.team_id} value={t.team_id}>{t.name}</option>)}</select></label>
            <label class="stack"><span>Away</span><select name="away" required>{teams.value.map((t) => <option key={t.team_id} value={t.team_id}>{t.name}</option>)}</select></label>
            <label class="stack"><span>Title</span><input name="title" maxLength={120} placeholder="e.g. Spring Showdown" /></label>
            <label class="stack"><span>Venue</span><input name="venue" maxLength={120} placeholder="e.g. Roller Dome" /></label>
            <label class="stack"><span>Date</span><input name="date" type="date" /></label>
            <label class="stack">
              <span>Sanctioning body</span>
              <input name="body" list="sanctioning-bodies" maxLength={64} placeholder="Optional (e.g. WFTDA)" />
              <datalist id="sanctioning-bodies">
                <option value="WFTDA" />
                <option value="MRDA" />
                <option value="JRDA" />
              </datalist>
            </label>
          </div>
          {presets.value.length > 0 && (
            <RulesetEditor
              presets={presets.value}
              presetId={newRuleset.value.presetId}
              rules={newRuleset.value.rules}
              onChange={(v) => (newRuleset.value = v)}
            />
          )}
          {sponsors.value.length > 0 && (
            <fieldset class="dash-sponsors-pick">
              <legend>Sponsors</legend>
              <div class="row">
                {sponsors.value.map((s) => (
                  <label key={s.sponsor_id} class="sponsor-chip">
                    <input type="checkbox" name="sponsor" value={s.sponsor_id} />
                    <span>{s.name}</span>
                    <span class="muted">({s.tier})</span>
                  </label>
                ))}
              </div>
            </fieldset>
          )}
          <div class="row">
            <button class="primary" type="submit" disabled={teams.value.length < 2}>Create bout</button>
            {teams.value.length < 2 && <span class="muted">Create at least 2 teams below to start a bout.</span>}
          </div>
        </form>
      </section>

      <div class="dash-two-col">
        <section class="card stack dash-section">
          <div class="row dash-section-head">
            <h2>Teams</h2>
            <span class="badge">{teams.value.length}</span>
          </div>
          {teams.value.length > 0 && (
            <ul class="stack list-reset">
              {teams.value.map((t) => {
                const inUse = teamInUse(t.team_id);
                return (
                  <li key={t.team_id} class="row dash-row">
                    <span><span class="swatch" style={{ background: t.color_hex }} /> <strong>{t.name}</strong> · {t.skaters?.length ?? 0} skaters</span>
                    <div class="row">
                      <button class="btn-compact" type="button" onClick={() => openEditTeam(t)}>Edit</button>
                      <button
                        class="btn-compact danger"
                        type="button"
                        disabled={inUse}
                        title={inUse ? 'Delete bouts using this team first' : undefined}
                        onClick={() => {
                          deletingTeam.value = t;
                          deleteTeamDialog.current?.showModal();
                        }}
                      >
                        Delete
                      </button>
                    </div>
                  </li>
                );
              })}
            </ul>
          )}
          <form class="stack dash-form" onSubmit={createTeam}>
            <h3>New team</h3>
            <div class="dash-fields">
              <label class="stack"><span>Name</span><input name="name" required maxLength={60} placeholder="e.g. Rink Rockets" /></label>
              <label class="stack">
                <span>Color</span>
                <span class="color-picker-wrap row">
                  <input name="color" type="color" value={teamColor.value} onInput={(e) => (teamColor.value = e.currentTarget.value)} />
                  <span class="mono muted">{teamColor.value}</span>
                </span>
              </label>
            </div>
            <label class="stack"><span>Roster (one skater per line: number name)</span><textarea name="roster" rows={6} placeholder={'12 Jamma Lamma\n404 Not Found'} /></label>
            <button class="primary" type="submit">Create team</button>
          </form>
        </section>

        <section class="card stack dash-section">
          <div class="row dash-section-head">
            <h2>Sponsors</h2>
            <div class="row">
              <a class="chip-link" href="/docs/help/sponsors.html">Placement guide</a>
              <span class="badge">{sponsors.value.length}</span>
            </div>
          </div>
          {sponsors.value.length > 0 && (
            <ul class="stack list-reset">
              {sponsors.value.map((s) => (
                <li key={s.sponsor_id} class="row dash-row">
                  <div class="row">
                    <img src={s.asset_url} alt="" width={56} height={28} style={{ objectFit: 'contain' }} />
                    <span>{s.name}</span>
                    <span class="badge">{s.tier}</span>
                    {!s.active && <span class="badge">paused</span>}
                  </div>
                  <div class="row">
                    <button class="btn-compact" type="button" onClick={() => openEditSponsor(s)}>Edit</button>
                    <button class="btn-compact danger" type="button" onClick={() => { deletingSponsor.value = s; deleteSponsorDialog.current?.showModal(); }}>Delete</button>
                  </div>
                </li>
              ))}
            </ul>
          )}
          <form class="stack dash-form" onSubmit={createSponsor}>
            <h3>New sponsor</h3>
            <div class="dash-fields">
              <label class="stack"><span>Name</span><input name="name" required maxLength={80} placeholder="e.g. Derby Diner" /></label>
              <label class="stack"><span>Tier</span><select name="tier">{tiers.map((t) => <option key={t}>{t}</option>)}</select></label>
            </div>
            <label class="stack"><span>Image (PNG, JPEG or WebP, up to 2 MB)</span><input name="asset" type="file" required accept="image/png,image/jpeg,image/webp" /></label>
            <label class="stack"><span>Link</span><input name="click" type="url" placeholder="https://example.com" /></label>
            <button class="primary" type="submit">Add sponsor</button>
          </form>
        </section>
      </div>

      <dialog
        ref={editTeamDialog}
        aria-labelledby="edit-team-title"
        onClose={(e) => {
          e.currentTarget.returnValue = '';
          editingTeam.value = null;
        }}
      >
        {editingTeam.value && (
          <form class="stack" onSubmit={saveTeam}>
            <h2 id="edit-team-title">Edit {editingTeam.value.name}</h2>
            <div class="dash-fields">
              <label class="stack">
                <span>Name</span>
                <input
                  name="name"
                  required
                  maxLength={64}
                  value={editTeamName.value}
                  onInput={(e) => (editTeamName.value = e.currentTarget.value)}
                />
              </label>
              <label class="stack">
                <span>Color</span>
                <span class="color-picker-wrap row">
                  <input
                    name="color"
                    type="color"
                    value={editTeamColor.value}
                    onInput={(e) => (editTeamColor.value = e.currentTarget.value)}
                  />
                  <span class="mono muted">{editTeamColor.value}</span>
                </span>
              </label>
            </div>
            <label class="stack">
              <span>Roster (one skater per line: number name)</span>
              <textarea
                name="roster"
                rows={8}
                value={editRosterText.value}
                onInput={(e) => (editRosterText.value = e.currentTarget.value)}
              />
            </label>
            <div class="row">
              <button type="button" onClick={() => editTeamDialog.current?.close()}>Cancel</button>
              <button class="primary" type="submit">Save team</button>
            </div>
          </form>
        )}
      </dialog>
      <dialog
        ref={editBoutDialog}
        aria-labelledby="edit-bout-title"
        onClose={(e) => {
          e.currentTarget.returnValue = '';
          editingBout.value = null;
        }}
      >
        {editingBout.value && (
          <form class="stack" onSubmit={saveBout}>
            <h2 id="edit-bout-title">Edit bout ({editingBout.value.short_code})</h2>
            <div class="dash-fields">
              <label class="stack">
                <span>Title</span>
                <input
                  name="title"
                  maxLength={120}
                  value={editBoutTitle.value}
                  onInput={(e) => (editBoutTitle.value = e.currentTarget.value)}
                />
              </label>
              <label class="stack">
                <span>Venue</span>
                <input
                  name="venue"
                  maxLength={120}
                  value={editBoutVenue.value}
                  onInput={(e) => (editBoutVenue.value = e.currentTarget.value)}
                />
              </label>
              <label class="stack">
                <span>Date</span>
                <input
                  name="date"
                  type="date"
                  value={editBoutDate.value}
                  onInput={(e) => (editBoutDate.value = e.currentTarget.value)}
                />
              </label>
              <label class="stack">
                <span>Sanctioning body</span>
                <input
                  name="body"
                  list="sanctioning-bodies"
                  maxLength={64}
                  value={editBoutBody.value}
                  onInput={(e) => (editBoutBody.value = e.currentTarget.value)}
                />
              </label>
            </div>
            {presets.value.length > 0 && (
              <RulesetEditor
                presets={presets.value}
                presetId={editBoutRuleset.value.presetId}
                rules={editBoutRuleset.value.rules}
                onChange={(v) => (editBoutRuleset.value = v)}
                readOnly={editingBout.value.status !== 'scheduled'}
              />
            )}
            {sponsors.value.length > 0 && (
              <fieldset class="dash-sponsors-pick">
                <legend>Sponsors</legend>
                <div class="row">
                  {sponsors.value.map((s) => (
                    <label key={s.sponsor_id} class="sponsor-chip">
                      <input
                        type="checkbox"
                        checked={editBoutSponsors.value.includes(s.sponsor_id)}
                        onChange={() => toggleEditBoutSponsor(s.sponsor_id)}
                      />
                      <span>{s.name}</span>
                      <span class="muted">({s.tier})</span>
                    </label>
                  ))}
                </div>
              </fieldset>
            )}
            <div class="row">
              <button type="button" onClick={() => editBoutDialog.current?.close()}>Cancel</button>
              <button class="primary" type="submit">Save bout</button>
            </div>
          </form>
        )}
      </dialog>
      <dialog
        ref={editSponsorDialog}
        aria-labelledby="edit-sponsor-title"
        onClose={(e) => {
          e.currentTarget.returnValue = '';
          editingSponsor.value = null;
        }}
      >
        {editingSponsor.value && (
          <form class="stack" onSubmit={saveSponsor}>
            <h2 id="edit-sponsor-title">Edit sponsor {editingSponsor.value.name}</h2>
            <div class="dash-fields">
              <label class="stack">
                <span>Name</span>
                <input
                  name="name"
                  required
                  maxLength={80}
                  value={editSponsorName.value}
                  onInput={(e) => (editSponsorName.value = e.currentTarget.value)}
                />
              </label>
              <label class="stack">
                <span>Tier</span>
                <select
                  name="tier"
                  value={editSponsorTier.value}
                  onChange={(e) => (editSponsorTier.value = e.currentTarget.value)}
                >
                  {tiers.map((t) => <option key={t} value={t}>{t}</option>)}
                </select>
              </label>
              <label class="stack">
                <span>Display duration (seconds)</span>
                <input
                  name="display_sec"
                  type="number"
                  min={1}
                  max={120}
                  required
                  value={editSponsorSec.value}
                  onInput={(e) => (editSponsorSec.value = e.currentTarget.value)}
                />
              </label>
              <label class="stack">
                <span>Link</span>
                <input
                  name="click"
                  type="url"
                  placeholder="https://example.com"
                  value={editSponsorClick.value}
                  onInput={(e) => (editSponsorClick.value = e.currentTarget.value)}
                />
              </label>
            </div>
            <label class="stack">
              <span>Replace image (optional — PNG, JPEG or WebP, up to 2 MB)</span>
              <input name="asset" type="file" accept="image/png,image/jpeg,image/webp" />
            </label>
            <label class="row">
              <input
                type="checkbox"
                checked={editSponsorActive.value}
                onChange={(e) => (editSponsorActive.value = e.currentTarget.checked)}
              />
              <span>Active (uncheck to pause this sponsor without deleting it)</span>
            </label>
            <div class="row">
              <button type="button" onClick={() => editSponsorDialog.current?.close()}>Cancel</button>
              <button class="primary" type="submit">Save sponsor</button>
            </div>
          </form>
        )}
      </dialog>
      <dialog
        ref={deleteTeamDialog}
        aria-labelledby="delete-team-title"
        onClose={(e) => {
          e.currentTarget.returnValue = '';
          deletingTeam.value = null;
        }}
      >
        {deletingTeam.value && (
          <form method="dialog" class="stack">
            <h2 id="delete-team-title">Delete team {deletingTeam.value.name}?</h2>
            <p class="muted">This removes the team and its saved roster. This cannot be undone.</p>
            <div class="row">
              <button type="submit" value="cancel" autoFocus>Cancel</button>
              <button class="danger" type="submit" value="confirm" onClick={() => void deleteTeam(deletingTeam.value.team_id)}>
                Delete team
              </button>
            </div>
          </form>
        )}
      </dialog>
      <dialog
        ref={deleteBoutDialog}
        aria-labelledby="delete-bout-title"
        onClose={(e) => {
          e.currentTarget.returnValue = '';
          deletingBout.value = null;
        }}
      >
        {deletingBout.value && (
          <form method="dialog" class="stack">
            <h2 id="delete-bout-title">
              Delete bout {deletingBout.value.title || `${teamName(deletingBout.value.home_team_id)} vs ${teamName(deletingBout.value.away_team_id)}`}?
            </h2>
            <p class="muted">
              This permanently deletes the bout ({deletingBout.value.short_code}), its scores, penalties, lineups, role locks, and any exported StatsBook. Saved teams are kept. This cannot be undone.
            </p>
            <div class="row">
              <button type="submit" value="cancel" autoFocus>Cancel</button>
              <button class="danger" type="submit" value="confirm" onClick={() => void deleteBout(deletingBout.value.bout_id)}>
                Delete bout
              </button>
            </div>
          </form>
        )}
      </dialog>
      <dialog ref={deleteSponsorDialog} aria-label="confirm delete sponsor">
        {deletingSponsor.value && (
          <form method="dialog" class="stack">
            <h2>Delete sponsor {deletingSponsor.value.name}?</h2>
            <p class="muted">This removes the sponsor from your library.</p>
            <div class="row">
              <button type="submit" value="cancel">Cancel</button>
              <button class="danger" type="submit" value="confirm" onClick={() => void deleteSponsor(deletingSponsor.value.sponsor_id)}>Delete</button>
            </div>
          </form>
        )}
      </dialog>
    </main>
  );
}
