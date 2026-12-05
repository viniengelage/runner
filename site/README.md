# Site de documentação

O site público do runner, em [Fumadocs](https://fumadocs.dev) com export estático. Não entra na imagem Docker nem no binário.

```sh
bun install
bun run dev      # http://localhost:3000
bun run build    # gera out/, HTML estático para qualquer hospedagem
```

- As páginas ficam em `content/docs`, em pt-BR. A ordem do menu está nos `meta.json`.
- `content/docs/referencia/protocolo.mdx` inclui `../docs/protocol.md`: o protocolo tem uma fonte só. Mudou o protocolo, o site acompanha no próximo build.
- O visual segue `design/design-system.md` (roxo da marca, SN Pro) em `app/global.css`.
