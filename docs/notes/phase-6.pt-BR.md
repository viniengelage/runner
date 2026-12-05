*[Read in English](phase-6.md)*

# Fase 6: jobs atrasados e cron

## O que tem

- **Jobs atrasados**: `POST /v1/jobs` aceita `run_at` (RFC 3339) ou `delay_ms`. O claim já filtrava `run_at <= now()` desde a fase 1; faltava deixar o cliente escolher.
- **Migration 0009**: tabela `schedules` e `jobs.schedule_id`.
- **`internal/schedule`**: `Store` (upsert declarativo, get, list, delete), `Next` (cron + fuso) e o `Scheduler`.
- **API**: `PUT/GET/DELETE /v1/schedules/{key}` e `GET /v1/schedules`.
- **`scripts/lab-cron.sh`**: três instâncias reais e um cron de minuto em minuto.

## O problema: três instâncias, um cron das 8h

O capítulo 12 do guia anunciou: *com três instâncias, quem dispara o cron das 8h? Se todas dispararem, a contadora recebe três avisos.*

## O experimento: cada defesa sozinha

`go test -run TestSchedulerFiresOnce -v ./internal/schedule/`

Três agendadores fazem o tick no mesmo instante, para o mesmo schedule vencido. Os campos `labNoLock` e `labNoKey` desligam cada defesa:

```
naive: no lock, no key   3 instances → 3 job(s) for the 8:00 run
row lock only            3 instances → 1 job(s) for the 8:00 run
idempotency key only     3 instances → 1 job(s) for the 8:00 run
both (production)        3 instances → 1 job(s) for the 8:00 run
```

**Ingênuo**: cada instância lê "vencido", enfileira e avança `next_run_at`. As três leram antes de qualquer uma avançar. É o read-then-write pela terceira vez no projeto (claim na fase 1, idempotência na fase 5).

**Só a trava**: `FOR UPDATE SKIP LOCKED` faz a primeira instância travar a linha; as outras pulam. Ela enfileira e avança `next_run_at` **na mesma transação**: quando a trava solta, a linha já não está vencida.

**Só a chave**: as três enfileiram, mas com a mesma chave `schedule:<id>:<horário>`. O índice único da fase 5 deixa passar uma. As outras duas recebem o job existente.

Na produção ficam as duas. São defesas **independentes**: uma é sobre quem processa a linha do schedule, a outra é sobre o que pode existir na tabela de jobs. Um bug futuro em uma não basta para duplicar.

## Por que não eleição de líder

Era o plano do roadmap. A comparação completa está em [`docs/decisions/008-scheduling.pt-BR.md`](../decisions/008-scheduling.pt-BR.md). Em resumo: eleição de líder resolve "só um processo pode fazer isso", e tem um custo: alguém precisa perceber que o líder morreu e assumir. Aqui o problema real é "cada horário só pode ser disparado uma vez", e o banco resolve isso linha a linha, sem líder e sem failover. Se uma instância cai, as outras já estão agendando.

## Os detalhes que custam caro se errar

### Sincronizar não pode adiar o disparo

O Lastro sincroniza as rotinas a cada minuto (`boss.schedule` para cada uma). Se o PUT recalculasse `next_run_at` a partir de agora, um sync que chegasse às 8:00:00.3, antes do tick do agendador, empurraria o disparo das 8:00 para amanhã. Silenciosamente. Por isso o upsert **mantém `next_run_at` quando cron e fuso não mudaram** (`TestUpsertKeepsNextRunWhenCronIsUnchanged`).

### Fora do ar por uma hora: 1 job, não 60

Com `next_run_at` uma hora no passado, o tick enfileira **um** job e calcula o próximo horário a partir de agora. Para lembretes e varreduras, reexecutar 60 vezes em rajada seria pior que perder 59. Se um dia algum caso precisar do contrário (catch-up), vira opção do schedule.

### Horário de verão

```
"0 8 * * *" em America/New_York
  2026-03-07 → 13:00 UTC   (EST, UTC-5)
  2026-03-08 → 12:00 UTC   (EDT, UTC-4, o horário mudou nesse dia)
```

O cron é avaliado no fuso do schedule, então 8h é sempre 8h no relógio de quem configurou. Guardar só o UTC ("todo dia às 11:00 UTC") quebraria duas vezes por ano em países com horário de verão. O Brasil não tem hoje, mas já teve, e outros clientes do runner podem estar em outro lugar.

### O relógio da aplicação atrasado

`now()` do banco decide o que está vencido; o Go calcula o próximo horário. Se o relógio da aplicação estiver 1 s atrás do banco, "próximo horário depois de agora" daria o **mesmo** horário que acabou de disparar. A base é o maior entre agora e o horário vencido. (E se isso falhasse, a idempotency key ainda impediria o job duplicado.)

## O experimento com processos de verdade

`scripts/lab-cron.sh 2`: três instâncias, um cron `* * * * *` em `America/Sao_Paulo`, dois minutos.

```
== jobs per scheduled minute
 due      | jobs | states
 18:36:00 |    1 | completed
 18:37:00 |    1 | completed

== which instance fired each minute
  18:36:00 instance 3 fired the 18:36:00 run (new job: true)
  18:37:00 instance 3 fired the 18:37:00 run (new job: true)
```

Um job por minuto, com três instâncias fazendo tick a cada segundo. A instância 3 disparou as duas vezes só porque fez o tick primeiro depois do horário: as outras chegaram milissegundos depois e a linha já não estava vencida. Não existe dono fixo. Se a 3 morrer, a próxima a fazer o tick dispara, sem ninguém precisar perceber a queda.

O script remove o schedule ao sair. Na primeira versão ele não removia, e os schedules de rodadas anteriores continuavam disparando no banco de dev a cada minuto, para um receptor que já tinha outro segredo (as assinaturas recusadas no log). Um schedule esquecido é um job eterno: no Lastro, o `syncRoutines` remove os schedules de rotinas que não existem mais pelo mesmo motivo.

## O bug que apareceu de brinde: logs no stdout

A primeira rodada do laboratório falhou com `400 Bad Request` no `PUT`. A segunda passou. Já tinha acontecido uma vez no laboratório da fase 4, e também tinha sumido sozinho.

Em vez de rodar de novo até passar, o script passou a imprimir o corpo da resposta. A pista: o corpo era `400 Bad Request` em texto puro, não o JSON de erro do runner. Ou seja, o pedido nem chegou ao nosso código: o servidor HTTP do Go recusou antes.

A causa:

```sh
KEY=$(bin/runner project create meu-app ...)
```

O `project create` aplica as migrations pendentes antes de criar o projeto, e o logger escrevia em **stdout**. Na primeira execução depois de uma migration nova, `$KEY` capturava:

```
time=... msg="migration applied" version=0009_schedules ...
rk_3Z4W2AYZCGWKYQIL4M727SFFLY
```

O header `Authorization: Bearer time=...\nrk_...` tem uma quebra de linha, e o Go recusa headers com quebra de linha (é assim que se injeta header falso, *header injection*). Nas execuções seguintes não havia migration a aplicar, nada era logado, e a chave saía limpa. Por isso "sumia sozinho".

A correção é uma linha: o logger escreve em **stderr**. É a convenção Unix: stdout é a saída do programa (dados, o que se captura com `$(...)` ou `|`), stderr é diagnóstico. Containers e systemd capturam os dois, então os logs continuam aparecendo.

A lição de processo vale mais que a correção: **um teste que falha às vezes está dizendo algo**. Rodar de novo até passar teria escondido um bug que apareceria em produção no primeiro deploy com migration, no script que provisiona a chave do Lastro.

## Do pg-boss para o runner

| Lastro hoje (pg-boss) | Runner |
|---|---|
| `boss.schedule(q, cron, data, { tz, key })` | `PUT /v1/schedules/{key}` com `{queue, cron, timezone, payload}` |
| `boss.getSchedules(q)` | `GET /v1/schedules` |
| `boss.unschedule(q, key)` | `DELETE /v1/schedules/{key}` |
| `boss.sendAfter(q, data, opts, date)` | `POST /v1/jobs` com `run_at` ou `delay_ms` |

A chave do pg-boss é por fila; a do runner é por projeto. No Lastro: `routine:<id>`, `sweep:ai`, `sweep:invoices`, `sync:routines`.
