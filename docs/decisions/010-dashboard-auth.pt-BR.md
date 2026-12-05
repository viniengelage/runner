*[Read in English](010-dashboard-auth.md)*

# 010: Autenticação do painel, feita em Go e sem dependências

**Data:** 2026-12-04 · Fase 11: login, sessão e auditoria; papéis e bloqueio compartilhado na atualização do fim. Sem times.

## Decisão

- **Usuários no Postgres** (`users`, `sessions`, migração 0011). Senha com **PBKDF2-SHA256, 600 mil iterações** (`crypto/pbkdf2`, biblioteca padrão), cerca de 55 ms por tentativa. O formato `pbkdf2-sha256$<iterações>$<sal>$<hash>` permite subir o custo depois sem invalidar senhas antigas.
- **Sessão opaca em cookie**, não JWT: `runner_session`, com `HttpOnly`, `SameSite=Strict` e `Secure` atrás de HTTPS. O banco guarda só o SHA-256 do token, como já faz com as API keys. A sessão expira depois de 7 dias sem uso e, no máximo, 30 dias depois do login. Para não escrever a cada polling de 1 s, a renovação vai ao banco no máximo uma vez por minuto.
- **CSRF:** `http.CrossOriginProtection` (Go 1.25+) em todo o `/api`, somado ao `SameSite=Strict`.
- **Força bruta:** depois de 10 senhas erradas para um e-mail em 15 minutos, aquele e-mail fica bloqueado até a janela passar, mesmo com a senha certa. Um e-mail desconhecido leva o mesmo tempo que uma senha errada, para a resposta não revelar quem tem conta.
- **Contas criadas pelo terminal:** `runner user add|password|remove|list`. Não há cadastro nem "esqueci a senha" no painel: quem tem acesso ao servidor administra. Trocar a senha encerra todas as sessões do usuário.
- **Auditoria no log:** login, falha de login, "tentar de novo", cancelar e mudança de limite saem com o e-mail de quem fez.
- A `/v1` não muda: apps continuam usando a API key do projeto.

## Por que não Better Auth (ou outra biblioteca)

Better Auth é TypeScript e roda dentro de um servidor Node ou Bun. Usá-la exigiria um segundo processo ao lado do binário Go, só para o login, e o runner deixaria de ser um binário único. O que o painel precisa (e-mail, senha e sessão) cabe em pouco mais de 400 linhas de Go, testes à parte, sem nenhuma dependência nova. Recursos como OAuth, 2FA e convites não fazem falta numa ferramenta interna administrada pelo terminal.

## Consequências

- ~~**O bloqueio de tentativas fica em memória**~~ (resolvido na atualização abaixo), então cada instância conta as suas. Com 3 instâncias, são até 30 tentativas a cada 15 minutos. Com 55 ms por tentativa, ainda é lento demais para adivinhar uma senha de 12 caracteres ou mais.
- **Quem pode bloquear um e-mail** é qualquer um que saiba qual é. O efeito é 15 minutos sem conseguir entrar, sem vazar nada. Para uma ferramenta interna, esse custo é aceitável.
- ~~**Todo usuário pode tudo** no painel.~~ (resolvido na atualização abaixo) Papéis (só leitura × operador) ficam para quando houver mais de um time.
- **O `lab.html` também exige sessão:** entre pelo painel primeiro e abra `/lab.html` em seguida.
- **Em testes** o PBKDF2 usa 1.000 iterações (`testing.Testing()`). Com o `-race`, cada hash levaria mais de um segundo.

## Atualização: papéis e bloqueio compartilhado (migração 0014)

As duas consequências marcadas acima como provisórias foram resolvidas:

- **Papéis:** `viewer` vê tudo e não muda nada; `operator` também tenta de novo, cancela e altera limites. Fica no próprio usuário (`runner user add ... --role viewer`, `runner user role <e-mail> viewer|operator`), e quem já existia virou `operator`. A regra fica num lugar só, o `requireSession`: qualquer método que não seja `GET` em `/api` exige operador (`403 forbidden`). O painel esconde os botões de quem é viewer, mas é a API que decide. Uma troca de papel vale já no próximo pedido, porque a sessão não guarda papel próprio. Times (usuário por projeto) continuam fora: com um dono só, não fazem falta.
- **Bloqueio no Postgres** (`login_attempts`): agora conta *tentativas reservadas antes* de conferir a senha, num único `INSERT ... ON CONFLICT ... RETURNING`. Contar a falha depois deixava pedidos paralelos passarem todos pelo "menos de 10?" antes de qualquer um ser contado: com 40 senhas erradas ao mesmo tempo, o jeito ingênuo conferiu as 40 e o atual confere exatamente 10 (`TestAttemptsCannotBeRaced`). Com várias instâncias, o limite continua sendo 10 por e-mail, não 10 por instância (`TestLoginLimit` alterna entre dois servidores). Um login certo zera a contagem. Janelas vencidas são apagadas quando uma janela nova começa.
