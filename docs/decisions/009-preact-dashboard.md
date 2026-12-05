*[Leia em português](009-preact-dashboard.pt-BR.md)*

# 009: Dashboard in Preact, built by Bun

**Date:** 2026-12-04 · Replaces the frontend part of [decision 004](004-dashboard.md). The rest of 004 still holds: dashboard embedded in the binary, management API at `/api`, SSE in the future.

## Decision

- **Preact + `@preact/signals`** in `web/`, with TypeScript and JSX.
- **Build with `bun build`** (`web/scripts/build.ts`), no Vite. The output goes to `internal/dashboard/static/` and **is committed**, so `go build` and `go install` do not depend on Bun or Node.
- **Hand-written CSS**, with the tokens from `design/Runner.fig` as variables and dark mode in `[data-theme=dark]`. No Tailwind.
- **Hash router** (`#/jobs?state=failed&job=…`), about 30 lines. Data by 1 s polling (`usePoll`), which pauses when the tab is not visible.
- The old single-file dashboard stays at `/lab.html`, because the study labs use its controls.

## Why

The dashboard updates numbers and tables every second, across 6 screens with sheets and filters. Comparison:

| | gzip | Note |
|---|---|---|
| Plain HTML + JS | ~10 KB | Each update turns into manual code touching the DOM. `lab.html` (33 KB) already showed the limit. |
| React + TanStack (decision 004) | ~100 KB+ | React + ReactDOM ~45 KB, Router + Query + Table ~40 KB |
| **Preact + signals** | **19 KB of JS + 2.6 KB of CSS** | Same JSX and hooks as React. Signals re-render only what changed. |

Adding the HTML and the SN Pro font (46 KB, only the Latin subset, which covers pt-BR), the whole dashboard is 68 KB gzipped.

## Consequences

- **Preact 11 does not add `px` to numbers in `style`.** Use `'8px'`, never `8`. The bug showed up in the first screenshot: the `gap`s and the column widths disappeared.
- **Changed something in `web/src`?** Run `bun run build` and commit `internal/dashboard/static` with it. `bun run build --check` fails if the two diverge.
- Without TanStack Query, there is no cache between screens: each screen fetches its own data. With 1 s polling, this makes no difference.
