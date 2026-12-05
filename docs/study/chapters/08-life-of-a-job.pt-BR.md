# Fase 1, parte A: o caminho de um job

Este capítulo segue um job desde o `curl` até a linha no banco.

![O caminho de uma requisição de enfileiramento.](img/request.png)

## 1. Criar um projeto

```text
$ runner project create meu-app
project meu-app created (01a2...)
API key, shown only once:
rk_K7TQ2XW...
```

`internal/projects/projects.go`

```go
key := keyPrefix + rand.Text()
hash := sha256.Sum256([]byte(key))

err := pgx.BeginFunc(ctx, pool,
    func(tx pgx.Tx) error {
        // INSERT INTO projects ... RETURNING id
        // INSERT INTO api_keys (project_id,
        //   key_hash, prefix) ...
    })
return p, key, err
```

`rand.Text()` gera 26 caracteres aleatórios criptograficamente seguros (cerca de 130 bits). Projeto e chave nascem **na mesma transação**: nunca existe um projeto sem chave.

A chave vai para o `stdout` e as mensagens para o `stderr`. Assim um script consegue capturar só a chave:

```text
KEY=$(runner project create meu-app)
```

## 2. Enfileirar

```text
curl -X POST localhost:8080/v1/jobs \
  -H "Authorization: Bearer $KEY" \
  -d '{"queue":"emails",
       "payload":{"to":"a@b.c"}}'
```

### O roteador

`internal/httpapi/server.go`

```go
auth := requireAPIKey(d.Pool, d.Logger)
mux.Handle("POST /v1/jobs",
    auth(enqueueJob(d.Store, d.Logger)))
mux.Handle("GET /v1/jobs/{id}",
    auth(getJob(d.Store, d.Logger)))
```

`auth(...)` é um **middleware**: uma função que recebe um handler e devolve outro, que faz algo antes de chamar o original. É o mesmo conceito dos middlewares do Express ou do Elysia.

### O middleware de autenticação

`internal/httpapi/auth.go`

```go
key, ok := strings.CutPrefix(
    r.Header.Get("Authorization"), "Bearer ")
if !ok || key == "" {
    writeError(w, 401, "unauthorized",
        "missing bearer API key")
    return
}
projectID, err := projects.ProjectIDForKey(
    r.Context(), pool, key)
// ...
ctx := context.WithValue(r.Context(),
    projectIDKey, projectID)
next.ServeHTTP(w, r.WithContext(ctx))
```

O middleware descobre o projeto e o **guarda no contexto da requisição**. Os handlers seguintes leem de lá. O contexto, além de cancelamento, carrega valores do escopo da requisição.

### O handler

`internal/httpapi/jobs.go`

```go
r.Body = http.MaxBytesReader(w, r.Body,
    maxBodyBytes)
dec := json.NewDecoder(r.Body)
dec.DisallowUnknownFields()

var req enqueueRequest
if err := dec.Decode(&req); err != nil {
    writeError(w, 400, "invalid_body",
        err.Error())
    return
}
```

Três defesas baratas:

- **`MaxBytesReader`**: limita o corpo a 1 MiB. Sem isso, alguém manda 2 GB e a memória acaba.
- **`DisallowUnknownFields`**: `{"queu": "x"}` (com erro de digitação) vira `400`, e não um job silenciosamente na fila errada.
- **Validação do nome da fila** por expressão regular.

### O banco

`internal/queue/queue.go`

```go
rows, err := s.pool.Query(ctx,
    `INSERT INTO jobs (project_id, queue, payload)
     VALUES ($1, $2, $3) RETURNING `+columns,
    projectID, queue, payload)
// ...
return pgx.CollectExactlyOneRow(rows,
    pgx.RowToStructByName[Job])
```

`RETURNING` devolve a linha criada, já com `id`, `created_at` e os valores padrão. Uma ida ao banco em vez de duas.

`RowToStructByName` mapeia colunas para campos da struct usando as tags `db:"..."`:

```go
type Job struct {
    ID    string `db:"id"    json:"id"`
    State string `db:"state" json:"state"`
    // ...
}
```

As mesmas tags `json:"..."` controlam como o job vira JSON na resposta. Uma struct, dois formatos.

## 3. Consultar

```text
GET /v1/jobs/{id}
```

```go
`SELECT ... FROM jobs
 WHERE id = $1 AND project_id = $2`
```

O `AND project_id = $2` garante que um projeto só enxerga os próprios jobs. Se o job é de outro projeto, a resposta é **404**, e não 403: responder "proibido" confirmaria que aquele ID existe.

## O formato de erro

Todo erro da API tem o mesmo formato:

```json
{"error": {"code": "invalid_queue",
           "message": "queue must be ..."}}
```

`code` é estável e serve para programas. `message` é para pessoas. Erros inesperados viram `500` com `code: "internal"`, e a causa real vai só para o log: nunca se vaza detalhe interno para o cliente.
