# Instruções para agentes

**Integrando o runner num app?** Siga [`docs/integration.md`](docs/integration.md). Este arquivo é para quem mexe *no runner*.

## Mapa

| Caminho | O que é |
|---|---|
| `cmd/runner` | binário: `serve`, `migrate`, `health`, `project ...` |
| `internal/queue` | jobs no Postgres: enqueue, claim (SKIP LOCKED, limites por fila e por chave, rate limit, rodízio entre filas), finish e passos com fencing (decisão 011), leases, reaper |
| `internal/worker` | pool: claim → execute → Complete/Retry/Fail, heartbeat, retry com backoff |
| `internal/notify` | avisos "job pronto" e "mudou": na hora no processo, `pg_notify` agrupado entre instâncias (nunca dentro da transação do job, veja `docs/notes/fase-10.md`) |
| `internal/metrics` | `/metrics` no formato Prometheus, sem dependência |
| `internal/dispatch` | `worker.Handler` de produção: POST assinado para o endpoint do projeto |
| `internal/users` | contas do painel, papéis, sessões e limite de login compartilhado (decisão 010); criadas por `runner user add` |
| `internal/schedule` | cron sem líder (row lock + idempotency key) |
| `internal/httpapi` | API `/v1` (Bearer API key), `/api` do painel (sessão por cookie, `session.go`) e o servidor MCP em `/mcp` (`mcp.go`, decisão 012) |
| `internal/docs`, `embed.go` | as páginas de `site/content/docs` embutidas no binário, com busca, para o MCP |
| `internal/protocol` | contrato com os apps: envelope e assinatura. Mudou aqui, é breaking change |
| `migrations/` | SQL embutido, aplicado em ordem. **Nunca edite uma migração já commitada**: crie outra |
| `sdks/typescript` | SDK (cliente + handler da Fetch API), sem dependências |
| `web/` | painel em Preact (decisão 009). `bun run build` gera `internal/dashboard/static/`, que é commitado |
| `site/` | site de docs em pt e en (Fumadocs, export estático, `/pt` e `/en`), fora da imagem. O protocolo em pt vem de `docs/protocol.md` por include |
| `design/` | `Runner.fig` (OpenPencil) e `design-system.md`: as telas e os tokens que o painel segue |
| `docs/protocol.md` | contrato HTTP, fonte de verdade para SDKs |
| `docs/decisions/`, `docs/notes/` | o porquê de cada fase e o que os laboratórios mostraram |

## Regras

- Código, comentários, nomes e logs em inglês; docs em pt-BR.
- Comentário só para o porquê ou uma restrição invisível no código, nunca para repetir o que a linha faz. Histórico de bugs vai para `docs/notes/`, não para o código.
- Toda garantia de concorrência tem um teste que a quebra quando a proteção é desligada (veja `TestSchedulerFiresOnce`, `internal/queue/claim_test.go`). Mantenha esse padrão.
- O runner é um produto independente (decisão 001): nada específico de um cliente no código.
- Painel e site em pt-BR e inglês. No painel, todo texto visível passa por `tr('pt', 'en')` (`web/src/i18n.ts`), com os dois idiomas lado a lado; datas e números pelos formatadores de `format.ts`, que seguem o idioma. No site, cada página `x.mdx` tem a sua `x.en.mdx`, com os mesmos slugs.
- Painel: tokens só do `design/design-system.md`, a cor de marca só em ação principal, item ativo, foco e link. No Preact 11, número em `style` não ganha `px`: escreva `'8px'`.
- Mudou o protocolo? Atualize `docs/protocol.md`, `internal/protocol` e o SDK juntos, com o vetor de teste nos dois lados, e a tradução em `site/content/docs/referencia/protocolo.en.mdx`.

## Antes de dizer que funciona

```sh
make db                                   # Postgres de dev (porta 5434)
gofmt -l . && go vet ./... && make test   # go test -race; precisa do banco
(cd sdks/typescript && bun test && bunx tsc --noEmit)
(cd web && bunx tsc --noEmit && bun run build --check)   # painel compilado e commitado em dia
(cd site && bun run build)                # site de docs
```

Para comportamento entre processos (crash, várias instâncias), use os laboratórios em `scripts/lab-*.sh`.
