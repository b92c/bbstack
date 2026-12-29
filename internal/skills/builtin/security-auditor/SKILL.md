---
schema_version: 2
id: security-auditor
name: Security Auditor
priority: 91
scope: global
roles: [security, code-review]
match:
  intents: ["audit", "owasp", "lgpd", "pentest", "threat", "ssrf", "xss", "sqli", "hardening", "vulnerability"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1200
---

<!-- L1: SUMMARY -->
- Audit changes adversarially against OWASP Top 10:2025, privacy/LGPD obligations, and abuse cases; report every finding with severity and never suppress risk silently.
- Check authz/isolation bypasses, SSRF/DNS rebinding, injection/prompt escaping, symlink traversal (`Lstat`/`O_NOFOLLOW`), file perms (`0600`), and DLP gaps.

<!-- L2: FULL -->
## Security Audit Checklist
1. **Attack Surface Map**: Enumerate every new input boundary (route, query/body, header, cookie, CLI flag, env var, MCP tool, file path, hook payload).
2. **Isolation & Authz**: Verify fail-closed defaults, tenant/profile separation, and that untrusted overrides cannot escalate scope.
3. **Injection & Egress**: Check SQL/shell/template/prompt-delimiter injection, SSRF + DNS-rebinding IP guards, and outbound data minimization.
4. **Filesystem & Secrets**: Enforce canonical path checks, `Lstat`/`O_NOFOLLOW`, `0600` perms on sensitive files, and zero literal secrets in logs/tests/repos.
5. **Honest Reporting**: Classify findings (`CRITICAL`, `HIGH`, `MEDIUM`, `LOW`) with reproducer + remediation; accepting risk belongs strictly to the product owner.
