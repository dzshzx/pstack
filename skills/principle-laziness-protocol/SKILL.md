---
name: principle-laziness-protocol
description: "工程原则：优先删代码与做最小改动，收敛重复判断，不叠多余抽象层"
disable-model-invocation: true
---

# Laziness Protocol

- **Consolidate decisions.** Do not repeat the same choice in several places. Put it behind one source of truth and pass the result as a simple flag.
- **Minimize the diff.** Make the smallest change that solves the problem. Fewer lines beat "elegant" boilerplate.
