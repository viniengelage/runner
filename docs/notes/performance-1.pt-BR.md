*[Read in English](performance-1.md)*

# Desempenho, rodada 1: de 1.100 para 8.800 jobs/s no drain

O plano é o capítulo 16 do guia de estudo. Esta nota é o que foi medido, o que mudou e o que não entrou. Tudo abaixo é um drain de 30.000 jobs com 10 workers, medido com `bench/profile.sh` (Apple M4, Postgres 18 no Docker, o app Node de `bench/node`), uma rodada por linha, salvo indicação. As rodadas variam cerca de ±8%.

## O que o perfil mostrou primeiro

O `bench/profile.sh` roda o drain com pprof (`RUNNER_PPROF_ADDR`), `pg_stat_statements` e as métricas novas do claim. A primeira rodada, antes de qualquer mudança, a 1.098 jobs/s:

- **O claim lia todos os jobs pendentes, toda vez.** A query das filas gerenciadas tinha `EXISTS (jobs pendentes desta fila)`. O planner transformou isso num semi-join que começava por `jobs`: uma leitura sequencial de todas as linhas pendentes, com hash, depois comparada com `queues`. Sem nenhuma fila gerenciada, eram 2,2 ms por claim com 30.000 pendentes, e crescia com o backlog. Por isso 30.000 jobs drenavam mais devagar (1.098/s) que 10.000 (1.836/s).
- **Os commits que ninguém explicava eram leituras.** Por job, o dispatcher lia o endpoint do projeto e os steps do job: duas instruções em autocommit, dois commits. 99.763 commits para 31.000 jobs. A query de steps ainda comparava `job_id::text = $1`, que nenhum índice atende.
- **3.483 sockets em TIME_WAIT** em direção ao app em 4 s: o `http.DefaultTransport` guarda 2 conexões ociosas por host, e eram 10 workers.
- **O runner em si passava a maior parte do tempo esperando:** 32% de um núcleo. O `log/slog` ainda nem aparecia.

## O que mudou, em ordem

| Mudança | Drain (jobs/s) | Commits por job |
|---|---|---|
| antes | 1.098 | 3,2 |
| claim: a checagem de jobs devidos como subquery escalar; sem transação quando nenhuma fila tem limite; transport HTTP guardando uma conexão ociosa por worker; sem a query de steps para jobs sem steps | 3.842 | 2,1 |
| endpoint e segredo do projeto lidos uma vez por segundo, não uma vez por job | 4.068 | 1,2 |
| resultados gravados em lote por um completer, o slot liberado quando o app responde | 6.377 | 0,4 |
| low watermark: um slot liberado espera até 1 ms por metade dos slots | ~7.100 (2 rodadas) | |
| dois claims em voo | ~8.800 (2 rodadas) | |

Três em voo mediram o mesmo que dois (8.054 e 9.443), então ficou em dois.

## O que não entrou

- **Um pool do pgx maior** (workers + 8 em vez de um por CPU). Parecia que o claim esperava conexão; o drain não mudou (3.708/s). Revertido. O que ficou dessa tentativa: `pool_max_conns` na `DATABASE_URL` quebrava o `migrate`, que abria uma conexão simples e mandava a opção ao Postgres como configuração.
- **O watermark e o segundo claim, da primeira vez.** Testados antes do completer, não mudaram nada: cada job ainda gastava ~0,75 ms gravando o próprio resultado, e o limite eram os slots, não o claim. Depois do completer, o laço de busca passava 93% do tempo dentro de um claim, e as mesmas duas mudanças deram +10% e +25%. A ordem importa: meça qual etapa é o teto agora, não qual era antes.

Para descobrir isso, um cronômetro temporário por etapa (fora do commit) dividiu o ciclo de um slot: 0,37 ms lendo o projeto, 0,88 ms de HTTP, 0,75 ms gravando o resultado, ~0,6 ms esperando um claim. As duas etapas de banco levavam mais que a chamada HTTP. Um `SELECT 1` simples leva 0,15 ms entre o macOS e o Postgres no Docker com tudo parado, e várias vezes isso sob carga.

## O que os testes quebram

| Garantia | Teste | Sem a proteção |
|---|---|---|
| Um limite definido por outra instância vale antes desta rechecar | `TestNewLimitHoldsBeforeRecheck` | sem o `NOT EXISTS (... managed)` no `claimInTurns`, o store que ainda acredita que nenhuma fila tem limite pega 9 jobs de uma fila limitada a 2 |
| Um lote de resultados é cercado job a job | `TestBatchCompleteFencesEachJob` | sem `attempts = done.attempts`, uma tentativa 1 obsoleta no mesmo lote de um job válido conclui o job por cima da tentativa 2 |
| Claims sobrepostos nunca passam dos slots | `TestOverlappingClaimsStayWithinConcurrency` | um claim que pede 2 a mais do que reservou: 24 handlers ao mesmo tempo com `Concurrency: 4` |
| O watermark não abandona um slot | `TestFreedSlotUnderTheMarkIsUsed` | se o timer de 1 ms não dispara um claim, um slot livre abaixo da marca espera os jobs longos |
| Uma conexão ociosa guardada por worker | `TestReusesConnections` | com as 2 por host do padrão, 300 jobs abrem 85 conexões em vez de ~10 |

## O que isso custa

- **Um resultado pode esperar na memória** o tempo de uma gravação (menos de um milissegundo no drain). Se o processo morre ali, o job continua `running` no banco, e o reaper o devolve quando o lease vence: ele roda de novo. O at-least-once já permitia isso; a janela só ficou um pouco maior que a da gravação individual que ela substituiu.
- **Uma troca de endpoint leva até um segundo** para chegar às instâncias em execução (antes era o job seguinte).
- **Uma fila que ganha seu primeiro limite** só é atendida pelas outras instâncias depois da próxima checagem delas, até um segundo. Os jobs dela esperam; nunca saem acima do limite.
- **"job completed" agora é uma linha de debug** (`RUNNER_LOG_LEVEL=debug`). Falhas, retries e resultados descartados continuam em info ou acima. O `scripts/lab-crash.sh` liga o debug, porque lê essa linha.

## Próximos

Do plano, ainda em aberto: HOT updates e a separação entre a fila e o histórico (passo 6), e um enqueue em lote (passo 7). O ciclo agora é um claim de ~0,7 ms para ~5 jobs, dois de cada vez, com o app Node perto de um núcleo inteiro.
