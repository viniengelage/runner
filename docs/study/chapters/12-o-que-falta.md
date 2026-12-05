# O que ainda está quebrado (de propósito)

O runner de hoje funciona, mas tem buracos. Cada um é o tema de uma fase futura. Conhecê-los é tão importante quanto entender o que já existe.

## 1. O job zumbi → fase 4

**Experimento**: suba o servidor com `RUNNER_SHUTDOWN_TIMEOUT=1s`, enfileire `{"payload":{"sleep_ms":10000}}` e mate o processo.

```text
 state   | worker              | finished_at
---------+---------------------+------------
 running | MacBook-...-LBJPSN  |
```

O job fica `running` **para sempre**, preso a um worker que não existe mais. O mesmo acontece com `kill -9`, queda de energia ou falta de memória. Nada no sistema percebe.

No painel, ele aparece como o **worker fantasma**.

**A solução (fase 4): leases.** O worker não "pega" o job para sempre: ele o **aluga** por, digamos, 30 segundos, e renova o aluguel enquanto trabalha (**heartbeat**). Um processo chamado **reaper** procura aluguéis vencidos e devolve esses jobs para a fila.

Essa solução cria um problema novo: e se o worker não morreu, só travou por 40 segundos e depois volta? Agora dois workers rodam o mesmo job. É por isso que `Complete` e `Fail` já conferem `worker = $2`, e é por isso que a fase 5 (idempotência) vem logo depois.

## 2. Falhou, acabou → fase 3

Hoje um erro leva o job direto para `failed`. Mas a maioria das falhas é passageira: timeout, serviço reiniciando, limite de taxa.

**A solução (fase 3): retry com backoff exponencial e jitter.**

- **Backoff exponencial**: esperar 1s, 2s, 4s, 8s... entre tentativas, para não martelar um serviço que já está com problema.
- **Jitter**: somar um valor aleatório à espera. Sem isso, mil jobs que falharam juntos tentam de novo juntos, no mesmo segundo, e derrubam o serviço outra vez. É o **thundering herd**.
- **Dead letter**: depois de N tentativas, o job vai para um estado final, para alguém olhar.

## 3. Ninguém chama o seu app → fase 2

O handler simulado só dorme. Na fase 2, o worker fará um `POST` para o endpoint do projeto, **assinado com HMAC**, para o app ter certeza de que a chamada veio do runner. Nascem aqui o contrato do protocolo (`docs/protocol.md`) e as perguntas de timeout: quanto esperar? E se o app processou mas a resposta se perdeu?

## 4. Mesmo pedido, duas vezes → fase 5

Se o app chama `POST /v1/jobs`, a rede cai antes da resposta e o app tenta de novo, nascem **dois jobs**. A fase 5 introduz **idempotency keys**: o cliente manda uma chave única por pedido, e uma restrição `UNIQUE` no banco garante que a segunda tentativa devolva o job original.

## 5. Tudo agora, nada depois → fase 6

`run_at` já existe na tabela e o claim já filtra `run_at <= now()`, mas ainda não há como agendar. A fase 6 traz jobs atrasados e **cron**. O desafio: com três instâncias, quem dispara o cron das 8h? Se todas dispararem, a contadora recebe três avisos. A resposta reaproveita o advisory lock da fase 0, agora como **eleição de líder**.

## 6. O barulhento trava todo mundo → fase 7

Um projeto que enfileira 100 mil jobs ocupa todos os slots, e os jobs de outro projeto esperam horas. O painel já mostra isso ("30 lentos" seguidos de uma "rajada"). A fase 7 traz limites por fila, por chave e por projeto.

## 7. Polling → fase 10

O painel pergunta ao servidor a cada segundo, e os workers perguntam ao banco a cada 500 ms quando a fila está vazia. A fase 10 troca isso por **push**: o Postgres avisa quando algo muda (`LISTEN/NOTIFY`), e o servidor repassa ao navegador por **Server-Sent Events**.

## 8. Painel aberto → fase 11

Resolvido em parte: a fase 11 trouxe login e sessões (decisão 010). Papéis e times continuam faltando.
