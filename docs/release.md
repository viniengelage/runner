*[Leia em português](release.pt-BR.md)*

# How to publish a version

The runner has two artifacts with independent versions: the **binary/image** (tag `vX.Y.Z` in git) and the **SDK** (`runner-sdk` on npm, version in `sdks/typescript/package.json`). Changed the protocol? Both go up together (see `AGENTS.md`).

## Binary and image (automatic from the tag)

```sh
git tag v0.1.0 && git push origin v0.1.0
```

The `.github/workflows/release.yml` workflow:

- builds `runner` for linux and darwin (amd64 and arm64) with `runner version` saying `v0.1.0`, and attaches the `.tar.gz` files and `checksums.txt` to a GitHub release with notes generated from the commits;
- publishes the multi-architecture image (linux amd64 and arm64) at `ghcr.io/viniengelage/runner:0.1.0`, `:0.1` and `:latest`. In production, pin the version: `latest` moves with every release.

On the first publish, the GHCR package is created private. To make the image public: GitHub → Packages → runner → Package settings → Change visibility. While it is private, a server pulls it after logging in with a personal access token (classic) that has only `read:packages`:

```sh
echo "$TOKEN" | docker login ghcr.io -u <github-user> --password-stdin
docker pull ghcr.io/viniengelage/runner:0.1.0
```

CI also builds the image (without pushing) on every push to `main`, so a broken `Dockerfile` shows up before the tag.

## SDK (automatic from the tag `sdk-v*`)

```sh
cd sdks/typescript
npm version patch --no-git-tag-version   # or minor/major; changes package.json
git commit -am "SDK 0.1.1"
git tag sdk-v0.1.1 && git push origin main sdk-v0.1.1
```

The `.github/workflows/release-sdk.yml` workflow checks that the tag matches `package.json` and runs `npm publish` (`prepublishOnly`: tsc, bun test and build to `dist/`). It has no npm token: npm trusts the workflow through Trusted Publishing (OIDC). Set up once, on npmjs.com → `runner-sdk` → Settings → Trusted publisher → GitHub Actions: owner `viniengelage`, repository `runner`, workflow `release-sdk.yml`, no environment. Then, under Publishing access, choose "Require two-factor authentication and disallow tokens", so only the workflow (and you, with 2FA) can publish. While the repository is private, npm does not attach a provenance statement.

A new version may wait in npm's staged publishing review before it becomes `latest`: approve it on npmjs.com. By hand, from your machine, `npm publish` in `sdks/typescript` still works (it asks for the 2FA code).

The package ships `dist/` (JS and `.d.ts`), `src/` (for the source maps), the READMEs and the license. To see the contents without publishing: `npm pack --dry-run`.

## Before either one

CI (`.github/workflows/ci.yml`) runs on every push to `main` the same thing `AGENTS.md` asks for: gofmt, vet, `go test -race` with Postgres, SDK tests and types, the SDK loading in Node, the dashboard build up to date, the docs site and the Docker image.
