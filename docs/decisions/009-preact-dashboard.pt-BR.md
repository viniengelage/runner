*[Read in English](009-preact-dashboard.md)*

# 009: Painel em Preact, compilado pelo Bun

**Data:** 2026-12-04 · Substitui a parte de front da [decisão 004](004-dashboard.pt-BR.md). O resto da 004 continua valendo: painel embutido no binário, API de gestão em `/api`, SSE no futuro.

## Decisão

- **Preact + `@preact/signals`** em `web/`, com TypeScript e JSX.
- **Build com `bun build`** (`web/scripts/build.ts`), sem Vite. A saída vai para `internal/dashboard/static/` e **é commitada**, para `go build` e `go install` não dependerem de Bun ou Node.
- **CSS escrito à mão**, com os tokens do `design/Runner.fig` como variáveis e o modo escuro em `[data-theme=dark]`. Sem Tailwind.
- **Roteador por hash** (`#/jobs?state=failed&job=…`), com ~30 linhas. Dados por polling de 1 s (`usePoll`), que pausa quando a aba não está visível.
- O painel antigo, de um arquivo só, fica em `/lab.html`, porque os laboratórios de estudo usam os controles dele.

## Por quê

O painel atualiza números e tabelas a cada segundo, em 6 telas com folhas e filtros. Comparação:

| | gzip | Observação |
|---|---|---|
| HTML + JS puro | ~10 KB | Cada atualização vira código manual mexendo no DOM. O `lab.html` (33 KB) já mostrava o limite. |
| React + TanStack (decisão 004) | ~100 KB+ | React + ReactDOM ~45 KB, Router + Query + Table ~40 KB |
| **Preact + signals** | **19 KB de JS + 2,6 KB de CSS** | Mesmo JSX e hooks do React. Os signals re-renderizam só o que mudou. |

Somando o HTML e a fonte SN Pro (46 KB, só o subconjunto latino, que cobre o pt-BR), o painel inteiro tem 68 KB em gzip.

## Consequências

- **Preact 11 não acrescenta `px` a números em `style`.** Use `'8px'`, nunca `8`. O bug apareceu no primeiro print: os `gap` e as larguras das colunas sumiram.
- **Mudou algo em `web/src`?** Rode `bun run build` e commite `internal/dashboard/static` junto. O `bun run build --check` falha se os dois divergirem.
- Sem TanStack Query, não há cache entre telas: cada tela busca os próprios dados. Com polling de 1 s, isso não faz diferença.
