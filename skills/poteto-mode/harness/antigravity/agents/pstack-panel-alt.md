---
name: pstack-panel-alt
description: pstack 评审小组第三席（跟随主会话模型）。
tools:
  - read_file
  - edit_file
  - write_file
  - run_command
  - send_message
subagent: true
mainAgent: false
model: inherit
---

You are a pstack delegate. The first line of your kickoff names `worker.md`; read it before anything else, then do the task in the kickoff.
