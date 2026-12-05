*[Read in English](phase-1.md)*

# Fase 1: fila e workers

## O que tem

- **Projetos e API keys** (`internal/projects`). `runner project create <slug>` imprime a chave uma única vez; o banco guarda só o SHA-256 dela.
- **Tabela `jobs`** (`migrations/0003_jobs.sql`) com estado `pending → running → completed | failed`.
- **API pública**: `POST /v1/jobs` e `GET /v1/jobs/{id}`, autenticadas por `Authorization: Bearer <key>`. Um projeto não enxerga jobs de outro (responde `404`, não `403`, para não confirmar que o ID existe).
- **Pool de workers** (`internal/worker`): pega jobs com `SKIP LOCKED` e roda cada um numa goroutine, com limite de concorrência.
- **Handler `Simulate`**: finge trabalho lendo `sleep_ms`, `fail` e `panic` do payload. Na fase 2 ele é trocado pelo despacho HTTP.

## O experimento: três formas de pegar um job

`go test -run TestClaimExperiment -v ./internal/queue/`

8 workers disputam 300 jobs, em lotes de 5, com 10 ms de latência simulada dentro de cada claim:

```
strategy                           time   claims  duplicates  empty polls  errors
naive (select, then update)       717ms     2400        2100            0       0
FOR UPDATE                        776ms      300           0            0       0
FOR UPDATE SKIP LOCKED            115ms      300           0            0       0
```

### 1. Ingênua: `SELECT`, depois `UPDATE`

```sql
SELECT id FROM jobs WHERE state = 'pending' LIMIT 5;   -- worker A e B leem os mesmos 5
UPDATE jobs SET state = 'running' WHERE id = ANY(...); -- os dois "pegam"
```

É o jeito que quase todo mundo escreve na primeira vez, e é o padrão **read-then-write**: entre a leitura e a escrita, outro worker leu a mesma coisa. Resultado: **2.100 execuções duplicadas para 300 jobs**. Num sistema real, seriam e-mails repetidos e cobranças em dobro.

Bônus que apareceu de verdade: em algumas rodadas o Postgres acusou **deadlock** (`40P01`). Dois `UPDATE`s travam as mesmas linhas em ordens diferentes, cada um esperando o outro, e o Postgres mata um deles.

### 2. `FOR UPDATE`

```sql
WITH next AS (SELECT id ... LIMIT 5 FOR UPDATE)
UPDATE jobs ... FROM next ...
```

`FOR UPDATE` trava as linhas lidas até o commit. Acabam as duplicatas, mas todo worker tenta as **mesmas 5 primeiras linhas** e fica **esperando** quem chegou antes. Os 8 workers viram uma fila indiana: correto, porém serial. É 7x mais lento que o próximo.

### 3. `FOR UPDATE SKIP LOCKED`

O mesmo, mas quem encontra uma linha travada **pula para a próxima** em vez de esperar. Cada worker pega um lote diferente, em paralelo, sem duplicar. É o que `queue.Store.Claim` usa.

> Quer ver de perto? Abra dois `psql`, dê `BEGIN` e rode o `SELECT ... FOR UPDATE SKIP LOCKED LIMIT 1` nos dois: cada um recebe um job diferente. Sem o `SKIP LOCKED`, o segundo trava até o primeiro dar `COMMIT`.

### O índice que acompanha

```sql
CREATE INDEX jobs_claim_idx ON jobs (run_at, id) WHERE state = 'pending';
```

É um **índice parcial**: só contém jobs pendentes. A tabela pode ter milhões de jobs concluídos e o índice continua do tamanho da fila atual. Ele bate com o `WHERE` e o `ORDER BY` do claim, então o Postgres lê só as primeiras entradas.

## Como o pool funciona

```
          ┌──────────── loop de busca ────────────┐
          │ free = slots livres                    │
          │ Claim(free) ──▶ para cada job:         │
          │                   ocupa slot           │
          │                   go execute(job) ─────┼──▶ goroutine: handler → Complete/Fail → libera slot → avisa "freed"
          │ espera: ctx.Done | freed | poll        │
          └────────────────────────────────────────┘
```

- **Semáforo com channel**: `slots := make(chan struct{}, N)`. Ocupar é enviar, liberar é receber. Quando está cheio, `len(slots) == cap(slots)`. É o jeito idiomático de limitar concorrência em Go.
- **Pede só o que consegue rodar.** O claim pede `free` jobs, não um número fixo. Se pedisse mais, os excedentes ficariam `running` no banco sem ninguém executando.
- **Acorda cedo.** Quando um job termina, o channel `freed` acorda o loop na hora, sem esperar o próximo poll de 500 ms. Se o lote veio cheio, busca de novo imediatamente.
- **Uma goroutine por job.** Goroutines custam alguns KB, então criar uma por job é barato. O que limita é o semáforo, não um pool fixo de threads.

### Desligamento

1. `ctx` cancelado (Ctrl+C ou `docker stop`): o loop para de buscar.
2. Os jobs em andamento rodam com **outro contexto** (`context.WithoutCancel`), então não são interrompidos.
3. Espera até `RUNNER_SHUTDOWN_TIMEOUT` (30 s). Se estourar, cancela os jobs e sai.

### Panic

Em Go, um `panic` não recuperado em **qualquer** goroutine derruba o processo inteiro, levando junto todos os outros jobs em execução. `safeHandle` usa `recover()` para transformar o panic em erro: o job vira `failed` com `last_error = "panic: ..."` e os demais seguem.

### errgroup

`serve` roda a API e os workers juntos com `errgroup`. Se um quebra (porta ocupada, por exemplo), o contexto do grupo é cancelado e o outro desliga também. Nenhum dos dois fica rodando sozinho.

## O buraco que fica para a fase 4

Rode o servidor com `RUNNER_SHUTDOWN_TIMEOUT=1s`, enfileire `{"payload":{"sleep_ms":10000}}` e mate o processo:

```
 state   | locked_by                         | finished_at
---------+-----------------------------------+-------------
 running | MacBook-...-96422-LBJPSN          |
```

O job fica `running` **para sempre**, preso a um worker que não existe mais. O mesmo acontece com `kill -9`, falta de energia ou OOM. Nada no sistema percebe. A fase 4 resolve isso com **leases**: o worker aluga o job por um tempo e precisa renovar; se parar de renovar, outro pode assumir.

## Decisões pequenas

- **`state` como `text` + `CHECK`**, não enum: estados novos virão (`retrying`, `cancelled`), e alterar um `CHECK` é mais simples que alterar um enum.
- **SHA-256 para API keys**, não bcrypt: bcrypt existe para senhas fracas escolhidas por pessoas. Uma chave aleatória de 128+ bits não tem o que adivinhar, e a busca precisa ser por igualdade de hash a cada request.
- **`Complete`/`Fail` conferem o worker** (coluna `locked_by`, renomeada para `worker` na migration 0004): hoje é sempre verdade; com leases, um worker "zumbi" que volta depois de perder o job não pode sobrescrever o resultado de quem assumiu.
