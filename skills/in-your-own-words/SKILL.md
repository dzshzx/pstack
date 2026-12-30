---
name: in-your-own-words
description: "动手前先用代理自己的话复述你的目标与要解决的问题，并经 decision-2 校验保真度与真歧义"
disable-model-invocation: true
---

## 1. Frame (read-only)

Read only enough context to unpack references in the user's message (prior turns, attached files, or named files, commits, and PR descriptions). Never edit files, run mutating commands, or start the task.

Draft the complete user-facing reply (`<draft_restatement>`) in your own words and the user's language:

- **Goal**: concrete outcome and action mode (code change, read-only investigation, review, or prompt/plan).
- **Problem**: observed symptom, gap, or friction to solve—no unverified root-cause guesses or unrequested architecture/budget mandates.
- **Boundaries**: explicit constraints, exclusions ("do not do X"), and done checks when stated.
- **Open forks (only when needed)**: if an unresolved fork remains—incompatible goals/targets, an unspecified destructive/privacy/paid boundary, or a user-owned product/UX/scope trade-off that reading the codebase cannot settle—include concise single-axis fork questions directly inside `<draft_restatement>` so `decision-2` audits them too.

## 2. Audit with `decision-2`

Put every established fact your draft relies on (from prior turns, read-only codebase checks in Step 1, or commit/PR history) into `<context_facts>` so grounded facts are not mistaken for fabrications. Run `agent-hooks decide-run` with `<rubric>` set to [`references/rubric.json`](references/rubric.json) next to this file:

```bash
agent-hooks decide-run --caller in-your-own-words --rubric <rubric> --stdin <<'EOF'
<restate_audit>
<user_message>
<verbatim user prompt>
</user_message>
<context_facts>
<all established facts from prior turns, read-only codebase inspection, or commit/PR history; empty if none>
</context_facts>
<draft_restatement>
<your complete draft restatement including any fork questions>
</draft_restatement>
</restate_audit>
EOF
```

For user-attached images or documents, replace `--stdin` with `--jsonl` and pass one line: `{"id":"restate","input":"<restate_audit>...</restate_audit>","files":["/abs/path/to/file"]}`. When auditing many items in batch, pack multiple `<item id="...">` envelopes and `<ID>__<question>` keys into one single `decide-run` request at `--concurrency 1` or `2` instead of high-concurrency per-item calls.

If `agent-hooks` is absent from `PATH` or fails with an infrastructure error, note `Skipped: decision-2 check (<reason>).` and proceed with your draft.

## 3. Gate and deliver

- **Revise** (at most once, max 2 `decide-run` calls): fix the flagged issue against `<user_message>` and `<context_facts>` and rerun `decide-run` if:
  - `primary_defect.choice != "none"` with `primary_defect.confidence >= 0.50`,
  - `fidelity.score < 1.9`,
  - any of `premature_or_goal_drift`, `dropped_constraint`, `unasked_prescription`, `parrot_without_synthesis`, `noisy_questions`, `primary_defect_ood` has `noul >= 0.50`, or
  - `genuine_ambiguity.noul >= 0.35` while `<draft_restatement>` omitted fork questions for an unresolved user-owned fork.
- **Direct `/in-your-own-words`**: Output the checked `<draft_restatement>`, omit raw `decide-run` JSON, and stop until the user confirms.
- **Called by another skill** (such as [`interrogate`](../interrogate/SKILL.md)): Hand back the checked restatement and continue the caller skill; ask the user only when an unresolved `genuine_ambiguity >= 0.35` fork blocks it.
