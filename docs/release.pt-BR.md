*[Read in English](release.md)*

# Como publicar uma versão

O runner tem dois artefatos com versões independentes: o **binário/imagem** (tag `vX.Y.Z` no git) e o **SDK** (`runner-sdk` no npm, versão no `sdks/typescript/package.json`). Mudou o protocolo? Os dois sobem juntos (veja `AGENTS.md`).

## Binário e imagem (automático pela tag)

```sh
git tag v0.1.0 && git push origin v0.1.0
```

O workflow `.github/workflows/release.yml`:

- compila `runner` para linux e darwin (amd64 e arm64) com `runner version` dizendo `v0.1.0`, e anexa os `.tar.gz` e o `checksums.txt` a uma release do GitHub com as notas geradas pelos commits;
- publica a imagem multi-arquitetura em `ghcr.io/viniengelage/runner:0.1.0` e `:0.1`. Não há `latest`: quem usa a imagem fixa a versão.

Na primeira publicação, o pacote no GHCR nasce privado. Para tornar a imagem pública: GitHub → Packages → runner → Package settings → Change visibility.

## SDK (manual)

```sh
cd sdks/typescript
npm version patch            # ou minor/major; altera o package.json
npm publish                  # prepublishOnly: tsc, bun test e build para dist/
git push --follow-tags
```

O pacote leva `dist/` (JS e `.d.ts`), `src/` (para os source maps), o README e a licença. Para ver o conteúdo sem publicar: `npm pack --dry-run`.

## Antes de qualquer uma

O CI (`.github/workflows/ci.yml`) roda em todo push na `main` o mesmo que o `AGENTS.md` pede: gofmt, vet, `go test -race` com Postgres, testes e tipos do SDK, o SDK carregando no Node, e o painel compilado em dia.
