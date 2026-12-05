*[Read in English](003-postgres-18.md)*

# 003: Postgres 18 como versão mínima

**Data:** 2026-12-02

## Decisão

Exigir Postgres 18 ou mais novo, para usar `uuidv7()` nativo como chave primária.

## Por quê

UUID v7 começa com um timestamp, então IDs novos são sempre "maiores" que os antigos. Num índice B-tree isso significa inserir sempre no fim, em vez de espalhar escritas pelo índice inteiro como acontece com UUID v4 aleatório. Numa tabela de jobs, que recebe muitos inserts, isso reduz I/O e fragmentação. De brinde, o ID já ordena por criação.

## Alternativa descartada

Gerar o UUID v7 no Go e aceitar Postgres mais antigo. Fica para reconsiderar se alguém pedir suporte a versões anteriores.
