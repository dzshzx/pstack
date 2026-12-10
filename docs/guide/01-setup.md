# Set up pstack

In this page you install the skills, link the subagent types that pick which models pstack uses, and run your first task. Setup is two commands.

## Install the skills

Run:

```text
npx skills add dzshzx/pstack -g
```

Then link pstack's subagent types into your harness. The Setup section of the [Claude Code](../../skills/poteto-mode/harness/claude-code.md), [Codex](../../skills/poteto-mode/harness/codex.md), or [Antigravity](../../skills/poteto-mode/harness/antigravity.md) harness file has the command. That file covers the other differences in your harness.

## Pick your models

Each subagent type pins its model and effort. Your [harness file](../../skills/poteto-mode/harness/) lists every role (code delegates, judgment, the review panels) with the model it runs on. To change a role, edit its agent type.

## Generate a verification skill

Check whether your project has a way to prove app behavior, either a `verify-*` skill or an existing harness. If it has neither, generate one with [`/create-verification-skill`](../../skills/create-verification-skill/SKILL.md).

It writes `verify-<app>/` in your harness's project skill folder, a project-local skill that teaches agents to drive your app the way a user does. It proves the skill works once before handing it over. [Verify and ship](./06-verify-and-ship.md#create-a-project-verification-skill) covers it in depth.

If you're new to pstack, run it. An agent that can check its own work keeps going until the check passes. An agent that can't hands every result back to you to check by hand. Of everything in this guide, the verification skill pays off the most.

You can also generate a formal verification skill with [`/create-formal-verification-skill`](../../skills/create-formal-verification-skill/SKILL.md), unless the project already has one. Tests check the cases someone thought to write. A formal verification skill checks one key property of your code, such as "a job never runs twice at once", in every case within a stated scope. Run it when your code has concurrency, retries, a state machine, or a parser, where a bug is costly and tests rarely reach the case that breaks. Otherwise skip it, and run it later if that changes. [Verify and ship](./06-verify-and-ship.md#prove-a-property-with-a-formal-verification-skill) covers it.

After you link the agent types, start a new chat. They load at session start.

## Keep the cost in check

pstack spends extra tokens on subagents and review panels. That's the price of the rigor. To spend fewer:

- Edit the agent types to use lower effort or cheaper models. A strong model in the main chat with cheaper, faster models in the code roles is a good split.
- Drop a seat from a panel in your harness file. Each seat runs one subagent.
- Save `/poteto-mode` for work that needs rigor. A small, obvious edit doesn't.

## Run your first task

Pick something real but small, and describe it the way you'd describe it to a colleague:

```text
/poteto-mode add a --json flag to this command. text output stays byte-identical. verify both.
```

Watch the todo list. Its first items are the matched playbook's steps copied in, the Feature playbook for this prompt.

From here you can type normal follow-ups.

Next: [Route work through `/poteto-mode`](./02-poteto-mode.md).
