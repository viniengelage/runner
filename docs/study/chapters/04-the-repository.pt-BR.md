# O mapa do repositório

## As pastas

```text
runner/
├── cmd/runner/main.go      o binário
├── internal/
│   ├── config/             variáveis de ambiente
│   ├── db/                 pool e migrations
│   │   └── dbtest/         schema isolado p/ testes
│   ├── projects/           projetos e API keys
│   ├── queue/              a fila: SQL dos jobs
│   ├── worker/             o pool de workers
│   ├── httpapi/            rotas HTTP
│   ├── lab/                experimentos
│   └── dashboard/          o painel (HTML)
├── migrations/             SQL, embutido
├── scripts/demo.sh         gera carga via curl
├── docs/
│   ├── decisions/          registros de decisão
│   ├── notes/              notas de cada fase
│   └── roadmap.md
├── compose.yml             Postgres de desenvolvimento
└── Makefile                atalhos: dev, test, psql
```

## Quem depende de quem

![Dependências entre os pacotes. As setas apontam para quem é usado.](img/packages.png)

A regra é simples: **as setas só descem**. O `main` conhece todo mundo; `queue` e `db` não conhecem ninguém acima deles.

- **`queue`** é o coração: todo o SQL da tabela `jobs` mora aqui. Não sabe nada de HTTP nem de goroutines.
- **`worker`** usa `queue` para pegar e finalizar jobs, mas não sabe o que o job faz: isso é do `Handler`.
- **`httpapi`** traduz HTTP em chamadas a `queue` e `projects`.
- **`main`** monta as peças e decide o que roda.

Essa separação permite testar o pool de workers sem HTTP, e trocar o handler simulado pelo despacho HTTP na fase 2 sem mexer no pool.

## Por que `internal/`

Em Go, um pacote dentro de `internal/` **só pode ser importado** pelo próprio módulo. É a forma de dizer "isto é detalhe de implementação". Quando o runner virar open source, ninguém vai depender acidentalmente da struct `queue.Store`: o contrato público é a API HTTP.

## Os comandos do dia a dia

| Comando | O que faz |
|---|---|
| `make dev` | Sobe o Postgres e o servidor em `:8080` |
| `make test` | Roda os testes com o detector de corrida |
| `make psql` | Abre um shell SQL no schema `runner` |
| `make build` | Gera `bin/runner` |
| `scripts/demo.sh 200` | Enfileira 200 jobs via HTTP |

E o binário tem três subcomandos:

```text
runner serve                  API + workers
runner migrate                só aplica migrations
runner project create <slug>  cria projeto e
                              imprime a API key
```
