# Site de documentação

O site público do runner, em [Fumadocs](https://fumadocs.dev) com export estático. Não entra na imagem Docker nem no binário.

```sh
bun install
bun run dev      # http://localhost:3000
bun run build    # gera out/, HTML estático para qualquer hospedagem
```

- Dois idiomas, sempre com o prefixo na URL: `/pt/docs/...` e `/en/docs/...`. A raiz `/` escolhe pelo idioma do navegador.
- As páginas ficam em `content/docs`: `x.mdx` em português e `x.en.mdx` em inglês, com o mesmo caminho (é o que faz o seletor de idioma levar à página equivalente). Os slugs ficam em português nos dois. A ordem do menu está em `meta.json` e `meta.en.json`. Página sem tradução cai no português.
- Links internos levam o idioma: `/pt/docs/...` nas páginas em português, `/en/docs/...` nas em inglês.
- `content/docs/referencia/protocolo.mdx` inclui `../docs/protocol.md`, a fonte do protocolo. A versão em inglês (`protocolo.en.mdx`) é uma tradução: atualize junto.
- Os textos da interface do Fumadocs em português estão em `lib/pt-br.ts`.
- O visual segue `design/design-system.md` (roxo da marca, SN Pro) em `app/global.css`.
