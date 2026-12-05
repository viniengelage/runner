*[Read in English](002-postgres-as-queue.md)*

# 002: Postgres como fila e como único armazenamento

**Data:** 2026-12-02

## Contexto

Precisamos guardar jobs, distribuí-los entre workers concorrentes, agendar execuções e manter histórico para o dashboard. As opções óbvias são Redis, um broker (RabbitMQ, NATS) ou o próprio Postgres.

## Decisão

Usar só o Postgres. Workers pegam jobs com `SELECT ... FOR UPDATE SKIP LOCKED`, que deixa várias transações disputarem linhas sem se bloquear: cada uma pula as que já estão travadas por outra.

- Tudo fica num **schema configurável** (`RUNNER_SCHEMA`, padrão `runner`). Assim o runner pode usar um Postgres próprio (padrão do `compose.yml`) ou dividir um que já existe, sem conflito de nomes.
- As migrations rodam na subida, protegidas por um **advisory lock** para que várias instâncias subindo juntas não apliquem a mesma migration duas vezes.

## Por quê

- Uma dependência só para operar, o que importa num produto self-hosted.
- Transações de verdade: estado do job, histórico e agendamento mudam juntos ou não mudam.
- Unicidade e locks nativos resolvem idempotência e eleição de líder sem infraestrutura extra.
- É um modelo comprovado (River, Graphile Worker, pg-boss, Solid Queue).

## Limites conhecidos

- Throughput menor que Redis em volumes muito altos (dezenas de milhares de jobs por segundo). Não é o alvo.
- Tabela de jobs com muito `UPDATE` gera bloat: vamos precisar pensar em `fillfactor`, vacuum e arquivamento de jobs antigos. Isso também é tema de estudo.
