*[Read in English](roadmap.md)*

# Roadmap

Cada fase entrega algo que funciona e tem um tema de estudo. Em toda fase há um teste ou script que **provoca a falha** antes de mostrar a solução.

| Fase | Entrega | Tema de estudo | Status |
|---|---|---|---|
| 0 | Esqueleto, migrations embutidas, `/health`, compose | Toolchain Go, `context`, desligamento gracioso, advisory lock | ✅ |
| 1 | Tabela `jobs`, `POST /v1/jobs`, pool de workers com `SKIP LOCKED` | goroutines, channels, disputa por linhas | ✅ |
| 2 | Despacho HTTP assinado (HMAC) para o endpoint do projeto | Contrato do protocolo, timeouts | ✅ |
| 3 | Retry com backoff e jitter, dead letter, cancelamento | Entrega at-least-once | ✅ |
| 4 | Leases, heartbeat e reaper | Worker que morre no meio do job | ✅ |
| 5 | Idempotency keys e deduplicação | Por que exactly-once é ilusão | ✅ (idempotency key e dedup por chave/janela; chaves não expiram) |
| 6 | Jobs atrasados, cron (sem líder: trava por linha + chave) | Agendamento distribuído sem disparo duplicado | ✅ |
| 7 | Concorrência por fila e por chave, rate limit, fairness entre projetos | Semáforos, starvation | ✅ (fairness entre filas, não por peso) |
| 8 | SDK TypeScript (`sdks/typescript`) e app de exemplo | Design de SDK, tipos ponta a ponta | ✅ (sem publicação no npm) |
| 9 | Dashboard: projetos, filas, runs, payloads, retry manual | API de gestão, SPA embutida no binário | ✅ (Preact, decisão 009) |
| 10 | Tempo real e métricas: runs ao vivo, throughput, latência, `/metrics` | LISTEN/NOTIFY → SSE, agregação | ✅ (sem percentis no painel) |
| 11 | Auth do dashboard e times | Sessões, papéis | ✅ (login, sessão, papéis viewer/operator; sem times; decisão 010) |
| 12 | Workflows com steps e checkpoint | Durable execution | ✅ (`step.run` e `step.sleep`, um passo por chamada; decisão 011) |
| 13 | Site de docs e release (imagem Docker, binários) | Distribuição open source | ✅ (release por tag, CI, SDK pronto para npm; sem site de docs) |

O dashboard não espera o fim: ele começa simples na fase 9, e as fases seguintes acrescentam telas ao que construírem.
