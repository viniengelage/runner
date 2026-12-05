# Desempenho: do benchmark ao plano

Este capítulo parte dos números de `bench/` e vira um plano. Para cada melhoria, ele diz o que medir antes, o que mudar, qual teste protege a mudança e o que estudar para entendê-la. A ordem é a de execução: medir, depois o que custa pouco, depois o que muda a arquitetura.

## 1. Onde estamos

Mesma máquina (Apple M4, 10 núcleos, 16 GB), Postgres 18 em Docker com a configuração padrão, 10 workers, 10 mil jobs, mediana de 3 rodadas:

| | runner | graphile-worker | pg-boss | River | BullMQ |
|---|---|---|---|---|---|
| enqueue (jobs/s) | 4.488 | 4.815 | 3.372 | 5.935 | 31.339 |
| drain (jobs/s) | **1.836** | 4.698 | 7.739 | 8.151 | 14.427 |
| latência p50 (ms) | 2,3 | 1,3 | 1,6 | 1,6 | 1,0 |
| latência p99 (ms) | 6,1 | 3,0 | 3,8 | 3,3 | 2,1 |

O enqueue está na média das ferramentas em Postgres. A latência paga ~1 ms de ida e volta HTTP que as outras não pagam (elas rodam o handler no mesmo processo). O drain é o problema: 4 vezes mais lento que River e pg-boss.

## 2. O que uma rodada de drain mostrou

Uma rodada de drain com 10 mil jobs, olhando o banco depois (`pg_stat_database`, `pg_stat_user_tables` e as próprias linhas):

| Medida | Valor | O que diz |
|---|---|---|
| Duração do handler (`took` no log) | ~1 a 1,6 ms | O HTTP até o app e a resposta |
| Ciclo por slot | ~5,5 ms | 10 slots ÷ 1.800 jobs/s |
| Claims que pegaram jobs | 2.006 | `count(DISTINCT (worker, started_at))`: `started_at = now()` é o início da transação |
| Jobs por claim | ~5 | De 10 slots possíveis |
| Commits no banco | 48.711 | Para 10 mil jobs |
| Commits explicados | ~22 mil | 10 mil enqueues + 10 mil completes + 2 mil claims |
| UPDATEs HOT em `jobs` | 0 | Toda mudança de estado reescreve todos os índices |

Três conclusões, a confirmar no passo 0:

1. **O HTTP não é o gargalo.** De 5,5 ms por ciclo, ~1 ms é o handler. Os outros ~4,5 ms são claim, complete e espera.
2. **O claim é serial.** Uma instância tem um único laço de busca, e ele faz um claim por vez. Se cada claim leva T ms e traz ~5 jobs, a vazão não passa de 5/T por instância. Com 1.800 jobs/s, T ≈ 2,8 ms. Essa conta é a lei de Little (seção 6).
3. **Sobram ~26 mil commits sem explicação.** Os candidatos: claims vazios, `pg_notify` em lote do `notify.Hub`, mais de uma instrução fora de transação no enqueue. É a primeira coisa a descobrir.

## 3. O caminho quente, linha por linha

O que acontece com cada job no drain, e quantas idas ao banco custa:

```text
laço de busca (1 goroutine)          goroutine do job
─────────────────────────            ─────────────────
BEGIN                         ─┐
SELECT filas gerenciadas       │ claim: 4 idas ao banco,
  (EXISTS em jobs)             │ mesmo sem nenhuma fila com limite
CTE recursiva claimInTurns     │
COMMIT                        ─┘
                                     POST assinado ao app (~1 ms)
                                     UPDATE jobs + INSERT job_attempts (1 ida)
                                     slog.Info("job completed")
                                     freed → acorda o laço
```

Onde olhar no código:

- `internal/queue/claim.go`, `Claim`: a consulta das filas gerenciadas roda em todo claim, mesmo quando nenhuma fila tem limite. Ela faz um `EXISTS` em `jobs` para cada fila. `claimInTurns` é uma CTE recursiva que lista os pares (projeto, fila) antes de escolher.
- `internal/worker/worker.go`, `Run`: o laço só pede `free` jobs, o número de slots livres. Como os jobs terminam um de cada vez, ele acorda com 1 ou 2 slots livres e faz claims pequenos. Em média, 5 de 10.
- `internal/queue/queue.go`, `finish`: um UPDATE cercado (`worker` e `attempts`, decisão 011) mais um INSERT em `job_attempts`, por job.
- `internal/dispatch/dispatch.go`, `New`: `&http.Client{}` sem `Transport` usa o `http.DefaultTransport`, que guarda só **2** conexões ociosas por host (`DefaultMaxIdleConnsPerHost`). Com 10 workers falando com o mesmo app, até 8 conexões são abertas e fechadas a cada rodada.

## 4. O plano

Cada passo tem: hipótese, como medir, a mudança, o teste que a protege e a meta. Faça um passo por vez e rode `bench/run.sh` antes e depois. Melhoria que o benchmark não mostra não entra.

### Passo 0. Instrumentar (antes de mudar qualquer coisa)

Sem isto, os outros passos são chute.

- **pprof:** expor `net/http/pprof` atrás de uma flag (`RUNNER_PPROF_ADDR`, só em localhost). Durante o drain: `go tool pprof -http=: http://localhost:6060/debug/pprof/profile?seconds=5`. Veja quanto do tempo de CPU está em pgx, `encoding/json`, `crypto/hmac` e `log/slog`.
- **trace:** `curl -o trace.out localhost:6060/debug/pprof/trace?seconds=2` e `go tool trace trace.out`. É o que mostra a goroutine do laço de busca parada esperando o banco.
- **pg_stat_statements:** ligar no `compose.yml` (`command: postgres -c shared_preload_libraries=pg_stat_statements`), `CREATE EXTENSION pg_stat_statements` e, depois do drain, ordenar por `total_exec_time` e por `calls`. Responde de onde vêm os 26 mil commits.
- **Métricas novas:** histograma da duração do claim e contador de jobs por claim em `internal/metrics`. Ficam úteis em produção também, e alimentam a tela de Recursos (`design/exports/06-resources.png`).

Meta: uma tabela com o custo de cada etapa do ciclo de 5,5 ms.

### Passo 1. Conexões HTTP reaproveitadas

- **Hipótese:** parte do ~1 ms do handler é TCP sendo aberto e fechado.
- **Medir:** durante o drain, `netstat -an | grep 8096 | grep -c TIME_WAIT`. Centenas ou milhares confirmam.
- **Mudança:** um `http.Transport` próprio, com `MaxIdleConnsPerHost` pelo menos igual a `RUNNER_WORKER_CONCURRENCY` e `IdleConnTimeout` explícito.
- **Teste:** um teste com `httptest.Server` que conta conexões novas (`ConnState`) e falha se 100 jobs abrirem mais conexões que a concorrência.
- **Meta:** TIME_WAIT perto de zero e o `took` caindo.

### Passo 2. Log por job

- **Hipótese:** um `slog.Info` por job, com 6 atributos, custa CPU no laço quente.
- **Medir:** a fatia de `log/slog` no pprof.
- **Mudança:** "job completed" vai para Debug. Falha, retry e resultado descartado continuam em Info ou acima, porque é onde o log ajuda.
- **Meta:** só vale se o pprof mostrar mais de ~5%.

### Passo 3. Claim sem cerimônia quando não há limites

- **Hipótese:** sem filas gerenciadas, o claim faz 4 idas ao banco quando poderia fazer 1.
- **Mudança:** se não há nenhuma fila gerenciada com jobs devidos, pular `BEGIN`, a consulta de filas e o `COMMIT`, e rodar `claimInTurns` como instrução única (autocommit). Duas formas:
  1. guardar em memória "existem filas gerenciadas?", atualizado por `ConfigureQueue` e pelo sinal `notify.Changed` das outras instâncias;
  2. juntar a checagem na própria instrução.

  A 1 é mais rápida; a 2 não tem cache para ficar velho. Comece pela 2 e meça.
- **Cuidado:** a corretude do semáforo depende do snapshot novo depois do lock (comentário em `Claim`). O atalho só vale quando *nenhuma* fila do lote é gerenciada.
- **Teste:** os testes de limite em `internal/queue/claim_test.go` têm que continuar passando, e um teste novo garante que uma fila que *vira* gerenciada no meio do drain passa a respeitar o limite.
- **Meta:** o claim de ~2,8 ms para menos de 1 ms.

### Passo 4. Claims maiores (marca d'água)

- **Hipótese:** claims de 1 ou 2 jobs desperdiçam a ida ao banco.
- **Mudança:** o laço só busca quando os slots livres passam de uma marca (por exemplo, metade da concorrência), ou quando o laço ficaria ocioso. Mais agressivo: um buffer local pequeno de jobs já reivindicados, como o `localQueue` do graphile-worker e o producer do River.
- **Custo:** com buffer, uma instância segura jobs que outra, ociosa, poderia rodar, e o lease conta desde o claim, não desde o início do job. Mantenha o buffer pequeno e o lease longe do limite.
- **Teste:** com duas instâncias e jobs lentos, nenhuma fica ociosa enquanto a outra tem jobs no buffer além da concorrência (padrão do `TestQueuesTakeTurns`).
- **Meta:** jobs por claim de 5 para perto de 10.

### Passo 5. Completes em lote

- **Hipótese:** um UPDATE + INSERT por job é a maior parte dos commits que sobram.
- **Mudança:** um "completer" junta as conclusões por até ~1 ms ou N jobs e grava tudo numa instrução só: `UPDATE jobs ... FROM unnest($ids, $workers, $attempts)`, devolvendo os ids aplicados. É o que River faz (batch completer) e o que o graphile-worker oferece (`completeJobBatchDelay`).
- **Corretude:** o cerco (decisão 011) continua por linha, porque cada tripla `(id, worker, attempts)` é checada no `WHERE`. Se o processo morrer com conclusões no buffer, os jobs voltam pelo reaper e rodam de novo. Isso o at-least-once já permite, mas a janela cresce: documente em `docs/notes/`.
- **Teste:** o teste de lease perdido (o resultado de um job reaped é descartado) tem que valer também para o lote: misture no mesmo lote um job válido e um cuja `attempts` mudou, e só o válido pode ser aplicado. Desligue o cerco e o teste tem que quebrar (regra do AGENTS.md).
- **Meta:** os commits por job de ~4,9 para perto de 1,5.

### Passo 6. HOT updates e índices

- **Hipótese:** com 0% de HOT, cada mudança de estado escreve uma versão nova da linha e atualiza todos os índices. São 11 índices em `jobs` (contando a chave primária), vários parciais por `state`. Numa rodada de drain, 5 deles não foram usados nenhuma vez (`idx_scan = 0`), o que é normal para dedup e agendamentos, mas vale conferir.
- **Medir:** `pg_stat_user_tables` (`n_tup_hot_upd`, `n_dead_tup`) e o tamanho dos índices antes e depois de um drain.
- **Caminhos a estudar, nesta ordem:**
  1. Ver se algum índice deixou de servir (`pg_stat_user_indexes.idx_scan = 0` depois de uma rodada completa de testes e labs).
  2. `fillfactor` menor em `jobs` (90 ou 80). Sozinho não liga o HOT, porque `state` está nos índices parciais, mas reduz o espalhamento das páginas.
  3. A grande: separar a parte quente (fila) da fria (histórico). Jobs concluídos saem para `job_history` ou para uma partição, e a fila fica pequena. É o que pg-boss faz com o arquivamento. Isso é uma migração nova e uma decisão nova (`docs/decisions/`).
- **Meta:** menos bytes escritos por job (`pg_stat_wal`) e autovacuum mais calmo em carga longa.

### Passo 7. Enqueue

- **Hipótese:** a 4.488/s, o enqueue paga uma transação por job, mais a busca de dedup quando há chave.
- **Mudança:** o SDK expõe `enqueueBatch`, e o servidor usa `COPY` ou `INSERT ... SELECT FROM unnest` no lote. O benchmark ganha um cenário `enqueue-batch`. BullMQ (31 mil/s) é Redis e não é o alvo; River é.
- **Meta:** batch acima de 20 mil/s; o unitário igual.

### Passo 8. Latência

- **Hipótese:** p50 de 2,3 ms é ~1 ms de HTTP mais o claim do passo 3. O p99 de 6 ms tem a ver com o laço ocupado num claim quando o sinal chega.
- **Mudança:** os passos 1 e 3 já devem levar o p50 para ~1,8 ms. O resto é inerente ao modelo HTTP, e o README do bench tem que dizer isso, não esconder.

## 5. Metas

| Marco | Drain | p50 | Como saber |
|---|---|---|---|
| Hoje | 1.836/s | 2,3 ms | `bench/results/20261205-010959.jsonl` |
| Depois dos passos 0 a 3 | 4.500/s (graphile-worker) | 1,8 ms | `TOOLS=runner bench/run.sh` |
| Depois dos passos 4 e 5 | 8.000/s (River) | 1,8 ms | idem |
| Depois do passo 6 | estável em carga longa (1 milhão de jobs) | igual | cenário novo `soak` |

Lembre que o runner faz uma ida HTTP por job que as outras não fazem. Empatar com River em drain, pagando o HTTP, já é um resultado forte.

## 6. O que estudar

Na ordem em que cada assunto aparece no plano.

**Medir**

- **Lei de Little** (L = λ·W). Fila com N servidores, vazão máxima = N ÷ tempo de serviço. É a conta da seção 2. Leia sobre *utilization law* e por que a latência explode perto de 100% de uso.
- **Metodologia de benchmark:** aquecimento, variância entre rodadas, mediana em vez de média, e *coordinated omission*: por que um gerador que espera a resposta antes de mandar a próxima esconde a cauda. O cenário de latência do bench usa taxa fixa por isso.
- **pprof e trace em Go:** perfis de CPU, heap e bloqueio (`runtime.SetBlockProfileRate`), e o `go tool trace` para ver goroutines esperando rede.

**Postgres**

- **`EXPLAIN (ANALYZE, BUFFERS)`** e **`pg_stat_statements`**: ler um plano, achar a etapa cara, saber quantas páginas cada consulta toca.
- **MVCC:** cada UPDATE cria uma versão nova da linha. Daí vêm tuplas mortas, VACUUM e inchaço.
- **HOT updates:** quando o Postgres evita atualizar os índices (nenhuma coluna indexada mudou e cabe na mesma página), e por que índice parcial por `state` impede isso.
- **`FOR UPDATE SKIP LOCKED`** sob concorrência: o capítulo 9 explica a garantia; agora o custo. Quantas linhas cada claimer lê e pula.
- **Commits e WAL:** cada commit espera o `fsync` do WAL. `synchronous_commit`, *group commit*, e por que lotes ganham tanto.
- **pgx:** `pgx.Batch` (várias instruções numa ida), `CopyFrom`, protocolo estendido e cache de statements.

**Go e rede**

- **`net/http.Transport`:** pool de conexões, keep-alive, `MaxIdleConnsPerHost`, TIME_WAIT. Por que o padrão (2) é ruim para um cliente que fala muito com poucos hosts.
- **Custo de alocação:** `encoding/json` e `slog` no laço quente, `go test -bench` com `-benchmem`.

**Ler o código dos outros**

- **River** (`riverqueue/river`): o producer (quanto busca e quando), o batch completer, e como ele usa `LISTEN/NOTIFY`. Vale ler como o FetchCooldown muda a vazão, porque você viu isso no benchmark.
- **graphile-worker:** `localQueue` e o atraso de lote nos completes.
- **pg-boss:** arquivamento e a separação entre fila e histórico.

## 7. Exercícios

1. **A conta do ciclo.** Com os números da seção 2, calcule a vazão máxima se o claim cair para 1 ms e continuar trazendo 5 jobs. E se trouxer 10? *O que esperar:* ~5.000/s e ~10.000/s, até o próximo gargalo, que deve ser o complete.
2. **De onde vêm os commits.** Ligue `pg_stat_statements`, rode `TOOLS=runner SCENARIOS=drain REPEAT=1 bench/run.sh` e explique os 48 mil commits instrução por instrução.
3. **TIME_WAIT.** Conte as conexões em TIME_WAIT durante o drain, troque o Transport (passo 1) e conte de novo.
4. **HOT na mão.** Num banco de teste, crie uma tabela com um índice parcial `WHERE state = 'pending'`, mude `state` de 1.000 linhas e olhe `n_tup_hot_upd`. Tire o índice e repita.
5. **O teste que quebra.** Antes de escrever o completer em lote, escreva o teste do passo 5 e veja-o falhar com um completer que ignora `attempts`.
