*[Leia em português](003-postgres-18.pt-BR.md)*

# 003: Postgres 18 as the minimum version

**Date:** 2026-12-02

## Decision

Require Postgres 18 or newer, to use native `uuidv7()` as the primary key.

## Why

UUID v7 starts with a timestamp, so new IDs are always "greater" than old ones. In a B-tree index this means always inserting at the end, instead of spreading writes over the whole index as happens with random UUID v4. In a jobs table, which gets many inserts, this reduces I/O and fragmentation. As a bonus, the ID already sorts by creation.

## Discarded alternative

Generate the UUID v7 in Go and accept older Postgres. To be reconsidered if someone asks for support for earlier versions.
