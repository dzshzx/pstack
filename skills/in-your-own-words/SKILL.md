---
name: in-your-own-words
description: "动手前先用代理自己的话复述你的目标与要解决的问题，并经 decision-2 校验保真度与真歧义"
disable-model-invocation: true
---

## 1. Frame (read-only)

Read only enough context to unpack references in the user's message (prior turns, attached files, or named files, commits, and PR descriptions). Do not edit files or start the task.

Draft a concise restatement in your own words and the user's language:

- **Goal**: concrete outcome and action mode (code change, read-only investigation, review, or prompt/plan).
- **Problem**: observed symptom, gap, or friction to solve—no unverified root-cause guesses or unrequested architecture choices.
- **Boundaries**: explicit constraints, exclusions ("do not do X"), and done checks when stated.

## 2. Audit with `decision-2`

Run `agent-hooks decide-run` with `<rubric>` set to [`references/rubric.json`](references/rubric.json) next to this file:

```bash
agent-hooks decide-run --caller in-your-own-words --rubric <rubric> --stdin <<'EOF'
<restate_audit>
<user_message>
<verbatim user prompt>
</user_message>
<context_facts>
<established facts from prior turns, referenced files, or commit/PR history; empty if none>
</context_facts>
<draft_restatement>
<your draft restatement>
</draft_restatement>
</restate_audit>
EOF
```

For user-attached images or documents, replace `--stdin` with `--jsonl` and pass one line: `{"id":"restate","input":"<restate_audit>...</restate_audit>","files":["/abs/path/to/file"]}`.

If `agent-hooks` is absent from `PATH` or fails with an infrastructure error, note `Skipped: decision-2 check (<reason>).` and proceed with your draft.

## 3. Gate and deliver

- **Revise**: If `primary_defect.choice != "none"`, `fidelity.score < 2.0`, or any of `goal_drift`, `dropped_constraint`, `unasked_prescription`, `parrot_without_synthesis`, `primary_defect_ood` has `noul >= 0.50`, fix the flagged defect against `<user_message>` and `<context_facts>` and rerun `decide-run` at most once (max 2 calls).
- **Ambiguity**: If `genuine_ambiguity.noul >= 0.50` and a read-only codebase check cannot settle the fork, append 1–2 concrete questions naming the competing interpretations.
- **Direct `/in-your-own-words`**: Output the checked restatement (plus fork questions only when `genuine_ambiguity` fired), omit raw `decide-run` JSON, and stop until the user confirms.
- **Called by another skill** (such as [`interrogate`](../interrogate/SKILL.md)): Hand back the checked restatement and continue the caller skill; ask the user only when an unresolved `genuine_ambiguity` fork blocks it.
