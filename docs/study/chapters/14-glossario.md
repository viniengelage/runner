# Glossário

**Advisory lock**
: Um mutex do Postgres identificado por um número. O banco não sabe o que ele protege; o significado é combinado entre quem usa. Usado nas migrations e, na fase 6, na eleição de líder.

**At-least-once**
: Garantia de entrega em que cada job roda **pelo menos** uma vez, podendo rodar mais. É o que filas reais oferecem.

**Backoff exponencial**
: Esperar cada vez mais entre tentativas: 1s, 2s, 4s, 8s...

**Bloat**
: Espaço ocupado por versões antigas de linhas que o Postgres ainda não limpou. Tabelas com muito `UPDATE` sofrem com isso.

**Channel**
: Cano tipado entre goroutines em Go. Envio e recebimento podem bloquear, o que sincroniza as goroutines.

**Claim**
: O ato de um worker marcar um job como seu.

**Context**
: Em Go, um valor que carrega cancelamento, prazo e dados do escopo de uma operação.

**CTE**
: *Common Table Expression*, o `WITH ... AS (...)` do SQL. No claim, junta a leitura e a escrita num comando só.

**Dead letter**
: Destino final de um job que esgotou as tentativas.

**Deadlock**
: Duas transações esperando uma pela outra para sempre. O Postgres detecta e aborta uma (erro `40P01`).

**errgroup**
: Biblioteca Go que roda várias goroutines e cancela todas se uma falhar.

**Exactly-once**
: "Executar exatamente uma vez". Impossível de garantir em sistemas distribuídos; o que se faz é at-least-once com idempotência.

**Fairness**
: Garantir que um cliente não monopolize os recursos e deixe os outros esperando.

**FOR UPDATE**
: Cláusula do SQL que trava as linhas lidas até o fim da transação.

**Goroutine**
: Função executando concorrentemente em Go. Leve: custa poucos KB.

**Graceful shutdown**
: Desligamento gracioso: parar de aceitar trabalho novo e terminar o que está em andamento antes de sair.

**Heartbeat**
: Sinal periódico de "estou vivo" de um worker (fase 4).

**HMAC**
: Assinatura com chave secreta que prova a origem e a integridade de uma mensagem (fase 2).

**Idempotência**
: Propriedade de uma operação que, repetida, tem o mesmo efeito que feita uma vez.

**Índice parcial**
: Índice que só contém as linhas que satisfazem um `WHERE`.

**Jitter**
: Aleatoriedade somada a uma espera, para que muitos clientes não ajam no mesmo instante.

**Job**
: Registro de um trabalho a ser feito, com payload e estado.

**Lease**
: "Aluguel" de um job por um worker, com prazo de validade renovável (fase 4).

**Middleware**
: Função que envolve um handler HTTP para fazer algo antes ou depois dele.

**Migration**
: Script SQL versionado que evolui o schema do banco.

**Panic / recover**
: Em Go, um erro que interrompe a goroutine (`panic`) e o mecanismo para capturá-lo (`recover`).

**Payload**
: Os dados do job, em JSON. Opacos para o runner.

**Poll**
: Perguntar periodicamente se há algo novo.

**Read-then-write**
: Padrão em que se lê, decide e depois escreve em passos separados. Abre uma janela para corridas.

**Reaper**
: Processo que recolhe jobs abandonados (fase 4).

**Schema (Postgres)**
: Namespace dentro de um banco. As tabelas do runner vivem em `runner`.

**Semáforo**
: Mecanismo que limita quantas coisas acontecem ao mesmo tempo. No runner, um channel com capacidade N.

**SKIP LOCKED**
: Faz uma leitura com `FOR UPDATE` pular linhas já travadas por outra transação, em vez de esperar.

**SSE**
: *Server-Sent Events*: o servidor envia eventos ao navegador por uma conexão HTTP aberta (fase 10).

**Thundering herd**
: Muitos clientes acordando e agindo juntos, sobrecarregando um recurso.

**UUID v7**
: Identificador único que começa com um timestamp; ordenado por criação.

**WaitGroup**
: Contador de goroutines em Go, com espera até todas terminarem.

**Worker**
: Processo ou goroutine que pega jobs da fila e os executa.
