# Protocolo runner ↔ app

Este é o contrato entre o runner e o app que executa os jobs. Ele é o produto: o SDK TypeScript é só o primeiro cliente, e qualquer linguagem que siga este documento funciona.

> Versão 1 (fase 2). Mudar o formato da assinatura ou do envelope é uma mudança incompatível.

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
| `attempt` | Começa em 1. A partir da fase 3, retries incrementam. |
| `payload` | O JSON enviado em `POST /v1/jobs`, sem alteração de conteúdo. |
| `created_at` | Quando o job foi enfileirado. |

## A resposta

| O app responde | O runner registra |
|---|---|
| `2xx` | `completed`. O corpo é ignorado. |
| Qualquer outro status | `failed`, com `app answered <status>: <primeiro 1 KB do corpo>` em `last_error`. |
| `3xx` | `failed`. **Redirects não são seguidos.** |
| Nada dentro de `RUNNER_DISPATCH_TIMEOUT` (30 s) | `failed`, com `no answer within ...`. |
| Erro de conexão (DNS, recusada, TLS) | `failed`, com a mensagem do erro. |

A partir da fase 3, falhas passam a ser retentadas com backoff; o status vai separar o que vale retentar (`5xx`, `429`, timeout) do que não vale (`4xx`).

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

O runner **não consegue garantir** que o job rodou uma vez só. O caso clássico: o app terminou o trabalho, mas a resposta não chegou (timeout, conexão caiu). O runner registra falha, e com retries (fase 3) vai mandar de novo.

Por isso: **o app deve tratar `id` como chave de idempotência**. Antes de efeitos colaterais irreversíveis (enviar e-mail, cobrar, emitir nota), confira se aquele `id` já foi processado.

Outras regras para o app:

- Responda rápido. Trabalho longo deve terminar dentro do timeout; a fase 4 traz heartbeat para jobs longos.
- Observe o cancelamento da requisição (`req.signal` no Bun, `r.Context()` no Go) para parar de trabalhar quando o runner desistir.
