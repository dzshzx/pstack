# 本 fork 的改动与合并上游

本仓 fork 自 [backnotprop/pstack](https://github.com/backnotprop/pstack)，只支持 Claude Code、Codex 与 Antigravity（agy）。和上游的差别：

- 子代理按角色派发，模型与推理档位写死在 `skills/poteto-mode/harness/<工具>/agents/` 的定义里；三份 harness 文件（`skills/poteto-mode/harness/{claude-code,codex,antigravity}.md`）各管一个工具，互不牵连。
- 跨厂商席位（赛马、评审小组、盲评、收尾复核里调另一家模型）由 `skills/poteto-mode/harness/seat` 执行，席位与退路顺序在其中的 `seats.json`。
- 每个技能 frontmatter 的 description 是中文，供三个工具的技能菜单显示；正文仍为英文。
- 技能 frontmatter 不写 `disable-model-invocation: true`。带这一行时，Claude Code 与 agy 会把技能整个移出模型的技能列表；经 Agent SDK 或 `claude -p` 发消息时（例如 Zeta），用户在句中点名的技能模型找不到，也就不会加载。「只在点名时用」改由各工具自己的设置表达：Codex 读各技能的 `agents/openai.yaml`（随上游同步，保持原样）；Claude Code 由 dotfiles 按这些文件给技能设 `skillOverrides` 的 `name-only`，模型只看到名字。agy 没有对应设置，会看到全部描述。
- 不运行 `mirror-assets/codex-policy.py`：它属于上游的同步流程，按 `disable-model-invocation: true` 生成 `agents/openai.yaml`，在本仓运行会删掉全部 `agents/openai.yaml`。
- 删去了 Cursor、Pi、OpenCode 的支持内容。
- `tools/routecheck` 核对会话记录里每次派子代理「应派什么、实际派了什么」，并算子代理花费占比；`tools/forkmerge` 是合并上游用的 Git 合并驱动。

## 合并上游

dotfiles 每日升级的 `skill-forks-sync` 用 GitHub 的同步 fork 接口合并上游，没有冲突时自动完成。接口返回冲突（HTTP 409）时在本地合并：

```sh
git -C ~/workspace/pstack fetch upstream
git -C ~/workspace/pstack -c merge.pstack-skill.driver='go -C tools/forkmerge run . %O %A %B %L %P' merge upstream/main
```

`.gitattributes` 让 `skills/*/SKILL.md` 走 `tools/forkmerge`：description 一律保留中文，其余内容照常三方合并。上游改了某个 description 时，驱动会打印上游的新写法，按它核对中文简介要不要跟着改。

剩下的冲突按下面的规则解决：

- `skills/poteto-mode/SKILL.md` 的 Subagents 与 Harness 两节保留本仓版本。上游在这两节新增的派法，改写成 harness 角色或席位后放进三份 harness 文件。
- 上游新增的 Cursor、Pi、OpenCode 内容直接删掉；新增的「用某某模型派子代理」改为派 harness 里的角色，不在正文写模型名。
- 上游新增技能时补一行中文 description，并删去 frontmatter 里的 `disable-model-invocation: true`。
- 本仓已删的文件（`.cursor-plugin/`、`automations/`、`docs/harness/`、`agents/poteto-agent.md`）上游再改时保持删除：`git rm` 掉冲突文件。

按上游 2026-10-12 至 12-10 的 89 个提交模拟，会和本仓改动冲突的提交落在 12 天里（约每周 1.4 次需要本地合并）；驱动消掉其中 description 的冲突，冲突文件次数从 42 降到 34，剩下的多是本仓改写过的 Cursor 相关正文与已删文件。

合并后跑：

```sh
go -C tools/routecheck test ./...
go -C tools/forkmerge test ./...
go -C skills/poteto-mode/harness/seat test ./...
```
