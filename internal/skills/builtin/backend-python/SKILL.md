---
schema_version: 2
id: backend-python
name: Python Backend Engineering
priority: 88
scope: global
roles: [backend, code-review]
match:
  files: ["pyproject.toml", "requirements.txt", "Pipfile"]
  globs: ["*.py"]
  intents: ["python", "fastapi", "django", "flask", "pytest", "backend"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1200
---

<!-- L1: SUMMARY -->
- Use explicit type hints, validate untrusted inputs at boundaries (Pydantic/dataclasses), and manage resources with context managers.
- Avoid blocking I/O in `async` paths, never use bare `except:`, and cover failure paths with `pytest`.

<!-- L2: FULL -->
## Python Backend Guidelines
1. **Types & Validation**: Annotate public functions and schemas with strict type hints; validate external payloads with Pydantic or dataclasses at service boundaries.
2. **Async Hygiene**: Never run synchronous blocking calls (heavy CPU, blocking sockets, `time.sleep`) directly inside `async def` handlers; offload to executors when needed.
3. **Errors & Resources**: Catch specific exceptions (never bare `except:`), preserve chains with `raise ... from err`, and always use `with` / `async with` for DB sessions, files, and HTTP clients.
4. **Security**: Use parameterized SQL/ORM queries, avoid `eval`/`exec`/unsafe `pickle`/`yaml.load`, and keep credentials in environment variables.
5. **Testing**: Write focused `pytest` tests with explicit assertions and dynamic fixtures; avoid hitting live external services in unit tests.
