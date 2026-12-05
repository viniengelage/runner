*[Read in English](temporary-dashboard.md)*

# Painel temporário

`make dev` e abra http://localhost:8080.

Um HTML único (`internal/dashboard/static/index.html`), sem build, embutido no binário com `go:embed`. Consulta a API de gestão (`/api/...`) a cada segundo. Serve para **ver** o que as fases fazem enquanto são construídas; na fase 9 vira o dashboard em React (decisão 004).

> Desde a fase 11, a API de gestão pede sessão: entre pelo painel (`/`) e abra `/lab.html` em seguida (decisão 010).

## Ao vivo

- **Contadores e vazão**: jobs por estado e jobs finalizados por segundo no último minuto.
- **Disparar carga**: enfileira N jobs simulados com duração sorteada e uma porcentagem que falha ou dá panic. Os presets cobrem os cenários das notas.
- **Timeline dos workers**: cada worker ganha uma faixa por job simultâneo (um slot). A altura de um worker mostra quantos slots ele usou, e nunca passa da concorrência.
- **Jobs recentes** e **detalhe do job**: o ciclo de vida separa o tempo **na fila** (até o claim) do tempo **executando**.

## Laboratório

Roda o experimento de claim da fase 1 (`internal/lab`) num schema temporário e desenha cada chamada de claim de cada worker, com a mesma escala de tempo para as três estratégias. A parte clara de uma barra é espera (lock ou consulta), a escura é a latência simulada.

## O que procurar

- Na timeline, o worker "fantasma" com 1 job rodando há muito tempo é o job abandonado no desligamento da fase 1. Ele fica lá até a fase 4.
- Suba uma segunda instância (`RUNNER_HTTP_ADDR=:8081 make dev`) e dispare uma rajada: dois workers dividem a fila na timeline, sem nenhum job repetido.
- Dispare "30 lentos" e logo depois uma "rajada": os lentos ocupam os slots e a rajada espera **na fila**. É o problema de fairness da fase 7.

## Mudança de schema

A migration `0004` renomeou `locked_by` para `worker` e passou a mantê-lo depois que o job termina, para o painel desenhar o histórico. Foi uma migration nova, e não uma edição da `0003`: migrations aplicadas são imutáveis, porque bancos que já rodaram a `0003` nunca veriam a edição.
