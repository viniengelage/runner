# Exercícios e roteiros

Cada exercício leva de 5 a 15 minutos. A resposta ou o que esperar está logo abaixo.

## 1. O semáforo na prática

Rode o servidor com concorrência 3:

```text
RUNNER_WORKER_CONCURRENCY=3 make dev
```

No painel, dispare "30 lentos". Quantas faixas o worker mostra? E o card "Rodando"?

*O que esperar*: no máximo 3 faixas e "3 / 3". A fila diminui de 3 em 3.

## 2. Duas instâncias

Em outro terminal:

```text
RUNNER_HTTP_ADDR=:8081 make dev
```

Dispare uma rajada de 200. Os dois workers aparecem na timeline? Algum job aparece nos dois?

*O que esperar*: dois workers, cada um com até 10 faixas, dividindo a fila. Nenhum job repetido: é o `SKIP LOCKED` entre processos diferentes.

## 3. SKIP LOCKED à mão

Faça o experimento dos dois `psql` do capítulo 9, com e sem `SKIP LOCKED`.

*Pergunta extra*: com `FOR UPDATE` sem `SKIP LOCKED`, o segundo terminal recebe o **mesmo** job depois do `ROLLBACK` do primeiro? E depois de um `COMMIT` que mudou o estado para `running`?

*Resposta*: depois do `ROLLBACK`, sim, porque o job continua `pending`. Depois do `COMMIT` com `running`, o Postgres reavalia o `WHERE state = 'pending'` na versão nova da linha, descarta essa linha e pode devolver **menos** linhas que o `LIMIT`.

## 4. Mexendo no laboratório

Na aba Laboratório, rode com latência 0 ms e depois com 50 ms.

*O que esperar*: com 0 ms, as diferenças diminuem e a estratégia ingênua duplica menos, porque a janela entre `SELECT` e `UPDATE` é menor. A janela nunca chega a zero: com latência real de rede, o problema sempre aparece em produção.

Agora rode com **1 worker**. As três estratégias empatam. Por quê?

*Resposta*: sem concorrência, não há disputa. Muitos bugs de concorrência são invisíveis em desenvolvimento justamente porque lá só existe um processo.

## 5. Panic isolado

Dispare o preset "1 panic" junto com uma rajada. Abra o job que falhou.

*O que esperar*: `last_error = "panic: simulated panic"`. Os outros jobs seguiram normalmente. No log do servidor aparece o stack trace.

## 6. Quebre o lock de propósito

Em `internal/db/migrate.go`, troque `pg_advisory_lock(hashtext($1))` por `$1::text` e rode:

```text
go test -count=5 ./internal/db/
```

*O que esperar*: falhas com `duplicate key value`. Desfaça a mudança depois.

## 7. O zumbi

Reproduza o job zumbi (capítulo 12). Depois responda: se você simplesmente devolvesse para `pending` todo job `running` há mais de 1 minuto, o que poderia dar errado?

*Resposta*: um job legítimo que demora 2 minutos seria pego por outro worker enquanto o primeiro ainda roda. Por isso a fase 4 usa **heartbeat**: o critério não é "quanto tempo rodando", e sim "há quanto tempo o worker não dá sinal de vida".

## 8. Leia o código

Abra `internal/worker/worker.go` e responda:

1. O que aconteceria se `freed` fosse criado sem capacidade (`make(chan struct{})`)?
2. Por que `execute` recebe `jobCtx`, e não `ctx`?

*Respostas*:

1. Sem buffer, um envio não bloqueante (`select` com `default`) só funciona se o loop estiver **naquele instante** parado no `select` de espera. Um job que termina enquanto o loop está ocupado (no meio de um `Claim`, por exemplo) perderia o aviso, e o slot ficaria ocioso até o próximo poll. Com capacidade 1, o aviso fica guardado até o loop voltar a esperar.
2. Porque `ctx` é cancelado no desligamento. Os jobs precisam continuar rodando até terminar ou até o timeout, então usam um contexto separado.
