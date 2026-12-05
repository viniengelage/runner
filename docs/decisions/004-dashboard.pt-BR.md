*[Read in English](004-dashboard.md)*

# 004: Dashboard embutido no binário

> A escolha de React + TanStack foi substituída pela [decisão 009](009-preact-dashboard.pt-BR.md) (Preact + Bun). O resto continua valendo.

**Data:** 2026-12-02

## Decisão

- SPA em **React + Vite + TanStack (Router, Query, Table)** na pasta `web/`. O build vira arquivos estáticos que o Go embute com `go:embed` e serve no mesmo endereço da API.
- O dashboard conversa com uma **API de gestão** (`/api/...`, autenticada por sessão), separada da **API pública** (`/v1/...`, autenticada por API key de projeto). São públicos diferentes com permissões diferentes.
- **Tempo real** com Server-Sent Events alimentados por `LISTEN/NOTIFY` do Postgres, sem broker extra.
- Métricas vêm de agregações no Postgres para o dashboard e de um endpoint `/metrics` no formato Prometheus para quem já tem observabilidade.

## Por quê

- Self-hosted fica simples: um binário, uma porta, sem servidor de front separado. É o modelo de Grafana, Temporal UI e River UI.
- Stack de front que o autor já domina, para o estudo ficar no Go e na arquitetura.
- SSE é unidirecional e passa por qualquer proxy HTTP; o dashboard só precisa receber eventos.
