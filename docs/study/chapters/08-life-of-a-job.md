# Phase 1, part A: the life of a job

This chapter follows a job from the `curl` to the row in the database.

![The path of an enqueue request.](img/request.png)

## 1. Create a project

```text
$ runner project create my-app
project my-app created (01a2...)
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

`rand.Text()` generates 26 cryptographically secure random characters (about 130 bits). The project and the key are born **in the same transaction**: a project without a key never exists.

The key goes to `stdout` and the messages go to `stderr`. That way a script can capture only the key:

```text
KEY=$(runner project create my-app)
```

## 2. Enqueue

```text
curl -X POST localhost:8080/v1/jobs \
  -H "Authorization: Bearer $KEY" \
  -d '{"queue":"emails",
       "payload":{"to":"a@b.c"}}'
```

### The router

`internal/httpapi/server.go`

```go
auth := requireAPIKey(d.Pool, d.Logger)
mux.Handle("POST /v1/jobs",
    auth(enqueueJob(d.Store, d.Logger)))
mux.Handle("GET /v1/jobs/{id}",
    auth(getJob(d.Store, d.Logger)))
```

`auth(...)` is a **middleware**: a function that takes a handler and returns another one, which does something before calling the original. It is the same concept as middlewares in Express or Elysia.

### The authentication middleware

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

The middleware finds the project and **stores it in the request context**. The handlers that come after read it from there. Besides cancellation, the context carries request-scoped values.

### The handler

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

Three cheap defenses:

- **`MaxBytesReader`**: limits the body to 1 MiB. Without it, someone sends 2 GB and memory runs out.
- **`DisallowUnknownFields`**: `{"queu": "x"}` (with a typo) becomes a `400`, not a job silently sitting in the wrong queue.
- **Queue name validation** with a regular expression.

### The database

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

`RETURNING` returns the created row, already with `id`, `created_at` and the default values. One round trip to the database instead of two.

`RowToStructByName` maps columns to struct fields using the `db:"..."` tags:

```go
type Job struct {
    ID    string `db:"id"    json:"id"`
    State string `db:"state" json:"state"`
    // ...
}
```

The same `json:"..."` tags control how the job becomes JSON in the response. One struct, two formats.

## 3. Look it up

```text
GET /v1/jobs/{id}
```

```go
`SELECT ... FROM jobs
 WHERE id = $1 AND project_id = $2`
```

The `AND project_id = $2` ensures a project only sees its own jobs. If the job belongs to another project, the response is **404**, not 403: answering "forbidden" would confirm that the ID exists.

## The error format

Every API error has the same format:

```json
{"error": {"code": "invalid_queue",
           "message": "queue must be ..."}}
```

`code` is stable and meant for programs. `message` is for people. Unexpected errors become `500` with `code: "internal"`, and the real cause goes only to the log: internal details never leak to the client.
