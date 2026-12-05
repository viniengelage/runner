*[Read in English](011-durable-steps.md)*

# 011: Passos duráveis no app, memória no runner

**Data:** 2026-12-05

## Contexto

Um job longo ("buscar dados, cobrar, esperar um dia, mandar o lembrete") falha no meio e volta do começo: cobra de novo. O app pode se proteger com idempotência em cada efeito, mas aí cada handler reinventa um checkpoint. A fase 12 do roadmap pedia execução durável.

Havia dois modelos:

- **A. Jobs encadeados**: cada etapa é um job, e a etapa seguinte é enfileirada ao fim da anterior (com `parent_id`). Simples no runner, mas o fluxo fica espalhado em vários handlers e o estado passa pelo payload.
- **B. Passos dentro de um handler** (como `step.run` do Inngest e do trigger.dev): o código do fluxo é uma função comum; o runner guarda o resultado de cada passo e chama o handler de novo, que pula o que já foi feito.

## Decisão

**B**, sem mudar o que já existe: um app que não usa passos não vê diferença.

- A requisição ganha `steps`: os passos concluídos e seus resultados.
- O app que concluiu um passo novo responde `2xx` com o header `Runner-Step` e `{"id", "result"}` (ou `{"id", "sleep_until"}` para dormir). Sem o header, `2xx` continua sendo "concluído".
- O runner grava o passo em `job_steps` **no mesmo comando cercado** (fencing por `attempts`) que encerra a chamada, e devolve o job à fila na hora, ou em `sleep_until`. Uma chamada velha, de um lease vencido, não grava nada.
- **Um passo novo por chamada.** É o que torna o modelo simples: o app nunca precisa reportar dois resultados, e o runner nunca precisa decidir qual vale. O custo é uma ida e volta HTTP por passo.
- **Tentativas contam por passo.** `step_base` guarda `attempts` do último passo; a tentativa do passo atual é `attempts - step_base`. Assim `max_attempts: 3` vale para cada passo, e `attempts` segue subindo, porque é o token de fencing.
- Sono não segura worker nem conexão: o job fica `pending` com `run_at` no futuro, como um retry.

## Consequências

- O código fora dos passos roda em toda chamada. O SDK documenta: efeitos só dentro de `step.run`.
- Resultados passam por JSON (uma `Date` volta como string). Limites: 1 MiB por resultado, 1000 passos por job. Um relato mal formado falha o job de vez, porque perguntar de novo traria o mesmo relato.
- Ids de passo precisam ser estáveis entre deploys. Renomear um passo num fluxo em andamento faz ele rodar de novo.
- O SDK roda o primeiro passo não concluído e deixa os outros esperando para sempre. Com `Promise.all`, os passos rodam um por chamada, em sequência: correto, não paralelo. Paralelismo de verdade fica para depois (vários passos por chamada exigiriam relatos múltiplos).
- Entrega continua sendo pelo menos uma vez: um passo pode rodar duas vezes se o app morrer depois do efeito e antes de responder. O passo reduz a janela de repetição de "o job todo" para "um passo"; não a elimina.
