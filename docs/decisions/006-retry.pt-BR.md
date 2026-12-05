*[Read in English](006-retry.md)*

# 006: Retry com backoff, jitter e dead letter

**Data:** 2026-12-04

## Contexto

Na fase 2 toda falha era final. Mas a maioria das falhas é passageira: o app reiniciando, um timeout, um limite de taxa. E o runner nunca sabe se uma falha "de verdade" aconteceu: um timeout pode esconder um job que rodou (fase 2).

## Decisão

- **Retry não é um estado**: o job volta para `pending` com `run_at` no futuro. O claim já filtrava `run_at <= now()`, então o mesmo índice parcial e a mesma query servem. `failed` passa a ser final (o dead letter).
- **Backoff exponencial com "equal jitter"**: espera entre `base × 2^(n-1) / 2` e `base × 2^(n-1)`, teto de 1 h. Metade fixa evita retries quase imediatos (o problema do full jitter); metade aleatória espalha a manada.
- **O erro decide se vale retentar.** Erros são retentáveis por padrão; um erro que implementa `Retryable() bool` pode dizer que não. Para HTTP: `5xx`, `408`, `429`, timeout e rede retentam; outros `4xx` são finais. O app controla isso pelo status que devolve.
- **`Retry-After` do app vence o backoff.** Quem sabe quando vai estar pronto é o app.
- **Opções por job** (`max_attempts`, `retry_delay_ms`, `timeout_ms`), não por fila. Cobrem o que o Lastro usa do pg-boss sem uma tabela de configuração de filas, que pode vir depois como padrão.
- **`job_attempts`**: uma linha por tentativa, gravada no mesmo statement que muda o job (um `WITH ... UPDATE ... INSERT`). O job guarda só a última tentativa; o histórico mostra o que aconteceu.
- **Cancelar não interrompe** uma tentativa em andamento, só descarta o resultado e impede retries. Interromper exigiria avisar o worker certo em outra instância (fase 10, `LISTEN/NOTIFY`).

## Por quê

- At-least-once é o máximo que dá para garantir; o retry é o que transforma "pelo menos uma vez" em "quase sempre dá certo", e a idempotência do app (protocolo) fecha a conta.
- Usar o status HTTP como sinal não exige nada novo do app: é o que qualquer framework já devolve.

## Limites conhecidos

- **A precisão do agendamento é o intervalo de polling** (500 ms com a fila vazia). Um retry marcado para daqui a 150 ms sai em até 500 ms. Fase 10 (`LISTEN/NOTIFY`) ou acordar o worker no próximo `run_at` resolvem.
- **Um job cancelado enquanto roda ocupa o slot** até a chamada HTTP terminar.
- **`job_attempts` cresce sem limite.** Arquivamento e limpeza de jobs antigos é tema futuro, junto com o bloat da tabela `jobs`.
