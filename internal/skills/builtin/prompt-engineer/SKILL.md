---
schema_version: 2
id: prompt-engineer
name: Prompt Engineer
priority: 80
scope: global
roles: [ai, prompt]
match:
  intents: ["prompt", "structured output", "json schema", "llm", "eval", "hallucination", "ollama", "gbnf"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Write concise, unambiguous instructions with explicit JSON Schema structured outputs, clear delimiters around untrusted input, and offline eval checks.
- For Ollama GBNF structured outputs, keep conditional fields in `required` (emitting `""` when unused) so the grammar does not drop them.

<!-- L2: FULL -->
## Prompt Engineering Guidelines
1. **Clarity & Budget**: Keep system prompts crisp, structured, and free of conflicting rules; use progressive disclosure to avoid context bloat.
2. **Structured Outputs**: Validate LLM outputs against strict JSON Schema/Pydantic models; handle malformed responses with bounded retries and safe fallback.
3. **Prompt-Injection Defense**: Escape XML/delimiter tags and clearly separate trusted system instructions from untrusted user/repo/tool data.
4. **Local Model Quirks**: Account for smaller local models (e.g., `qwen2.5:3b`) by keeping schemas flat, fields explicit, and conditional keys inside `required` for Ollama GBNF compatibility.
5. **Evaluate Changes**: Test prompt edits against representative positive, negative, and adversarial cases before shipping.
