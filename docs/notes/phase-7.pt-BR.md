*[Read in English](phase-7.md)*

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

**Uma instância fez todo o trabalho limitado** (antes da fase 10; com os avisos entre instâncias, as três passaram a dividir: `instâncias usadas 3`, mesmo pico 2). Quando um job termina, o canal `freed` acorda o loop daquela instância na hora (fase 1), e ela pega a vaga antes de as outras fazerem o poll de 500 ms. Para o limite isso não importa; para distribuir carga entre instâncias, sim. É um tema para a fase completa de fairness.

## O que ficou de fora

- **Limite por chave** (por exemplo, no máximo 1 job por escritório ao mesmo tempo).
- **Rate limit** (N jobs por minuto, não N ao mesmo tempo): é outra estrutura (token bucket).
- **Fairness entre projetos**: um projeto que enfileira 100 mil jobs ainda ocupa todos os slots sem limite.

# Segunda parte: limite por chave, rate limit e rodízio entre filas

Os três itens que tinham ficado de fora. Os dois limites novos usam a mesma trava da fila da primeira parte. O rodízio é uma mudança só na consulta das filas sem limite.

## Uma trava, três limites

A migração `0013` adiciona `jobs.concurrency_key` e, em `queues`, `key_concurrency`, `rate_limit`/`rate_period_ms` e o estado do balde (`rate_tokens`, `rate_refilled_at`). A coluna gerada `managed` diz se a fila tem algum limite. O claim trava `WHERE managed`, e a consulta das filas livres exclui `managed`. Por ser calculada pelo Postgres, um tipo de limite novo não tem como ficar de fora de uma das duas consultas.

Com a linha da fila travada, ninguém mais pega jobs dela. Dentro dessa janela:

- **Por chave**: um statement ordena os jobs que esperam por chave (`row_number() OVER (PARTITION BY concurrency_key)`) e fica com os que cabem: `posição + rodando com essa chave ≤ key_concurrency`. O lote não conta duas vezes a mesma vaga, e outro worker não vê a mesma contagem, porque está esperando a trava ou pulou a fila.
- **Rate limit**: o balde mora na própria linha da fila. Os tokens são o que sobrou mais o que acumulou desde a última reposição, com teto de `rate_limit`. O claim pega no máximo os tokens inteiros, desconta e grava. Quando o balde esvazia, o runner arma um aviso `Ready` para quando entrar o próximo token (fase 10). Sem isso, os jobs esperariam o poll de 2 s.

Os testes seguem o padrão da primeira parte, com o jeito ingênuo ao lado:

```
TestKeyConcurrencyLimit  (6 workers, lotes de 5, 4 chaves × 20 jobs, 1 por chave)
  contagem por chave no claim      → pico de 10 rodando numa chave (30 no total)
  trava da fila + posição por chave → pico de 1 por chave, 4 chaves lado a lado

TestRateLimit  (balde de 5 por segundo, 20 jobs)
  seis claims paralelos com o balde cheio pegam 5 no total; logo depois, 0;
  um segundo depois, 4 ou 5
```

**Limitação conhecida:** só os 1000 jobs mais antigos da fila entram na ordenação por chave. Se uma chave tem um backlog enorme na frente das outras, elas podem esperar algumas rodadas. Bloquear de vez não acontece, porque os jobs da chave grande vão sendo consumidos.

## Rodízio entre filas sem limite

Antes, as filas livres saíam em ordem de `run_at`: uma fila que recebeu 20 mil jobs fazia outra, que recebeu 20 logo depois, esperar todos eles. Agora o claim pega o mais antigo de cada fila, depois o segundo de cada uma, e assim por diante:

1. Lista os pares (projeto, fila) com jobs pendentes "pulando" pelo índice `jobs_pending_queue_idx`: uma descida no índice por par, sem ler as linhas pendentes. É a técnica de *loose index scan* (CTE recursiva).
2. Pega até 4n jobs de cada par e numera a vez de cada um.
3. Trava os de melhor vez com `SKIP LOCKED`. A folga de 4n deixa claimers concorrentes, que numeram os mesmos jobs, pularem os do outro e ainda encherem o lote.

Medição com 8 workers drenando 20 mil jobs de uma fila e 20 de outra. O worker só marca concluído, para isolar o custo do claim:

```
                 vazão          os 20 jobs da fila pequena terminam em
oldest first     ~40–46 mil/s   435–528 ms (depois de quase toda a fila grande)
rodízio          ~34–36 mil/s   11–19 ms
```

O claim ficou cerca de 20% mais caro num cenário que só faz claim. Com trabalho de verdade, de milissegundos a segundos por job, essa diferença some. A espera da fila pequena caiu de meio segundo para a primeira rodada, e cresce com o tamanho do backlog da outra. `TestQueuesTakeTurns` garante isso: com 2000 jobs numa fila e 5 em cada uma de outras duas, um claim de 12 pega 4 de cada.

O rodízio é **por fila**, não por projeto, e sem pesos. Um projeto com 10 filas ganha 10 vezes mais vezes que um com uma. Pesos ficam para quando houver um caso real.

## Painel

A tela de filas mostra o limite por chave e o ritmo embaixo do limite total ("1 por chave", "60 por minuto"). A folha continua editando só a concorrência. Como o `PUT` agora muda só os campos enviados, salvar a folha não apaga o que o app definiu. A folha também avisa quais limites do app continuam valendo.
