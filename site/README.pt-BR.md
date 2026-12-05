*[Read in English](README.md)*

# Site de documentação

O site público do runner, em [Fumadocs](https://fumadocs.dev) com export estático. Não entra na imagem Docker nem no binário.

```sh
bun install
bun run dev      # http://localhost:3000
bun run build    # gera out/, HTML estático para qualquer hospedagem
```

- Dois idiomas, sempre com o prefixo na URL: `/en/docs/...` e `/pt/docs/...`. O inglês é o padrão. A raiz `/` escolhe pelo idioma do navegador.
- As páginas ficam em `content/docs`: `x.mdx` em inglês e `x.pt.mdx` em português, com o mesmo caminho (é o que faz o seletor de idioma levar à página equivalente). Os slugs ficam em inglês nos dois. A ordem do menu está em `meta.json` e `meta.pt.json`. Página sem tradução cai no inglês.
- Links internos levam o idioma: `/en/docs/...` nas páginas em inglês, `/pt/docs/...` nas em português.
- `content/docs/reference/protocol.mdx` inclui `../docs/protocol.md`, a fonte do protocolo, e `protocol.pt.mdx` inclui a versão em português, `../docs/protocol.pt-BR.md`. Atualize os dois juntos.
- Os textos da interface do Fumadocs em português estão em `lib/pt-br.ts`.
- O visual segue `design/design-system.pt-BR.md` (roxo da marca, SN Pro) em `app/global.css`.
