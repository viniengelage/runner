*[Read in English](phase-4.md)*

# Fase 4: leases, heartbeat e reaper

## O que tem

- **Migration 0007**: `jobs.lease_until` e um índice parcial para os jobs `running`. Os zumbis das fases anteriores ganham um lease já vencido e são recuperados no primeiro ciclo do reaper.
- **`queue.Store`**: `Claim` com lease, `Heartbeat`, `ReapExpired`, e o fencing por tentativa em `Complete`/`Retry`/`Fail`.
- **`worker.Pool`**: duas goroutines a mais, o heartbeat e o reaper, e um mapa dos jobs em andamento com a função que cancela cada um.
- **`RUNNER_LEASE_DURATION`** (padrão 30 s).
- **`scripts/lab-crash.sh kill|pause`**: duas instâncias reais, uma morre ou congela.

## O problema

```text
 state   | worker              | finished_at
---------+---------------------+------------
 running | MacBook-...-LBJPSN  |
```

Desde a fase 1 este é o "job zumbi" (capítulo 12 do guia). Matar o processo no meio de um job deixava a linha `running` para sempre. Nada no sistema percebia.

## A ideia: alugar em vez de possuir

```
claim ──▶ lease_until = agora + 30s
             │
   heartbeat a cada 10s: lease_until = agora + 30s   (enquanto o worker vive)
             │
   worker morre: ninguém renova
             │
   reaper (qualquer instância, a cada 10s): lease_until < agora? → volta para pending
```

O runner não consegue saber se um worker morreu ou só está lento. Ninguém consegue, numa rede: um processo que não responde pode estar morto, travado ou numa rede particionada. O lease troca essa pergunta impossível por uma regra de tempo: **quem não renovou em 30 s perdeu o job**.

## O experimento 1: `kill -9`

`scripts/lab-crash.sh kill`: a instância A pega 3 jobs de 5 s e leva `kill -9`. A instância B sobe logo depois.

```
18:19:21 kill -9 A
18:19:24 B: reaped jobs with expired leases count=3
18:19:29 B: job completed ×3 (attempt=2)

 job   | attempt | worker | outcome   | started  | finished | error
 job-1 |       1 | KHUIRP | failed    | 18:19:20 | 18:19:24 | worker lost: lease expired with no heartbeat
 job-1 |       2 | QZDLV5 | completed | 18:19:24 | 18:19:29 |
```

Recuperado em 3 s, que é o lease do laboratório. Agora veja o app:

```
→ job-1 #1 started
→ job-1 #2 started          ← enquanto o #1 ainda rodava
✓ job-1 #1 done (but the runner had already hung up)
✓ job-1 #2 done
```

O `kill -9` matou o runner, **não o trabalho**: a requisição já estava no app, que continuou. Quando o B reenviou, o job rodou duas vezes **ao mesmo tempo**. Até aqui, as duplicatas eram em sequência (retry depois de timeout); agora podem ser paralelas. Um `SELECT` antes de agir não basta para o app se proteger: precisa de `UNIQUE` ou de lock no banco dele.

## O experimento 2: o zumbi

`scripts/lab-crash.sh pause`: em vez de matar, **congela** A com `kill -STOP` (o que uma pausa longa de GC, uma VM migrando ou um laptop dormindo fazem) e acorda depois de 9 s.

```
18:19:55 kill -STOP A
18:19:58 B: reaped jobs with expired leases count=3
18:20:03 B: job completed ×3 (attempt=2)
18:20:04 kill -CONT A: the zombie wakes up
18:20:04 A: lease lost, stopping job ×3
18:20:04 A: job no longer ours (cancelled or lease lost): result discarded ×3
```

A acorda achando que ainda é dono dos jobs: as respostas do app chegaram durante o congelamento e estão no buffer. Ele tenta gravar `completed`... e o banco recusa.

### Por que o banco recusa: o fencing token

```sql
UPDATE jobs SET state = 'completed' ...
WHERE id = $1 AND worker = $2 AND attempts = $6 AND state = 'running'
```

Cada claim incrementa `attempts`. A gravou com `attempts = 1`; o job está em `attempts = 2` (do B). Não casa, não grava.

Por que `worker = $2` não basta? Porque o job pode ter sido devolvido e pego **pelo mesmo worker** de novo. `TestStaleAttemptIsFencedOff` (em `internal/queue`) monta esse caso: worker `w1`, tentativa 1, lease vence, reaper devolve, `w1` pega de novo como tentativa 2. Sem `attempts` no `WHERE`, a tentativa 1 atrasada casaria (`worker = w1`, `state = running`) e gravaria por cima da 2.

O nome vem do artigo de Martin Kleppmann sobre locks distribuídos: todo lock com prazo precisa de um número que só cresce, e quem guarda o recurso recusa números antigos. Aqui, o recurso é a linha e o guardião é o `WHERE`.

### E o log mentiroso

Na primeira versão, A logava `job completed` **antes** de gravar, e só depois `result discarded`. Quem lesse o log acharia que A concluiu o job. Agora o worker decide, grava e só então loga, conforme o resultado da gravação.

## O heartbeat também cancela

Se o `UPDATE` do heartbeat não devolve um job (foi reaped ou cancelado pela API), o worker cancela o contexto daquele job. A requisição HTTP é abortada e o app, se observar `req.signal`, para de trabalhar. `TestLostLeaseCancelsTheHandler`: cancelado pela API, o handler para em ~100 ms, a próxima batida do heartbeat.

Um cuidado no código: o heartbeat tira uma foto dos ids, consulta o banco e depois cancela os que sumiram. Um job pego **entre** a foto e o cancelamento não estava na consulta, e sua ausência não significa nada. Por isso só são julgados os ids que estavam na foto.

## Conceitos de Go que apareceram

**`sync.Mutex`**: o mapa `running` é lido pelo heartbeat e escrito pelas goroutines dos jobs. Mapas em Go não são seguros para acesso concorrente: o `-race` acusa, e em produção dá `fatal error: concurrent map writes`. O mutex protege cada acesso. É o primeiro estado compartilhado do projeto que não é um channel.

**Dois contextos, dois destinos**: o reaper para junto com o `ctx` do desligamento (não faz sentido reapar depois de decidir sair). O heartbeat usa um contexto que vive até o fim do `Run`: durante o desligamento os jobs ainda estão rodando e precisam de leases renovados.

**Struct como chave de mapa**: `runKey{id, attempt}`. Em Go, qualquer struct com campos comparáveis serve de chave. Em TypeScript seria preciso montar uma string `${id}:${attempt}`.

## O que ficou de fora

- **Interromper o job no app** quando o lease se perde: o runner aborta a requisição, mas o app só para se observar o cancelamento.
- **Lease por job** (para jobs muito longos com heartbeat do próprio app): por enquanto, o heartbeat é do worker e cobre qualquer duração.
- **Ver os workers vivos** no painel a partir dos leases: hoje a lista vem do histórico de jobs.
