---
name: principle-migrate-callers-then-delete-legacy-apis
description: "工程原则：内部新接口上线时同一波迁完所有调用方并删掉旧接口，不留兼容层"
disable-model-invocation: true
---

# Migrate Callers Then Delete Legacy APIs

- Update tests to assert the new contract, and delete tests that only protect pre-refactor implementation details

**When this applies:**
- No external users depend on backward compatibility
- The project can absorb coordinated breaking changes
- The new API is part of a simplification or refactor initiative
