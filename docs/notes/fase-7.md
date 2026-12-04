# Fase 7: limite de concorrência por fila

> Versão reduzida para o MVP: só o limite por fila. Limite por chave, rate limit (N por minuto) e fairness entre projetos ficam para depois.

## O que tem

- **Migration 0010**: tabela `queues (project_id, name, concurrency)` e dois índices parciais por fila.
- **`queue.Store.Claim`** virou uma transação com um semáforo para as filas limitadas (`internal/queue/claim.go`).
- **API**: `PUT /v1/queues/{name}` com `{"concurrency": 2}` (ou `null` para tirar o limite) e `GET /v1/queues`.
- **`scripts/lab-limit.sh [n|null]`**: três instâncias, uma fila limitada.

## Por que limitar

O worker do runner tem `RUNNER_WORKER_CONCURRENCY` slots (10) por instância, para **todas** as filas de **todos** os projetos. Mas o gargalo costuma estar do outro lado: o provedor de NFS-e aceita 2 requisições simultâneas, a cota da API de IA é pequena, o banco do app não aguenta 30 relatórios pesados ao mesmo tempo.

No Lastro isso é o `localConcurrency: 2` do pg-boss em `ai.task` e `invoices.submit`. Uma diferença importante: o do pg-boss é **por processo**. Com três workers do Lastro rodando, `2` vira 6. O do runner é **global**: 2 é 2, quantas instâncias houver. É o que protege de fato o provedor.

## O experimento: contar e pegar

`go test -run TestQueueConcurrencyLimit -v ./internal/queue/`

Seis workers, lotes de 5, 120 jobs numa fila limitada a 2:

```
naive count in the claim                 limit 2 → peak of 25 running at once
semaphore (lock queue row, then count)   limit 2 → peak of 2 running at once
```

O jeito óbvio é colocar a conta dentro do claim:

```sql
SELECT id FROM jobs j
WHERE state = 'pending'
  AND (SELECT count(*) FROM jobs r WHERE r.state = 'running' AND r.queue = j.queue) < 2
LIMIT 5 FOR UPDATE SKIP LOCKED
```

Ele erra de dois jeitos ao mesmo tempo:

1. **Dentro do próprio lote**: o `count` vê o banco como estava no início do statement. As 5 linhas candidatas veem "0 rodando" e as 5 passam. Com lotes de 5, uma fila limitada a 2 já começa com 5.
2. **Entre workers**: dois claims simultâneos veem o mesmo `count` e os dois pegam. É o read-then-write de novo, pela quarta vez no projeto.

Resultado: 25 rodando numa fila limitada a 2. Se fosse o provedor de NFS-e, seriam 23 requisições recusadas, retentadas e talvez emitidas em dobro.

## A solução: um semáforo com a linha da fila

```
claim (uma transação):
  1. SELECT ... FROM queues WHERE concurrency IS NOT NULL ... FOR UPDATE SKIP LOCKED
     → trava as filas limitadas com jobs vencidos (a trava é o "mutex" da fila)
  2. SELECT count(*) FROM jobs WHERE queue = $1 AND state = 'running'   ← statement novo
  3. pega no máximo (limite - rodando) jobs dessa fila
  4. pega o resto dos slots das filas sem limite, como sempre
COMMIT  → solta as travas
```

**Por que a contagem precisa ser outro statement.** No nível de isolamento padrão do Postgres (READ COMMITTED), cada *statement* enxerga um snapshot tirado no seu início. Se a contagem fosse uma subquery do statement que trava a fila, ela usaria o snapshot de antes de conseguir a trava, e podia não ver os jobs que o worker anterior acabou de pegar e commitar. Um statement novo, depois da trava, tira um snapshot novo, que vê tudo o que foi commitado. Esse é o tipo de detalhe que passa num teste fraco e falha em produção.

**Por que `SKIP LOCKED` na fila.** Se outro worker está pegando jobs dessa fila agora, não faz sentido esperar: pulamos e pegamos de outras filas. A fila pulada é atendida por quem tem a trava, ou na próxima rodada.

**Filas sem limite não pagam nada**: não têm linha travada nem contagem, só o filtro `NOT EXISTS` na tabela `queues` (pequena, por chave primária).

`TestLimitedQueueDoesNotBlockOthers`: uma fila com limite 1 e 3 jobs, outra sem limite com 3 jobs. Um claim de 10 pega 1 e 3. A fila cheia não segura as outras.

## Com processos de verdade

`scripts/lab-limit.sh`: três instâncias com 10 slots cada, 12 jobs de 1 s.

```
limite 2:     attempts 12 | instâncias usadas 1 | pico 2  | total 6,1 s
sem limite:   attempts 12 | instâncias usadas 3 | pico 12 | total 1,5 s
```

Com limite 2 o pico foi 2 e o total foi 6 s, exatamente 12 jobs ÷ 2 de cada vez. O pico é calculado a partir de `job_attempts` (quantas tentativas se sobrepõem ao início de cada uma), não de logs.

**Uma instância fez todo o trabalho limitado.** Quando um job termina, o canal `freed` acorda o loop daquela instância na hora (fase 1), e ela pega a vaga antes de as outras fazerem o poll de 500 ms. Para o limite isso não importa; para distribuir carga entre instâncias, sim. É um tema para a fase completa de fairness.

## O que ficou de fora

- **Limite por chave** (por exemplo, no máximo 1 job por escritório ao mesmo tempo).
- **Rate limit** (N jobs por minuto, não N ao mesmo tempo): é outra estrutura (token bucket).
- **Fairness entre projetos**: um projeto que enfileira 100 mil jobs ainda ocupa todos os slots sem limite.
