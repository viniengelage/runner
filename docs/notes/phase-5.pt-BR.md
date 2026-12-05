*[Read in English](phase-5.md)*

# Fase 5: idempotency keys

> Versão reduzida para o MVP: só a chave no enfileiramento. Expiração de chaves e deduplicação por janela de tempo ficam para depois.

## O que tem

- **Migration 0008**: `jobs.idempotency_key` e um índice `UNIQUE (project_id, idempotency_key)` parcial.
- **`POST /v1/jobs`** aceita `idempotency_key` no corpo ou o header `Idempotency-Key`.

| Situação | Resposta |
|---|---|
| Chave nova | `201`, job criado |
| Mesma chave, mesma fila e payload | `200` com o **job original** e `Idempotent-Replayed: true` |
| Mesma chave, fila ou payload diferente | `409 idempotency_key_reused` |
| Sem chave | `201`, sempre um job novo |

## O problema, visto do outro lado

As fases 2 a 4 foram sobre o runner entregar duas vezes ao app. Esta é o espelho: **o app pedindo duas vezes ao runner**.

```
app ──POST /v1/jobs──▶ runner   grava o job
app ◀──── 201 ──────╳ runner    a resposta se perde (timeout, deploy, rede)
app ──POST /v1/jobs──▶ runner   o app tenta de novo: segundo job
```

O app não tem como saber se o primeiro pedido valeu. É o mesmo silêncio da fase 2, agora na outra direção. Sem uma chave, o retry do cliente cria uma cobrança duplicada, um e-mail duplicado ou dois lembretes.

## O experimento: verificar antes de inserir

`go test -run TestIdempotencyRace -v ./internal/queue/`

20 cópias do mesmo pedido chegam ao mesmo tempo.

```
naive select then insert:  20 requests → 20 jobs
unique index:              20 requests → 1 job, 1 created
```

O jeito ingênuo é o primeiro que vem à cabeça:

```sql
SELECT exists(SELECT 1 FROM jobs WHERE key = 'order-42');  -- todos veem "não existe"
INSERT INTO jobs ...;                                       -- todos inserem
```

É o **read-then-write** do claim ingênuo da fase 1, de novo. Entre ler e escrever, os outros também leram. Nenhuma quantidade de cuidado no código da aplicação fecha essa janela; só o banco consegue, porque é o único lugar que vê todas as escritas em ordem.

O jeito certo:

```sql
INSERT INTO jobs (..., idempotency_key) VALUES (...)
ON CONFLICT (project_id, idempotency_key) WHERE idempotency_key IS NOT NULL DO NOTHING
RETURNING ...;
```

O índice único decide quem chegou primeiro, de forma atômica. Quem perde não recebe erro, recebe zero linhas, e então busca o job que ganhou.

## Por que comparar o payload

Se a mesma chave chega com outro payload, o cliente está reaproveitando chaves por engano (um contador que reiniciou, uma chave fixa num teste). Responder `200` com o job antigo esconderia o bug: o cliente acharia que enfileirou `{"valor": 200}` e o job tem `{"valor": 100}`. Por isso `409`, como faz o Stripe.

A comparação usa `jsonb`, então `{"a":1,"b":2}` e `{ "b": 2, "a": 1 }` são iguais: o que importa é o conteúdo, não a formatação.

## Por que "exactly-once" é ilusão

Juntando as fases 2 a 5:

| Trecho | O que pode duplicar | Quem resolve |
|---|---|---|
| app → runner (`POST /v1/jobs`) | o retry do cliente | idempotency key, no runner |
| runner → app (entrega) | timeout, retry, worker que morre | `id` do job, no app |

Nenhuma das pontas consegue garantir sozinha que algo acontece exatamente uma vez. O que existe é **at-least-once** em cada trecho, mais **deduplicação** em quem recebe. Kafka, SQS FIFO e Temporal, que anunciam "exactly-once", fazem a mesma coisa por dentro: entrega repetida mais deduplicação por chave, dentro de uma fronteira que eles controlam.

## Como o Lastro vai usar

- Rotinas e cron (fase 6): a chave será `schedule:<id>:<horário>`. Se duas instâncias dispararem o mesmo minuto, só um job nasce.
- Ações iniciadas por usuários: a chave vem do registro que originou o job (`invoice:<id>:submit`), não de um UUID aleatório por requisição. Um UUID novo a cada tentativa não deduplica nada.

## O que ficou de fora

- **Expiração**: a chave vale enquanto o job existir. O Stripe expira em 24 h; aqui ela some quando o job é apagado (purge).
- ~~**Deduplicação por janela**~~: feita, veja a segunda parte abaixo.

# Segunda parte: deduplicação por chave e por janela

A idempotency key resolve "o mesmo pedido chegou duas vezes". Falta o caso vizinho: **pedidos diferentes que não precisam de um job cada.** Um usuário salva o cadastro cinco vezes em dez segundos, e cada salvamento pede "recalcular o relatório do escritório 42". Basta um job, o que estiver esperando. É o `singletonKey` do pg-boss.

```
dedup_key        → enquanto um job da fila com a chave está pending/running, devolve esse job
dedup_window_ms  → também devolve um criado dentro da janela, mesmo terminado (cancelados não contam)
```

Diferenças para a idempotency key: o escopo é **projeto + fila**, o payload pode mudar sem erro, e a chave tem prazo (o fim do job, ou a janela).

## Por que não um índice único

A idempotency key se apoia num índice único: o banco decide sozinho quem chegou primeiro. "Único entre os não terminados" até caberia num índice parcial. Mas "único entre os criados na última hora" não cabe, porque um índice não sabe o que é `now()`.

Então o enqueue com `dedup_key` abre uma transação e:

1. Pega `pg_advisory_xact_lock(espaço, hashtext(projeto/fila/chave))`, que vale até o commit. Quem enfileira a mesma chave espera aqui; chaves diferentes não se tocam, a não ser por colisão de hash, que só faz duas chaves esperarem uma pela outra.
2. Num **statement novo**, procura o job a repetir. É o mesmo cuidado do claim com limite (fase 7): em READ COMMITTED, o snapshot é tirado no início de cada statement. Procurar dentro do statement que trava usaria um snapshot de antes da espera e não veria o job que o outro acabou de commitar.
3. Se não achou, insere. O commit solta a trava.

O espaço de chaves de duas partes (`int4, int4`) não se sobrepõe ao de uma parte (`bigint`), que é o usado pela trava das migrações.

```
TestDedupCannotBeRaced (30 enqueues da mesma chave ao mesmo tempo)
  procura, depois insere   → 24 jobs
  trava a chave, procura   → 1 job
```

A resposta é `200` com `Deduplicated: true`, para diferenciar do `Idempotent-Replayed: true` da idempotência. O SDK manda `dedupKey`/`dedupWindowMs`, mas **não** retenta sozinho por causa delas: se o primeiro job terminar entre duas tentativas, a segunda cria outro. Só a idempotency key torna o enqueue seguro de repetir.

## O que continua de fora

- **Expiração da idempotency key**: continua valendo enquanto o job existir.
- **Debounce** ("espere 30 s de silêncio e rode o último payload"): a dedup mantém o **primeiro** job e descarta os payloads seguintes. Se o handler precisa do estado mais recente, ele deve ler do banco do app, não do payload.
