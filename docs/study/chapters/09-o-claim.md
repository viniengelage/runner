# Fase 1, parte B: o claim

**Claim** é o momento em que um worker diz "este job é meu". É a operação mais importante de uma fila, e a mais fácil de errar.

O requisito parece simples: **cada job vai para exatamente um worker**, e os workers não podem atrapalhar uns aos outros. Vamos ver três tentativas.

![As três estratégias, com dois workers.](img/claim_strategies.png)

## Tentativa 1: SELECT, depois UPDATE

É o que quase todo mundo escreve na primeira vez:

```sql
SELECT id FROM jobs
WHERE state = 'pending'
ORDER BY run_at, id LIMIT 5;

-- (o app recebe os ids)

UPDATE jobs SET state = 'running'
WHERE id = ANY($1);
```

O problema está **entre** os dois comandos. O worker A lê os jobs 1 a 5. Antes que ele faça o `UPDATE`, o worker B lê... os mesmos 1 a 5, porque ainda estão `pending`. Os dois "pegam". Os jobs rodam duas vezes.

Esse padrão tem nome: **read-then-write** (ler e depois escrever). Toda vez que uma decisão é tomada com base numa leitura e a escrita vem num passo separado, existe uma janela para outro processo ler a mesma coisa.

### O deadlock de brinde

No experimento, essa estratégia às vezes produziu um erro inesperado:

```text
ERROR: deadlock detected (SQLSTATE 40P01)
```

![Como dois UPDATEs se travam mutuamente.](img/deadlock.png)

Dois `UPDATE`s travam as mesmas linhas em **ordens diferentes**. A transação A travou a linha 3 e quer a 7; a B travou a 7 e quer a 3. Cada uma espera a outra para sempre. O Postgres detecta o ciclo e mata uma delas.

## Tentativa 2: FOR UPDATE

```sql
WITH next AS (
  SELECT id FROM jobs
  WHERE state = 'pending'
  ORDER BY run_at, id LIMIT 5
  FOR UPDATE
)
UPDATE jobs j SET state = 'running'
FROM next WHERE j.id = next.id
RETURNING j.*;
```

Duas mudanças:

1. Leitura e escrita viraram **um único comando** (uma CTE com `UPDATE`).
2. `FOR UPDATE` **trava** as linhas lidas até o fim da transação.

Agora, quando B tenta ler as linhas 1 a 5, elas estão travadas por A. B **espera**. Quando A termina, as linhas já são `running`, e B segue para as próximas.

Correto: nenhuma duplicata. Mas todos os workers tentam **as mesmas primeiras linhas** e ficam esperando quem chegou antes. Com 8 workers, eles formam uma fila indiana. O trabalho fica serial.

## Tentativa 3: FOR UPDATE SKIP LOCKED

```sql
WITH next AS (
  SELECT id FROM jobs
  WHERE state = 'pending' AND run_at <= now()
  ORDER BY run_at, id
  LIMIT $1
  FOR UPDATE SKIP LOCKED
)
UPDATE jobs j
SET state = 'running',
    attempts = j.attempts + 1,
    worker = $2,
    started_at = now()
FROM next
WHERE j.id = next.id
RETURNING ...;
```

Duas palavras a mais: **`SKIP LOCKED`**. Quem encontra uma linha travada **pula para a próxima**, em vez de esperar.

A trava 1 a 5. B encontra 1 a 5 travadas, pula, e pega 6 a 10. Ao mesmo tempo. Sem duplicatas e sem espera.

Esta é a query real de `queue.Store.Claim`. Ela também já incrementa `attempts`, registra o `worker` e marca `started_at`, tudo atômico.

> `SKIP LOCKED` foi criado para isso: o Postgres o adicionou na versão 9.5 (2016) pensando exatamente em filas.

## O experimento com números reais

O pacote `internal/lab` coloca 8 workers disputando 300 jobs, em lotes de 5, com 10 ms de latência simulada dentro de cada claim (a ida e volta da rede, que em produção existe sempre).

![Resultado real do experimento.](img/lab_results.png)

| Estratégia | Tempo | Claims | Duplicadas |
|---|---|---|---|
| SELECT, depois UPDATE | 740 ms | 2.365 | 2.065 |
| FOR UPDATE | 803 ms | 300 | 0 |
| SKIP LOCKED | 127 ms | 300 | 0 |

Leia a primeira linha com calma: **300 jobs viraram 2.365 execuções**. Num sistema real, seriam e-mails repetidos e cobranças em dobro. E ela nem foi rápida, porque os workers brigam pelas mesmas linhas no `UPDATE`.

O `FOR UPDATE` corrige a duplicação, mas é 6x mais lento que o `SKIP LOCKED`, que faz as duas coisas: é correto e é paralelo.

### Experimento: ver com seus olhos

Abra dois terminais com `make psql`. Nos dois:

```sql
BEGIN;
SELECT id FROM jobs WHERE state = 'pending'
ORDER BY run_at, id LIMIT 1
FOR UPDATE SKIP LOCKED;
```

Cada terminal recebe um job **diferente**. Agora repita sem o `SKIP LOCKED`: o segundo terminal **trava** até o primeiro dar `COMMIT`. Finalize com `ROLLBACK` nos dois.

Para rodar o experimento completo:

```text
go test -run TestClaimExperiment -v \
  ./internal/lab/
```

Ou na aba **Laboratório** do painel.

## Uma observação sobre o lote

O claim pede `LIMIT $1` jobs, e o pool passa como `$1` o número de **slots livres**, e não um número fixo. Se pedisse 50 com só 3 slots livres, 47 jobs ficariam marcados `running` no banco sem ninguém executando. O próximo capítulo mostra como o pool calcula isso.
