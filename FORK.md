# 本 fork 的改动与合并上游

本仓 fork 自 [backnotprop/pstack](https://github.com/backnotprop/pstack)，只支持 Claude Code、Codex 与 Antigravity（agy）。和上游的差别：

- 子代理按角色派发，模型与推理档位写死在 `skills/poteto-mode/harness/<工具>/agents/` 的定义里；三份 harness 文件（`skills/poteto-mode/harness/{claude-code,codex,antigravity}.md`）各管一个工具，互不牵连。
- 跨厂商席位（赛马、评审小组、盲评、收尾复核里调另一家模型）由 `skills/poteto-mode/harness/seat` 执行，席位与退路顺序在其中的 `seats.json`。
- 每个技能 frontmatter 的 description 是中文，供三个工具的技能菜单显示；除新增的中文专用去 AI 腔技能 `skills/unslop-zh/` 外，正文仍为英文。
- 各显式触发技能的 frontmatter 保留 `disable-model-invocation: true`，仅显式点名时触发（经 `claude -p` / Zeta 发消息时须将 `/<skill>` 放在消息开头）；Codex 侧对应的 `agents/openai.yaml` 由 `mirror-assets/codex-policy.py` 同步。
- `skills/in-your-own-words/` 默认开启 `decision-2`（`agent-hooks decide-run` + `references/rubric.json`）复述保真自检与真歧义探测；宿主缺少 `agent-hooks` 时自动跳过并回退纯复述。
- 删去了 Cursor、Pi、OpenCode 的支持内容。
- `tools/routecheck` 核对会话记录里每次派子代理「应派什么、实际派了什么」，并算子代理花费占比；`tools/forkmerge` 是合并上游用的 Git 合并驱动。

## 合并上游

没有冲突时可用 GitHub 的同步 fork 功能合并上游；有冲突时在仓库根目录本地合并：

```sh
git fetch upstream
git -c merge.pstack-skill.driver='go -C tools/forkmerge run . %O %A %B %L %P' merge upstream/main
```

`.gitattributes` 让 `skills/*/SKILL.md` 走 `tools/forkmerge`：description 一律保留中文，其余内容照常三方合并。上游改了某个 description 时，驱动会打印上游的新写法，按它核对中文简介要不要跟着改。

剩下的冲突按下面的规则解决：

- `skills/poteto-mode/SKILL.md` 的 Subagents 与 Harness 两节保留本仓版本。上游在这两节新增的派法，改写成 harness 角色或席位后放进三份 harness 文件。
- 上游新增的 Cursor、Pi、OpenCode 内容直接删掉；新增的「用某某模型派子代理」改为派 harness 里的角色，不在正文写模型名。
- 上游新增技能时补一行中文 description，并运行 `python3 mirror-assets/codex-policy.py` 同步 `agents/openai.yaml`。
- 本仓已删的文件（`.cursor-plugin/`、`automations/`、`docs/harness/`、`agents/poteto-agent.md`）上游再改时保持删除：`git rm` 掉冲突文件。

合并后跑：

```sh
go -C tools/routecheck test ./...
go -C tools/forkmerge test ./...
go -C skills/poteto-mode/harness/seat test ./...
python3 mirror-assets/codex-policy.py --check
```
