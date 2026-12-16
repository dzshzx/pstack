---
name: principle-guard-the-context-window
description: "工程原则：大输出、长文件与批量扫描委派给子代理，主会话只保留结论摘要"
disable-model-invocation: true
---

# Guard the Context Window

**Why:** Context overflow degrades reasoning quality, creates compression artifacts, and halts progress.

**Pattern:**
- **Size phases and cap scope.** Limit files per phase, set turn budgets, account for mechanism costs.
