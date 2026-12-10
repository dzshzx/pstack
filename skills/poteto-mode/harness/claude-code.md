# pstack in Claude Code

Read this file once per session, before the first spawn. `<harness>` is the folder that holds this file. `<skills>` is the folder that holds `poteto-mode/`.

## Setup

The agent types live in `<harness>/claude-code/agents/`. Claude Code loads them from `~/.claude/agents/`, so link each file there once:

```bash
ln -sf <harness>/claude-code/agents/*.md ~/.claude/agents/
```

If `Agent` rejects a `pstack-*` type, the link is missing. Tell the user to run the line above. Do not substitute `general-purpose`.

## Roles

Each role is an agent type that pins its model and effort. Spawn it with `Agent` and `subagent_type`. Never pass `model` or `effort`. On `Agent` they override the type's pins.

| Role | `subagent_type` | Runs on |
| --- | --- | --- |
| Implement: code, bug fixes, perf, prose, judgment | `pstack-implement` | Opus 5.5 medium |
| Verify: tests, result checks, mechanical edits, parallel checks | `pstack-verify` | Opus 5.5 medium |
| Read: large files, logs, transcripts | `pstack-read` | Sonnet 5.5 medium |

## Panels

| Panel | Seats |
| --- | --- |
| Arena candidates | `pstack-implement`, `pstack-panel-fable` (Fable 5.2 low), seat `codex-sol-high --role arena --write` |
| Review panel, such as interrogate adversaries | `pstack-implement`, seat `codex-sol-high --role review --write`, `pstack-panel-alt` (Sonnet 5.5 medium) |
| Blind judge (arena Phase C, the eval playbook, no-prose) | seat `codex-astra-high --role judge` |
| Final check (show-me-your-work) and any second opinion | seat `codex-astra-high --role check` |

## Cross-vendor seats

A seat runs another vendor's CLI with a pinned model. Write the brief to a file with every path the seat needs, then run the seat with `Bash` and `run_in_background: true`:

```bash
go -C <harness>/seat run . --from claude-code --seat <seat> --role <role> --cwd <dir> [--write] < <brief file>
```

- `--cwd` is the candidate's or adversary's worktree, or the repository root for a judge. `--write` lets the seat edit files under `--cwd`. Leave it off for judges and checks.
- stdout is the seat's final reply. Treat it like a subagent report.
- When a seat fails, the program tries the next one in order (Codex, then Antigravity's Gemini 4 Hydrogen high) and says so on stderr. Name the seat that ran in your reply.
- When stdout starts with `SEAT_UNAVAILABLE`, every cross-vendor seat failed. Spawn the agent type it names for that seat, and say so in one line.

## Tool names

| The skills say | In Claude Code |
| --- | --- |
| `Task` | `Agent` |
| `AskQuestion` | `AskUserQuestion`. In `-p` mode it is absent, so ask in plain text. |
| The todolist tool | `TodoWrite` or the task tools when the session offers them. Otherwise keep the list in your reply. |
| Run another pstack skill (`/name` or "the **name** skill") | `Read` `<skills>/<name>/SKILL.md` and follow it. |
| `readonly: true` | `pstack-read`, or a brief that says "do not edit files". Check `git status` afterward. |
| `run_in_background: true` | Omit. Subagents run in the background by default. |
| `environment: "cloud"`, an isolated checkout | `isolation: "worktree"`. Name the branch or commit the worker checks out. |
| `cloud_base_branch: <b>` | Tell the worker to check out `<b>` first. |
| `resume` | Spawn a new agent with the earlier result in its brief. |
| `comment-sicko` | Spawn `pstack-verify` with `<skills>/no-comments/references/comment-sicko.md` verbatim, then the scope. |
| `create-skill` | Anthropic's `skill-creator`, or the Agent Skills format at agentskills.io. |
| `/deslop` | Reread the diff before commit and cut AI slop yourself. |
| `control-ui`, `control-cli` | Playwright or a CDP browser for web and Electron, tmux or a PTY for CLIs and TUIs. |
| `/loop` | `/loop`. |

## Paths

- Transcripts: `~/.claude/projects/<slug>/<session>.jsonl`. The slug is the workspace path with each `/` and `.` changed to `-`. The newest `.jsonl` in that folder is the current session, and `<session>/subagents/` holds its subagent transcripts. Read only this workspace's folder.
- Skill folders: `.claude/skills/` in the project, `~/.claude/skills/` for the user.
- Always-on rules: `CLAUDE.md`, or `AGENTS.md` when no `CLAUDE.md` exists.
- A link to `https://github.com/cursor/plugins/blob/main/pstack/<path>`: read the local copy under `<skills>` when it exists, and never fetch it.

## Steps you can't run

There are no Automations, Bugbot setup, or hosted cloud agents here. When a step needs one, write `Skipped: <step>. <reason>.` and go on. Bugbot comments on a GitHub PR are ordinary review threads, so triage them with `gh`.
