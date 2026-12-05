*[Leia em português](design-system.pt-BR.md)*

# runner dashboard design system (draft 0.1)

The dashboard follows the Lastro system (`~/Projects/pbo/design/design-system.md` and the `lastro-design` skill): same font (SN Pro), same spacing scale, radii, heights, the 8 text styles and the icon library. What changes is here.

Canvas: `design/Runner.fig`.
- `00 · Fundamentos`: the `Runner · Cores` color collection (modes `Claro` and `Escuro`, light and dark) and the `texto/…` styles.
- `00 · Ícones`: Lastro's 45 icons as `Ícone/<nome>` components.
- `01 · Visão geral` (overview), `02 · Jobs`, `03 · Filas e agendamentos` (queues and schedules), `04 · Projetos` (projects), `05 · Entrar` (sign in).

## Brand color: purple

| Token | Light | Dark | Use |
|---|---|---|---|
| `cor/marca/preencher` | `#6D28D9` | `#6D28D9` | Primary button background (white on top: 7.1:1) |
| `cor/marca/destaque` | `#7C3AED` | `#A78BFA` | What is not text: symbol, active item icon, focus |
| `cor/marca/texto` | `#6D28D9` | `#C4B5FD` | Active item, link, row action |
| `cor/marca/tinta` | `#F3EEFF` | `#261B3F` | Background of the active menu item |

The restraint is the same as Lastro's: purple only appears on the primary action, active item, focus and link. Charts use neutral, with failures in negative.

## Job states

The runner needs one more tone than Lastro: "running" is neither positive nor neutral.

| State | Tone | Pill |
|---|---|---|
| Queued | neutral | `Queued` |
| Running | **info** (`#0E7490` / tint `#E3F5F8`; dark `#5CC8DE` / `#0E2B31`) | `Running` |
| Retry pending | warning | `Retry pending` |
| Completed | positive | `Completed` |
| Failed | negative | `Failed` |
| Cancelled | neutral | `Cancelled` |

Info is teal so it is not confused with the brand purple.

## How the screens were built

- Screens rendered in JSX through the OpenPencil MCP, with `defineVars("Runner · Cores", …)` to bind colors to the variables.
- Icons go in as `Ícone/<nome>|<token>` placeholders and a script swaps each one for the component instance, with the stroke bound to the token. Text styles are applied in the same pass, by size and weight.
- Dark is the same screen with the collection's `Escuro` mode, never a redrawn copy.

## Screens

| Screen | Export |
|---|---|
| Overview (light and dark) | `exports/01-overview.png`, `exports/01-overview-dark.png` |
| Overview · first run (empty, with the 3 integration steps) | `exports/01-overview-first-run.png` |
| Overview · loading (skeletons in the shape of the content) | `exports/01-overview-loading.png` |
| Overview · no connection to the API (data frozen, "Reconnecting…" pill) | `exports/01-overview-offline.png` |
| Jobs with the sheet of a failed job | `exports/02-job-detail.png` |
| Queues: limit usage, queued, retry, failures and "Change" | `exports/03-queues.png` |
| Schedules: read only (the app declares them through the SDK), next and last run | `exports/03-schedules.png` |
| Queues · "Concurrency limit" sheet (no limit / at most N, with the expected effect) | `exports/03-queues-limit.png` |
| Schedules · schedule sheet (rule, next 3 runs, last runs with "Open job", payload) | `exports/03-schedule-detail.png` |
| Projects: each one's endpoint, simulated and without endpoint, and the terminal commands | `exports/04-projects.png` |
| Sign in (light, dark and wrong password) | `exports/05-sign-in.png`, `exports/05-sign-in-error.png` |
| Resources · off (what each metric group collects, cost, "Turn on collection") | `exports/06-resources-off.png` |
| Resources: CPU, memory, workers, Postgres and GPU, charts per instance, instances table | `exports/06-resources.png` |
| Resources · "Collection settings" sheet (groups, interval, retention, storage estimate) | `exports/06-resources-settings.png` |

### Decisions from the authentication round

- **The menu footer has the user** (initials, name, email) and the Sign out button, below the instances, on every screen.
- **Sign in is a centered column, without Lastro's side panel.** The dashboard is an internal tool, and whoever reaches it already knows what it is.
- **There is no sign up or "forgot password" on the screen.** Whoever has access to the server creates and changes passwords with `runner user …`, and the sign in screen teaches the command.
- **Projects stays read only in the dashboard.** The API key shows up once, in the terminal, and never goes through the browser.

### Decisions from the first round

- **Schedules is read only.** The app is what declares them (`syncSchedules`). Editing from the dashboard would create two sources of truth, and the app's next sync would undo the change.
- **The queue limit can be changed from the dashboard** ("Change"), because the runner accepts `PUT /v1/queues/{name}` from either side and the last write wins. The note below the table warns about this.
- **The top pill shows the connection:** "Live" (positive; "· refreshes every second" when SSE drops and the dashboard falls back to polling), "Connecting…" (neutral) and "Reconnecting…" (warning). Without a connection, the numbers freeze and a notice says since when.

### Decisions from the limits and roles round

- **The schedule sheet is also read only.** It answers "when does it run again?" and "did the last ones work?". Each run opens the job, and the note at the end reminds that changes go through the app.
- **Per-key limit and rate appear below the total limit** ("1 per key", "60 per minute"), as a caption. The limit sheet only edits concurrency and lists the other limits, which come from the app.
- **Viewers do not see action buttons** ("Change", "Retry", "Cancel job"). The footer says "Read only" before the email. The API refuses the same way; the dashboard just does not offer what will not work.

### Decisions from the resources round

- **Resources measures the runner, not the jobs.** Jobs run in the app; the screen shows each instance's process (CPU, memory, goroutines, GC, workers busy) and the Postgres they share. The subtitle says so, so nobody reads it as the app's usage.
- **Collection is off by default and opt-in per group.** Process and Postgres come on together; Host and GPU stay off. GPU says "No device found" when NVML finds nothing, and the summary shows "Not detected" in tertiary text instead of a zero.
- **Samples live in the runner's own tables**, every 10 s for 7 days by default, with the storage estimate in the sheet. Whoever already scrapes `/metrics` can leave it off; the off screen points there.
- **Charts use the neutral text tones, one per instance**, never the brand color or the feedback colors: a line is not a state. A legend under each chart names the instances.
- **Toggle:** 36×20 pill. On is `cor/marca/preencher` with a `sobre-marca` knob (the active item, so the brand color is allowed); off is `cor/texto/terciario` with a `superficie` knob. The activity icon (`Ícone/activity`) marks the menu item and the off state.

## Still missing

- The "Settings" menu item has no screen yet; the dashboard does not show it.
- Empty states for Jobs, Queues and Schedules (only the overview has them).
- Components in `00 · Componentes` (pill, menu item, table row, sheet), so screens use instances.
- On the canvas, SN Pro draws `=>` as the `⇒` ligature in code blocks. In the dashboard code, use `font-variant-ligatures: none` on code blocks.
