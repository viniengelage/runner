# A arquitetura

## Visão geral

![Os componentes do runner. Os tracejados ainda não existem.](img/architecture.png)

O runner é **um único binário Go** que contém tudo:

- **API pública** (`/v1/...`): onde os apps enfileiram jobs. Autenticada por API key de projeto.
- **API de gestão** (`/api/...`): o que o painel consulta. Ainda sem autenticação (fase 11).
- **Painel**: um HTML embutido no binário.
- **Pool de workers**: goroutines que pegam jobs da fila e executam.
- **Scheduler** (fase 6) e **Reaper** (fase 4): virão depois.

E **um Postgres**, onde vive tudo: projetos, chaves, jobs e histórico.

Deploy é uma imagem Docker e um banco. Nada de Redis, RabbitMQ ou servidor de front separado.

## Decisão 1: um produto independente

O runner nasceu para o Lastro, mas **não pertence** ao Lastro. Isso foi decidido cedo e muda muita coisa:

- **Payload opaco.** O runner guarda JSON e não sabe o que é "nota fiscal" ou "lembrete".
- **Vários projetos desde o início.** Uma instância atende o Lastro e qualquer outro app. Cada projeto tem sua API key.
- **O produto é o contrato HTTP.** As duas pontas (como enfileirar e como o runner chama o seu app) serão especificadas num documento de protocolo. A SDK TypeScript é só o primeiro cliente desse contrato. Alguém pode escrever uma em Python sem ler o código Go.
- **Banco próprio por padrão.** Dividir o Postgres do Lastro é só uma opção de deploy: basta apontar `DATABASE_URL` e escolher o nome do schema.

## Decisão 2: Postgres como fila

A alternativa óbvia seria Redis. O runner usa **só o Postgres**:

- **Uma dependência só.** Num produto self-hosted, cada peça a mais é uma peça a mais para alguém operar.
- **Transações de verdade.** Estado do job, histórico e agendamento mudam juntos ou não mudam.
- **Locks e unicidade nativos.** Resolvem disputa entre workers, idempotência e eleição de líder sem infraestrutura extra.
- **Modelo comprovado.** River (Go), Graphile Worker (Node), pg-boss (Node) e Solid Queue (Rails) fazem o mesmo.

O preço: throughput menor que o Redis em volumes enormes (dezenas de milhares de jobs por segundo). Não é o alvo.

O capítulo 6 entra nos detalhes.

## Decisão 3: o runner chama o seu app (fase 2)

Existem dois modelos de execução:

1. **Biblioteca**: as tarefas são funções Go registradas no próprio runner. É o modelo de asynq e River. Só serve para apps em Go.
2. **Despacho HTTP**: o runner faz um `POST` assinado para um endpoint do seu app, e o app executa. É o modelo de Inngest e QStash. Serve para qualquer linguagem.

O runner usa o segundo, porque o Lastro é TypeScript e o objetivo é atender qualquer projeto. Até a fase 2, um **handler simulado** faz o papel do app.

## Decisão 4: Postgres 18

O runner exige Postgres 18 para usar `uuidv7()` como chave primária. Um UUID v7 começa com um timestamp, então:

- IDs novos são sempre "maiores" que os antigos e entram **no fim** do índice B-tree, em vez de espalhados. Numa tabela que recebe muitos inserts, isso reduz I/O.
- Ordenar por `id` é ordenar por criação. O painel usa isso para listar os jobs mais recentes.

## Decisão 5: dashboard embutido

O dashboard definitivo (fase 9) será React + Vite + TanStack, compilado e **embutido no binário** com `go:embed`. Uma porta, um processo: o modelo de Grafana e Temporal UI. O painel temporário de hoje já segue esse modelo, só que com um HTML simples.

## Onde estão as decisões

Cada decisão tem um registro em `docs/decisions/`, com contexto, decisão e consequências:

| Arquivo | Assunto |
|---|---|
| `001-independent-product.pt-BR.md` | Multi-projeto, contrato HTTP, binário único |
| `002-postgres-as-queue.pt-BR.md` | Postgres, schema configurável, advisory lock |
| `003-postgres-18.pt-BR.md` | `uuidv7()` e versão mínima |
| `004-dashboard.pt-BR.md` | SPA embutida, APIs separadas, SSE |
