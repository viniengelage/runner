*[Read in English](005-http-dispatch.md)*

# 005: Despacho por HTTP assinado

**Data:** 2026-12-04

## Contexto

Até a fase 1 o worker rodava um handler simulado. Para executar código de verdade, o runner precisa chamar o app do cliente. As opções: o app puxa jobs (long polling, como pg-boss e River), o runner empurra por HTTP (como trigger.dev, Inngest, QStash e webhooks em geral), ou um processo worker do runner embutido no app.

## Decisão

O runner **empurra**: faz `POST` assinado com HMAC no endpoint do projeto (detalhes em [`docs/protocol.pt-BR.md`](../protocol.pt-BR.md)).

- **Um endpoint por projeto**, com a fila no corpo. O SDK roteia por fila. Um endpoint por fila multiplicaria configuração sem ganho.
- **Assinatura no estilo Stripe**: `t=<unix>,v1=<hmac>`, com o timestamp dentro do HMAC. O formato com chave `v1` permite trocar o algoritmo e rotacionar segredos sem quebrar clientes.
- **Segredo em texto no banco.** A API key é guardada como hash porque só precisamos conferir; o segredo de assinatura precisa estar disponível para assinar. Quem lê o banco consegue forjar chamadas para o app; é o mesmo modelo de qualquer provedor de webhooks.
- **Redirects não são seguidos.** Na prática um redirect é endpoint mal configurado (`http` → `https`, página de login), e seguir mandaria o payload para outro lugar.
- **`simulate://`** é um endpoint explícito que mantém o handler falso, para o painel e os demos. Projetos sem endpoint falham com erro claro em vez de cair silenciosamente no simulador.

## Por quê

- **O app não precisa de processo worker**: serverless, um app Bun, qualquer coisa que receba HTTP serve. O runner concentra concorrência, retry e agendamento.
- **O contrato é HTTP + JSON + HMAC**: qualquer linguagem implementa em poucas linhas, e o SDK vira conveniência, não requisito.
- Assinatura em vez de IP fixo ou mTLS: funciona atrás de qualquer proxy e é o que os desenvolvedores já conhecem de webhooks.

## Custos

- **O app precisa ser alcançável** pelo runner. Em dev, o runner local chama `localhost`; em produção, rede interna ou URL pública.
- **Timeout vira ambiguidade**: se a resposta não chega, o runner não sabe se o job rodou. O app tem que ser idempotente por `id` (fase 5 aprofunda).
- Um job ocupa um slot do worker durante toda a chamada HTTP. Para jobs longos, a fase 4 (heartbeat) e talvez um modo assíncrono ("aceitei, aviso quando terminar") resolvem.
- O endpoint é configurado pelo administrador do runner, então chamadas para a rede interna (SSRF) são esperadas. Se um dia projetos forem criados por terceiros, será preciso restringir destinos.
