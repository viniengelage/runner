*[Read in English](README.md)*

# runner-sdk (TypeScript)

Cliente e handler para o [runner](../../README.pt-BR.md). Implementa o [protocolo](../../docs/protocol.pt-BR.md); qualquer linguagem pode fazer o mesmo sem SDK.

Funciona em Bun, Node 18+, Deno e runtimes de borda (Cloudflare Workers): só usa Fetch API e Web Crypto, sem dependências.

## Uso

```ts
import { createRunner, PermanentError, RetryLaterError } from 'runner-sdk';

type Queues = {
  'email.send': { to: string; template: 'welcome' | 'reminder' };
  'invoices.submit': { invoiceId: string };
};

const runner = createRunner<Queues>({
  url: 'http://localhost:8080',
  apiKey: process.env.RUNNER_API_KEY!,             // runner project create <slug>
  signingSecret: process.env.RUNNER_SIGNING_SECRET!, // runner project secret <slug>
});
```

### Enfileirar

```ts
await runner.enqueue('email.send', { to, template: 'welcome' }, {
  idempotencyKey: `welcome:${userId}`, // repetir a chamada devolve o mesmo job
  maxAttempts: 5,
  delayMs: 60_000,                      // ou runAt: new Date(...)
});
```

Com `idempotencyKey`, o cliente também retenta sozinho erros de rede e `5xx`. Sem chave ele não retenta: se a resposta se perdeu, repetir criaria um segundo job.

### Receber

```ts
Bun.serve({
  port: 3000,
  fetch: runner.handler({
    'email.send': async (payload, job) => {
      await sendEmail(payload, { signal: job.signal });
    },
    'invoices.submit': async ({ invoiceId }, job) => {
      if (await alreadySubmitted(job.id)) return;          // idempotente pelo id do job
      const r = await provider.submit(invoiceId);
      if (r.status === 429) throw new RetryLaterError(30); // 503 + Retry-After: 30
      if (r.status === 400) throw new PermanentError(r.message); // 422: sem retry
    },
  }),
});
```

| O handler | Resposta | O runner |
|---|---|---|
| retorna | `204` | `completed` |
| lança `PermanentError` | `422` | `failed`, sem retry |
| lança `RetryLaterError(s)` | `503` + `Retry-After` | tenta de novo em `s` segundos |
| lança qualquer outro erro | `500` | tenta de novo com backoff |
| fila sem handler | `503` | tenta de novo (num deploy gradual, a versão nova pode ainda não ter chegado) |
| assinatura inválida | `401` | nada roda |

`runner.handler()` devolve `(req: Request) => Promise<Response>`: serve para `Bun.serve`, Hono (`app.post('/jobs', (c) => handle(c.req.raw))`), rotas do Next.js e `Deno.serve`.

**O mesmo job pode chegar mais de uma vez, até ao mesmo tempo** (timeout, retry, uma instância do runner que morre). Use `job.id` como chave de idempotência, com uma garantia do seu banco (`UNIQUE`), antes de efeitos que não podem repetir.

### Passos duráveis

Um job longo vira uma sequência de passos. Cada passo roda uma vez e tem o resultado guardado no runner; se algo falhar, ou o app reiniciar, só o passo que falhou roda de novo:

```ts
'report.build': async ({ officeId }, job) => {
  const rows = await job.step.run('fetch', () => loadRows(officeId));
  await job.step.run('charge', () => billing.charge(officeId, rows.length));
  await job.step.sleep('cool-down', 24 * 3600_000);   // não segura worker
  await job.step.run('follow-up', () => remind(officeId));
},
```

- Ids únicos no job e estáveis entre deploys. Renomear um passo de um fluxo em andamento faz ele rodar de novo.
- O código fora de `step.run` roda em toda chamada: efeitos só dentro dos passos.
- Resultados passam por JSON (uma `Date` volta como string); até 1 MiB cada.
- `job.attempt` conta as tentativas do passo atual; `maxAttempts` vale por passo.
- `Promise.all` com vários passos funciona, mas roda um passo por chamada, em sequência.

### Cron e filas

```ts
await runner.schedule('report:daily', { queue: 'email.send', cron: '0 8 * * 1-5', timezone: 'America/Sao_Paulo', payload: {...} });
await runner.unschedule('report:daily');

// todos os schedules com o prefixo passam a ser exatamente estes: cria/atualiza e apaga o resto
await runner.syncSchedules('routine:', routines.map((r) => [`routine:${r.id}`, { queue: 'routine.run', cron: r.cron, payload: { routineId: r.id } }]));

await runner.setConcurrency('invoices.submit', 2); // no máximo 2 ao mesmo tempo, em todas as instâncias

// só os campos passados mudam; null remove o limite
await runner.configureQueue('ai.generate', {
  keyConcurrency: 1,                          // 1 por concurrencyKey de cada vez
  rateLimit: { limit: 60, periodMs: 60_000 }, // no máximo 60 iniciados por minuto
});
await runner.enqueue('ai.generate', { officeId: 42 }, { concurrencyKey: 'office:42' });
```

## Migrando do pg-boss

| pg-boss | runner-sdk |
|---|---|
| `boss.send(q, data, { retryLimit: 3, retryDelay: 5, expireInSeconds: 600 })` | `runner.enqueue(q, data, { maxAttempts: 4, retryDelayMs: 5000, timeoutMs: 600_000 })` |
| `boss.sendAfter(q, data, opts, date)` | `runner.enqueue(q, data, { runAt: date })` |
| `boss.schedule(q, cron, data, { tz, key })` | `runner.schedule(key, { queue: q, cron, timezone: tz, payload: data })` |
| `getSchedules` + `unschedule` em loop | `runner.syncSchedules(prefix, wanted)` |
| `singletonKey` (+ `singletonSeconds`) | `{ dedupKey }` (+ `dedupWindowMs`) |
| `boss.work(q, { localConcurrency: 2 }, fn)` | `runner.setConcurrency(q, 2)` + `runner.handler({ [q]: fn })` (o limite é **global**, não por processo) |
| `throw` para retentar | `throw` (500); `PermanentError` para não retentar |
| `boss.work` puxa jobs (processo worker) | o runner chama o seu app por HTTP: o "worker" vira um `Bun.serve` |

Diferenças que importam:

- **retryLimit conta retries, maxAttempts conta tentativas**: `retryLimit: 3` = `maxAttempts: 4`.
- **O backoff é sempre exponencial com jitter.** Não há delay fixo.
- **Um job por requisição.** O `batchSize` do pg-boss não existe: o runner controla a concorrência.

## Exemplo e testes

```sh
bun test                       # unitários (sem runner)
bunx tsc --noEmit              # tipos
bun examples/app.ts --produce  # contra um runner local (veja o cabeçalho do arquivo)
```
