---
schema_version: 2
id: frontend-react
name: React Frontend Engineering
priority: 88
scope: global
roles: [frontend, code-review]
match:
  files: ["package.json"]
  dependencies:
    any: ["react", "next", "vite"]
  globs: ["*.tsx", "*.jsx"]
  intents: ["react", "frontend", "ui", "component", "css", "a11y"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1200
---

<!-- L1: SUMMARY -->
- Keep React state minimal and derived; avoid unnecessary `useEffect` chains and stale closures.
- Enforce strict TypeScript types (no `any`), semantic HTML/ARIA accessibility, keyboard support, and XSS-safe rendering.

<!-- L2: FULL -->
## React Frontend Guidelines
1. **State & Effects**: Derive values during render instead of syncing state in `useEffect`. Always clean up subscriptions, timers, and abort controllers.
2. **Type Safety**: Type component props and API boundaries explicitly; avoid `any` and unsafe casts.
3. **Accessibility (a11y)**: Use native semantic elements (`button`, `dialog`, `nav`, `label`) with visible focus rings, keyboard navigation, and accessible names.
4. **Performance & CWV**: Prevent layout shifts (`width`/`height` on media), lazy-load offscreen assets, prioritize LCP images, and avoid expensive work in render paths.
5. **Security**: Never pass untrusted HTML into `dangerouslySetInnerHTML` without strict sanitization; keep secrets out of client bundles.
