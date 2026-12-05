# 010: Autenticação do painel, feita em Go e sem dependências

**Data:** 2026-12-04 · Fase 11, reduzida: login, sessão e auditoria. Sem papéis e sem times.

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

- **O bloqueio de tentativas fica em memória**, então cada instância conta as suas. Com 3 instâncias, são até 30 tentativas a cada 15 minutos. Com 55 ms por tentativa, ainda é lento demais para adivinhar uma senha de 12 caracteres ou mais.
- **Quem pode bloquear um e-mail** é qualquer um que saiba qual é. O efeito é 15 minutos sem conseguir entrar, sem vazar nada. Para uma ferramenta interna, esse custo é aceitável.
- **Todo usuário pode tudo** no painel. Papéis (só leitura × operador) ficam para quando houver mais de um time.
- **O `lab.html` também exige sessão:** entre pelo painel primeiro e abra `/lab.html` em seguida.
- **Em testes** o PBKDF2 usa 1.000 iterações (`testing.Testing()`). Com o `-race`, cada hash levaria mais de um segundo.
