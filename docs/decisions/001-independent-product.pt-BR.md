*[Read in English](001-independent-product.md)*

# 001: O runner é um produto independente

**Data:** 2026-12-02

## Contexto

O runner nasce para atender bots e avisos agendados do Lastro, mas o objetivo é que sirva a qualquer projeto e vire um produto self-hosted open source, com dashboard e documentação.

## Decisão

- O runner não conhece nenhum cliente. Payload é JSON opaco; nada de conceitos de domínio no código ou no schema.
- **Multi-projeto desde o início**: cada projeto tem API key, endpoint de despacho, filas e limites próprios.
- **O produto é o contrato HTTP**: a API para enfileirar e o protocolo de despacho (como o runner chama o endpoint do cliente). Os dois ficam especificados em `docs/protocol.md`. As SDKs são clientes desse contrato; a TypeScript é a primeira.
- **Um binário só** (API, workers, scheduler e dashboard), com as migrations e a interface embutidas via `go:embed`. Deploy é uma imagem Docker e um Postgres.
- Servidor, SDKs, dashboard e docs ficam no mesmo repositório, porque o protocolo e seus clientes evoluem juntos.

## Consequências

- O Lastro integra como qualquer outro projeto: pela SDK.
- Recursos que só fazem sentido em um caso (como enfileirar na mesma transação de um banco compartilhado) entram como opcionais, nunca no núcleo.
