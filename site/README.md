*[Leia em português](README.pt-BR.md)*

# Documentation site

The runner's public site, in [Fumadocs](https://fumadocs.dev) with static export. It is not part of the Docker image or the binary.

```sh
bun install
bun run dev      # http://localhost:3000
bun run build    # generates out/, static HTML for any hosting
```

Published at https://viniengelage.github.io/runner by `.github/workflows/docs.yml` on every push to `main` that touches the site or the protocol. GitHub Pages serves it under `/runner`, so that build sets `SITE_BASE_PATH=/runner`; local builds leave it empty. Links in the content stay as `/en/docs/...`: Next adds the base path.

- Two languages, always with the prefix in the URL: `/en/docs/...` and `/pt/docs/...`. English is the default. The root `/` redirects to `/en`.
- Pages live in `content/docs`: `x.mdx` in English and `x.pt.mdx` in Portuguese, at the same path (that is what makes the language switcher go to the equivalent page). Slugs are in English in both. The menu order is in `meta.json` and `meta.pt.json`. A page without a translation falls back to English.
- Internal links carry the language: `/en/docs/...` in English pages, `/pt/docs/...` in Portuguese pages.
- `content/docs/reference/protocol.mdx` includes `../docs/protocol.md`, the source of the protocol, and `protocol.pt.mdx` includes its Portuguese version, `../docs/protocol.pt-BR.md`. Update both together.
- The Portuguese texts for the Fumadocs interface are in `lib/pt-br.ts`.
- The look follows `design/design-system.md` (brand purple, SN Pro) in `app/global.css`.
