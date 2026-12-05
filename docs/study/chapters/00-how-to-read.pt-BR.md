# Como ler este guia {.unnumbered}

Este guia acompanha a construção do **runner**, um executor de jobs em segundo plano escrito em Go, inspirado no trigger.dev. Ele cobre o que existe até agora: o plano, a arquitetura, a fase 0 (esqueleto), a fase 1 (fila e workers) e o painel temporário.

O objetivo não é ensinar Go linha por linha. É entender **por que** cada peça existe, **qual problema** ela resolve e **o que quebra** quando ela não está lá. O código aparece para ancorar as ideias.

## O caminho sugerido

1. **Capítulos 1 a 4**: o problema, o plano, a arquitetura e o mapa do repositório. Dá para ler sem ter o código aberto.
2. **Capítulo 5**: Go para quem vem do TypeScript. Só o necessário para ler o resto.
3. **Capítulo 6**: por que o Postgres serve como fila e como a tabela `jobs` foi desenhada.
4. **Capítulos 7 a 11**: cada parte construída, com código comentado e os experimentos que provam cada decisão.
5. **Capítulo 12**: o que ainda está quebrado de propósito, ponte para as próximas fases.
6. **Capítulos 13 a 15**: exercícios, glossário e referência rápida.
7. **Capítulo 16**: desempenho. O benchmark contra outras ferramentas, para onde vai o tempo, e um plano passo a passo para melhorar os números, com o que estudar em cada passo.

## Convenções

Trechos de código foram encurtados para caber na tela do Kindle. Quando algo foi omitido, aparece `// ...`. O arquivo de origem vem indicado antes de cada trecho, assim:

`internal/worker/worker.go`

```go
func (p *Pool) Run(ctx context.Context) error {
    // ...
}
```

Os quadros marcados **Experimento** descrevem algo que você pode rodar para ver o problema acontecer. A ideia que guia o projeto inteiro é esta: **primeiro ver quebrar, depois ver a solução.**

> Termos em inglês foram mantidos quando são o nome usado na prática (*job*, *worker*, *lock*, *claim*). O glossário no fim explica cada um.
