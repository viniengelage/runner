# Fase 0: o esqueleto

## O que acontece quando o runner sobe

`runner serve` faz, em ordem:

1. Lê a configuração (`internal/config`).
2. Aplica as migrations pendentes (`internal/db/migrate.go`).
3. Abre um pool de conexões com o Postgres.
4. Sobe a API HTTP e o pool de workers, lado a lado.
5. Espera um sinal para desligar.

## O ponto de entrada

`cmd/runner/main.go`

```go
func main() {
    // ...
    ctx, stop := signal.NotifyContext(
        context.Background(),
        os.Interrupt, syscall.SIGTERM,
    )
    defer stop()

    logger := slog.New(
        slog.NewTextHandler(os.Stdout, nil))

    if err := run(ctx, os.Args[1:], logger);
        err != nil {
        logger.Error("runner stopped", "err", err)
        os.Exit(1)
    }
}
```

Duas ideias aqui:

- **O `ctx` nasce no topo** e desce para todo mundo. Quando chega `SIGTERM` (o que o `docker stop` envia), ele é cancelado e cada componente começa a desligar.
- **`main` é fino.** A lógica fica em `run`, que devolve um `error`. Isso facilita testar e mantém um único ponto de saída.

`slog` é o logger estruturado da biblioteca padrão: em vez de frases, pares chave e valor (`job=... attempt=2`), fáceis de filtrar.

## Configuração

`internal/config/config.go`

```go
func Load() (Config, error) {
    c := Config{
        DatabaseURL: os.Getenv("DATABASE_URL"),
        Schema:   envOr("RUNNER_SCHEMA", "runner"),
        HTTPAddr: envOr("RUNNER_HTTP_ADDR", ":8080"),
    }
    var errs []error
    c.WorkerConcurrency, errs = intEnv(
        "RUNNER_WORKER_CONCURRENCY", 10, errs)
    // ...
    return c, errors.Join(errs...)
}
```

Detalhe: os erros são **acumulados** e devolvidos juntos com `errors.Join`. Se três variáveis estão erradas, a mensagem mostra as três de uma vez, em vez de uma por tentativa.

O nome do schema é validado com uma expressão regular, porque ele entra no SQL como identificador. Nunca se interpola texto livre em SQL.

## Migrations embutidas

As migrations são arquivos `.sql` numerados em `migrations/`, embutidos no binário com `go:embed`. A tabela `schema_migrations` registra quais já rodaram.

`internal/db/migrate.go` (resumido)

```go
for _, name := range files {
    version := strings.TrimSuffix(name, ".sql")
    if applied[version] {
        continue
    }
    body, _ := migrations.FS.ReadFile(name)
    err = pgx.BeginFunc(ctx, conn,
        func(tx pgx.Tx) error {
            tx.Exec(ctx, string(body))
            tx.Exec(ctx, `INSERT INTO
              schema_migrations (version)
              VALUES ($1)`, version)
            // ...
        })
}
```

Cada migration roda **numa transação**, junto com o registro em `schema_migrations`. Se a migration falha no meio, nada fica aplicado pela metade.

> **Regra**: uma migration aplicada nunca é editada. Quando o painel precisou mudar a coluna `locked_by`, foi criada a **0004**, e não editada a 0003. Bancos que já rodaram a 0003 nunca veriam a edição.

## O primeiro problema de concorrência

Imagine três réplicas do runner subindo ao mesmo tempo num deploy. As três tentam aplicar as migrations. O que acontece?

![Duas instâncias aplicando migrations, sem e com lock.](img/migrate_race.png)

### Experimento: tirar o lock

O teste `TestMigrateConcurrently` sobe **cinco migrations simultâneas** no mesmo schema. Com o lock removido, ele falha:

```text
ERROR: duplicate key value violates unique
constraint "pg_namespace_nspname_index"
```

Surpresa: até `CREATE SCHEMA IF NOT EXISTS` tem corrida. O `IF NOT EXISTS` checa e cria em dois passos. Duas transações checam "não existe" ao mesmo tempo, as duas tentam criar, e a segunda bate na unicidade do catálogo interno do Postgres.

### A solução: advisory lock

```go
lockKey := "runner.migrate." + schema
conn.Exec(ctx,
    "SELECT pg_advisory_lock(hashtext($1))",
    lockKey)
defer conn.Exec(context.Background(),
    "SELECT pg_advisory_unlock(hashtext($1))",
    lockKey)
```

Um **advisory lock** é um mutex que mora no Postgres, identificado por um número. O Postgres não sabe o que ele protege: o significado é combinado entre quem usa ("advisory" significa consultivo). `hashtext` transforma o nome em número.

A primeira instância pega o lock. As outras **esperam na fila**. Quando entram, as migrations já estão em `schema_migrations` e elas não fazem nada.

Detalhe importante: a função usa **uma conexão única**, e não o pool. Um advisory lock de sessão pertence à conexão que o pegou. Com um pool, o `unlock` poderia sair por outra conexão e não soltar nada.

> Este padrão volta na fase 6: para garantir que só **uma** instância rode o cron, todas tentam pegar o mesmo advisory lock, e quem conseguir vira líder.

## O servidor HTTP e o desligamento

`internal/httpapi/server.go`

```go
errCh := make(chan error, 1)
go func() {
    errCh <- srv.ListenAndServe()
}()

select {
case err := <-errCh:
    return err
case <-ctx.Done():
}

shutdownCtx, cancel := context.WithTimeout(
    context.Background(), 10*time.Second)
defer cancel()
return srv.Shutdown(shutdownCtx)
```

Este trecho é um resumo de concorrência em Go:

- `ListenAndServe` **bloqueia** enquanto o servidor roda, então vai para uma goroutine.
- O `select` espera o que vier primeiro: o servidor quebrar (porta ocupada, por exemplo) ou o pedido de desligamento.
- `Shutdown` para de aceitar conexões novas e espera até 10 segundos pelas que estão em andamento. Ninguém recebe uma conexão cortada no meio de um deploy.
- O canal tem capacidade 1 para que a goroutine consiga enviar o erro e terminar, mesmo que ninguém mais esteja ouvindo.

## O `/health`

```go
mux.HandleFunc("GET /health", health(d.Pool))
```

Responde `200` se o banco responde a um `ping` em até 2 segundos, e `503` caso contrário. É o que orquestradores (Docker, Kubernetes) usam para saber se a instância está viva.

A sintaxe `"GET /health"` é do roteador da biblioteca padrão do Go: método e caminho na mesma string. Para um projeto deste tamanho, nenhum framework web é necessário.
