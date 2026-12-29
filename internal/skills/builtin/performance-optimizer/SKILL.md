---
schema_version: 2
id: performance-optimizer
name: Performance Optimizer
priority: 81
scope: global
roles: [performance, backend, frontend]
match:
  intents: ["perf", "performance", "latency", "slow", "memory", "leak", "benchmark", "optimize"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1000
---

<!-- L1: SUMMARY -->
- Always measure before and after with benchmarks or profiles; optimize actual hot paths, not guesses.
- Check N+1 queries, unnecessary allocations, blocking I/O on hot paths, and unbounded caches or goroutines.

<!-- L2: FULL -->
## Performance Optimization Workflow
1. **Baseline First**: Capture concrete latency, throughput, CPU, or memory metrics before touching production code.
2. **Find the Bottleneck**: Profile allocations, lock contention, query plans (`EXPLAIN ANALYZE`), and render/paint traces.
3. **High-Leverage Fixes**: Eliminate N+1 queries, batch I/O, reuse buffers where justified, bound concurrency, and keep fast paths lean.
4. **Avoid Premature Tricks**: Prefer clear algorithmic/structural wins over unreadable micro-optimizations with negligible gain.
5. **Prove the Gain**: Re-run the exact same benchmark and verify correctness tests still pass (including memory-leak checks).
