# How to read this guide {.unnumbered}

This guide follows the construction of the **runner**, a background job runner written in Go, inspired by trigger.dev. It covers what exists so far: the plan, the architecture, phase 0 (skeleton), phase 1 (queue and workers) and the temporary dashboard.

The goal is not to teach Go line by line. It is to understand **why** each piece exists, **what problem** it solves and **what breaks** when it is not there. The code shows up to anchor the ideas.

## The suggested path

1. **Chapters 1 to 4**: the problem, the plan, the architecture and the map of the repository. You can read them without the code open.
2. **Chapter 5**: Go for people coming from TypeScript. Only what you need to read the rest.
3. **Chapter 6**: why Postgres works as a queue and how the `jobs` table was designed.
4. **Chapters 7 to 11**: each part that was built, with annotated code and the experiments that prove each decision.
5. **Chapter 12**: what is still broken on purpose, a bridge to the next phases.
6. **Chapters 13 to 15**: exercises, glossary and quick reference.
7. **Chapter 16**: performance. The benchmark against other tools, where the time goes, and a step by step plan to improve the numbers, with what to study for each step.

## Conventions

Code snippets were shortened to fit on a Kindle screen. When something was left out, you see `// ...`. The source file is named before each snippet, like this:

`internal/worker/worker.go`

```go
func (p *Pool) Run(ctx context.Context) error {
    // ...
}
```

The boxes marked **Experiment** describe something you can run to watch the problem happen. The idea that guides the whole project is this: **first watch it break, then watch the fix.**

> Terms such as *job*, *worker*, *lock* and *claim* are explained in the glossary at the end.
