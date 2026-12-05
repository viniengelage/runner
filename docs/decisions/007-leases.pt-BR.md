*[Read in English](007-leases.md)*

# 007: Leases, heartbeat, reaper e fencing token

**Data:** 2026-12-04

## Contexto

Até a fase 3, um job `running` pertencia ao worker para sempre. Se o processo morria (`kill -9`, OOM, deploy que estourou o shutdown timeout, máquina que caiu), o job ficava `running` eternamente. Num deploy do Lastro, todo restart podia deixar jobs presos.

## Decisão

- **Lease**: o claim grava `lease_until = now() + RUNNER_LEASE_DURATION` (30 s). O job é do worker só até lá.
- **Heartbeat**: a cada 1/3 do lease, o worker renova os leases de todos os jobs que está rodando, num `UPDATE ... WHERE id = ANY(...)`. Três batidas por lease: perder uma ou duas (banco lento, rede) não custa o job.
- **Reaper**: em toda instância, a cada 1/3 do lease, um `UPDATE` com `SKIP LOCKED` pega jobs `running` com lease vencido e os devolve para `pending` (ou `failed`, se não restam tentativas), gravando a tentativa como `worker lost` em `job_attempts`. Não há reaper "líder": vários reapers rodando juntos não disputam linhas.
- **Volta sem backoff**: um worker morto não diz nada sobre a saúde do app. A tentativa conta para `max_attempts`, o que limita um job que derruba o worker (OOM) em loop.
- **Fencing token**: `Complete`/`Retry`/`Fail` exigem `attempts = <tentativa do worker>`, além de `worker` e `state`. Um worker que volta de uma pausa não grava por cima de quem assumiu, nem quando o "outro" é ele mesmo numa tentativa nova.
- **Heartbeat que perde o lease cancela o trabalho**: se o `UPDATE` do heartbeat não devolve um job, o contexto dele é cancelado. Vale também para jobs cancelados pela API.

## Por quê

- O runner não tem como distinguir "morreu" de "está lento". O lease transforma isso numa regra de tempo: quem não renova, perde.
- Tudo no Postgres, com o mesmo padrão do claim (`SKIP LOCKED`, índice parcial). Nenhum coordenador ou registro de workers vivos.

## Custos

- **Duplicatas**: um worker congelado por mais que o lease volta e encontra seu job rodando em outro lugar. O fencing impede que ele grave, mas não impede que o app execute duas vezes, **inclusive em paralelo**. A idempotência do app (protocolo) é o que resolve.
- **Tempo de recuperação ≈ lease + 1/3 do lease**. Lease curto recupera rápido, mas qualquer pausa de GC ou banco lento vira duplicata; lease longo é tolerante, mas deixa jobs parados por mais tempo. 30 s é um meio-termo comum.
- Mais escrita: um `UPDATE` por instância a cada 10 s, com todos os jobs em andamento dela.
