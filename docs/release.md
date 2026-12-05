*[Leia em português](release.pt-BR.md)*

# How to publish a version

The runner has two artifacts with independent versions: the **binary/image** (tag `vX.Y.Z` in git) and the **SDK** (`runner-sdk` on npm, version in `sdks/typescript/package.json`). Changed the protocol? Both go up together (see `AGENTS.md`).

## Binary and image (automatic from the tag)

```sh
git tag v0.1.0 && git push origin v0.1.0
```

The `.github/workflows/release.yml` workflow:

- builds `runner` for linux and darwin (amd64 and arm64) with `runner version` saying `v0.1.0`, and attaches the `.tar.gz` files and `checksums.txt` to a GitHub release with notes generated from the commits;
- publishes the multi-architecture image at `ghcr.io/viniengelage/runner:0.1.0` and `:0.1`. There is no `latest`: whoever uses the image pins the version.

On the first publish, the GHCR package is created private. To make the image public: GitHub → Packages → runner → Package settings → Change visibility.

## SDK (manual)

```sh
cd sdks/typescript
npm version patch            # or minor/major; changes package.json
npm publish                  # prepublishOnly: tsc, bun test and build to dist/
git push --follow-tags
```

The package ships `dist/` (JS and `.d.ts`), `src/` (for the source maps), the README and the license. To see the contents without publishing: `npm pack --dry-run`.

## Before either one

CI (`.github/workflows/ci.yml`) runs on every push to `main` the same thing `AGENTS.md` asks for: gofmt, vet, `go test -race` with Postgres, SDK tests and types, the SDK loading in Node, and the dashboard build up to date.
