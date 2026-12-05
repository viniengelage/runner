*[Read in English](design-system.md)*

# Design system do painel do runner (rascunho 0.1)

O painel segue o sistema do Lastro (`~/Projects/pbo/design/design-system.md` e a skill `lastro-design`): mesma fonte (SN Pro), mesma régua de espaço, raios, alturas, os 8 estilos de texto e a biblioteca de ícones. O que muda está aqui.

Canvas: `design/Runner.fig`.
- `00 · Fundamentos`: a coleção de cores `Runner · Cores` (modos Claro e Escuro) e os estilos `texto/…`.
- `00 · Ícones`: os 45 ícones do Lastro como componentes `Ícone/<nome>`.
- `01 · Visão geral`, `02 · Jobs`, `03 · Filas e agendamentos`, `04 · Projetos`, `05 · Entrar`.

## Cor de marca: roxo

| Token | Claro | Escuro | Uso |
|---|---|---|---|
| `cor/marca/preencher` | `#6D28D9` | `#6D28D9` | Fundo do botão primário (branco por cima: 7,1:1) |
| `cor/marca/destaque` | `#7C3AED` | `#A78BFA` | O que não é texto: símbolo, ícone do item ativo, foco |
| `cor/marca/texto` | `#6D28D9` | `#C4B5FD` | Item ativo, link, ação de linha |
| `cor/marca/tinta` | `#F3EEFF` | `#261B3F` | Fundo do item ativo do menu |

A reserva é a mesma do Lastro: o roxo só aparece em ação principal, item ativo, foco e link. Gráficos usam neutro, com falhas em negativo.

## Estados de job

O runner precisa de um tom a mais que o Lastro: "rodando" não é nem positivo nem neutro.

| Estado | Tom | Pílula |
|---|---|---|
| Na fila | neutro | `Na fila` |
| Rodando | **info** (`#0E7490` / tinta `#E3F5F8`; escuro `#5CC8DE` / `#0E2B31`) | `Rodando` |
| Aguardando retry | atenção | `Aguardando retry` |
| Concluído | positivo | `Concluído` |
| Falhou | negativo | `Falhou` |
| Cancelado | neutro | `Cancelado` |

O info é azul-petróleo para não se confundir com o roxo da marca.

## Como as telas foram montadas

- Telas renderizadas em JSX pelo MCP do OpenPencil, com `defineVars("Runner · Cores", …)` para ligar as cores às variáveis.
- Ícones entram como placeholders `Ícone/<nome>|<token>` e um script troca cada um pela instância do componente, com o traço ligado ao token. Os estilos de texto são aplicados no mesmo passo, pelo tamanho e peso.
- O escuro é a mesma tela com o modo `Escuro` da coleção, nunca uma cópia redesenhada.

## Telas

| Tela | Export |
|---|---|
| Visão geral (claro e escuro) | `exports/01-overview.png`, `exports/01-overview-dark.png` |
| Visão geral · primeiro uso (vazio, com os 3 passos de integração) | `exports/01-overview-first-run.png` |
| Visão geral · carregando (esqueletos na forma do conteúdo) | `exports/01-overview-loading.png` |
| Visão geral · sem conexão com a API (dados parados, pílula "Reconectando…") | `exports/01-overview-offline.png` |
| Jobs com a folha de um job que falhou | `exports/02-job-detail.png` |
| Filas: ocupação do limite, fila, retry, falhas e "Alterar" | `exports/03-queues.png` |
| Agendamentos: só leitura (o app declara pelo SDK), próximo e último disparo | `exports/03-schedules.png` |
| Filas · folha "Limite de concorrência" (sem limite / no máximo N, com o efeito previsto) | `exports/03-queues-limit.png` |
| Agendamentos · folha do agendamento (regra, próximos 3 disparos, últimos disparos com "Abrir job", payload) | `exports/03-schedule-detail.png` |
| Projetos: endpoint de cada um, simulado e sem endpoint, e os comandos do terminal | `exports/04-projects.png` |
| Entrar (claro, escuro e senha incorreta) | `exports/05-sign-in.png`, `exports/05-sign-in-error.png` |
| Recursos · desligado (o que cada grupo coleta, custo, "Turn on collection") | `exports/06-resources-off.png` |
| Recursos: CPU, memória, workers, Postgres e GPU, gráficos por instância, tabela de instâncias | `exports/06-resources.png` |
| Recursos · folha "Collection settings" (grupos, intervalo, retenção, estimativa de espaço) | `exports/06-resources-settings.png` |

### Decisões da rodada de autenticação

- **O rodapé do menu tem o usuário** (iniciais, nome, e-mail) e o botão Sair, abaixo das instâncias, em todas as telas.
- **Entrar é uma coluna centralizada, sem o painel lateral do Lastro.** O painel é uma ferramenta interna, e quem chega nele já sabe o que é.
- **Não há cadastro nem "esqueci a senha" na tela.** Quem tem acesso ao servidor cria e troca senhas com `runner user …`, e a tela de entrar ensina o comando.
- **Projetos continua só leitura no painel.** A API key aparece uma vez, no terminal, e nunca passa pelo navegador.

### Decisões da primeira rodada

- **Agendamentos é só leitura.** Quem declara é o app (`syncSchedules`). Editar pelo painel criaria duas fontes da verdade, e o próximo sync do app desfaria a mudança.
- **O limite da fila pode ser alterado pelo painel** ("Alterar"), porque o runner aceita `PUT /v1/queues/{name}` de qualquer lado e a última escrita vale. A nota abaixo da tabela avisa isso.
- **A pílula do topo mostra a conexão:** "Ao vivo" (positivo; "· atualiza a cada segundo" quando o SSE cai e o painel volta ao polling), "Conectando…" (neutro) e "Reconectando…" (atenção). Sem conexão, os números ficam parados e um aviso diz desde quando.

### Decisões da rodada de limites e papéis

- **A folha do agendamento também é só leitura.** Ela responde "quando roda de novo?" e "os últimos deram certo?". Cada disparo abre o job, e a nota no fim lembra que mudar é pelo app.
- **Limite por chave e ritmo aparecem embaixo do limite total** ("1 por chave", "60 por minuto"), em legenda. A folha de limite só edita a concorrência e lista os outros limites, que vêm do app.
- **Quem é viewer não vê botões de ação** ("Alterar", "Tentar de novo", "Cancelar job"). O rodapé diz "Só leitura" antes do e-mail. A API recusa do mesmo jeito; o painel só não oferece o que não vai funcionar.

### Decisões da rodada de recursos

- **Recursos mede o runner, não os jobs.** Os jobs rodam no app; a tela mostra o processo de cada instância (CPU, memória, goroutines, GC, workers ocupados) e o Postgres que elas dividem. O subtítulo diz isso, para ninguém ler como consumo do app.
- **A coleta vem desligada e se liga por grupo.** Processo e Postgres ligam juntos; Host e GPU ficam desligados. GPU diz "No device found" quando o NVML não acha nada, e o resumo mostra "Not detected" em texto terciário em vez de um zero.
- **As amostras ficam nas tabelas do próprio runner**, a cada 10 s por 7 dias por padrão, com a estimativa de espaço na folha. Quem já coleta `/metrics` pode deixar desligado; a tela desligada aponta para lá.
- **Os gráficos usam os tons neutros de texto, um por instância**, nunca a cor de marca nem as cores de feedback: linha não é estado. Uma legenda embaixo de cada gráfico nomeia as instâncias.
- **Chave (toggle):** pílula 36×20. Ligada é `cor/marca/preencher` com botão `sobre-marca` (é item ativo, então a cor de marca vale); desligada é `cor/texto/terciario` com botão `superficie`. O ícone activity (`Ícone/activity`) marca o item do menu e o estado desligado.

## Ainda falta

- O item "Configurações" do menu ainda não tem tela; o painel não o mostra.
- Estados vazios de Jobs, Filas e Agendamentos (só a visão geral tem).
- Componentes em `00 · Componentes` (pílula, item de menu, linha de tabela, folha), para as telas usarem instâncias.
- No canvas, a SN Pro desenha `=>` como a ligadura `⇒` nos blocos de código. No código do painel, use `font-variant-ligatures: none` nos blocos de código.
