*[Read in English](release.md)*

# Como publicar uma versão

O runner tem dois artefatos com versões independentes: o **binário/imagem** (tag `vX.Y.Z` no git) e o **SDK** (`runner-sdk` no npm, versão no `sdks/typescript/package.json`). Mudou o protocolo? Os dois sobem juntos (veja `AGENTS.md`).

## Binário e imagem (automático pela tag)

```sh
git tag v0.1.0 && git push origin v0.1.0
```

O workflow `.github/workflows/release.yml`:

- compila `runner` para linux e darwin (amd64 e arm64) com `runner version` dizendo `v0.1.0`, e anexa os `.tar.gz` e o `checksums.txt` a uma release do GitHub com as notas geradas pelos commits;
- publica a imagem multi-arquitetura (linux amd64 e arm64) em `ghcr.io/viniengelage/runner:0.1.0`, `:0.1` e `:latest`. Em produção, fixe a versão: o `latest` muda a cada release.

Na primeira publicação, o pacote no GHCR nasce privado. Para tornar a imagem pública: GitHub → Packages → runner → Package settings → Change visibility. Enquanto for privada, um servidor baixa a imagem depois de entrar com um personal access token (classic) só com `read:packages`:

```sh
echo "$TOKEN" | docker login ghcr.io -u <usuario-github> --password-stdin
docker pull ghcr.io/viniengelage/runner:0.1.0
```

O CI também compila a imagem (sem publicar) a cada push na `main`, então um `Dockerfile` quebrado aparece antes da tag.

## SDK (automático pela tag `sdk-v*`)

```sh
cd sdks/typescript
npm version patch --no-git-tag-version   # ou minor/major; altera o package.json
git commit -am "SDK 0.1.1"
git tag sdk-v0.1.1 && git push origin main sdk-v0.1.1
```

O workflow `.github/workflows/release-sdk.yml` confere se a tag bate com o `package.json` e roda `npm publish` (`prepublishOnly`: tsc, bun test e build para `dist/`). Ele não tem token do npm: o npm confia no workflow pelo Trusted Publishing (OIDC). Configure uma vez, em npmjs.com → `runner-sdk` → Settings → Trusted publisher → GitHub Actions: owner `viniengelage`, repositório `runner`, workflow `release-sdk.yml`, sem environment. Depois, em Publishing access, escolha "Require two-factor authentication and disallow tokens", para que só o workflow (e você, com 2FA) publique. Enquanto o repositório for privado, o npm não anexa o atestado de proveniência.

Uma versão nova pode esperar na revisão de staged publishing do npm antes de virar `latest`: aprove em npmjs.com. À mão, da sua máquina, `npm publish` em `sdks/typescript` continua funcionando (pede o código do 2FA).

O pacote leva `dist/` (JS e `.d.ts`), `src/` (para os source maps), os READMEs e a licença. Para ver o conteúdo sem publicar: `npm pack --dry-run`.

## Antes de qualquer uma

O CI (`.github/workflows/ci.yml`) roda em todo push na `main` o mesmo que o `AGENTS.md` pede: gofmt, vet, `go test -race` com Postgres, testes e tipos do SDK, o SDK carregando no Node, o painel compilado em dia, o site de docs e a imagem Docker.
