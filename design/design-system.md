# Design system do painel do runner (rascunho 0.1)

O painel segue o sistema do Lastro (`~/Projects/pbo/design/design-system.md` e a skill `lastro-design`): mesma fonte (SN Pro), mesma régua de espaço, raios, alturas, os 8 estilos de texto e a biblioteca de ícones. O que muda está aqui.

Canvas: `design/Runner.fig`.
- `00 · Fundamentos`: a coleção de cores `Runner · Cores` (modos Claro e Escuro) e os estilos `texto/…`.
- `00 · Ícones`: os 45 ícones do Lastro como componentes `Ícone/<nome>`.
- `01 · Visão geral`, `02 · Jobs`, `03 · Filas e agendamentos`.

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
| Visão geral (claro e escuro) | `exports/01-visao-geral.png`, `exports/01-visao-geral-escuro.png` |
| Jobs com a folha de um job que falhou | `exports/02-jobs-detalhe.png` |

## Ainda falta

- Estados: carregando, vazio (nenhum job ainda), erro (sem conexão com a API).
- `03 · Filas e agendamentos`: lista de filas com limite editável e lista de schedules com próximo disparo.
- Componentes em `00 · Componentes` (pílula, item de menu, linha de tabela, folha), para as telas usarem instâncias.
