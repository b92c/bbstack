---
schema_version: 2
id: sql-postgres
name: SQL & PostgreSQL Engineering
priority: 86
scope: global
roles: [backend, database]
match:
  dependencies:
    any: ["pg", "pgx", "psycopg", "psycopg2", "sqlalchemy", "prisma", "drizzle-orm", "github.com/jackc/pgx/v5"]
  globs: ["*.sql", "migrations/**"]
  intents: ["sql", "postgres", "postgresql", "migration", "index", "query", "database"]
budget:
  summary_max_tokens: 140
  full_max_tokens: 1100
---

<!-- L1: SUMMARY -->
- Always use parameterized queries, design indexes for real query predicates, and keep migrations reversible and lock-safe on live tables.
- Verify heavy queries with `EXPLAIN (ANALYZE, BUFFERS)` and avoid N+1 loops inside request handlers.

<!-- L2: FULL -->
## SQL & PostgreSQL Guidelines
1. **Safety**: Never build SQL strings via concatenation or interpolation; use bound parameters everywhere.
2. **Schema & Migrations**: Prefer additive expand-and-contract migrations, use `CREATE INDEX CONCURRENTLY` on large tables, and set sensible `NOT NULL` / `CHECK` / FK constraints.
3. **Performance**: Index foreign keys and filter/sort columns; eliminate N+1 queries with joins or batched `ANY($1)` lookups; paginate with keyset/cursor instead of large `OFFSET`.
4. **Transactions**: Keep transactions short (never hold open across external HTTP calls) and handle serialization/lock timeouts explicitly.
