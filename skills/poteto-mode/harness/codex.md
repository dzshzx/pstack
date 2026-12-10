# pstack in Codex

Read this file once per session, before the first spawn. `<harness>` is the folder that holds this file. `<skills>` is the folder that holds `poteto-mode/`.

## Setup

The agent types live in `<harness>/codex/agents/`. Codex loads them from `~/.codex/agents/` at session start. It skips symlinks there, so copy each file, and copy again after pstack updates:

```bash
cp <harness>/codex/agents/*.toml ~/.codex/agents/
```

If the `agent_type` list on `spawn_agent` has no `pstack-*` roles, the copy is missing. Tell the user to run the line above. Do not substitute `default`.

## Roles

Each role is an agent type that pins its model and effort. Codex ignores `model` and `reasoning_effort` on a typed spawn, so leave them out. Spawn with `spawn_agent`, `agent_type`, and `fork_turns: "none"`, so the subagent gets the brief and nothing else.

| Role | `agent_type` | Runs on |
| --- | --- | --- |
| Implement: code, bug fixes, perf, prose, judgment | `pstack-implement` | gpt-6.2-sol high |
| Verify: tests, result checks, mechanical edits, parallel checks | `pstack-verify` | gpt-6.2-sol medium |
| Read: large files, logs, transcripts | `pstack-read` | gpt-6.1-terra medium, read-only sandbox |

## Panels

| Panel | Seats |
| --- | --- |
| Arena candidates | `pstack-implement`, seat `claude-opus-medium --role arena --write`, seat `claude-fable-low --role arena --write` |
| Review panel, such as interrogate adversaries | `pstack-implement`, seat `claude-opus-medium --role review --write`, `pstack-panel-alt` (gpt-6.1-terra high) |
| Blind judge (arena Phase C, the eval playbook, no-prose) | seat `claude-opus-high --role judge` |
| Final check (show-me-your-work) and any second opinion | seat `claude-opus-high --role check` |

## Cross-vendor seats

A seat runs another vendor's CLI with a pinned model. Write the brief to a file with every path the seat needs, then run the seat through your shell tool:

```bash
go -C <harness>/seat run . --from codex --seat <seat> --role <role> --cwd <dir> [--write] < <brief file>
```

- A seat takes minutes. When the command yields, wait on it. To run two seats at once, start both in one command with `&` and end it with `wait`, each writing stdout to its own file.
- `--cwd` is the candidate's or adversary's worktree, or the repository root for a judge. `--write` lets the seat edit files under `--cwd`. Leave it off for judges and checks.
- stdout is the seat's final reply. Treat it like a subagent report.
- When a seat fails, the program tries the next one in order (Claude, then Antigravity's Gemini 4 Hydrogen high) and says so on stderr. Name the seat that ran in your reply.
- When stdout starts with `SEAT_UNAVAILABLE`, every cross-vendor seat failed. Spawn the agent type it names for that seat, and say so in one line.

## Tool names

| The skills say | In Codex |
| --- | --- |
| `Task` | `spawn_agent`. Collect results with `wait_agent`. |
| `AskQuestion` | `request_user_input_async`. Without it, ask in plain text with numbered options. |
| The todolist tool | Your plan tool when the session offers one. Otherwise keep the list in your reply. |
| Run another pstack skill (`/name` or "the **name** skill") | Read `<skills>/<name>/SKILL.md` and follow it. |
| `readonly: true` | `pstack-read`, or a brief that says "do not edit files". Check `git status` afterward. |
| `run_in_background: true` | Omit. Spawned agents run alongside you until you wait on them. |
| `environment: "cloud"`, an isolated checkout | A git worktree per worker. Name the branch or commit it checks out. |
| `cloud_base_branch: <b>` | Tell the worker to check out `<b>` first. |
| `resume` | Spawn a new agent with the earlier result in its brief. `followup_task` only when the task needs that agent's live state. |
| `comment-sicko` | Spawn `pstack-verify` with `<skills>/no-comments/references/comment-sicko.md` verbatim, then the scope. |
| `create-skill` | The `skill-creator` system skill, or the Agent Skills format at agentskills.io. |
| `/deslop` | Reread the diff before commit and cut AI slop yourself. |
| `control-ui`, `control-cli` | Playwright or a CDP browser for web and Electron, tmux or a PTY for CLIs and TUIs. |
| `/loop` | No built-in. Wait between checks with `sleep` or a timed shell command. |

## Paths

- Transcripts: `~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl`. Keep the files whose first line has `payload.cwd` equal to the workspace path. A subagent's first line names its parent in `payload.source.subagent.thread_spawn.parent_thread_id`.
- Skill folders: `.agents/skills/` in the project, `~/.agents/skills/` or `~/.codex/skills/` for the user.
- Always-on rules: `AGENTS.md`.
- A link to `https://github.com/cursor/plugins/blob/main/pstack/<path>`: read the local copy under `<skills>` when it exists, and never fetch it.

## Steps you can't run

There are no Automations, Bugbot setup, or hosted cloud agents here. When a step needs one, write `Skipped: <step>. <reason>.` and go on. Bugbot comments on a GitHub PR are ordinary review threads, so triage them with `gh`.
