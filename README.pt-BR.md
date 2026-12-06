*[Read in English](README.md)*

# runner

Um executor de jobs em segundo plano, self-hosted, inspirado no trigger.dev, em escala menor: filas, retries, idempotência, tarefas agendadas e um dashboard para acompanhar tudo. Um binário em Go e um Postgres.

Documentação: https://viniengelage.github.io/runner/pt

Também é um laboratório de estudo: cada decisão está em [`docs/decisions`](docs/decisions) e cada fase tem notas em [`docs/notes`](docs/notes). Veja o [roadmap](docs/roadmap.pt-BR.md).

## Rodando

Requer Go 1.27+ e Docker.

```sh
make dev     # sobe o Postgres, aplica migrations e inicia em :8080
echo -n "uma-senha-longa" | go run ./cmd/runner user add voce@empresa.com --password-stdin
open http://localhost:8080   # painel
make test    # testes (com -race)
make psql    # shell no schema do runner
```

## Instalar

- **Docker:** `ghcr.io/viniengelage/runner:<versão>` (linux amd64 e arm64), com `DATABASE_URL` apontando para um Postgres.
- **Binário:** baixe o `.tar.gz` da sua plataforma na página de releases do GitHub; `runner version` confirma a versão.
- **SDK:** `npm install runner-sdk` (ou `bun add runner-sdk`).

Como publicar uma versão: `docs/release.pt-BR.md`.

## Usando

```sh
# cria um projeto apontando para o seu app e imprime a API key (mostrada uma única vez)
KEY=$(go run ./cmd/runner project create meu-app --endpoint http://localhost:3000/jobs)

# app de exemplo em Bun que verifica a assinatura e executa os jobs
RUNNER_SIGNING_SECRET=$(go run ./cmd/runner project secret meu-app) bun scripts/receiver.ts

curl -X POST localhost:8080/v1/jobs -H "Authorization: Bearer $KEY" \
  -d '{"queue": "emails", "payload": {"sleep_ms": 300}}'

# com opções de retry e timeout (docs/protocol.pt-BR.md)
curl -X POST localhost:8080/v1/jobs -H "Authorization: Bearer $KEY" \
  -d '{"queue": "emails", "payload": {}, "max_attempts": 5, "retry_delay_ms": 5000, "timeout_ms": 60000}'

# seguro para repetir: a mesma chave devolve o mesmo job
curl -X POST localhost:8080/v1/jobs -H "Authorization: Bearer $KEY" -H "Idempotency-Key: invoice-42-submit" \
  -d '{"queue": "invoices", "payload": {"id": 42}}'

# daqui a 10 minutos
curl -X POST localhost:8080/v1/jobs -H "Authorization: Bearer $KEY" -d '{"queue": "emails", "payload": {}, "delay_ms": 600000}'

# cron: dias úteis às 8h no horário de Brasília
curl -X PUT localhost:8080/v1/schedules/lembrete-diario -H "Authorization: Bearer $KEY" \
  -d '{"queue": "reminders", "cron": "0 8 * * 1-5", "timezone": "America/Sao_Paulo", "payload": {}}'

# no máximo 2 jobs desta fila ao mesmo tempo, em todas as instâncias
curl -X PUT localhost:8080/v1/queues/invoices -H "Authorization: Bearer $KEY" -d '{"concurrency": 2}'

curl localhost:8080/v1/jobs/<id> -H "Authorization: Bearer $KEY"
curl -X POST localhost:8080/v1/jobs/<id>/cancel -H "Authorization: Bearer $KEY"
curl -X POST localhost:8080/v1/jobs/<id>/retry  -H "Authorization: Bearer $KEY"   # tira do dead letter

scripts/demo.sh 200        # enfileira 200 jobs variados (alguns falham)
scripts/lab-retry.sh       # cenários de retry contra um app de verdade (IDEMPOTENT=1 para comparar)
scripts/lab-crash.sh kill  # uma instância morre no meio dos jobs; outra recupera (ou: pause)
scripts/lab-cron.sh        # três instâncias, um cron por minuto: quantos jobs nascem?
scripts/lab-limit.sh 2     # fila limitada a 2 com três instâncias: qual o pico?
```

O runner entrega cada job com um `POST` assinado no endpoint do projeto: veja o [protocolo](docs/protocol.pt-BR.md). O endpoint especial `simulate://` usa um handler falso que lê `sleep_ms`, `fail` e `panic` do payload (é o que o painel e o `demo.sh` usam).

## SDK TypeScript

[`sdks/typescript`](sdks/typescript): cliente tipado (enfileirar, cron, limites) e um handler da Fetch API que verifica a assinatura e roteia por fila. Tem um guia de migração do pg-boss.

```ts
const runner = createRunner<Queues>({ url, apiKey, signingSecret });
await runner.enqueue('email.send', { to }, { idempotencyKey: `welcome:${userId}` });
Bun.serve({ fetch: runner.handler({ 'email.send': (p, job) => send(p) }) });
```

## Painel

Em `http://localhost:8080/`: visão geral, jobs (com o histórico de tentativas e "Tentar de novo"), filas (com o limite editável), agendamentos e projetos, em claro e escuro. O código está em `web/` (Preact, decisão 009). Para mexer: `cd web && bun run dev`, que recompila a cada mudança, e o `go run` serve o resultado. O painel antigo, com os laboratórios, fica em `/lab.html`.

**Login:** as contas são criadas pelo terminal (decisão 010). Sem `--password-stdin`, uma senha é gerada e impressa uma única vez:

```sh
runner user add ana@empresa.com "Ana Souza"     # no Docker: docker compose exec runner runner user add ...
runner user add bia@empresa.com --role viewer   # só leitura: vê tudo, não muda nada
runner user role bia@empresa.com operator       # operador: tenta de novo, cancela, muda limites
runner user password ana@empresa.com            # nova senha; encerra as sessões abertas
runner user list
runner user remove ana@empresa.com
```

## Métricas

`GET /metrics` no formato Prometheus: tentativas por resultado, duração, ocupação dos workers e, lidos do banco, jobs prontos, rodando, com falha final e a idade do job pronto mais antigo. Defina `RUNNER_METRICS_TOKEN` para exigir `Authorization: Bearer`. Detalhes e alertas sugeridos: `docs/notes/phase-10.pt-BR.md`.

## Integrando num app

[`docs/integration.pt-BR.md`](docs/integration.pt-BR.md): passo a passo (banco, compose, projeto, SDK, produtor, consumidor), invariantes, tradução do pg-boss e um plano para o Lastro. Escrito para ser seguido por um agente.

## Configuração

| Variável | Padrão | |
|---|---|---|
| `DATABASE_URL` | — | Postgres 18+ |
| `RUNNER_SCHEMA` | `runner` | Schema onde ficam as tabelas. Permite dividir um Postgres existente. |
| `RUNNER_HTTP_ADDR` | `:8080` | Endereço do servidor HTTP |
| `RUNNER_WORKER_CONCURRENCY` | `10` | Jobs simultâneos por instância |
| `RUNNER_POLL_INTERVAL` | `2s` | Busca de reserva quando a fila está vazia. Jobs novos e retries acordam os workers na hora (fase 10); o polling cobre atrasos acima de 10 min e um `LISTEN` caído |
| `RUNNER_METRICS_TOKEN` | vazio | Se definido, `/metrics` exige `Authorization: Bearer <token>` |
| `RUNNER_LOG_LEVEL` | `info` | `debug` também registra cada job concluído |
| `RUNNER_PPROF_ADDR` | vazio | Se definido (por exemplo `127.0.0.1:6060`), serve o profiler do Go ali, separado da API (`bench/profile.sh`) |
| `RUNNER_SHUTDOWN_TIMEOUT` | `30s` | Quanto esperar pelos jobs em andamento ao desligar |
| `RUNNER_DISPATCH_TIMEOUT` | `30s` | Quanto esperar pela resposta do app em cada job |
| `RUNNER_LEASE_DURATION` | `30s` | Por quanto tempo um job é do worker sem heartbeat. Se a instância morrer, os jobs dela voltam para a fila depois disso. |
