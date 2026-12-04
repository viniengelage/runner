# Fase 1, parte C: o pool de workers

O pool é a parte mais "Go" do projeto. Em pouco mais de cem linhas, ele junta quase todos os conceitos do capítulo 5.

## O que ele precisa garantir

1. Rodar vários jobs em paralelo, mas **nunca mais que N** ao mesmo tempo.
2. Só pedir ao banco os jobs que consegue executar.
3. Começar um job novo **assim que** outro termina, sem esperar o próximo poll.
4. Um job com defeito não pode derrubar os outros.
5. No desligamento, parar de buscar e deixar os jobs em andamento terminarem.

## O loop

![O loop do pool de workers.](img/workerloop.png)

`internal/worker/worker.go` (resumido)

```go
slots := make(chan struct{}, p.cfg.Concurrency)
freed := make(chan struct{}, 1)
var wg sync.WaitGroup

loop:
for {
    free := cap(slots) - len(slots)
    if free > 0 {
        jobs, err := p.store.Claim(ctx, p.id, free)
        // (loga err)
        for _, job := range jobs {
            slots <- struct{}{}
            wg.Go(func() {
                defer func() {
                    <-slots
                    select {
                    case freed <- struct{}{}:
                    default:
                    }
                }()
                p.execute(jobCtx, job)
            })
        }
        if len(jobs) == free {
            continue
        }
    }

    select {
    case <-ctx.Done():
        break loop
    case <-freed:
    case <-time.After(p.cfg.PollInterval):
    }
}
```

Vamos por partes.

## O semáforo: um channel com capacidade N

![O channel usado como semáforo.](img/semaphore.png)

```go
slots := make(chan struct{}, p.cfg.Concurrency)
```

Um channel de capacidade 10 é um **semáforo** com 10 vagas:

- **Ocupar**: `slots <- struct{}{}` envia algo para o canal.
- **Liberar**: `<-slots` tira algo do canal.
- **Contar vagas**: `cap(slots) - len(slots)`.

`struct{}` é um tipo que ocupa **zero bytes**. O que importa não é o valor enviado, é a contagem.

É o jeito idiomático de limitar concorrência em Go. Não precisa de mutex nem de contador manual.

## Uma goroutine por job

```go
wg.Go(func() {
    defer func() { <-slots; /* avisa freed */ }()
    p.execute(jobCtx, job)
})
```

Cada job ganha uma goroutine própria. Em outras linguagens isso seria caro, e o normal seria um "pool fixo de 10 threads". Em Go, uma goroutine custa alguns KB, então criar uma por job é barato. **Quem limita é o semáforo**, não a quantidade de threads.

`wg.Go` registra a goroutine no `WaitGroup`, para o desligamento saber quantas estão em andamento. O `defer` garante que o slot é liberado **em qualquer caso**, até se o job der panic.

## Acordar cedo: o channel `freed`

Se o loop só dormisse o intervalo de poll (500 ms), cada slot liberado ficaria até meio segundo ocioso. Com jobs de 50 ms, isso desperdiçaria 90% da capacidade.

Por isso, quando um job termina, a goroutine avisa pelo `freed`:

```go
select {
case freed <- struct{}{}:
default:
}
```

O `select` com `default` é um **envio não bloqueante**: se já há um aviso pendente no canal (capacidade 1), não precisa de outro, e a goroutine segue sem esperar. Dez jobs terminando juntos geram um aviso só, e o loop, ao acordar, calcula quantos slots estão livres.

O `select` de espera reage ao que vier primeiro:

```go
select {
case <-ctx.Done():         // desligar
    break loop
case <-freed:              // um slot abriu
case <-time.After(poll):   // fila pode ter novidade
}
```

E se o lote veio cheio (`len(jobs) == free`), provavelmente há mais jobs esperando, e o loop busca de novo **sem dormir**.

> No painel, isso aparece na timeline: quando uma barra termina, a próxima começa praticamente no mesmo pixel.

## Executar um job

```go
func (p *Pool) execute(ctx context.Context,
    job queue.Job) {
    err := p.safeHandle(ctx, job)

    writeCtx, cancel := context.WithTimeout(
        context.WithoutCancel(ctx), 5*time.Second)
    defer cancel()

    if err != nil {
        p.store.Fail(writeCtx, job.ID, p.id,
            err.Error())
        return
    }
    p.store.Complete(writeCtx, job.ID, p.id)
}
```

O resultado é gravado com um contexto **novo** (`WithoutCancel` mais timeout próprio). Motivo: se o desligamento começou enquanto o job rodava, o `ctx` original pode estar cancelado. O job terminou e o resultado **precisa** ser registrado.

`Complete` e `Fail` têm uma proteção:

```sql
UPDATE jobs SET state = 'completed', ...
WHERE id = $1 AND worker = $2
  AND state = 'running'
```

Só finaliza se o job ainda está `running` **com este worker**. Hoje isso é sempre verdade. Na fase 4, outro worker poderá assumir um job abandonado, e um worker "zumbi" que volta à vida não pode sobrescrever o resultado de quem assumiu.

## Panic: um job não derruba os outros

```go
func (p *Pool) safeHandle(ctx context.Context,
    job queue.Job) (err error) {
    defer func() {
        if r := recover(); r != nil {
            err = fmt.Errorf("panic: %v", r)
        }
    }()
    return p.handler.Handle(ctx, job)
}
```

Em Go, um panic não recuperado em **qualquer** goroutine mata o processo inteiro, levando junto os outros nove jobs em execução. `recover()` dentro do `defer` captura o panic e o transforma num erro comum. O job vira `failed` com `last_error = "panic: ..."` e os outros seguem.

O retorno nomeado `(err error)` é o que permite ao `defer` alterar o valor devolvido depois do panic.

## Desligamento gracioso

![O que acontece com cada parte quando chega um SIGTERM.](img/shutdown.png)

```go
jobCtx, cancelJobs := context.WithCancel(
    context.WithoutCancel(ctx))
```

Os jobs rodam com um contexto **separado** do contexto do loop. Quando chega o `SIGTERM`:

1. O `ctx` do loop é cancelado e ele **para de buscar**.
2. Os jobs em andamento **continuam**, porque o `jobCtx` não foi cancelado.
3. O pool espera até `RUNNER_SHUTDOWN_TIMEOUT` (30 s).
4. Se o tempo estourar, cancela o `jobCtx` e sai.

```go
done := make(chan struct{})
go func() { wg.Wait(); close(done) }()

select {
case <-done:
    // todos terminaram
case <-time.After(p.cfg.ShutdownTimeout):
    cancelJobs() // desiste dos que restaram
}
```

O truque do `close(done)`: `wg.Wait()` bloqueia e não combina com `select`. Então ele roda numa goroutine que **fecha** um canal ao terminar. Fechar um canal acorda todos que esperam nele, e assim o `wg.Wait()` vira algo que se pode esperar com timeout.

## API e workers juntos: errgroup

`cmd/runner/main.go`

```go
g, gctx := errgroup.WithContext(ctx)
g.Go(func() error {
    return httpapi.Serve(gctx, addr, h, logger)
})
g.Go(func() error {
    return workers.Run(gctx)
})
return g.Wait()
```

`errgroup` roda as duas partes e **amarra o destino delas**. Se a API falha (porta ocupada, por exemplo), o `gctx` é cancelado e os workers desligam também. Nenhum dos dois fica rodando sozinho, num estado meio vivo.

## Os testes que provam

`internal/worker/worker_test.go` tem três testes:

| Teste | O que prova |
|---|---|
| `TestPoolsRunEachJobExactlyOnce` | 3 pools, 300 jobs: cada um roda uma vez |
| `TestPoolRecordsFailuresAndPanics` | erro e panic viram `failed` |
| `TestShutdownWaitsForRunningJobs` | job em andamento termina no desligamento |

O primeiro simula **três instâncias** do runner (três pools) esvaziando a mesma fila, e conta quantas vezes cada job rodou. Ele roda com `-race`, que também vigia o `map` compartilhado do teste.
