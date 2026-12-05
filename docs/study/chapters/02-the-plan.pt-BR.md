# O plano

## Fases pequenas, cada uma com uma lição

O projeto foi dividido em fases. Cada uma entrega algo que **funciona** e encara **um** tema de estudo. Em toda fase existe um teste ou script que provoca a falha antes de mostrar a solução.

![As fases do projeto. As cinzas já foram concluídas.](img/roadmap.png)

| Fase | O que entrega | O que se aprende |
|---|---|---|
| 0 | Esqueleto, migrations, `/health` | `context`, desligamento, advisory lock |
| 1 | Fila e pool de workers | goroutines, channels, `SKIP LOCKED` |
| 2 | Despacho HTTP assinado | Contrato do protocolo, timeouts |
| 3 | Retry, backoff, dead letter | Entrega *at-least-once* |
| 4 | Leases, heartbeat, reaper | Worker que morre no meio do job |
| 5 | Idempotency keys | Por que *exactly-once* é ilusão |
| 6 | Delay, cron, eleição de líder | Agendar sem disparar duas vezes |
| 7 | Concorrência por chave | Semáforos, *starvation*, fairness |
| 8 | SDK TypeScript | Design de SDK, tipos ponta a ponta |
| 9 | Dashboard em React | API de gestão, SPA embutida |
| 10 | Tempo real e métricas | `LISTEN/NOTIFY`, SSE |
| 11 | Login e times | Sessões, papéis |
| 12 | Workflows com etapas | *Durable execution* |
| 13 | Site de docs e release | Distribuição open source |

## Por que essa ordem

A ordem segue a dependência entre os problemas:

- **Despacho HTTP (2) antes de retry (3)**: só faz sentido tentar de novo depois que existe algo de verdade que pode falhar, como um endpoint fora do ar.
- **Retry (3) antes de leases (4)**: com retry, um job já pode rodar mais de uma vez. Os leases aumentam essa chance, e é bom já ter pensado nela.
- **Leases (4) antes de idempotência (5)**: depois de ver um job rodar duas vezes por causa de um worker que "voltou dos mortos", a necessidade de idempotência fica óbvia.
- **SDK (8) depois do núcleo**: a SDK é uma camada fina sobre um contrato estável. Escrever antes seria reescrever depois.
- **Dashboard definitivo (9) depois da SDK**: a essa altura já se sabe tudo o que vale a pena mostrar.

## O painel temporário

Entre a fase 1 e a 2 entrou um passo extra: um **painel temporário**. A motivação foi simples: ler tabelas no `psql` não mostra concorrência acontecendo. Ver barras se movendo numa timeline mostra. O capítulo 11 explica como ele funciona.

## Como cada fase é trabalhada

1. Escrever o código mínimo que entrega a fase.
2. Escrever um teste que **prova** a propriedade principal (exemplo: "nenhum job roda duas vezes").
3. Sempre que possível, um experimento que **remove** a proteção e mostra a falha.
4. Registrar o porquê em `docs/decisions/` e a lição em `docs/notes/`.
