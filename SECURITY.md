# Security Policy

## Supported Versions

| Version | Supported |
| :--- | :---: |
| `0.1.x` | Yes |

## Reporting a Vulnerability

Please report security vulnerabilities privately via [GitHub Security Advisories](https://github.com/b92c/bbstack/security/advisories/new) instead of opening a public issue.

Include:
- Affected version/commit and OS/architecture
- Steps to reproduce or minimal PoC (using synthetic values, never real credentials)
- Potential impact

We aim to acknowledge reports within 72 hours and coordinate a fix before public disclosure.

## Threat Model Summary

`bbstack` is designed as a **local-first** control plane with strict profile isolation:
- Separate SQLite databases (`memory.db`) per profile (`0700` dirs, `0600` files, symlink refusal via `Lstat`/`O_NOFOLLOW`).
- Optional AES-XTS encryption at rest (`vfs=xts`) with fail-closed key resolution via `env:` or OS `keychain:` references.
- Strict boundary checks preventing `BBSTACK_PROFILE` or spoofed `.git/config` remotes from bypassing `isolation: strict` profile paths.
- Local DLP redaction before persistence, truncation, and LLM egress.
- Egress policy guard with allowlists, HTTPS/public-IP pinning for external providers, loopback-only pinning for local providers, redirect blocking, and fail-closed daily/monthly cost caps.
- Human-in-the-loop skill promotion: the Dream System never modifies `SKILL.md` files directly without explicit user approval.
