*[Read in English](phase-2.md)*

# Fase 2: despacho HTTP assinado

## O que tem

- **Migration 0005**: `projects.endpoint_url` e `projects.signing_secret`. Projetos antigos viram `simulate://`, então o comportamento da fase 1 não muda.
- **`internal/protocol`**: `Sign` e `Verify`, o envelope e os nomes dos headers. É o contrato em código ([`docs/protocol.pt-BR.md`](../protocol.pt-BR.md)).
- **`internal/dispatch`**: o `Dispatcher`, que implementa `worker.Handler`. Busca o endpoint do projeto, monta o envelope, assina e faz o `POST`. O worker não mudou nada: ele só recebeu outro handler.
- **CLI**: `project create <slug> --endpoint URL`, `project endpoint <slug> <url>`, `project secret <slug>`.
- **`RUNNER_DISPATCH_TIMEOUT`** (padrão 30 s).
- **`scripts/receiver.ts`**: um app em Bun que verifica a assinatura e executa o job. É o lado TypeScript do contrato e um rascunho do SDK.

## Por que o worker não mudou

O pool chama `handler.Handle(ctx, job)` e só quer saber se voltou erro. Na fase 1 o handler era o `Simulate`; agora é o `Dispatcher`. É a vantagem de uma **interface pequena** em Go: `Handler` tem um método só, e qualquer tipo que tenha esse método serve, sem declarar `implements`. Os testes do worker continuam usando `HandlerFunc` e `Simulate`, sem HTTP nenhum.

## Rodando com um app de verdade

```sh
make dev   # terminal 1, runner em :8080

# terminal 2
KEY=$(go run ./cmd/runner project create meu-app --endpoint http://localhost:3000/jobs)
RUNNER_SIGNING_SECRET=$(go run ./cmd/runner project secret meu-app) bun scripts/receiver.ts

# terminal 3
curl -X POST localhost:8080/v1/jobs -H "Authorization: Bearer $KEY" \
  -d '{"queue":"emails","payload":{"sleep_ms":200}}'
```

## O experimento: o app fez, o runner acha que falhou

Com `RUNNER_DISPATCH_TIMEOUT=1s`, três jobs: um rápido, um que falha, um de 2,5 s.

```
runner (GET /v1/jobs/<id>)                                         receiver.ts
completed  null                                                    ✓ emails/05628aa8 #1 done
failed     app answered 500: smtp down                             ✗ emails/29caedb0 #1 failed: smtp down
failed     no answer within 1s (the app may still have run the job) ✓ emails/7d0142a7 #1 done (but the runner had already hung up)
```

A terceira linha é o ponto da fase. **O banco diz `failed`, mas o e-mail foi enviado.** O runner esperou 1 s, desistiu e fechou a conexão. O receptor não estava olhando para isso e terminou o trabalho mesmo assim.

E não tem como o runner saber. Do lado dele, "o app nem recebeu", "o app está processando" e "o app terminou, mas a resposta se perdeu" parecem iguais: silêncio. É o **problema dos dois generais**: nenhuma quantidade de mensagens dá certeza para os dois lados ao mesmo tempo.

As consequências guiam as próximas fases:

- **Fase 3 (retry)** vai reenviar esse job. Se o app não se proteger, o e-mail sai duas vezes. Por isso o protocolo diz que `id` é a chave de idempotência do app.
- **Fase 5** mostra por que "exactly-once" é, na prática, **at-least-once + idempotência** de quem recebe.

Também está em teste: `go test -run TestTimeoutWhileAppKeepsWorking -v ./internal/dispatch/`.

## O experimento: atacando o receptor

Com o receptor rodando, forjar requisições com `openssl`:

```sh
BODY='{"id":"x","queue":"emails","attempt":1,"payload":{},"created_at":"2026-12-04T00:00:00Z"}'

# replay: assinatura válida, mas de 10 minutos atrás
T=$(( $(date +%s) - 600 ))
SIG=$(echo -n "$T.$BODY" | openssl dgst -sha256 -hmac "$SECRET" -hex | awk '{print $NF}')
curl -X POST localhost:3000/jobs -H "Runner-Signature: t=$T,v1=$SIG" -d "$BODY"
# → 401 signature expired

# adulteração: assinatura nova, corpo trocado depois de assinar
T=$(date +%s)
SIG=$(echo -n "$T.$BODY" | openssl dgst -sha256 -hmac "$SECRET" -hex | awk '{print $NF}')
curl -X POST localhost:3000/jobs -H "Runner-Signature: t=$T,v1=$SIG" -d "${BODY/x/y}"
# → 401 signature mismatch
```

Por que cada peça existe:

- **HMAC** em vez de um token fixo no header: um token vazado em log vale para sempre e para qualquer corpo. O HMAC prova que quem assinou tem o segredo *e* que o corpo não mudou.
- **Timestamp dentro do HMAC**: sem ele, uma requisição capturada (log de proxy, ferramenta de debug) pode ser reenviada à vontade. Como `t` faz parte do que foi assinado, o atacante não consegue atualizá-lo.
- **Tolerância de 5 minutos** e não de 5 segundos: os relógios do runner e do app nunca estão perfeitamente iguais.
- **Comparação em tempo constante** (`hmac.Equal`, `timingSafeEqual`): um `==` comum para no primeiro byte diferente. Medindo o tempo de resposta, dá para descobrir a assinatura byte a byte.
- **Assinar o corpo cru**: `JSON.parse` + `JSON.stringify` pode mudar espaços e ordem das chaves, e a assinatura deixa de bater.

## Conceitos de Go que apareceram

**`context.WithTimeout`**: o mesmo `context` da fase 0, agora com prazo. A requisição HTTP é criada com `http.NewRequestWithContext(ctx, ...)`; quando o prazo vence, o Go fecha a conexão e `client.Do` devolve um erro que satisfaz `errors.Is(err, context.DeadlineExceeded)`. Se o desligamento cancelar o contexto do job, a mesma requisição é abortada.

**Tipos de erro**: `HTTPError` e `TimeoutError` são structs que implementam `Error() string`. Quem chama usa `errors.As(err, &httpErr)` para recuperar o status. É o equivalente a `instanceof` de uma classe de erro no TypeScript, e é o que a fase 3 vai usar para decidir o que retentar.

**`io.LimitReader`**: o corpo da resposta de erro pode ser enorme (uma página HTML de 2 MB). Lemos só 1 KB para o `last_error`, descartamos até 64 KB para a conexão poder ser reaproveitada, e fechamos.

## O que ficou de fora (de propósito)

- **Retry**: toda falha ainda é final. Fase 3.
- **Distinguir 4xx de 5xx**: o status já fica no `HTTPError`, mas por enquanto não muda nada.
- **Jobs mais longos que o timeout**: fase 4 (heartbeat).
- **Cache do endpoint**: cada job faz um `SELECT` por chave primária no projeto. É barato e a troca de endpoint vale no próximo job, sem cache para invalidar.
