import { useSignal } from '@preact/signals';
import { api, ApiError, me, type User } from '../api.ts';
import { BrandMark, Icon } from '../ui.tsx';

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
          ? { title: 'E-mail ou senha incorretos', text: 'Depois de 10 tentativas erradas, o login fica bloqueado por 15 minutos.' }
          : status === 429
            ? { title: 'Login bloqueado por enquanto', text: `Foram muitas tentativas erradas. ${minutes((err as Error).message)}` }
            : { title: 'Não foi possível entrar', text: 'O runner não respondeu. Confira se ele está no ar e tente de novo.' };
      password.value = '';
      busy.value = false;
    }
  };

  return (
    <div class="login">
      <div class="login-col">
        <span class="brand">
          <BrandMark />
          <span class="t-logo">Runner</span>
        </span>
        <form class="card" onSubmit={submit}>
          <div class="hgroup">
            <h1 class="t-title">Entrar</h1>
            <span class="t-cap">Para ver e operar os jobs deste runner.</span>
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
            E-mail
            <input class="field" type="email" autocomplete="username" required autofocus value={email.value} onInput={(e) => (email.value = e.currentTarget.value)} />
          </label>
          <label>
            Senha
            <span class="pw">
              {show.value ? (
                <input class="field" type="text" autocomplete="current-password" required value={password.value} onInput={(e) => (password.value = e.currentTarget.value)} />
              ) : (
                <input class="field" type="password" autocomplete="current-password" required value={password.value} onInput={(e) => (password.value = e.currentTarget.value)} />
              )}
              <button type="button" class="icon-btn" aria-label={show.value ? 'Esconder senha' : 'Mostrar senha'} onClick={() => (show.value = !show.value)}>
                <Icon name={show.value ? 'eye-off' : 'eye'} />
              </button>
            </span>
          </label>
          <button class="btn primary" disabled={busy.value}>
            {busy.value ? 'Entrando…' : 'Entrar'}
          </button>
        </form>
        <div class="login-help t-cap">
          <Icon name="lock" />
          <div>
            Sem acesso? Quem administra o servidor cria o seu usuário pelo terminal:
            <code>runner user add {email.value.includes('@') ? email.value : 'voce@empresa.com'}</code>
          </div>
        </div>
      </div>
    </div>
  );
}

/** "try again in 12 min" from the API, in Portuguese. */
function minutes(msg: string) {
  const m = /(\d+) min/.exec(msg);
  return m ? `Tente de novo em ${m[1]} min.` : 'Tente de novo em alguns minutos.';
}
