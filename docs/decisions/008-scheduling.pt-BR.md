*[Read in English](008-scheduling.md)*

# 008: Agendamento sem líder

**Data:** 2026-12-04

## Contexto

Com várias instâncias do runner, quem dispara o cron das 8h? Se todas dispararem, a contadora recebe três lembretes. O roadmap previa resolver com **eleição de líder**: um advisory lock do Postgres (o mesmo das migrations, fase 0) escolhe uma instância, e só ela agenda.

## Decisão

**Não há líder.** Toda instância roda o agendador a cada segundo, e duas defesas independentes garantem um disparo por horário:

1. **Trava por linha**: `SELECT ... WHERE next_run_at <= now() FOR UPDATE SKIP LOCKED`, e na mesma transação: enfileirar o job e avançar `next_run_at`. Uma instância pega a linha, as outras pulam; depois do commit, a linha já não está vencida.
2. **Idempotency key do job**: `schedule:<id>:<horário em unix>`. Mesmo que a defesa 1 falhasse, um segundo job para o mesmo horário não pode existir (fase 5).

Outras regras:

- **Schedules são declarativos**: `PUT /v1/schedules/{key}` cria ou substitui. Repetir o mesmo PUT não muda nada, e **mantém `next_run_at`** se cron e fuso não mudaram. Isso permite o padrão do Lastro de sincronizar as rotinas a cada minuto, sem o risco de recalcular "o próximo horário a partir de agora" no exato segundo em que um disparo vencia.
- **Disparos perdidos não são reexecutados em rajada.** Se todas as instâncias ficaram fora por uma hora, sai **um** job e o agendamento volta ao relógio. Sessenta lembretes atrasados de uma vez seriam piores que um.
- **Fuso é do schedule** (`timezone`, padrão UTC). "0 8 * * *" em `America/Sao_Paulo` é 8h no relógio local, inclusive em dias de mudança de horário. O binário embute a base de fusos (`time/tzdata`).
- Cinco campos (sem segundos) e descritores (`@hourly`, `@daily`), via `robfig/cron`.

## Por que não eleição de líder

| | Líder (advisory lock) | Trava por linha |
|---|---|---|
| Quem agenda | uma instância | todas |
| Instância cai | outra precisa perceber e assumir; o lock de sessão só solta quando a conexão cai | nada a fazer: as outras já estão agendando |
| Estado especial | uma conexão dedicada segurando o lock, detectar perda de liderança | nenhum |
| Custo | 1 query por segundo | 1 query por segundo **por instância**, num índice pequeno |

A eleição de líder resolve "só um processo pode fazer isso". Aqui o problema é menor: "cada horário só pode ser disparado uma vez", e isso o banco resolve linha a linha, com o mesmo `SKIP LOCKED` do claim. Eleição de líder volta a fazer sentido para trabalho que não se divide em linhas (por exemplo, uma tarefa de manutenção global).

## Limites conhecidos

- **Precisão**: o agendador olha a cada 1 s e o worker a cada 500 ms com a fila vazia. Um cron das 8:00:00 começa a rodar até ~1,5 s depois.
- **Relógios**: `now()` do banco decide o que venceu; o relógio da aplicação calcula o próximo horário. Usar "depois do horário vencido" como base evita disparar o mesmo horário duas vezes se o relógio da aplicação estiver atrasado.
