---
schema_version: 2
id: api-design
name: API Design (REST & gRPC)
priority: 83
scope: global
roles: [architecture, backend]
match:
  files: ["openapi.yaml", "openapi.json"]
  globs: ["*.proto"]
  intents: ["rest", "openapi", "grpc", "api design", "pagination", "webhook", "idempotency"]
budget:
  summary_max_tokens: 130
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Design consistent, backwards-compatible contracts with explicit error shapes, cursor pagination, idempotency keys on mutating retries, and strict request validation.
- Document status codes, rate limits, and auth requirements alongside the schema.

<!-- L2: FULL -->
## API Design Guidelines
1. **Contracts**: Keep field naming, timestamps (ISO 8601 UTC), and error payloads (`code`, `message`, optional `details`) uniform across endpoints.
2. **Idempotency & Retries**: Support idempotency keys for non-idempotent writes and webhooks; verify webhook signatures in constant time.
3. **Pagination & Limits**: Enforce default and maximum page sizes; prefer cursor/keyset pagination for growing collections.
4. **Evolution**: Add optional fields rather than breaking existing clients; version breaking changes explicitly.
