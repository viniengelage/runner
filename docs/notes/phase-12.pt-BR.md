*[Read in English](phase-12.md)*

# Fase 12: passos duráveis

Decisão em [`011-durable-steps.pt-BR.md`](../decisions/011-durable-steps.pt-BR.md). Contrato em [`protocol.pt-BR.md`](../protocol.pt-BR.md#passos-duráveis).

## O que os testes quebram

| Garantia | Teste | Sem a proteção |
|---|---|---|
| Chamada velha não grava passo | `TestStaleInvocationRecordsNoStep` | o resultado da chamada morta sobrescreveria o da atual; sem `attempts` no `WHERE`, `worker` e `state` coincidem |
| Tentativas por passo | `TestAttemptsCountPerStep` | com `max_attempts: 2`, um primeiro passo que precisou de 2 tentativas deixaria o segundo sem nenhuma; o reaper também conta por passo |
| Sono segura o job | `TestSleepStep` | o job seria pego antes da hora, e o sono contaria como concluído |
| Fluxo inteiro, worker e dispatcher de verdade | `TestDurableSteps` | um passo concluído rodando de novo, ou o retry voltando ao início |
| Mesmo vetor nos dois lados | `testdata/steps.json` em `internal/protocol` e `sdks/typescript/test/steps.test.ts` | |

## Laboratório

`scripts/lab-steps.sh` sobe um runner e um app Bun com o SDK (`scripts/workflow-app.ts`): `fetch → charge (falha uma vez) → dormir 4 s → notify`. Durante o sono, o app é morto e outro processo sobe.

```
03:12:33.532 pid 81331  app up
03:12:35.564 pid 81331  fetch: office 42, 3 rows
03:12:35.575 pid 81331  charge: attempt 1 fails (api down)
03:12:36.022 pid 81331  charge: attempt 2 ok, 3 rows billed
03:12:36.051 pid 81361  app up
03:12:40.044 pid 81361  notify: report sent
```

Cada passo rodou uma vez (o `charge`, duas, pela falha), e o processo novo continuou de onde o antigo parou, depois do sono, sem refazer nada. Seis chamadas ao app no total: três passos, uma falha, o sono, e a conclusão.

## O que ficou de fora

- Passos em paralelo de verdade (`Promise.all` roda em sequência, um por chamada).
- `step.waitForEvent` (esperar um sinal externo). Precisaria de uma API para enviar o evento e de um estado "esperando".
- Limpeza de `job_steps`: os passos ficam enquanto o job existir (`ON DELETE CASCADE`).
