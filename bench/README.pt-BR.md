[English](README.md)

# Benchmarks

O runner ao lado de pg-boss, graphile-worker, River e BullMQ, numa máquina só, com cada ferramenta configurada como a documentação dela sugere para baixa latência. O que os números significam, e o plano para melhorar os nossos, está no capítulo 16 do guia de estudo (`docs/study/chapters/16-performance.pt-BR.md`).

## Como rodar

```sh
bench/run.sh                                         # todas as ferramentas e cenários, 3 rodadas cada
TOOLS="runner river" SCENARIOS=drain REPEAT=1 bench/run.sh
python3 bench/summarize.py bench/results/<arquivo>.jsonl  # tabelas com a mediana
bench/profile.sh                                     # um drain do runner com pprof, trace e pg_stat_statements
```

O `profile.sh` grava um perfil de CPU, um trace de execução, as instruções que o Postgres rodou, os commits e as linhas atualizadas, e as métricas do claim em `bench/results/profile-<hora>/` (comece pelo `summary.txt`). Foi assim que os números de `docs/notes/performance-1.pt-BR.md` apareceram.

Precisa de Docker (o Postgres do `compose.yml` e um container Redis para o BullMQ, que o script sobe), Go, Node 22+ e `psql`. Instale os drivers Node uma vez com `(cd bench/node && npm install)`. Cada rodada usa um banco novo; o BullMQ recebe `FLUSHALL`.

## Cenários

| Cenário | O que é cronometrado |
|---|---|
| `enqueue` | N jobs (10 mil) enviados por C produtores (10) ao mesmo tempo |
| `drain` | N jobs já esperando, C workers; da primeira chamada do handler à última |
| `latency` | workers ociosos, 200 jobs/s fixos por 20 s; do enqueue ao início do handler |

Os handlers não fazem nada: isto mede a fila, não o trabalho.

## Como cada ferramenta está configurada

| Ferramenta | Versão | Configuração |
|---|---|---|
| runner | este repositório | o servidor de verdade, `RUNNER_WORKER_CONCURRENCY=10`; o app é um servidor Node `node:http` com o SDK TypeScript, então **cada job é uma ida e volta HTTP assinada** |
| pg-boss | 12.41.0 | `useListenNotify: true`, fila com `notify`, `batchSize: C`, `burstWhenBatchFull`, `pollingIntervalSeconds: 0.5` |
| graphile-worker | 0.18.1 | padrão, `concurrency: C` |
| River | 0.51.2 | `FetchCooldown: 1ms` no cliente que insere e no que trabalha |
| BullMQ | 6.7.12 | `concurrency: C`, `removeOnComplete`, Redis 8 sem AOF |

No drain do runner, os jobs entram com `runAt` uma hora no futuro e um `UPDATE` deixa todos devidos de uma vez, para os workers verem a fila inteira, como nas outras ferramentas.

## Resultados

Apple M4 (10 núcleos, 16 GB), Postgres 18 em Docker com a configuração padrão, mediana de 3 rodadas (`results/20261205-121457.jsonl`):

| | runner | graphile-worker | pg-boss | River | BullMQ |
|---|---|---|---|---|---|
| enqueue (jobs/s) | 3.830 | 4.569 | 4.213 | 5.952 | 29.909 |
| drain (jobs/s) | 8.664 | 6.123 | 6.176 | 8.650 | 23.832 |
| latência p50 (ms) | 2,2 | 1,4 | 1,8 | 1,7 | 1,2 |
| latência p95 (ms) | 3,6 | 2,3 | 2,5 | 2,6 | 1,9 |
| latência p99 (ms) | 7,0 | 4,1 | 4,1 | 4,8 | 2,6 |

Antes da primeira rodada de desempenho (`docs/notes/performance-1.pt-BR.md`), o runner drenava 1.836 jobs/s (`results/20261205-010959.jsonl`). Entre as duas rodadas, as outras ferramentas variaram bastante sem nenhuma mudança delas (o drain do BullMQ foi de 14.427 para 23.832, o do graphile-worker de 4.698 para 6.123): leia diferenças pequenas como ruído, e compare dentro de uma mesma rodada.

## Lendo com honestidade

- **O runner é o único que chama um app por HTTP a cada job.** Os outros rodam o handler dentro do processo do worker. São ~1 ms por job que os outros não pagam, e isso compra apps serverless, qualquer linguagem e limites num lugar só. Ferramentas no mesmo processo ganham nos números brutos por construção.
- **O drain empata com o River apesar do HTTP**, depois da rodada 1 (claim numa instrução só, resultados gravados em lote, dois claims em voo). Enqueue e latência não mudaram nessa rodada e continuam atrás: o enqueue é uma transação por job, e a latência paga a ida e volta HTTP. O capítulo 16 tem o plano para os dois.
- **BullMQ é Redis**, em memória e sem AOF aqui. É a referência de teto, não uma meta para uma fila em Postgres.
- Um notebook, outros containers rodando, Postgres padrão. Compare ferramentas dentro de uma mesma rodada, não com números de outra máquina.
