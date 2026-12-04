# Postgres como fila

## A tabela `jobs`

Tudo gira em torno de uma tabela. Esta é a versão atual, juntando as migrations 0003 e 0004:

```sql
CREATE TABLE jobs (
  id          uuid PRIMARY KEY DEFAULT uuidv7(),
  project_id  uuid NOT NULL REFERENCES projects
                   ON DELETE CASCADE,
  queue       text NOT NULL,
  payload     jsonb NOT NULL,
  state       text NOT NULL DEFAULT 'pending'
              CHECK (state IN ('pending','running',
                               'completed','failed')),
  attempts    integer NOT NULL DEFAULT 0,
  last_error  text,
  worker      text,
  run_at      timestamptz NOT NULL DEFAULT now(),
  created_at  timestamptz NOT NULL DEFAULT now(),
  started_at  timestamptz,
  finished_at timestamptz
);
```

Campo a campo:

| Coluna | Para quê |
|---|---|
| `id` | UUID v7: único e ordenado por criação |
| `project_id` | De quem é o job; isola projetos |
| `queue` | Nome da fila (`emails`, `default`...) |
| `payload` | O JSON do cliente, opaco |
| `state` | Em que ponto do ciclo de vida está |
| `attempts` | Quantas vezes já foi pego |
| `last_error` | Mensagem da última falha |
| `worker` | Qual worker pegou o job |
| `run_at` | A partir de quando pode rodar (fase 6) |
| `started_at` / `finished_at` | Para medir espera e execução |

## O ciclo de vida

![Estados de um job. Os tracejados chegam nas fases 3 e 4.](img/states.png)

Hoje o caminho é curto: `pending → running → completed | failed`. As setas tracejadas mostram o que vem: **retry** (fase 3) devolve um job falho à fila depois de uma espera; **lease expirado** (fase 4) devolve um job cujo worker sumiu.

### Por que `text` + `CHECK` e não um `ENUM`

O Postgres tem `ENUM`, mas alterá-lo é chato: adicionar valor tem restrições dentro de transações, e remover é quase impossível. Como estados novos vão chegar (`retrying`, `cancelled`), um `CHECK` é mais simples de evoluir.

## O índice que faz a fila andar

```sql
CREATE INDEX jobs_claim_idx ON jobs (run_at, id)
  WHERE state = 'pending';
```

É um **índice parcial**: só contém as linhas onde `state = 'pending'`. Três consequências:

1. **Fica pequeno.** A tabela pode ter milhões de jobs concluídos; o índice continua do tamanho da fila atual.
2. **Bate com a consulta.** A busca do worker filtra por `state = 'pending'` e ordena por `run_at, id`. O Postgres lê as primeiras entradas do índice e para.
3. **Se mantém sozinho.** Quando um job sai de `pending`, a entrada sai do índice.

Há também `jobs_finished_idx` (para o gráfico de vazão do painel) e `jobs_project_idx` (para listar jobs de um projeto).

## Projetos e API keys

```sql
CREATE TABLE api_keys (
  id         uuid PRIMARY KEY DEFAULT uuidv7(),
  project_id uuid NOT NULL REFERENCES projects
                  ON DELETE CASCADE,
  key_hash   bytea NOT NULL UNIQUE,
  prefix     text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
```

A chave em texto (`rk_...`) é mostrada **uma única vez**, na criação. O banco guarda só o **SHA-256** dela. Se o banco vazar, as chaves não vazam.

> **Por que SHA-256 e não bcrypt?** bcrypt existe para senhas: pessoas escolhem senhas fracas, então o hash precisa ser lento para dificultar tentativas. Uma API key é aleatória, com mais de 128 bits: não há o que adivinhar. E a busca acontece a cada requisição, então precisa ser rápida e por igualdade.

O `prefix` guarda o começo da chave (`rk_ABC123`) para um dia mostrar no painel qual chave é qual, sem revelá-la.

## O schema configurável

Todas as tabelas ficam num **schema** do Postgres (padrão `runner`, configurável por `RUNNER_SCHEMA`). Schema é um "namespace" dentro do banco. Isso permite:

- usar o Postgres próprio do runner (o padrão);
- ou dividir o Postgres de outro app, como o do Lastro, sem conflito de nomes.

O pool de conexões configura `search_path` para esse schema, então as queries escrevem `jobs`, e não `runner.jobs`.

`internal/db/db.go`

```go
cfg.ConnConfig.RuntimeParams["search_path"] =
    schema
```

Os testes aproveitam isso: cada teste cria um schema próprio (`test_<timestamp>`), roda as migrations nele e o apaga no fim. Os testes rodam em paralelo no mesmo Postgres sem um ver os dados do outro.

## Os limites conhecidos

Uma fila no Postgres sofre com **bloat**: cada `UPDATE` cria uma versão nova da linha e deixa a antiga para o *vacuum* limpar. Uma tabela de jobs vive de `UPDATE`. Em volume alto, isso vai exigir cuidado com `fillfactor`, autovacuum e arquivamento de jobs antigos. Fica registrado como tema de estudo futuro.
