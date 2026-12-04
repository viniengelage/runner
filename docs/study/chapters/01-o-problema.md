# O problema: trabalho que não cabe numa requisição

## Um exemplo concreto

No Lastro, um bot precisa avisar uma contadora todo dia às 8h sobre as guias que vencem. Outro fluxo emite uma nota fiscal numa prefeitura que às vezes demora 40 segundos para responder, e às vezes simplesmente cai.

Se isso rodar **dentro** da requisição HTTP que a pessoa disparou:

- A tela fica travada esperando a prefeitura.
- Se a prefeitura cair, o trabalho se perde. Quem tenta de novo?
- Se o servidor reiniciar no meio, ninguém sabe se a nota foi emitida ou não.
- "Todo dia às 8h" não é uma requisição de ninguém. Quem dispara?

## A resposta clássica: uma fila de jobs

Em vez de **fazer** o trabalho, a aplicação **registra** que ele precisa ser feito e responde na hora. Um processo separado, o **worker**, pega esse registro e executa com calma.

Esse registro se chama **job**. O lugar onde os jobs esperam é a **fila**. Quem pega e executa é o **worker**. O sistema que junta tudo é um **job runner**.

Uma vez que o trabalho virou um registro num lugar durável, coisas difíceis ficam possíveis:

| Problema | O que a fila permite |
|---|---|
| Serviço externo caiu | Tentar de novo depois (**retry**) |
| Servidor reiniciou no meio | Outro worker assume o job |
| Pico de 10 mil pedidos | A fila absorve; os workers processam no ritmo deles |
| "Todo dia às 8h" | Um **scheduler** cria o job no horário |
| Mesmo pedido enviado duas vezes | Uma **idempotency key** evita executar duas vezes |
| "O que aconteceu com aquele envio?" | O histórico do job responde |

## Por que não usar algo pronto?

Existem ótimas opções: trigger.dev, Inngest, Temporal, BullMQ, pg-boss (que o Lastro já usa). O runner existe por dois motivos:

1. **Estudo.** Cada linha da tabela acima esconde um problema clássico de sistemas distribuídos. Construir do zero é o jeito mais honesto de entender por que essas ferramentas são do jeito que são.
2. **Produto.** No fim, um runner self-hosted, pequeno e bem documentado, que outros times possam usar. O Lastro é só o primeiro cliente.

## Os temas de estudo

Cada fase do projeto existe para encarar um desses temas:

- **Concorrência**: vários workers disputando a mesma fila sem pegar o mesmo job.
- **Falhas**: workers que morrem no meio, serviços que não respondem, entregas repetidas.
- **Idempotência**: por que "executar exatamente uma vez" é uma ilusão e como chegar perto.
- **Tempo**: agendar sem disparar duas vezes quando há várias instâncias.
- **Justiça (*fairness*)**: um cliente barulhento não pode travar os outros.
- **Observabilidade**: enxergar o que está acontecendo, o que motivou o painel.

O resto deste guia mostra como as duas primeiras fases já tocaram nos dois primeiros temas.
