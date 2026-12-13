import { useEffect, useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { api, get, post, put } from '../state/api.js';
import { navigate } from '../state/navigation.js';
import { StatsbookTemplateSettings } from '../components/StatsbookTemplateSettings.jsx';
import { ShortcutsButton } from '../components/KeybindingsDialog.jsx';
import { releaseAccountKeybindings, syncAccountKeybindings } from '../state/keybindings.js';
import { attachFormValidationAria, syncFieldAria } from '../state/formAria.js';
import {
  aaguidProviderName,
  getPasskeyCapabilities,
  registerPasskey,
  signalAllAcceptedCredentials,
  signalCurrentUserDetails,
} from '../state/passkeys.js';
import '../styles/layout.css';

function formatDate(iso) {
  if (!iso) return 'Never';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return 'Unknown';
  return d.toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' });
}

export function Profile() {
  const me = useSignal(null);
  const error = useSignal('');
  const notice = useSignal('');

  const passkeys = useSignal([]);
  const rpId = useSignal('');
  const passkeyUserId = useSignal('');
  const passkeyCaps = useSignal({ supported: false, platformAuthenticator: false, conditionalGet: false });
  const passkeyLabel = useSignal('');
  const passkeyBusy = useSignal(false);
  const renaming = useSignal(null);
  const renameText = useSignal('');
  const deleting = useSignal(null);
  const deleteDialog = useRef(null);

  const recoveryRemaining = useSignal(0);
  const generatedCodes = useSignal([]);
  const copiedCodes = useSignal(false);
  const regenDialog = useRef(null);

  const showPw = useSignal(false);
  const pwFormRef = useRef(null);
  const newPwRef = useRef(null);
  const confirmPwRef = useRef(null);

  const usernameInput = useSignal('');
  const usernameBusy = useSignal(false);

  const deleteConfirm = useSignal('');
  const deletingAccount = useSignal(false);
  const deleteAccountDialog = useRef(null);

  const syncPwConfirm = () => {
    const pw = newPwRef.current;
    const confirm = confirmPwRef.current;
    if (!pw || !confirm) return;
    if (confirm.value && confirm.value !== pw.value) {
      confirm.setCustomValidity('Passwords do not match.');
    } else {
      confirm.setCustomValidity('');
    }
    syncFieldAria(confirm);
  };

  const loadPasskeys = async (syncSignal = true) => {
    const res = await get('/api/auth/passkeys');
    rpId.value = res.rp_id || '';
    passkeyUserId.value = res.user_id || '';
    passkeys.value = res.passkeys || [];
    if (syncSignal) {
      await signalAllAcceptedCredentials(rpId.value, passkeyUserId.value, passkeys.value);
    }
  };

  const loadRecoveryCount = async () => {
    const res = await get('/api/auth/recovery-codes');
    recoveryRemaining.value = res.remaining ?? 0;
  };

  useEffect(() => {
    let active = true;
    getPasskeyCapabilities()
      .then((caps) => {
        if (active) passkeyCaps.value = caps;
      })
      .catch((err) => console.warn('Could not check passkey support:', err));
    get('/api/auth/me')
      .then((u) => {
        if (!active) return;
        me.value = u;
        usernameInput.value = u.username || '';
        void syncAccountKeybindings();
        return Promise.all([loadPasskeys(true), loadRecoveryCount()]);
      })
      .catch((err) => {
        if (!active) return;
        if (err.status === 401) {
          releaseAccountKeybindings();
          navigate('/login');
        } else error.value = err.message;
      });
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => attachFormValidationAria(pwFormRef.current), [me.value]);

  const addPasskey = async (e) => {
    e.preventDefault();
    error.value = '';
    notice.value = '';
    passkeyBusy.value = true;
    try {
      const created = await registerPasskey(passkeyLabel.value);
      if (created) {
        passkeyLabel.value = '';
        await loadPasskeys(true);
        notice.value = `Passkey "${created.name}" added.`;
      }
    } catch (err) {
      error.value = err.message || 'Could not register passkey.';
    } finally {
      passkeyBusy.value = false;
    }
  };

  const saveRename = async (e) => {
    e.preventDefault();
    const pk = renaming.value;
    if (!pk) return;
    error.value = '';
    notice.value = '';
    try {
      await put(`/api/auth/passkeys/${encodeURIComponent(pk.id)}`, { name: renameText.value.trim() });
      renaming.value = null;
      await loadPasskeys(false);
      notice.value = 'Passkey renamed.';
    } catch (err) {
      error.value = err.message;
    }
  };

  const confirmDeletePasskey = async () => {
    const pk = deleting.value;
    if (!pk) return;
    error.value = '';
    notice.value = '';
    try {
      await api(`/api/auth/passkeys/${encodeURIComponent(pk.id)}`, { method: 'DELETE' });
      deleting.value = null;
      await loadPasskeys(true);
      notice.value = 'Passkey removed.';
    } catch (err) {
      error.value = err.message;
    }
  };

  const doRegenerateCodes = async () => {
    error.value = '';
    notice.value = '';
    copiedCodes.value = false;
    try {
      const res = await post('/api/auth/recovery-codes/regenerate');
      generatedCodes.value = res.codes || [];
      recoveryRemaining.value = res.remaining ?? generatedCodes.value.length;
      notice.value = 'New recovery codes generated. Save them somewhere safe now—they will not be shown again.';
    } catch (err) {
      error.value = err.message;
    }
  };

  const requestRegenerateCodes = () => {
    if (recoveryRemaining.value > 0) {
      regenDialog.current?.showModal();
    } else {
      void doRegenerateCodes();
    }
  };

  const copyRecoveryCodes = async () => {
    try {
      await navigator.clipboard.writeText(generatedCodes.value.join('\n'));
      copiedCodes.value = true;
    } catch {
      error.value = 'Could not copy to clipboard; select and copy the codes manually.';
    }
  };

  const changePassword = async (e) => {
    e.preventDefault();
    syncPwConfirm();
    const form = e.currentTarget;
    if (!form.reportValidity()) return;
    const f = new FormData(form);
    error.value = '';
    notice.value = '';
    try {
      await post('/api/auth/password', {
        current_password: f.get('current_password'),
        new_password: f.get('new_password'),
        new_password_confirm: f.get('new_password_confirm'),
      });
      form.reset();
      confirmPwRef.current?.setCustomValidity('');
      notice.value = 'Password updated.';
    } catch (err) {
      error.value = err.status === 401 ? 'Current password is incorrect.' : err.message;
    }
  };

  const updateUsername = async (e) => {
    e.preventDefault();
    if (!me.value || usernameBusy.value) return;
    const next = usernameInput.value.trim();
    if (!next) return;
    error.value = '';
    notice.value = '';
    usernameBusy.value = true;
    try {
      const updated = await put('/api/auth/username', { username: next });
      me.value = updated;
      usernameInput.value = updated.username;
      await signalCurrentUserDetails(rpId.value, passkeyUserId.value, updated.username, updated.username);
      notice.value = `Username updated to "${updated.username}".`;
    } catch (err) {
      error.value = err.message || 'Could not update username.';
    } finally {
      usernameBusy.value = false;
    }
  };

  const confirmDeleteAccount = async (e) => {
    e.preventDefault();
    if (!me.value || deletingAccount.value) return;
    error.value = '';
    notice.value = '';
    deletingAccount.value = true;
    try {
      await api('/api/auth/me', { method: 'DELETE', body: { confirm_username: deleteConfirm.value.trim() } });
      await signalAllAcceptedCredentials(rpId.value, passkeyUserId.value, []);
      for (let i = localStorage.length - 1; i >= 0; i--) {
        const k = localStorage.key(i);
        if (k?.startsWith('jamline.')) localStorage.removeItem(k);
      }
      deleteAccountDialog.current?.close();
      releaseAccountKeybindings();
      navigate('/login');
    } catch (err) {
      error.value = err.message || 'Could not delete account.';
      deleteAccountDialog.current?.close();
    } finally {
      deletingAccount.value = false;
    }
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

  if (!me.value) {
    return (
      <main class="page profile-page">
        <p class="muted">Loading…</p>
        {error.value && <p class="error" role="alert">{error.value}</p>}
      </main>
    );
  }

  const canCreatePasskey = passkeyCaps.value.supported;

  return (
    <main class="page profile-page">
      <header class="row dash-head">
        <div class="row">
          <a class="chip-link" href="/dashboard">← Dashboard</a>
          <h1>Account &amp; Security</h1>
        </div>
        <div class="row">
          <span class="muted">{me.value.username}</span>
          <button class="btn-compact" type="button" onClick={logout}>Sign out</button>
        </div>
      </header>

      {error.value && <p class="error" role="alert">{error.value}</p>}
      {notice.value && <output class="notice">{notice.value}</output>}

      <section class="card stack">
        <h2>Username</h2>
        <p class="muted">
          We don’t want your Personal Information—bout.day never sends or requires email. Use any handle like <code>DerbyName@League</code> (if you signed up earlier with an email address, you can switch away from it here).
        </p>
        <form class="row" onSubmit={updateUsername}>
          <label class="visually-hidden" htmlFor="account-username">Username</label>
          <input
            id="account-username"
            type="text"
            required
            minLength={3}
            maxLength={254}
            pattern="[A-Za-z0-9._@+\-]{3,254}"
            spellcheck="false"
            autoCapitalize="none"
            value={usernameInput.value}
            onInput={(e) => (usernameInput.value = e.currentTarget.value)}
          />
          <button
            class="primary"
            type="submit"
            disabled={usernameBusy.value || usernameInput.value.trim().toLowerCase() === me.value.username.toLowerCase()}
          >
            {usernameBusy.value ? 'Saving…' : 'Update username'}
          </button>
        </form>
      </section>

      <section class="card stack">
        <div class="row dash-section-head">
          <h2>Passkeys</h2>
          <span class="badge">{passkeys.value.length} registered</span>
        </div>
        <p class="muted">
          Add a passkey (Touch ID, Face ID, Windows Hello, password manager, or security key) to sign in without typing your password.
        </p>

        {passkeys.value.length === 0 ? (
          <p class="muted">No passkeys registered yet.</p>
        ) : (
          <ul class="stack list-reset">
            {passkeys.value.map((pk) => {
              const provider = aaguidProviderName(pk.aaguid);
              const isRenaming = renaming.value?.id === pk.id;
              return (
                <li key={pk.id} class="row dash-row">
                  <div class="stack" style={{ gap: '0.2rem' }}>
                    {isRenaming ? (
                      <form class="row" onSubmit={saveRename}>
                        <label class="visually-hidden" htmlFor={`rename-${pk.id}`}>Passkey name</label>
                        <input
                          id={`rename-${pk.id}`}
                          type="text"
                          required
                          pattern=".*\S.*"
                          maxLength={80}
                          value={renameText.value}
                          onInput={(e) => (renameText.value = e.currentTarget.value)}
                        />
                        <button class="btn-compact primary" type="submit">Save</button>
                        <button class="btn-compact" type="button" onClick={() => (renaming.value = null)}>Cancel</button>
                      </form>
                    ) : (
                      <div class="row">
                        <strong>{pk.name}</strong>
                        {provider && provider !== pk.name && <span class="badge">{provider}</span>}
                      </div>
                    )}
                    <span class="muted" style={{ fontSize: '0.85rem' }}>
                      Added {formatDate(pk.created_at)} · Last used {formatDate(pk.last_used_at)}
                    </span>
                  </div>
                  {!isRenaming && (
                    <div class="row">
                      <button
                        class="btn-compact"
                        type="button"
                        onClick={() => {
                          renaming.value = pk;
                          renameText.value = pk.name;
                        }}
                      >
                        Rename
                      </button>
                      <button
                        class="btn-compact danger"
                        type="button"
                        onClick={() => {
                          deleting.value = pk;
                          deleteDialog.current?.showModal();
                        }}
                      >
                        Delete
                      </button>
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        )}

        {canCreatePasskey ? (
          <form class="row" onSubmit={addPasskey}>
            <label class="visually-hidden" htmlFor="passkey-label">Passkey label (optional)</label>
            <input
              id="passkey-label"
              type="text"
              maxLength={80}
              placeholder="Optional label (e.g. Work laptop)"
              value={passkeyLabel.value}
              onInput={(e) => (passkeyLabel.value = e.currentTarget.value)}
            />
            <button class="primary" type="submit" disabled={passkeyBusy.value}>
              {passkeyBusy.value ? 'Waiting for authenticator…' : 'Add passkey'}
            </button>
          </form>
        ) : (
          <p class="muted">
            Passkey registration is unavailable in this browser or context (HTTPS or localhost with a WebAuthn authenticator is required).
          </p>
        )}
      </section>

      <section class="card stack">
        <div class="row dash-section-head">
          <h2>Account recovery codes</h2>
          <span class="badge">{recoveryRemaining.value} remaining</span>
        </div>
        <p class="muted">
          One-time recovery codes let you reset your password and regain access to your account from the sign-in page if you forget your password or lose a passkey.
        </p>

        {recoveryRemaining.value === 0 && generatedCodes.value.length === 0 && (
          <p class="error">You have no active recovery codes. Generate a set now and store them in a password manager or safe place.</p>
        )}

        {generatedCodes.value.length > 0 && (
          <div class="stack">
            <ul class="recovery-grid list-reset" aria-label="One-time recovery codes">
              {generatedCodes.value.map((code) => (
                <li key={code} class="mono recovery-code">{code}</li>
              ))}
            </ul>
            <div class="row">
              <button type="button" onClick={copyRecoveryCodes}>
                {copiedCodes.value ? 'Copied!' : 'Copy all codes'}
              </button>
              <span class="muted">Each code works once. Store them now—they cannot be viewed again.</span>
            </div>
          </div>
        )}

        <div class="row">
          <button class="primary" type="button" onClick={requestRegenerateCodes}>
            {recoveryRemaining.value > 0 ? 'Regenerate recovery codes' : 'Generate recovery codes'}
          </button>
        </div>
      </section>

      <StatsbookTemplateSettings />

      <section id="keyboard-shortcuts" class="card stack" aria-labelledby="keyboard-shortcuts-heading">
        <h2 id="keyboard-shortcuts-heading">Keyboard shortcuts</h2>
        <p class="muted">
          Remap SBO clock and SK score keys for Master Control and the dedicated stations, including F13–F24 from Stream Decks and macro pads.
          Your shortcuts follow this account; export a JSON file to hand the same layout to volunteer laptops.
        </p>
        <div class="row">
          <ShortcutsButton label="Edit shortcuts" class="primary" />
        </div>
      </section>

      <section class="card stack">
        <h2>Change password</h2>
        <form ref={pwFormRef} class="stack" onSubmit={changePassword}>
          <div class="field stack">
            <label htmlFor="current-password">Current password</label>
            <input
              id="current-password"
              name="current_password"
              type={showPw.value ? 'text' : 'password'}
              required
              autocomplete="current-password"
              data-error="current-pw-error"
            />
            <div id="current-pw-error" class="field-error">
              <span role="img" aria-label="Error">⚠</span> Enter your current password.
            </div>
          </div>

          <div class="field stack">
            <label htmlFor="new-password">New password</label>
            <span id="new-pw-hint" class="field-hint">At least 12 characters.</span>
            <input
              ref={newPwRef}
              id="new-password"
              name="new_password"
              type={showPw.value ? 'text' : 'password'}
              required
              minLength={12}
              maxLength={256}
              autocomplete="new-password"
              aria-describedby="new-pw-hint"
              data-error="new-pw-error"
              onInput={syncPwConfirm}
            />
            <div id="new-pw-error" class="field-error">
              <span role="img" aria-label="Error">⚠</span> New password must be at least 12 characters.
            </div>
          </div>

          <div class="field stack">
            <label htmlFor="new-password-confirm">Confirm new password</label>
            <input
              ref={confirmPwRef}
              id="new-password-confirm"
              name="new_password_confirm"
              type={showPw.value ? 'text' : 'password'}
              required
              minLength={12}
              maxLength={256}
              autocomplete="new-password"
              data-error="confirm-pw-error"
              onInput={syncPwConfirm}
            />
            <div id="confirm-pw-error" class="field-error">
              <span role="img" aria-label="Error">⚠</span> Passwords must match.
            </div>
          </div>

          <div class="row">
            <button class="primary" type="submit">Update password</button>
            <button
              type="button"
              class="btn-compact"
              aria-pressed={showPw.value}
              onClick={() => (showPw.value = !showPw.value)}
            >
              {showPw.value ? 'Hide passwords' : 'Show passwords'}
            </button>
          </div>
        </form>
      </section>

      <section class="card stack">
        <h2>Delete account</h2>
        <p class="muted">
          Permanently delete your profile and all data owned by this account: username, credentials, passkeys, recovery codes, StatsBook template, teams, rosters, sponsors, bouts, and co-HNSO links. This cannot be undone.
        </p>
        <div class="row">
          <button
            class="danger"
            type="button"
            onClick={() => {
              deleteConfirm.value = '';
              deleteAccountDialog.current?.showModal();
            }}
          >
            Delete account
          </button>
        </div>
      </section>

      <dialog
        ref={deleteAccountDialog}
        aria-labelledby="delete-account-title"
        onClose={(e) => {
          e.currentTarget.returnValue = '';
          deleteConfirm.value = '';
        }}
      >
        <form class="stack" onSubmit={confirmDeleteAccount}>
          <h2 id="delete-account-title">Delete your account permanently?</h2>
          <p class="muted">
            All bouts, teams, rosters, sponsors, passkeys, recovery codes, and your uploaded StatsBook template will be permanently erased.
          </p>
          <div class="field stack">
            <label htmlFor="confirm-delete-username">Type your username ({me.value.username}) to confirm</label>
            <input
              id="confirm-delete-username"
              type="text"
              required
              autocomplete="off"
              placeholder={me.value.username}
              value={deleteConfirm.value}
              onInput={(e) => (deleteConfirm.value = e.currentTarget.value)}
            />
          </div>
          <div class="row">
            <button type="button" onClick={() => deleteAccountDialog.current?.close()}>Cancel</button>
            <button
              class="danger"
              type="submit"
              disabled={deletingAccount.value || deleteConfirm.value.trim().toLowerCase() !== me.value.username.toLowerCase()}
            >
              {deletingAccount.value ? 'Deleting…' : 'Permanently delete account'}
            </button>
          </div>
        </form>
      </dialog>

      <dialog ref={deleteDialog} aria-label="confirm delete passkey" onClose={() => (deleting.value = null)}>
        {deleting.value && (
          <form method="dialog" class="stack">
            <h2>Delete passkey {deleting.value.name}?</h2>
            <p class="muted">You will no longer be able to sign in with this passkey.</p>
            <div class="row">
              <button type="submit" value="cancel">Cancel</button>
              <button class="danger" type="submit" value="confirm" onClick={() => void confirmDeletePasskey()}>Delete</button>
            </div>
          </form>
        )}
      </dialog>

      <dialog ref={regenDialog} aria-label="confirm regenerate recovery codes">
        <form method="dialog" class="stack">
          <h2>Regenerate recovery codes?</h2>
          <p class="muted">Your {recoveryRemaining.value} existing unused recovery codes will immediately stop working.</p>
          <div class="row">
            <button type="submit" value="cancel">Cancel</button>
            <button class="primary" type="submit" value="confirm" onClick={() => void doRegenerateCodes()}>Regenerate</button>
          </div>
        </form>
      </dialog>
    </main>
  );
}
