*[Read in English](phase-0.md)*

# Fase 0: esqueleto

## O que tem

- `cmd/runner/main.go`: o binário. Subcomandos `migrate` e `serve`.
- `internal/config`: lê variáveis de ambiente. Em Go, `internal/` não pode ser importado por outros módulos: é a API privada do projeto.
- `internal/db`: pool de conexões e migrations.
- `internal/httpapi`: servidor HTTP com `GET /health`.
- `migrations/`: SQL embutido no binário.

## Conceitos de Go que apareceram

**`context.Context`**: um sinal de cancelamento que atravessa o programa. O `main` cria um contexto que é cancelado no Ctrl+C ou no `SIGTERM` do `docker stop`, e passa para tudo. Quem faz trabalho longo observa `ctx.Done()` e encerra. Vai ser o mecanismo central dos workers: "termine o job atual e pare de pegar novos".

**Erros são valores**: não existe `throw`. Cada função devolve `(resultado, error)` e quem chama decide. `fmt.Errorf("connect: %w", err)` embrulha o erro com contexto, formando uma trilha tipo `apply migration 0001: ERROR: ...`.

**`defer`**: agenda algo para rodar quando a função terminar, aconteça o que acontecer. Usado para fechar conexão e soltar o lock.

**goroutine + channel + select** (em `httpapi/server.go`): o servidor HTTP roda numa goroutine (`go func() {...}()`), uma "thread" leve gerenciada pelo Go. O `main` fica num `select` esperando o que vier primeiro: o servidor quebrar (`errCh`) ou o pedido de desligamento (`ctx.Done()`). No desligamento, `srv.Shutdown` para de aceitar conexões e espera até 10 segundos pelas requisições em andamento.

## O experimento: por que o advisory lock

`migrate_test.go` sobe **5 migrations ao mesmo tempo** no mesmo schema, simulando 5 réplicas do runner iniciando juntas.

Sem o `pg_advisory_lock`, o teste falha:

```
ERROR: duplicate key value violates unique constraint "pg_namespace_nspname_index"
ERROR: duplicate key value violates unique constraint "pg_type_typname_nsp_index"
```

Ou seja, **até `CREATE ... IF NOT EXISTS` tem corrida**: duas transações checam "não existe" ao mesmo tempo e as duas tentam criar. A segunda bate na unicidade do catálogo do Postgres.

O advisory lock é um mutex que vive no Postgres, identificado por um número (`hashtext('runner.migrate.<schema>')`). A primeira instância pega, as outras esperam na fila; quando entram, as migrations já estão em `schema_migrations` e elas não fazem nada. É o mesmo padrão que vamos usar na fase 6 para eleger qual instância roda o scheduler.

Para reproduzir: troque `pg_advisory_lock(hashtext($1))` por `$1::text` em `migrate.go` e rode `go test -count=5 ./internal/db/`.
