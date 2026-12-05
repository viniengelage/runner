*[Read in English](phase-8.md)*

# Fase 8: SDK TypeScript

> Versão do MVP: cliente, handler e tipos. Sem build para npm ainda (o pacote exporta o `.ts`, que Bun e bundlers consomem direto).

## O que tem

`sdks/typescript`, sem dependências em runtime:

- **`src/signature.ts`**: `sign`/`verify`, o mesmo esquema do Go, conferido pelo mesmo vetor de teste do protocolo.
- **`src/client.ts`**: `enqueue`, `getJob`, `cancel`, `retry`, `schedule`, `unschedule`, `schedules`, `syncSchedules`, `setConcurrency`.
- **`src/handler.ts`**: um handler da Fetch API que verifica, roteia por fila e traduz exceções em status.
- **`examples/app.ts`**: produtor e consumidor no mesmo app, rodado contra o runner real.

## Decisões

### O handler é `(Request) => Promise<Response>`

É a assinatura da Fetch API, que Bun, Deno, Hono, Next.js e Cloudflare Workers adotaram. O SDK não depende de nenhum framework e não precisa de adaptadores. No Lastro, o processo worker deixa de ser um loop de `boss.work` e vira um `Bun.serve({ fetch: runner.handler({...}) })`.

### O tipo de erro decide o retry

O contrato da fase 3 é HTTP: `5xx` retenta, `4xx` não. Quem escreve um handler não deveria pensar em status. O SDK traduz:

```
return             → 204
PermanentError     → 422 (falha final)
RetryLaterError(s) → 503 + Retry-After: s
qualquer throw     → 500 (retry com backoff)
```

O padrão é **retentar**, como no runner: um erro desconhecido é mais vezes passageiro do que bug. Para não retentar é preciso dizer isso explicitamente.

### Fila sem handler: 503, não 404

Num deploy gradual, a instância antiga do app pode receber um job de uma fila que só a nova conhece. Com `404` (um 4xx), o runner mataria o job na primeira tentativa. Com `503`, o job volta e cai numa instância nova. O preço é que um nome de fila errado só falha depois de `max_attempts`, com a mensagem `no handler for queue X` no `last_error`.

### O cliente só retenta o que é seguro repetir

```ts
#call(method, path, body, safe)
```

Leituras, `PUT`, `DELETE` e `enqueue` **com idempotencyKey** são retentados em erro de rede e `5xx`. Um `enqueue` sem chave não: se a resposta se perdeu, repetir criaria um segundo job (fase 5). O teste `retries a 5xx only when the enqueue has an idempotency key` fixa isso.

### Tipos ponta a ponta

```ts
type Queues = { 'email.send': { to: string; template: 'welcome' | 'reminder' } };
const runner = createRunner<Queues>(...)
runner.enqueue('email.send', { to, template: 'promo' })  // erro de compilação
runner.handler({ 'email.send': (p) => p.template })      // p tem o tipo certo
```

O mesmo mapa serve ao produtor e ao consumidor, como o `QueuePayloads` do Lastro. O runner continua tratando o payload como JSON opaco: os tipos existem só no app. `examples/app.ts` tem dois `@ts-expect-error` que quebram o `tsc` se a checagem deixar de funcionar.

### `syncSchedules`

O `syncRoutines` do Lastro faz `schedule` para cada rotina ativa e `unschedule` para as que sumiram. Virou uma chamada: tudo com o prefixo `routine:` passa a ser exatamente a lista dada. O prefixo protege os outros schedules do projeto (`sweep:ai` não é apagado por um sync de rotinas).

## Ponta a ponta

`examples/app.ts --produce` contra um runner local:

```
[email.send] attempt 1 failed: invalid address not-an-email
[email] welcome → ana@example.com (attempt 1)
[invoices.submit] attempt 1 failed: provider busy
[invoice] inv-42 submitted on attempt 2

 queue           | state     | attempts | err
 email.send      | completed |        1 |
 email.send      | failed    |        1 | app answered 422: invalid address not-an
 invoices.submit | completed |        2 |
```

Quatro chamadas de `enqueue` geraram três jobs: a segunda chamada do e-mail de boas-vindas usou a mesma chave e recebeu o primeiro job. O endereço inválido virou `PermanentError`, `422` e falha final sem retry. A nota pediu para esperar 2 s (`RetryLaterError`) e passou na segunda tentativa.

## O que ficou de fora

- **Build e publicação no npm** (ESM + `.d.ts` para Node sem bundler).
- **Helper de idempotência** no consumidor (por exemplo, um adaptador que grava `job.id` numa tabela na mesma transação).
- **Tipos gerados a partir do protocolo** (OpenAPI).
