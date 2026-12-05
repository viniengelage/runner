*[Read in English](phase-10.md)*

# Fase 10: tempo real e métricas

> Versão reduzida: avisos entre instâncias, painel por SSE e `/metrics`. Sem latência por percentil no painel, sem tracing.

## O que tem

- **`internal/notify`**: o hub que avisa "job pronto" (os workers buscam na hora) e "algo mudou" (o painel atualiza).
- **Workers acordam** com o aviso (`worker.Config.Wake`). O polling (`RUNNER_POLL_INTERVAL`) continua, mas só como reserva.
- **Painel por SSE**: `GET /api/events` manda `changed` no máximo a cada 250 ms. O painel só busca dados quando chega um evento, ou a cada 10 s para atualizar "há 2 s". Sem o stream, volta ao polling de 1 s.
- **`GET /metrics`** no formato Prometheus, escrito à mão (`internal/metrics`). Com `RUNNER_METRICS_TOKEN`, exige `Authorization: Bearer <token>`.
- **Migration 0012**: índice parcial dos jobs `failed`, para a métrica do dead letter não varrer a tabela.

## O experimento: NOTIFY dentro da transação

O jeito óbvio é um trigger em `jobs` que chama `pg_notify` quando um job fica pronto. Medido com 16 goroutines enfileirando e consumindo 3.000 jobs:

```
triggers no banco         enqueue     claim+complete
nenhum                    12.900/s    2.870/s
aviso de job pronto        7.300/s    2.600/s
pronto + "algo mudou"      7.400/s    2.230/s
```

Só o aviso de "pronto" já derrubou o enqueue em 43%. O `NOTIFY` entra numa fila global, e o Postgres serializa o commit de toda transação que notificou: 16 enqueues em paralelo viram 16 commits em fila.

**A solução**: nenhum `NOTIFY` dentro da transação do job.

1. **Na mesma instância**, o `Store` publica no hub depois do commit. Os workers e o painel do próprio processo recebem na hora, sem passar pelo banco.
2. **Para as outras instâncias**, cada tópico manda no máximo um `pg_notify` a cada 25 ms ("pronto") ou 250 ms ("mudou"), numa transação própria e minúscula. São no máximo 44 commits com a trava por segundo por instância, contra um por job.
3. **Prontos sem escrita**: um retry ou um job com `run_at` no futuro fica pronto sem ninguém escrever nada. Quem agenda arma um timer para avisar na hora (até 10 minutos; acima disso o polling basta).

Cada instância ouve numa conexão própria, fora do pool, e reconecta com backoff. O payload do `NOTIFY` leva o schema e o id do hub: vários runners podem dividir o mesmo banco (os testes fazem isso), e cada um ignora os avisos dos outros e os próprios.

`go test -run 'TestNewJobsWakeWorkers|TestRetryWakesWhenDue' -v ./internal/worker/`, com o polling em **1 hora**:

```
mesma instância      job rodou 13 ms depois do enqueue
outra instância      job rodou 28 ms depois do enqueue (via NOTIFY)
sem hub              não rodou em 2 s (esperaria a hora)
retry de 300 ms      segunda tentativa ~210 ms depois da primeira (o backoff tem jitter)
```

## Métricas

| Métrica | Tipo | De onde |
|---|---|---|
| `runner_job_attempts_total{queue,outcome}` | counter | esta instância: `completed`, `retried`, `failed`, `discarded` |
| `runner_job_duration_seconds{queue}` | histogram | esta instância, do claim ao resultado |
| `runner_worker_busy`, `runner_worker_capacity` | gauge | esta instância |
| `runner_jobs{project,queue,state}` | gauge | banco: prontos, rodando e falhas finais |
| `runner_jobs_scheduled{project,queue}` | gauge | banco: pendentes que ainda não venceram |
| `runner_queue_oldest_ready_seconds{project,queue}` | gauge | banco: há quanto tempo espera o job pronto mais antigo |

As do banco só leem estados com índice parcial (`pending`, `running`, `failed`), então a coleta continua barata com milhões de jobs concluídos. Todas as instâncias respondem as mesmas métricas de banco: no Prometheus, use `max by (project, queue)`, e não `sum`.

Alertas que valem a pena:

```promql
# a fila está atrasando: o job pronto mais antigo espera há mais de 5 min
max by (project, queue) (runner_queue_oldest_ready_seconds) > 300
# falhas finais aumentando
max by (project, queue) (runner_jobs{state="failed"}) - max by (project, queue) (runner_jobs{state="failed"} offset 1h) > 0
```

## O que ficou de fora

- O painel ainda mostra a vazão por janela, sem p50/p95 de duração. O histograma do `/metrics` já tem esses dados para o Grafana.
- `LISTEN` exige uma conexão de sessão. Atrás de um PgBouncer em modo *transaction*, o listener não recebe nada. Nesse caso o runner continua funcionando, só que no ritmo do polling.
