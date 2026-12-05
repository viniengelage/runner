# Protocolo runner ↔ app

Este é o contrato entre o runner e o app que executa os jobs. Ele é o produto: o SDK TypeScript é só o primeiro cliente, e qualquer linguagem que siga este documento funciona.

> Versão 1. Campos novos (como `steps`) são aditivos: um app que não os conhece continua funcionando. Mudar o formato da assinatura ou dos campos existentes é uma mudança incompatível.

## Visão geral

```
app ──POST /v1/jobs (API key)──▶ runner ──grava──▶ Postgres
                                   │
                    worker pega o job (SKIP LOCKED)
                                   │
app ◀──POST <endpoint> (assinado)──┘
    └── 2xx = concluído · outro status, erro de rede ou timeout = falhou
```

Cada projeto tem **um endpoint** (`runner project endpoint <slug> <url>`). Todas as filas do projeto vão para ele; o app decide o que fazer pelo campo `queue`.

## A requisição

```http
POST <endpoint>
Content-Type: application/json
User-Agent: runner
Runner-Job-Id: 01a242d7-a080-7c40-8815-32bb05628aa8
Runner-Attempt: 1
Runner-Signature: t=1733300000,v1=9b35f372...

{
  "id": "01a242d7-a080-7c40-8815-32bb05628aa8",
  "queue": "emails",
  "attempt": 1,
  "payload": { "to": "ana@exemplo.com" },
  "created_at": "2026-12-04T17:56:00.123-03:00"
}
```

| Campo | |
|---|---|
| `id` | ID do job. **É a chave de idempotência do app**: o mesmo job pode chegar mais de uma vez (veja abaixo). |
| `queue` | Nome da fila, como foi enfileirado. |
| `attempt` | Começa em 1 e sobe a cada retry. Com passos, conta as tentativas do passo atual. |
| `payload` | O JSON enviado em `POST /v1/jobs`, sem alteração de conteúdo. |
| `created_at` | Quando o job foi enfileirado. |
| `steps` | Só em jobs com [passos](#passos-duráveis): os concluídos, `{"<id>": {"result": ...}}`. |

## A resposta

| O app responde | O runner faz |
|---|---|
| `2xx` | `completed`. O corpo é ignorado. |
| `2xx` com `Runner-Step` | Um passo novo terminou: grava e chama de novo (veja abaixo). |
| `5xx`, `408`, `429` | Falha **retentável**: tenta de novo com backoff, até `max_attempts`. |
| Outro `4xx` | Falha **final**, sem retry. É assim que o app diz "este pedido nunca vai dar certo" (payload inválido, registro apagado). |
| `3xx` | Falha final. **Redirects não são seguidos.** |
| Nada dentro do timeout | Retentável, com `no answer within ...`. O app pode ter feito o trabalho. |
| Erro de conexão (DNS, recusada, TLS) | Retentável. |

`last_error` guarda `app answered <status>: <primeiro 1 KB do corpo>`, e cada tentativa fica registrada em `job_attempts`.

### Retry-After

Se o app responder com `Retry-After` (em segundos, `120`, ou data HTTP), o runner espera esse tempo em vez do backoff, até o máximo de 1 hora. Serve para "estou sobrecarregado, volte em 30 s" e para limites de taxa de terceiros.

### Backoff

Sem `Retry-After`, a espera depois da tentativa *n* é sorteada entre `retry_delay_ms × 2^(n-1) / 2` e `retry_delay_ms × 2^(n-1)`, com teto de 1 hora. Com o padrão de 1 s: 0,5–1 s, 1–2 s, 2–4 s...

## Passos duráveis

Um job pode ser um fluxo de vários passos que sobrevive a falhas, deploys e esperas longas sem refazer o que já terminou (decisão 011). O app que não usa passos não muda nada.

A cada chamada, o envelope traz em `steps` os passos já concluídos. O app pula esses (usa o resultado guardado), executa **o primeiro passo novo** e responde:

```http
HTTP/1.1 200 OK
Runner-Step: 1
Content-Type: application/json

{"id": "charge", "result": {"charged": 3}}
```

O runner grava o passo e chama de novo na hora, agora com `charge` em `steps`. Para dormir, `{"id": "cool-down", "sleep_until": "2026-12-06T08:00:00Z"}`: o job volta à fila nesse horário, sem segurar worker, e o passo aparece em `steps` com `"result": null` só depois que o horário passar. Quando todos os passos estiverem feitos, o app responde `2xx` **sem** o header, e o job fica `completed`.

| Regra | |
|---|---|
| `id` | 1 a 255 caracteres, único no job e estável entre deploys. |
| `result` | Qualquer JSON, até 1 MiB. Sem `result`, vale `null`. |
| `result` e `sleep_until` | Um ou outro, nunca os dois. |
| Passos por job | Até 1000. |
| Relato inválido | Falha final: a mesma chamada traria o mesmo relato. |
| O mesmo `id` duas vezes | Vale o primeiro resultado. |
| Falha num passo | Retry normal, mas `attempt` e `max_attempts` contam **por passo**: cada passo tem suas tentativas. |

O código fora dos passos roda em toda chamada; efeitos que não podem repetir ficam dentro de um passo. Um passo ainda pode rodar duas vezes se o app morrer depois do efeito e antes de responder (pelo menos uma vez, veja abaixo).

O vetor de teste compartilhado está em `internal/protocol/testdata/steps.json`.

## Opções por job

Em `POST /v1/jobs`, ao lado de `queue` e `payload`:

| Campo | Padrão | |
|---|---|---|
| `max_attempts` | `3` | Total de tentativas, a primeira incluída (1–100). |
| `retry_delay_ms` | `1000` | Base do backoff (0–3600000). `0` retenta imediatamente. |
| `timeout_ms` | `RUNNER_DISPATCH_TIMEOUT` | Quanto esperar a resposta em cada tentativa (100–900000). |
| `idempotency_key` | — | Até 255 caracteres. Repetir o pedido com a mesma chave devolve o job original (`200`, header `Idempotent-Replayed: true`) em vez de criar outro. Mesma chave com fila ou payload diferente: `409`. Também aceito no header `Idempotency-Key`. |
| `run_at` | agora | RFC 3339. O job não roda antes disso (até 1 ano à frente; no passado = já). |
| `delay_ms` | — | Atalho para `run_at = agora + delay`. Não junto com `run_at`. |
| `dedup_key` | — | Até 255 caracteres. Enquanto houver um job **da mesma fila** com essa chave em `pending` ou `running`, o pedido devolve esse job (`200`, header `Deduplicated: true`) em vez de criar outro. O payload pode ser diferente, e a chave volta a valer quando o job termina. |
| `dedup_window_ms` | — | Com `dedup_key`: também devolve um job com a chave criado dentro da janela, mesmo que já tenha terminado (cancelados não contam). 1000 ms a 1 ano. É o "no máximo um por hora". |
| `concurrency_key` | — | Até 255 caracteres. Agrupa jobs da fila para o `key_concurrency` dela (veja abaixo). Volta no job como `concurrency_key`. |

**Idempotência × deduplicação.** A `idempotency_key` protege contra o *mesmo pedido* chegando duas vezes (retry de rede): vale para sempre, e payload diferente é erro. A `dedup_key` junta *pedidos diferentes* que não precisam de um job cada ("recalcular o relatório do escritório 42" disparado cinco vezes em seguida). Com as duas no mesmo pedido, a deduplicação é conferida primeiro.

Equivalência com o pg-boss: `singletonKey` → `dedup_key`; `singletonSeconds` → `dedup_window_ms`; `retryLimit: 3` → `max_attempts: 4`; `retryDelay: 5` → `retry_delay_ms: 5000`; `expireInSeconds: 600` → `timeout_ms: 600000`. O backoff é sempre exponencial.

## Schedules (cron)

```http
PUT /v1/schedules/{key}
{"queue": "reminders", "cron": "0 8 * * 1-5", "timezone": "America/Sao_Paulo", "payload": {...},
 "max_attempts": 3, "retry_delay_ms": 1000, "timeout_ms": 30000}
```

- Cria (`201`) ou substitui (`200`) o schedule da chave. Repetir com a mesma definição não muda nada nem adia o próximo disparo.
- `cron`: 5 campos (minuto hora dia mês dia-da-semana) ou `@hourly`, `@daily`... `timezone`: nome IANA, padrão `UTC`.
- Cada disparo é um job comum na fila indicada, com o payload do schedule. Disparos perdidos com o runner fora do ar viram **um** job, não vários.
- `GET /v1/schedules`, `GET /v1/schedules/{key}`, `DELETE /v1/schedules/{key}` (`204`; jobs já criados continuam).
- Chave: 1–255 caracteres entre letras, dígitos, `.`, `_`, `:` e `-`.

## Limites por fila

```http
PUT /v1/queues/{name}
{"concurrency": 2, "key_concurrency": 1, "rate_limit": {"limit": 60, "period_ms": 60000}}
```

Todos valem **somando todas as instâncias do runner**:

| Campo | |
|---|---|
| `concurrency` | No máximo N jobs da fila rodando ao mesmo tempo (1–10000). |
| `key_concurrency` | No máximo N rodando ao mesmo tempo **por `concurrency_key`** (1–10000). Jobs sem chave só respeitam os outros limites. |
| `rate_limit` | No máximo `limit` jobs **iniciados** a cada `period_ms` (`limit` 1–1000000, `period_ms` 1000–86400000). É um token bucket: aceita rajadas de até `limit` e repõe aos poucos. Retries também gastam. |

Só os campos enviados mudam; os outros ficam como estão. `null` remove aquele limite (`{"concurrency": null}`), e trocar o `rate_limit` começa com o balde cheio. A resposta e o `GET /v1/queues` trazem `name`, `concurrency`, `key_concurrency`, `rate_limit`, `rate_period_ms` e `updated_at`. A fila não precisa existir antes: a configuração e os jobs só a referenciam pelo nome.

Entre filas sem limite, o runner pega os jobs **em rodízio**: o mais antigo de cada fila, depois o segundo de cada uma, e assim por diante. Uma fila com 100 mil jobs não faz outra esperar por eles.

## Estados

```
pending ──▶ running ──▶ completed
   ▲           │
   └── retry ──┤ (falha retentável e ainda há tentativas: volta com run_at no futuro)
               ├──▶ failed      (sem tentativas ou falha final: o "dead letter")
               └──▶ cancelled   (POST /v1/jobs/{id}/cancel)
```

- `POST /v1/jobs/{id}/cancel`: para jobs `pending` ou `running`. Um job rodando **não é interrompido** (a chamada HTTP já saiu), mas o resultado é descartado e não há retry.
- `POST /v1/jobs/{id}/retry`: para jobs `failed` ou `cancelled`. Dá **uma tentativa a mais**, agora.
- Fora desses estados, as duas respondem `409`.

## Assinatura

```
Runner-Signature: t=<unix segundos>,v1=<hex(HMAC-SHA256(segredo, "<t>.<corpo>"))>
```

Para verificar, o app:

1. Lê o **corpo cru**, antes de qualquer `JSON.parse`. Reserializar muda espaços e ordem de chaves e a assinatura não bate.
2. Separa `t` e os valores `v1` do header. Pode haver mais de um `v1` (rotação de segredo): basta um bater.
3. Rejeita se `|agora - t| > 5 minutos`. Isso impede **replay**: uma requisição capturada deixa de valer.
4. Calcula `HMAC-SHA256(segredo, t + "." + corpo)` e compara com **comparação de tempo constante** (`timingSafeEqual`, `hmac.Equal`).
5. Se falhar, responde `401` e não executa nada.

O segredo é por projeto: `runner project secret <slug>`.

### Vetor de teste

Toda implementação deve produzir exatamente isto:

```
segredo: rs_test
t:       1733300000
corpo:   {"hello":"world"}
header:  t=1733300000,v1=9b35f37294880b680ba64870b54ef94b134dbdd7d8f14cf154d88e2992b3224e
```

```sh
echo -n '1733300000.{"hello":"world"}' | openssl dgst -sha256 -hmac rs_test -hex
```

Implementações de referência: `internal/protocol` (Go) e `scripts/receiver.ts` (TypeScript).

## Entrega pelo menos uma vez

O runner **não consegue garantir** que o job rodou uma vez só. O caso clássico: o app terminou o trabalho, mas a resposta não chegou (timeout, conexão caiu). O runner registra uma falha retentável e **manda de novo**.

O mesmo vale quando uma instância do runner morre ou congela no meio de um job: outra instância o reenvia depois do lease (30 s), e as duas entregas podem estar **rodando ao mesmo tempo** no app.

Por isso: **o app deve tratar `id` como chave de idempotência**, com uma garantia do banco (`UNIQUE`, lock), não só um `SELECT` antes de agir, que não protege contra duas entregas simultâneas. Antes de efeitos colaterais irreversíveis (enviar e-mail, cobrar, emitir nota), confira se aquele `id` já foi processado.

Outras regras para o app:

- Responda rápido. Trabalho longo deve terminar dentro do timeout; a fase 4 traz heartbeat para jobs longos.
- Observe o cancelamento da requisição (`req.signal` no Bun, `r.Context()` no Go) para parar de trabalhar quando o runner desistir.
