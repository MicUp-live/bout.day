import { useSignal } from '@preact/signals';
import { post } from '../state/api.js';
import { navigate } from '../main.jsx';

export function Login() {
  const mode = useSignal('login');
  const error = useSignal('');
  const submit = async (e) => {
    e.preventDefault();
    const f = new FormData(e.currentTarget);
    error.value = '';
    try {
      await post(`/api/auth/${mode.value}`, { email: f.get('email'), password: f.get('password') });
      navigate('/dashboard');
    } catch (err) {
      error.value = err.status === 401 ? 'Wrong email or password.' : err.message;
    }
  };
  const register = mode.value === 'register';
  return (
    <main class="page">
      <p class="muted"><a href="/">← Back to bout.day</a></p>
      <h1>{register ? 'Create a Head NSO account' : 'Head NSO sign-in'}</h1>
      <form class="card" onSubmit={submit}>
        <label class="stack">
          <span>Email</span>
          <input name="email" type="email" required autocomplete="username" />
        </label>
        <label class="stack">
          <span>Password</span>
          <input name="password" type="password" required minLength={register ? 12 : 1} autocomplete={register ? 'new-password' : 'current-password'} />
        </label>
        {error.value && <p class="error" role="alert">{error.value}</p>}
        <button class="primary" type="submit">{register ? 'Create account' : 'Sign in'}</button>
      </form>
      <button type="button" onClick={() => (mode.value = register ? 'login' : 'register')}>
        {register ? 'I already have an account' : 'Create an account'}
      </button>
    </main>
  );
}
