# Apêndice: referência rápida

## Variáveis de ambiente

| Variável | Padrão | |
|---|---|---|
| `DATABASE_URL` | (obrigatória) | Postgres 18+ |
| `RUNNER_SCHEMA` | `runner` | Schema das tabelas |
| `RUNNER_HTTP_ADDR` | `:8080` | Endereço HTTP |
| `RUNNER_WORKER_CONCURRENCY` | `10` | Jobs simultâneos |
| `RUNNER_POLL_INTERVAL` | `500ms` | Poll com fila vazia |
| `RUNNER_SHUTDOWN_TIMEOUT` | `30s` | Espera no desligamento |

## API pública

```text
POST /v1/jobs
Authorization: Bearer rk_...
{"queue": "emails",
 "payload": {...}}
→ 201 + job

GET /v1/jobs/{id}
Authorization: Bearer rk_...
→ 200 + job | 404
```

## Payload do handler simulado

```json
{"sleep_ms": 300,
 "fail": "motivo",
 "panic": true}
```

Todos opcionais. Sem nenhum deles, o job conclui na hora.

## SQL útil no `make psql`

Jobs por estado:

```sql
SELECT state, count(*)
FROM jobs GROUP BY 1;
```

Jobs presos há mais de 1 minuto:

```sql
SELECT id, worker, started_at
FROM jobs
WHERE state = 'running'
  AND started_at < now() - interval '1 minute';
```

Tempo médio na fila e executando, último minuto:

```sql
SELECT
  avg(started_at - created_at) AS na_fila,
  avg(finished_at - started_at) AS executando
FROM jobs
WHERE finished_at > now() - interval '1 minute';
```

Quem está segurando locks agora:

```sql
SELECT pid, locktype, mode, granted
FROM pg_locks
WHERE locktype IN ('advisory', 'tuple');
```

## Onde está cada coisa

| Assunto | Arquivo |
|---|---|
| Subida e subcomandos | `cmd/runner/main.go` |
| Configuração | `internal/config/config.go` |
| Migrations e advisory lock | `internal/db/migrate.go` |
| Projetos e API keys | `internal/projects/projects.go` |
| SQL da fila e claim | `internal/queue/queue.go` |
| Consultas do painel | `internal/queue/stats.go` |
| Pool de workers | `internal/worker/worker.go` |
| Handler simulado | `internal/worker/simulate.go` |
| Rotas `/v1` | `internal/httpapi/jobs.go` |
| Rotas `/api` | `internal/httpapi/manage.go` |
| Experimento de claim | `internal/lab/claim.go` |
| Painel | `internal/dashboard/static/index.html` |
| Decisões | `docs/decisions/` |
| Notas das fases | `docs/notes/` |

## Reconstruir este guia

```text
make study
```

Gera `dist/runner-study.epub`, a edição em inglês, a partir de `docs/study/`. Para esta edição em português, rode `scripts/build-study.sh pt-BR`, que gera `dist/runner-study.pt-BR.epub`.
