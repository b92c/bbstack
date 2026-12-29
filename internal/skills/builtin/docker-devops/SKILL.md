---
schema_version: 2
id: docker-devops
name: Docker & CI/CD DevOps
priority: 80
scope: global
roles: [devops, infra]
match:
  files: ["Dockerfile", "docker-compose.yml", "compose.yaml", "docker-compose.yaml"]
  globs: [".github/workflows/*.yml", ".github/workflows/*.yaml", "**/Dockerfile*"]
  intents: ["docker", "ci", "cd", "deploy", "nginx", "container", "compose", "github actions"]
budget:
  summary_max_tokens: 130
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Use multi-stage minimal images, pin base tags/versions, drop root privileges where feasible, and never bake secrets into images or logs.
- Keep CI workflows fast, deterministic, least-privilege, and portable across macOS and Linux runners.

<!-- L2: FULL -->
## Docker & CI/CD Guidelines
1. **Images**: Use slim/alpine/distroless runtime stages, copy only built artifacts, set `.dockerignore`, and run as non-root when supported.
2. **Secrets & Config**: Pass secrets at runtime via env/secret mounts — never `ARG`/`ENV` literals in Dockerfiles or committed compose files.
3. **Reverse Proxy & Headers**: Enable gzip/caching for immutable assets and set `X-Content-Type-Options`, `X-Frame-Options`, and `Referrer-Policy` headers.
4. **CI Hygiene**: Grant minimal `permissions:` in GitHub Actions, pin tool versions, and ensure tests pass on both Linux CI and local macOS.
