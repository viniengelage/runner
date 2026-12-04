# O painel temporário

## Por que ele existe

Ler `SELECT state, count(*) FROM jobs` no terminal não mostra **concorrência**. Uma timeline mostra: as barras se sobrepõem, nunca passam de N, e um job novo começa no instante em que outro termina. O painel foi feito para enxergar o que as fases fazem.

Ele é **temporário** de propósito: um único HTML, sem framework e sem etapa de build. O dashboard definitivo vem na fase 9.

## Como ele chega ao navegador

`internal/dashboard/dashboard.go`

```go
//go:embed static
var static embed.FS

func Handler() http.Handler {
    sub, _ := fs.Sub(static, "static")
    return http.FileServerFS(sub)
}
```

O HTML é embutido no binário e servido na rota `GET /`. O roteador do Go escolhe a rota **mais específica**, então `/api/...` e `/v1/...` continuam indo para os handlers da API, e todo o resto cai no painel.

## A API de gestão

O painel não usa a API pública (`/v1`). Ele usa uma API separada, `/api`, pensada para quem **administra** o runner:

| Rota | Para quê |
|---|---|
| `GET /api/overview` | Contadores, vazão, workers |
| `GET /api/timeline` | Jobs dos últimos N segundos |
| `GET /api/jobs` | Lista dos mais recentes |
| `GET /api/jobs/{id}` | Detalhe de um job |
| `POST /api/jobs/batch` | Gerar carga simulada |
| `POST /api/jobs/purge` | Apagar finalizados |
| `GET/POST /api/projects` | Listar e criar projetos |
| `POST /api/lab/claim` | Rodar o experimento |

São públicos diferentes: a `/v1` é usada por **apps**, enxerga um projeto e se autentica por API key. A `/api` é usada por **pessoas**, enxerga tudo e vai se autenticar por login na fase 11.

> Hoje a `/api` **não tem autenticação**. Qualquer um que alcance a porta consegue criar projetos e enfileirar jobs. Use só em rede local.

## As consultas por trás

`internal/queue/stats.go` concentra as leituras do painel. Dois detalhes interessantes:

**Vazão por segundo.** O banco agrupa os jobs finalizados por segundo, e o Go preenche com zero os segundos vazios:

```sql
SELECT date_trunc('second', finished_at) AS t,
  count(*) FILTER (WHERE state = 'completed'),
  count(*) FILTER (WHERE state = 'failed')
FROM jobs
WHERE finished_at >= $1
GROUP BY 1
```

`FILTER (WHERE ...)` conta só as linhas que passam no filtro: duas contagens diferentes numa passada só.

**Mais recentes primeiro, de graça.** Como os IDs são UUID v7, `ORDER BY id DESC` já ordena por criação. É o benefício da decisão 3 aparecendo na prática.

## Por que a migration 0004 existiu

Para desenhar a timeline, o painel precisa saber **qual worker** rodou cada job, inclusive depois que ele termina. A coluna `locked_by` era apagada na conclusão. A migration 0004 renomeou a coluna para `worker` e ela passou a ser mantida.

## As faixas da timeline

![Como os jobs de um worker são distribuídos em faixas.](img/lanes.png)

Cada worker desenha **uma faixa por job simultâneo**. O algoritmo, no JavaScript do painel, é guloso:

1. Ordena os jobs pelo início.
2. Cada job vai para a **primeira faixa livre** no momento em que ele começa.
3. Se nenhuma estiver livre, cria uma faixa nova.

O número de faixas de um worker é exatamente o pico de jobs simultâneos dele. Como o semáforo limita a 10, **nunca aparecem mais de 10 faixas**. O semáforo do capítulo 10 vira algo visível.

## O laboratório

A aba **Laboratório** chama `POST /api/lab/claim`, que roda `lab.RunClaimExperiment`:

- Cria um **schema temporário** (`lab_<timestamp>`), aplica as migrations e semeia N jobs.
- Roda cada estratégia, gravando cada chamada de claim: worker, início, fim, quantos jobs, quantos duplicados.
- Apaga o schema no fim.

Dois cuidados no código:

```go
pool, err := db.Connect(ctx, url, schema,
    func(c *pgxpool.Config) {
        c.MaxConns = int32(maxConns)
    })
```

O pool do experimento tem **uma conexão por worker** (mais folga). Se tivesse menos, um worker esperando conexão livre pareceria contenção de lock e estragaria a comparação.

```go
if !m.labRunning.TryLock() {
    writeError(w, 409, "busy", ...)
    return
}
defer m.labRunning.Unlock()
```

Dois experimentos ao mesmo tempo disputariam o mesmo banco e distorceriam os números. `TryLock` tenta pegar o mutex **sem esperar**: se não conseguir, responde `409 Conflict`.

Nos gráficos, cada barra tem uma parte clara (espera: lock ou consulta) e uma escura (a latência simulada). No `FOR UPDATE`, as barras são quase todas claras: os workers passam a maior parte do tempo esperando.

## O que observar no painel

- **"Rodando" nunca passa da concorrência** por instância.
- **Dispare "30 lentos" e logo depois uma "rajada"**: os lentos ocupam os slots e a rajada espera na fila. É o problema de fairness da fase 7.
- **Suba uma segunda instância** (`RUNNER_HTTP_ADDR=:8081 make dev`): dois workers dividem a fila na timeline, sem repetir job.
- **O worker fantasma**: um worker com 1 job rodando há horas. É o próximo capítulo.
