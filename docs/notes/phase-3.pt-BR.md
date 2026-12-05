*[Read in English](phase-3.md)*

# Fase 3: retry, backoff, dead letter

## O que tem

- **Migration 0006**: `max_attempts`, `retry_delay_ms`, `timeout_ms` em `jobs`, o estado `cancelled` e a tabela `job_attempts`.
- **`internal/worker/retry.go`**: `Backoff`, `Permanent` e a decisão "retentar ou desistir".
- **`dispatch.HTTPError`** ganhou `Retryable()` e `RetryAfter()`: o status do app decide.
- **API**: opções por job em `POST /v1/jobs`, `POST /v1/jobs/{id}/cancel` e `POST /v1/jobs/{id}/retry`.
- **Painel**: card "aguardando retry", histórico de tentativas no detalhe do job, botões de cancelar e tentar de novo.
- **`scripts/lab-retry.sh`**: cinco cenários contra o receptor em Bun.

## O ciclo de vida agora

```
pending ──▶ running ──▶ completed
   ▲           │
   └── retry ──┤
               ├──▶ failed      (dead letter)
               └──▶ cancelled
```

O detalhe que simplifica tudo: **retry não é um estado novo**. O job volta para `pending` com `run_at = now() + backoff`. O claim da fase 1 já tinha `WHERE state = 'pending' AND run_at <= now()`, então o worker, o índice parcial e o `SKIP LOCKED` continuam iguais. O `run_at` que existia "para a fase 6" foi útil antes.

## O experimento 1: a manada (thundering herd)

`go test -run TestThunderingHerd -v ./internal/worker/`

O app caiu e 1.000 jobs falharam no mesmo instante. Quando eles voltam?

```
no jitter    after attempt 1: spread over  1 slots of 100ms, peak 1000 jobs in one slot ████████████████████████████████████████
no jitter    after attempt 3: spread over  1 slots of 100ms, peak 1000 jobs in one slot ████████████████████████████████████████
equal jitter after attempt 1: spread over  5 slots of 100ms, peak  228 jobs in one slot █████████
equal jitter after attempt 3: spread over 20 slots of 100ms, peak   71 jobs in one slot ██
```

Sem jitter, o backoff exponencial **não ajuda nada** contra a manada: todos esperam exatamente 1 s, depois exatamente 2 s, depois 4 s. O app volta, recebe 1.000 requisições no mesmo milissegundo e cai de novo. E isso se repete a cada rodada.

Com jitter, cada job sorteia sua espera. Na terceira tentativa, o pico cai de 1.000 para ~70 por janela de 100 ms. O sorteio fica mais largo a cada tentativa, porque o intervalo dobra.

**Por que "equal jitter" e não "full jitter"?** Full jitter sorteia entre 0 e o exponencial. Espalha mais, mas alguns jobs voltam em 5 ms, praticamente sem esperar. Equal jitter fixa metade e sorteia a outra metade: espera no mínimo metade do exponencial.

## O experimento 2: o app executa o job três vezes

`scripts/lab-retry.sh` (o runner usa timeout de 1 s)

| Cenário | O app | Resultado |
|---|---|---|
| 1-volta-sozinho | 503 nas 2 primeiras tentativas | `completed` na 3ª |
| 2-sempre-fora | 500 sempre | `failed` após 3 tentativas (dead letter) |
| 3-erro-do-pedido | 422 | `failed` na 1ª, **sem retry** |
| 4-pede-para-esperar | 503 com `Retry-After: 3` | 2ª tentativa **3 s depois**, `completed` |
| 5-lento-demais | demora 1,5 s | ... |

O cenário 5 é o da fase:

```
runner:  5-lento-demais | failed | 3 | no answer within 1s (the app may still have run the job)

app:     → 5-lento-demais #1 started
         ✓ 5-lento-demais #1 done (but the runner had already hung up)
         → 5-lento-demais #2 started
         ✓ 5-lento-demais #2 done (but the runner had already hung up)
         → 5-lento-demais #3 started
         ✓ 5-lento-demais #3 done (but the runner had already hung up)
```

**O app fez o trabalho três vezes, e o runner registra `failed`.** Se fosse um e-mail, o cliente recebeu três. O retry, que deveria dar confiabilidade, multiplicou o efeito colateral. É o preço de **at-least-once**: entre perder um job e repeti-lo, o runner prefere repetir.

Agora com `IDEMPOTENT=1 scripts/lab-retry.sh`, o receptor guarda os `id`s que já processou:

```
runner:  5-lento-demais | 2 | completed

app:     → 5-lento-demais #1 started
         ✓ 5-lento-demais #1 done (but the runner had already hung up)
         = 5-lento-demais #2 already done, skipping
```

Trabalho feito uma vez, job `completed`. Esta é a forma honesta de "exactly-once": **entrega at-least-once + processamento idempotente** do lado de quem recebe. O runner não tem como resolver isso sozinho, e é por isso que o protocolo diz que `id` é a chave de idempotência do app.

Detalhe do receptor idempotente: se o retry chega **enquanto a primeira tentativa ainda está rodando**, ele responde `503 Retry-After: 2`, não `409`. Um `409` é `4xx` e seria tratado como falha final. Escolher o status certo é parte do contrato.

No Lastro, o `Map` vira uma tabela (ou uma coluna `processed_job_id UNIQUE`) gravada **na mesma transação** do trabalho. Se gravasse depois, um crash entre o trabalho e a gravação repetiria o efeito.

## O que o laboratório mostrou sem querer: o polling limita a precisão

Na primeira rodada, com `retry_delay_ms: 300`, as esperas deviam ser 150–300 ms e depois 300–600 ms. Saíram todas **0,5 s**:

```
1-volta-sozinho | 2 | failed    | 0.51
1-volta-sozinho | 3 | completed | 0.51
```

Com a fila vazia, o worker só olha o banco a cada `RUNNER_POLL_INTERVAL` (500 ms). Um job com `run_at` daqui a 150 ms só é visto no próximo poll. O agendamento tem a **resolução do polling**. Com base de 1 s, aparece o padrão certo (1,0 s e depois 2,0 s), arredondado para cima pelo poll.

Duas saídas, para fases futuras: o worker calcular o próximo `run_at` e acordar nessa hora, ou `LISTEN/NOTIFY` (fase 10). Para jobs com retry em segundos, 500 ms de imprecisão não importa; para cron (fase 6) vale lembrar.

## Como o worker decide

```go
switch {
case err == nil:
    Complete
case job.Attempts < job.MaxAttempts && retryable(err):
    Retry(delay = Retry-After do app, ou Backoff)
default:
    Fail  // dead letter
}
```

`retryable` pergunta ao próprio erro. Em Go, qualquer erro na cadeia (`errors.As`) que tenha um método `Retryable() bool` responde; sem o método, a resposta é "sim". O `HTTPError` responde pelo status; `worker.Permanent(err)` embrulha qualquer erro para dizer "não".

É uma **interface definida por quem usa**, não por quem implementa: o pacote `worker` declara `interface{ Retryable() bool }` dentro da função, e o `dispatch` não sabe que ela existe. Em TypeScript seria um type guard (`'retryable' in err`), mas checado pelo compilador.

## O histórico na mesma operação

`Complete`, `Retry` e `Fail` gravam o job e a tentativa num único statement:

```sql
WITH j AS (
  UPDATE jobs SET state = $3, ... WHERE id = $1 AND worker = $2 AND state = 'running'
  RETURNING id, attempts, worker, started_at
)
INSERT INTO job_attempts (...) SELECT ... FROM j
```

Se o `UPDATE` não pega nenhuma linha (o job foi cancelado enquanto rodava), o `INSERT` também não insere nada, e `RowsAffected() == 0` avisa o worker: `result discarded`. Não há como o job e o histórico discordarem, porque não são duas operações.

## O que ficou de fora

- **Worker que morre no meio**: o job continua `running` para sempre. Fase 4.
- **Cancelar interrompendo a chamada em andamento**: precisa avisar outra instância. Fase 10.
- **Configuração por fila** (padrões de `max_attempts` por fila): por enquanto é por job; o SDK pode fixar padrões por fila.
- **Limpeza de `job_attempts`**: cresce sem limite.
