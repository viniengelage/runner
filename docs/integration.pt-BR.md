*[Read in English](integration.md)*

# Integração: como colocar o runner num app

> Guia escrito para ser seguido por um agente (ou uma pessoa) que vai integrar o runner num app existente. Cada passo tem **o que fazer**, **como verificar** e **o que não fazer**. A seção final cobre o caso concreto do Lastro (`~/Projects/pbo`, hoje em pg-boss).
>
> Fontes de verdade, se algo aqui divergir: [`docs/protocol.pt-BR.md`](protocol.pt-BR.md) (contrato HTTP) e [`sdks/typescript/README.pt-BR.md`](../sdks/typescript/README.pt-BR.md) (SDK).

## 1. Modelo mental (leia antes de mudar código)

```
 app (produtor)                    runner                          app (consumidor)
 ──────────────                    ──────                          ────────────────
 runner.enqueue(q, payload) ──►  POST /v1/jobs  ──► tabela jobs
                                  worker pega o job (lease)
                                  POST <endpoint do projeto> ──►  runner.handler({ [q]: fn })
                                  2xx → completed               ◄── 204
                                  5xx/408/429/timeout → retry   ◄── 500 / 503 + Retry-After
                                  outro 4xx → failed            ◄── 422
```

- O runner **não roda código do app**. Ele guarda o job e chama o app por HTTP, com uma requisição assinada. O "worker" do app passa a ser um servidor HTTP.
- **Projeto** é a unidade de isolamento. Cada projeto tem uma API key (`rk_...`, para enfileirar), um signing secret (para o app verificar quem chama) e um endpoint (a URL que recebe os jobs).
- **A entrega é pelo menos uma vez.** O mesmo job pode chegar duas vezes, inclusive ao mesmo tempo (timeout seguido de retry, ou uma instância do runner que morre). O handler precisa ser idempotente, e `job.id` é a chave para isso.

## 2. Invariantes (MUST / NEVER)

| # | Regra | Por quê |
|---|---|---|
| I1 | **MUST** tornar idempotente todo efeito colateral do handler, usando `job.id` (um `UNIQUE` no banco ou o `Idempotency-Key` do provedor). | Entrega pelo menos uma vez. Os laboratórios das fases 3 e 4 mostraram o job rodando 3 vezes sem isso. |
| I2 | **MUST** derivar a `idempotencyKey` do `enqueue` daquilo que causou o job (`invoice:42:submit`), nunca de um valor aleatório gerado a cada chamada. | Uma chave aleatória não deduplica nada. |
| I3 | **NEVER** expor a porta do runner (8080) na internet sem HTTPS na frente. | O painel pede login (decisão 010), mas a senha e o cookie de sessão só ficam protegidos com TLS. Prefira rede interna ou túnel. |
| I4 | **NEVER** expor publicamente o endpoint que recebe jobs sem verificar a assinatura. `runner.handler` já verifica, então não monte um handler à mão. | Qualquer um poderia disparar jobs. |
| I5 | **MUST** lançar `PermanentError` para falhas que um retry não resolve (payload inválido, registro apagado), e erro comum para o resto. | Erro comum é retentado até `maxAttempts`. |
| I6 | **NEVER** fazer o handler esperar mais que o `timeoutMs` do job (padrão `RUNNER_DISPATCH_TIMEOUT`, 30 s). Passe `job.signal` para `fetch` e verifique-o em laços longos. | Quando o tempo acaba, o runner desiste e retenta, mas o handler continua rodando. Junto com I1, isso evita trabalho em dobro. |
| I7 | **MUST** manter o mesmo mapa de tipos `Queues` no produtor e no consumidor. | Os tipos só existem no app: o runner trata o payload como JSON opaco. |
| I8 | **NEVER** criar schedules com chaves que colidam entre funcionalidades. Use um prefixo por funcionalidade (`routine:`, `sweep:`) e `syncSchedules(prefix, ...)`. | O `syncSchedules` apaga tudo do prefixo que não estiver na lista recebida. |

## 3. Pré-requisitos

- **Postgres 18+** (por causa do `uuidv7()`). Pode ser o Postgres do próprio app, num schema separado (`RUNNER_SCHEMA`, padrão `runner`).
- **Imagem do runner:** `docker build -t runner:<versão> .` na raiz deste repositório (22 MB, distroless, nonroot). Não há registry configurado ainda.
- **SDK:** sem npm por enquanto. O SDK está em `sdks/typescript/src`, sem dependências; ver o passo 5.

## 4. Passo a passo genérico

### Passo 1: banco

Com o papel `postgres` (ou o DBA), uma vez por ambiente:

```sql
CREATE ROLE app_runner LOGIN PASSWORD '...';
GRANT CONNECT ON DATABASE app TO app_runner;
CREATE SCHEMA runner AUTHORIZATION app_runner;
```

Ser dono do schema basta: o runner cria e migra as próprias tabelas, e não precisa de `CREATE` no banco. Ele não lê nem escreve fora desse schema.

**Verificar:** `docker run --rm -e DATABASE_URL=postgres://app_runner:...@db:5432/app runner:<v> migrate` termina com `migration applied version=0010_queue_limits` (ou sem mensagem nenhuma, se já estava migrado). O `serve` também migra ao subir, e várias instâncias ao mesmo tempo são seguras graças a um advisory lock.

### Passo 2: serviço no compose

```yaml
runner:
  image: runner:<versão>
  restart: unless-stopped
  environment:
    DATABASE_URL: postgres://app_runner:${DB_RUNNER_PASSWORD:?}@db:5432/app
    # opcionais, com padrões razoáveis (README do runner)
    RUNNER_DISPATCH_TIMEOUT: 30s
  expose: ["8080"]          # só rede interna (I3); nada de "ports:"
  depends_on:
    db: { condition: service_healthy }
```

A imagem já tem `HEALTHCHECK` (o subcomando `runner health`).

**Verificar:** `docker compose ps runner` mostra `healthy`.

### Passo 3: projeto, chave e secret

Uma vez por ambiente:

```sh
docker compose run --rm runner project create app --endpoint http://worker:3001/jobs   # imprime a API key, uma única vez
docker compose run --rm runner project secret app                                       # imprime o signing secret (pode ser lido de novo)
docker compose run --rm runner project endpoint app http://worker:3001/jobs             # trocar o endpoint depois
```

A API key só é mostrada nesse momento. Se perder, crie um projeto novo.

**Verificar:** `curl -H "Authorization: Bearer $KEY" http://runner:8080/v1/queues`, de dentro da rede, responde `200`.

### Passo 4: variáveis do app

| Variável | Processo | Valor |
|---|---|---|
| `RUNNER_URL` | produtor e consumidor | `http://runner:8080` |
| `RUNNER_API_KEY` | quem enfileira ou agenda | saída do `project create` |
| `RUNNER_SIGNING_SECRET` | quem recebe jobs | saída do `project secret` |
| porta do receptor (ex.: `JOBS_PORT=3001`) | quem recebe jobs | precisa bater com o endpoint do projeto |

### Passo 5: SDK no app

Enquanto não houver publicação no npm: **copie `sdks/typescript/src/` para o app** como um pacote interno (ex.: `packages/runner-sdk/src/`), com um `package.json` mínimo, e anote no topo do README do pacote o commit de origem deste repositório. São cinco arquivos, sem dependências, e usam só Fetch API e Web Crypto (sem `node:`).

Para atualizar, copie de novo e rode os testes do SDK (`sdks/typescript/test/`, que dá para copiar também).

### Passo 6: tipos e cliente

```ts
import { createRunner } from 'runner-sdk';

export type Queues = { 'email.send': EmailMessage /* ... */ };

export const runner = createRunner<Queues>({
  url: config.runner.url,
  apiKey: config.runner.apiKey,
  signingSecret: config.runner.signingSecret, // só no processo consumidor
});
```

### Passo 7: consumidor

```ts
Bun.serve({
  port: config.runner.jobsPort,
  fetch: runner.handler(
    {
      'email.send': async (msg, job) => {
        await sendEmail(msg, { idempotencyKey: job.id, signal: job.signal }); // I1, I6
      },
    },
    { onError: (e, job) => console.warn(`[${job.queue}] attempt ${job.attempt} failed`, e) },
  ),
});
```

Tradução do resultado do handler para resposta HTTP e efeito no runner:

| Resultado do handler | Resposta | Efeito no runner |
|---|---|---|
| retorna | `204` | `completed` |
| lança `PermanentError` | `422` | `failed`, sem retry |
| lança `RetryLaterError(s)` | `503` + `Retry-After` | tenta de novo depois de `s` segundos |
| lança outro erro | `500` | tenta de novo com backoff exponencial e jitter |

**Verificar:** enfileire um job de teste e veja a tabela `runner.jobs` (seção 6) chegar a `completed` com `attempts = 1`.

### Passo 8: produtor

```ts
await runner.enqueue('email.send', msg, { maxAttempts: 6, idempotencyKey: `welcome:${userId}` });
```

- Sem `idempotencyKey`, o SDK **não** retenta erros de rede, porque repetir poderia criar um job duplicado. Com a chave, ele retenta até 2 vezes.
- Uma chave repetida com o mesmo payload devolve o job original (`200`). Com um payload diferente, lança `RunnerError` com `code: 'idempotency_key_reused'` (`409`).

### Passo 9: limites e cron (quando migrar essas filas)

```ts
await runner.setConcurrency('ai.task', 2);   // limite GLOBAL, somando todas as instâncias
await runner.syncSchedules('routine:', rows.map((r) => [`routine:${r.id}`, { queue: 'routine.run', cron: r.cron, timezone: TZ, payload: {...} }]));
await runner.schedule('sweep:invoices', { queue: 'invoices.sweep', cron: '* * * * *', timezone: TZ });
```

Os dois são idempotentes, então podem rodar a cada boot ou num sync periódico. Um schedule sem mudança de `cron` e `timezone` mantém o seu `next_run_at`.

## 5. Tradução do pg-boss

| pg-boss | runner |
|---|---|
| `boss.send(q, d, { retryLimit: N })` | `runner.enqueue(q, d, { maxAttempts: N + 1 })` (**tentativas, não retries**) |
| `retryDelay: s`, `retryBackoff` | `retryDelayMs: s * 1000`. O backoff é sempre exponencial com jitter; não existe delay fixo. |
| `expireInSeconds: s` | `timeoutMs: s * 1000` |
| `boss.sendAfter(q, d, o, date)` / `startAfter` | `{ runAt: date }` ou `{ delayMs }` |
| `singletonKey` | `dedupKey`: um job por chave na fila enquanto ele espera ou roda |
| `singletonKey` + `singletonSeconds` | `dedupKey` + `dedupWindowMs`: também conta os criados dentro da janela, mesmo já terminados |
| (não existe) | `idempotencyKey`: repetir o mesmo pedido devolve o mesmo job, para sempre; payload diferente é erro `409` |
| `boss.schedule(q, cron, d, { tz, key })` | `runner.schedule(\`prefixo:${key}\`, { queue: q, cron, timezone: tz, payload: d })` |
| `getSchedules` + `unschedule` em loop | `runner.syncSchedules(prefixo, lista)` |
| `boss.work(q, { localConcurrency: n })` | `runner.setConcurrency(q, n)`, que é **global** e não por processo |
| `boss.work(q, { batchSize })` | não existe: um job por requisição |
| job lança erro → retry | handler lança erro → retry; `PermanentError` para não retentar |
| jobs no schema `pgboss` | jobs no schema `runner` (`jobs`, `job_attempts`, `schedules`, `queues`) |

## 6. Observar

O painel fica em `http://runner:8080/` e pede login. Crie a conta com `docker compose exec runner runner user add <e-mail>`; a senha gerada aparece uma única vez. Pelo banco:

```sql
-- estado por fila na última hora
SELECT queue, state, count(*) FROM runner.jobs WHERE created_at > now() - interval '1 hour' GROUP BY 1, 2 ORDER BY 1, 2;
-- falhas finais recentes, com o motivo
SELECT id, queue, attempts, last_error, finished_at FROM runner.jobs WHERE state = 'failed' ORDER BY finished_at DESC LIMIT 20;
-- histórico de tentativas de um job
SELECT attempt, worker, outcome, error, finished_at - started_at AS took FROM runner.job_attempts WHERE job_id = '<id>' ORDER BY attempt;
```

Para dar mais uma tentativa a um job `failed`, depois de corrigir a causa: `runner.retry(id)` ou `POST /v1/jobs/{id}/retry`.

## 7. Migrar sem big bang

1. Suba o runner e o receptor HTTP **ao lado** do pg-boss. Nada muda de comportamento ainda.
2. Migre **uma fila**. Troque o produtor dessa fila para `runner.enqueue` e mantenha o `boss.work` antigo, para drenar o que já estava na fila do pg-boss.
3. Observe por alguns dias (seção 6). O critério é não haver `failed` inesperado e `attempts` ficar em 1 na maioria dos jobs.
4. Remova o `boss.work` da fila migrada quando a fila do pg-boss esvaziar.
5. Próxima fila.

**Rollback** de uma fila: volte o produtor para `boss.send`. Os jobs que já estão no runner terminam normalmente, porque o receptor continua no ar.

## 8. Armadilhas conhecidas

- **Fila sem handler responde `503`**, que é retentável (para não matar jobs durante um deploy gradual). Um nome de fila digitado errado só aparece como `failed` depois de `maxAttempts`, com `last_error: no handler for queue X`.
- **Cancelar não interrompe a chamada HTTP que já saiu.** O resultado dela é descartado.
- **Precisão do agendamento:** cerca de 1 s para o cron. Um job novo é pego em milissegundos (aviso entre instâncias, fase 10); sem o aviso, em até `RUNNER_POLL_INTERVAL` (2 s).
- **`job_attempts` cresce sem limite.** Ainda não há limpeza automática.
- **Relógio:** a assinatura tolera 5 minutos de diferença entre os relógios. Fora disso, o receptor responde `401` e o job é retentado até falhar.

---

## Apêndice: Lastro (`~/Projects/pbo`)

Estado levantado em 2026-12-04. Confira de novo antes de agir, porque o repositório muda.

**Leia antes:** `AGENTS.md` e `CONSTITUICAO.md` do Lastro. Regras que afetam esta integração:
- só `packages/config` lê `process.env`;
- variável nova vira uma seção em `packages/config/src/sections/`, entra em `PROCESSES`, em `docs/infra/mapa-de-ligacao.md`, no `docker-compose.yml` e no `.env.example`;
- camadas: `config` ← `queue` ← `core` ← `apps`;
- comentário é exceção;
- decisões técnicas vão em `docs/decisoes/NNN-nome.md`;
- antes de dizer que funciona, rode `format`, `lint`, `typecheck`, `test` e `smoke`.

### Onde está o pg-boss hoje

| Arquivo | Papel |
|---|---|
| `packages/queue/src/index.ts` | `QUEUES`, `QueuePayloads`, `SEND_OPTIONS`, `sendJob`, `createBoss` |
| `apps/api/src/shared/queue.ts` | `enqueueEmail` (sem `await`, com `retryLimit: 5` e `retryBackoff`) e `sendJobs` (o job sink do core) |
| `apps/worker/src/index.ts` | todos os `boss.work` e `boss.schedule`; `syncRoutines` |
| `infra/postgres/init/01-roles.sh` | cria `lastro_owner`, `lastro_app` e o schema `pgboss`. **Só roda quando o volume é criado.** |
| `docker-compose.yml` | serviço `worker` (`./lastro worker`), sem portas expostas |

### Plano para a primeira fila: `email.send`

1. **Banco:**
   - Em `01-roles.sh`, crie o papel `lastro_runner` e o schema `runner AUTHORIZATION lastro_runner` (passo 1), com a senha vinda de `DB_RUNNER_PASSWORD`. Isso vale para volumes novos.
   - Para os bancos que já existem (dev e produção), rode o mesmo SQL uma vez à mão e documente esse passo na decisão.
2. **Compose:**
   - Adicione o serviço `runner` (passo 2) e `expose: ["3001"]` no `worker`.
   - A origem da imagem (build a partir de `../runner`, ou uma imagem publicada no servidor) é **decisão a confirmar com o usuário**. O servidor usa Openship (decisão 015 do Lastro).
3. **Config:**
   - Crie a seção `runner` em `packages/config/src/sections/runner.ts` com `RUNNER_URL` e `RUNNER_API_KEY`, e `RUNNER_SIGNING_SECRET` e `JOBS_PORT` só para o worker.
   - Coloque essa seção em `PROCESSES.api` e `PROCESSES.worker`.
   - Acrescente valores de placeholder em `PLACEHOLDER_ENV`.
4. **SDK:** copie para `packages/runner-sdk` (passo 5) e importe em `packages/queue`. O `runner` fica no pacote `queue`, ao lado do `createBoss`, reaproveitando `QueuePayloads` como o mapa `Queues` (I7).
5. **Produtor:**
   - Em `enqueueEmail`, troque `boss.send(...)` por `runner.enqueue(QUEUES.sendEmail, m, { maxAttempts: 6 })`, porque `retryLimit: 5` equivale a 6 tentativas.
   - Mantenha a chamada sem `await` e o `.catch` (o tempo de resposta não pode revelar se o e-mail existe).
   - Chave de idempotência: não há uma natural (o mesmo e-mail pode ser reenviado de propósito), então fica sem chave.
6. **Consumidor:**
   - No `apps/worker`, um `Bun.serve({ port: JOBS_PORT, fetch: runner.handler({ [QUEUES.sendEmail]: ... }) })`.
   - Idempotência (I1): passe `job.id` como header `Idempotency-Key` para o Resend no `sendWithResend` (`packages/emails/src/transports.ts`, que já aceita headers). **Confirme na documentação do Resend** se o header é suportado e por quanto tempo vale. O Mailpit, de dev, ignora o header.
   - Mantenha o `boss.work(QUEUES.sendEmail)` até a fila do pg-boss esvaziar (seção 7).
7. **Decisão:** escreva `docs/decisoes/NNN-runner.md` no Lastro: por que usar o runner, como ficam o schema e o papel no banco, a ordem de migração das filas e o rollback.
8. **Verificar:**
   - os comandos de verificação do `AGENTS.md`;
   - um teste ponta a ponta que dispara um e-mail (ex.: um OTP) e o vê chegar no Mailpit;
   - em `runner.jobs`, o job `completed` com `attempts = 1`.

### Filas seguintes (depois de alguns dias estável)

| Fila | Como migra |
|---|---|
| `routine.run` + `routine.sync` | `syncRoutines` vira `runner.syncSchedules('routine:', ...)`. O sync passa a rodar num cron do próprio runner (`runner.schedule('sweep:routines', { queue: 'routine.sync', cron: '* * * * *' })`) ou no boot do worker. `DomainError` continua sendo engolido com log, como hoje (sem retry). |
| `ai.task` | `SEND_OPTIONS` → `{ maxAttempts: 4, retryDelayMs: 5000, timeoutMs: 600_000 }`. `localConcurrency: 2` → `setConcurrency('ai.task', 2)`. Hoje o handler lança erro quando `runAiTask` devolve `'retry'`, e isso continua igual. |
| `invoices.submit` | `{ maxAttempts: 3, retryDelayMs: 10_000, timeoutMs: 120_000 }`, `setConcurrency(…, 2)`, `idempotencyKey: \`invoice:${invoiceId}:submit\``. Se o provedor de NFS-e mandar esperar, use `RetryLaterError`. |
| `ai.sweep`, `invoices.sweep` | `runner.schedule('sweep:ai', ...)` e `runner.schedule('sweep:invoices', ...)` a cada minuto, com `timezone: TIMEZONE`. |
| job sink (`setJobSink`) | `sendJob` passa a usar `runner.enqueue` com as opções de `SEND_OPTIONS` traduzidas. Feito isso, o `createBoss` pode sair. |
