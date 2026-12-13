import { useEffect, useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { post } from '../state/api.js';
import { navigate } from '../state/navigation.js';
import { attachFormValidationAria, syncFieldAria } from '../state/formAria.js';
import { authenticateWithPasskey, getPasskeyCapabilities } from '../state/passkeys.js';
import '../styles/layout.css';

const MODE_HEADINGS = {
  login: 'Head NSO sign-in',
  register: 'Create a Head NSO account',
  recover: 'Recover your account',
};

const SUBMIT_LABELS = {
  login: 'Sign in',
  register: 'Create account',
  recover: 'Reset password and sign in',
};

function passkeyErrorMessage(err) {
  if (err?.status === 404) return 'That passkey is no longer registered for this account.';
  return err?.message || 'Passkey sign-in failed.';
}

async function submitAuthForm(mode, f) {
  if (mode === 'register') {
    return post('/api/auth/register', {
      username: f.get('username'),
      password: f.get('password'),
      password_confirm: f.get('password_confirm'),
    });
  }
  if (mode === 'recover') {
    return post('/api/auth/recover', {
      username: f.get('username'),
      recovery_code: f.get('recovery_code'),
      new_password: f.get('password'),
      new_password_confirm: f.get('password_confirm'),
    });
  }
  return post('/api/auth/login', {
    username: f.get('username'),
    password: f.get('password'),
  });
}

export function Login() {
  const initialMode = new URLSearchParams(window.location.search).get('mode');
  const mode = useSignal(initialMode === 'register' || initialMode === 'recover' ? initialMode : 'login');
  const error = useSignal('');
  const showPassword = useSignal(false);
  const passkeyCaps = useSignal({ supported: false, platformAuthenticator: false, conditionalGet: false });
  const passkeyBusy = useSignal(false);
  const formRef = useRef(null);
  const passwordRef = useRef(null);
  const confirmRef = useRef(null);
  const abortRef = useRef(null);

  const syncConfirmValidity = () => {
    const pw = passwordRef.current;
    const confirm = confirmRef.current;
    if (!pw || !confirm) return;
    if (confirm.value && confirm.value !== pw.value) {
      confirm.setCustomValidity('Passwords do not match.');
    } else {
      confirm.setCustomValidity('');
    }
    syncFieldAria(confirm);
  };

  useEffect(() => attachFormValidationAria(formRef.current), [mode.value]);

  const mountedRef = useRef(true);
  const retryTimerRef = useRef(null);

  const startConditionalAutofill = async () => {
    clearTimeout(retryTimerRef.current);
    const caps = await getPasskeyCapabilities();
    if (!mountedRef.current) return;
    passkeyCaps.value = caps;
    if (mode.value !== 'login' || !caps.conditionalGet) return;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    try {
      const user = await authenticateWithPasskey({ mediation: 'conditional', signal: controller.signal });
      if (user && mountedRef.current) navigate('/dashboard');
    } catch (err) {
      if (controller.signal.aborted || !mountedRef.current) return;
      error.value = passkeyErrorMessage(err);
      retryTimerRef.current = setTimeout(() => {
        if (mountedRef.current && mode.value === 'login') void startConditionalAutofill();
      }, 1500);
    }
  };

  useEffect(() => {
    mountedRef.current = true;
    void startConditionalAutofill();
    return () => {
      mountedRef.current = false;
      clearTimeout(retryTimerRef.current);
      abortRef.current?.abort();
    };
  }, [mode.value]);

  const signInWithPasskey = async () => {
    error.value = '';
    passkeyBusy.value = true;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    try {
      const user = await authenticateWithPasskey({ signal: controller.signal });
      if (user) {
        navigate('/dashboard');
        return;
      }
      void startConditionalAutofill();
    } catch (err) {
      error.value = passkeyErrorMessage(err);
      void startConditionalAutofill();
    } finally {
      passkeyBusy.value = false;
    }
  };

  const switchMode = (next) => {
    error.value = '';
    showPassword.value = false;
    mode.value = next;
  };

  const submit = async (e) => {
    e.preventDefault();
    syncConfirmValidity();
    const form = e.currentTarget;
    if (!form.reportValidity()) return;
    const f = new FormData(form);
    error.value = '';
    try {
      await submitAuthForm(mode.value, f);
      navigate('/dashboard');
    } catch (err) {
      if (err.status === 401) {
        error.value = mode.value === 'recover' ? 'Wrong username or recovery code.' : 'Wrong username or password.';
      } else {
        error.value = err.message;
      }
    }
  };

  const isLogin = mode.value === 'login';
  const isRegister = mode.value === 'register';
  const isRecover = mode.value === 'recover';
  const heading = MODE_HEADINGS[mode.value];
  const pwType = showPassword.value ? 'text' : 'password';

  return (
    <main class="page auth-page">
      <p class="muted"><a href="/">← Back to bout.day</a></p>
      <h1 id="auth-heading">{heading}</h1>

      <form key={mode.value} ref={formRef} class="card stack" onSubmit={submit}>
        {isRegister && (
          <div class="notice stack" role="note" style={{ gap: '0.25rem' }}>
            <strong>We don’t want your Personal Information.</strong>
            <span>
              Pick any handle (for example, <code>DerbyName@League</code>)—no email address needed. We never collect, verify, or send email, so save your recovery codes in Account &amp; Security after signing up.
            </span>
          </div>
        )}

        <div class="field stack">
          <label htmlFor="auth-username">Username</label>
          <span id="auth-username-hint" class="field-hint">
            {isRegister
              ? '3+ characters (letters, numbers, ., _, -, +). No spaces.'
              : 'Your handle (or the email you previously signed up with).'}
          </span>
          <input
            id="auth-username"
            name="username"
            type="text"
            required
            minLength={3}
            maxLength={254}
            pattern="[A-Za-z0-9._@+\-]{3,254}"
            spellcheck="false"
            autoCapitalize="none"
            enterKeyHint="next"
            placeholder={isRegister ? 'e.g. DerbyName@League' : undefined}
            autocomplete={isLogin ? 'username webauthn' : 'username'}
            autofocus={isLogin}
            aria-describedby="auth-username-hint"
            data-error="auth-username-error"
          />
          <div id="auth-username-error" class="field-error">
            <span role="img" aria-label="Error">⚠</span> Enter a username of at least 3 characters with no spaces.
          </div>
        </div>

        {isRecover && (
          <div class="field stack">
            <label htmlFor="recover-code">One-time recovery code</label>
            <span id="recover-code-hint" class="field-hint">Format: XXXX-XXXX-XXXX (saved from your profile)</span>
            <input
              id="recover-code"
              name="recovery_code"
              type="text"
              required
              spellcheck="false"
              autocomplete="one-time-code"
              placeholder="XXXX-XXXX-XXXX"
              class="mono"
              aria-describedby="recover-code-hint"
              data-error="recover-code-error"
            />
            <div id="recover-code-error" class="field-error">
              <span role="img" aria-label="Error">⚠</span> Enter one of your saved recovery codes.
            </div>
          </div>
        )}

        <div class="field stack">
          <label htmlFor="auth-password">{isRecover ? 'New password' : 'Password'}</label>
          {!isLogin && (
            <span id="auth-password-hint" class="field-hint">At least 12 characters.</span>
          )}
          <div class="pw-row">
            <input
              ref={passwordRef}
              id="auth-password"
              name="password"
              type={pwType}
              required
              minLength={isLogin ? 1 : 12}
              maxLength={256}
              enterKeyHint={isLogin ? 'done' : 'next'}
              autocomplete={isLogin ? 'current-password' : 'new-password'}
              aria-describedby={!isLogin ? 'auth-password-hint' : undefined}
              data-error="auth-password-error"
              onInput={syncConfirmValidity}
            />
            <button
              type="button"
              class="btn-compact"
              aria-pressed={showPassword.value}
              onClick={() => (showPassword.value = !showPassword.value)}
            >
              {showPassword.value ? 'Hide' : 'Show'}
            </button>
          </div>
          <div id="auth-password-error" class="field-error">
            <span role="img" aria-label="Error">⚠</span> {isLogin ? 'Enter your password.' : 'Password must be at least 12 characters.'}
          </div>
        </div>

        {!isLogin && (
          <div class="field stack">
            <label htmlFor="auth-password-confirm">{isRecover ? 'Confirm new password' : 'Confirm password'}</label>
            <input
              ref={confirmRef}
              id="auth-password-confirm"
              name="password_confirm"
              type={pwType}
              required
              minLength={12}
              maxLength={256}
              enterKeyHint="done"
              autocomplete="new-password"
              data-error="auth-confirm-error"
              onInput={syncConfirmValidity}
            />
            <div id="auth-confirm-error" class="field-error">
              <span role="img" aria-label="Error">⚠</span> Passwords must match.
            </div>
          </div>
        )}

        {error.value && <p class="error" role="alert">{error.value}</p>}

        <button class="primary" type="submit">
          {SUBMIT_LABELS[mode.value]}
        </button>

        {isLogin && passkeyCaps.value.supported && (
          <button type="button" disabled={passkeyBusy.value} onClick={signInWithPasskey}>
            {passkeyBusy.value ? 'Waiting for passkey…' : 'Sign in with passkey'}
          </button>
        )}
      </form>

      <div class="row auth-links">
        {isLogin && (
          <>
            <button type="button" onClick={() => switchMode('register')}>Create an account</button>
            <button type="button" onClick={() => switchMode('recover')}>Forgot password?</button>
          </>
        )}
        {isRegister && (
          <button type="button" onClick={() => switchMode('login')}>I already have an account</button>
        )}
        {isRecover && (
          <button type="button" onClick={() => switchMode('login')}>Back to sign in</button>
        )}
      </div>
    </main>
  );
}
