import { useSignal } from '@preact/signals';
import { api, ApiError, me, type User } from '../api.ts';
import { BrandMark, Icon } from '../ui.tsx';
import { lang, tr } from '../i18n.ts';

export function LoginPage() {
  const email = useSignal('');
  const password = useSignal('');
  const show = useSignal(false);
  const busy = useSignal(false);
  const error = useSignal<{ title: string; text: string } | null>(null);

  const submit = async (e: Event) => {
    e.preventDefault();
    busy.value = true;
    error.value = null;
    try {
      me.value = await api<User>('/api/auth/login', {
        method: 'POST',
        body: JSON.stringify({ email: email.value, password: password.value }),
      });
    } catch (err) {
      const status = err instanceof ApiError ? err.status : 0;
      error.value =
        status === 401
          ? {
              title: tr('E-mail ou senha incorretos', 'Wrong email or password'),
              text: tr('Depois de 10 tentativas erradas, o login fica bloqueado por 15 minutos.', 'After 10 wrong attempts, sign-in is locked for 15 minutes.'),
            }
          : status === 429
            ? { title: tr('Login bloqueado por enquanto', 'Sign-in locked for now'), text: `${tr('Foram muitas tentativas erradas.', 'Too many wrong attempts.')} ${minutes((err as Error).message)}` }
            : { title: tr('Não foi possível entrar', 'Could not sign in'), text: tr('O runner não respondeu. Confira se ele está no ar e tente de novo.', 'The runner did not answer. Check that it is up and try again.') };
      password.value = '';
      busy.value = false;
    }
  };

  return (
    <div class="login">
      <div class="login-col">
        <div class="login-top">
          <span class="brand">
            <BrandMark />
            <span class="t-logo">Runner</span>
          </span>
          <button
            type="button"
            class="icon-btn lang-btn"
            aria-label={tr('Mudar para inglês', 'Switch to Portuguese')}
            title={tr('Mudar para inglês', 'Switch to Portuguese')}
            onClick={() => (lang.value = lang.value === 'pt' ? 'en' : 'pt')}
          >
            {lang.value === 'pt' ? 'EN' : 'PT'}
          </button>
        </div>
        <form class="card" onSubmit={submit}>
          <div class="hgroup">
            <h1 class="t-title">{tr('Entrar', 'Sign in')}</h1>
            <span class="t-cap">{tr('Para ver e operar os jobs deste runner.', "To see and operate this runner's jobs.")}</span>
          </div>
          {error.value && (
            <div class="banner tone-danger" role="alert" style={{ alignItems: 'flex-start' }}>
              <Icon name="circle-alert" />
              <div>
                <span class="t-body-m">{error.value.title}</span>
                <span class="t-cap" style={{ color: 'inherit' }}>
                  {error.value.text}
                </span>
              </div>
            </div>
          )}
          <label>
            {tr('E-mail', 'Email')}
            <input class="field" type="email" autocomplete="username" required autofocus value={email.value} onInput={(e) => (email.value = e.currentTarget.value)} />
          </label>
          <label>
            {tr('Senha', 'Password')}
            <span class="pw">
              {show.value ? (
                <input class="field" type="text" autocomplete="current-password" required value={password.value} onInput={(e) => (password.value = e.currentTarget.value)} />
              ) : (
                <input class="field" type="password" autocomplete="current-password" required value={password.value} onInput={(e) => (password.value = e.currentTarget.value)} />
              )}
              <button type="button" class="icon-btn" aria-label={show.value ? tr('Esconder senha', 'Hide password') : tr('Mostrar senha', 'Show password')} onClick={() => (show.value = !show.value)}>
                <Icon name={show.value ? 'eye-off' : 'eye'} />
              </button>
            </span>
          </label>
          <button class="btn primary" disabled={busy.value}>
            {busy.value ? tr('Entrando…', 'Signing in…') : tr('Entrar', 'Sign in')}
          </button>
        </form>
        <div class="login-help t-cap">
          <Icon name="lock" />
          <div>
            {tr('Sem acesso? Quem administra o servidor cria o seu usuário pelo terminal:', 'No access? Whoever runs the server creates your account from the terminal:')}
            <code>runner user add {email.value.includes('@') ? email.value : tr('voce@empresa.com', 'you@company.com')}</code>
          </div>
        </div>
      </div>
    </div>
  );
}

/** "try again in 12 min" from the API, in the dashboard's language. */
function minutes(msg: string) {
  const m = /(\d+) min/.exec(msg);
  return m ? tr(`Tente de novo em ${m[1]} min.`, `Try again in ${m[1]} min.`) : tr('Tente de novo em alguns minutos.', 'Try again in a few minutes.');
}
