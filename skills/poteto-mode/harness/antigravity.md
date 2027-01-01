# pstack in Antigravity

This covers Antigravity CLI (`agy`), Antigravity App, and Antigravity IDE. Read this file once per session, before the first spawn. `<harness>` is the folder that holds this file. `<skills>` is the folder that holds `poteto-mode/`.

## Setup

The agent types live in `<harness>/antigravity/agents/`. Antigravity loads them from `~/.gemini/config/agents/`, so link each file there once:

```bash
ln -sf <harness>/antigravity/agents/*.md ~/.gemini/config/agents/
```

These files inherit your rules, skills, MCP servers, and hooks. To trim a delegate's context with `inheritCustomizations: false` and `excludeDefaultComponents: true`, install a copy with those keys and list your own `hooks:` in it, since such a delegate no longer runs the main session's hooks. Keep `model` (or its intentional omission on `pstack-panel-alt`) and `tools` as they are here.

If `invoke_subagent` cannot find a `pstack-*` type, the link is missing. Tell the user to run the line above. Do not substitute `self`.

## Roles

`pstack-implement`, `pstack-verify`, and `pstack-read` fix their `model` tier in frontmatter; Antigravity ignores `Model` when frontmatter sets `model`, so leave `Model` out for them. Because Antigravity frontmatter only accepts `flash_lite`, `flash`, `pro`, or `inherit`, `pstack-panel-alt` omits `model` in frontmatter—always pass `Model: "Gemini Neon (XHigh)"` when spawning `pstack-panel-alt`. Spawn with `invoke_subagent`, `TypeName`, `Role`, and `Prompt` (plus `Model: "Gemini Neon (XHigh)"` on `pstack-panel-alt`).

| Role | `TypeName` | Tier / `Model` | Runs on |
| --- | --- | --- | --- |
| Implement: code, bug fixes, perf, prose, judgment | `pstack-implement` | `pro` | Gemini Helium xhigh |
| Verify: tests, result checks, mechanical edits, parallel checks | `pstack-verify` | `pro` | Gemini Helium xhigh |
| Read: large files, logs, transcripts | `pstack-read` | `flash` | Gemini 4 Hydrogen high |
| Panel alt: third seat | `pstack-panel-alt` | `Model: "Gemini Neon (XHigh)"` | Gemini 4 Neon xhigh |

When delegating source research (single-repo or cross-repo) to `pstack-read` (`flash`), require verbatim `file:line` quotes and verify critical paths in the main thread before citing them in a report or putting them into a plan.

## Panels

| Panel | Seats |
| --- | --- |
| Arena candidates | `pstack-implement`, seat `codex-sol-high --role arena --write`, seat `claude-fable-low --role arena --write` |
| Review panel, such as interrogate adversaries | `pstack-implement`, seat `codex-sol-high --role review --write`, `pstack-panel-alt` (`Model: "Gemini Neon (XHigh)"`) |
| Blind judge (arena Phase C, the eval playbook, no-prose) | seat `codex-astra-high --role judge` |
| Final check (show-me-your-work) and any second opinion | seat `codex-astra-high --role check` |

## Cross-vendor seats

A seat runs another vendor's CLI with a pinned model. Write the brief to a file with every path the seat needs, then run the seat with `run_command` in the background:

```bash
go -C <harness>/seat run . --from antigravity --seat <seat> --role <role> --cwd <dir> [--write] < <brief file>
```

- `--cwd` is the candidate's or adversary's worktree, or the repository root for a judge. `--write` lets the seat edit files under `--cwd`. Leave it off for judges and checks.
- stdout is the seat's final reply. Treat it like a subagent report.
- When a seat fails, the program tries the next one in order (Codex then Claude, or Claude then Codex) and says so on stderr. Name the seat that ran in your reply.
- When stdout starts with `SEAT_UNAVAILABLE`, every cross-vendor seat failed. Spawn the agent type it names for that seat, and say so in one line.

## Tool names

| The skills say | In Antigravity |
| --- | --- |
| `Task` | `invoke_subagent`. Use `send_message` to message an active or idle subagent and `manage_subagents` to list or kill subagents. |
| `AskQuestion` | `ask_question`. In headless `agy -p` mode it is absent, so ask in plain text or follow the autonomous-run rules. |
| The todolist tool | `update_steps` for 3 to 12 imperative steps. Otherwise keep the list in your reply. |
| Run another pstack skill (`/name` or "the **name** skill") | `read_file` on `<skills>/<name>/SKILL.md` and follow it. Antigravity has a built-in `/swarm`, so the pstack skill is `pstack-swarm`. |
| `readonly: true` | `pstack-read`, or a brief that says "do not edit files". Check `git status` afterward. |
| `run_in_background: true` | Omit. `invoke_subagent` always runs in the background and notifies you when it finishes. Do not poll. |
| `environment: "cloud"`, an isolated checkout | `Workspace: "branch"` or `"share"`. Name the branch or commit the worker checks out. |
| `cloud_base_branch: <b>` | Set `Workspace` and tell the worker to check out `<b>` first. |
| `resume` | Message the subagent's `conversationId` with `send_message` only when the task needs its live state. |
| `comment-sicko` | Spawn `pstack-verify` with `<skills>/no-comments/references/comment-sicko.md` verbatim, then the scope. |
| `create-skill` | The built-in `agy-customizations` skill, or the Agent Skills format at agentskills.io. |
| `/deslop` | Reread the diff before commit and cut AI slop yourself. |
| `control-ui`, `control-cli` | The built-in `browser` subagent for web UI, `run_command` with tmux or a PTY for CLIs and TUIs. |
| `/loop` | `schedule` with `DurationSeconds` for a one-shot timer or `CronExpression` for a recurring one. |
| `Grep`, `Glob` | The built-in search tools, or `run_command` with `rg`. |

## Paths

- Transcripts: `<appDataDir>/brain/<conversation-id>/.system_generated/logs/transcript_full.jsonl`, or `transcript.jsonl` for the compact form. `<appDataDir>` is `~/.gemini/antigravity-cli` for the CLI and `~/.gemini/antigravity` for the App and IDE. `agy conversations list` lists saved conversations. Read only the active workspace's sessions.
- Skill folders: `.agents/skills/` in the workspace, `~/.gemini/config/skills/` or `~/.agents/skills/` for the user.
- Always-on rules: `AGENTS.md` or `GEMINI.md`, or rule files in `.agents/rules/` and `~/.gemini/config/rules/`.
- A link to `https://github.com/cursor/plugins/blob/main/pstack/<path>`: read the local copy under `<skills>` when it exists, and never fetch it.

## Steps you can't run

There are no Automations, Bugbot setup, or hosted cloud agents here. When a step needs one, write `Skipped: <step>. <reason>.` and go on. Bugbot comments on a GitHub PR are ordinary review threads, so triage them with `gh`.
