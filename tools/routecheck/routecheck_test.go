package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// defsFixture 造一套三工具的子代理定义，Codex 的说明是多行字符串，里面有像键的行。
func defsFixture(t *testing.T) string {
	root := t.TempDir()
	write(t, filepath.Join(root, "claude-code/agents/pstack-verify.md"), "---\nname: pstack-verify\nmodel: opus\neffort: medium\n---\nbody: not a key\n")
	write(t, filepath.Join(root, "codex/agents/pstack-read.toml"), "name = \"pstack-read\"\nmodel = \"gpt-6.1-terra\"\nmodel_reasoning_effort = \"medium\"\ndeveloper_instructions = \"\"\"\nmodel = \"not-this\"\n\"\"\"\n")
	write(t, filepath.Join(root, "antigravity/agents/pstack-verify.md"), "---\nname: pstack-verify\ntools:\n  - read_file\nmodel: pro\n---\n")
	write(t, filepath.Join(root, "antigravity/agents/pstack-read.md"), "---\nname: pstack-read\ntools:\n  - read_file\nmodel: flash\n---\n")
	write(t, filepath.Join(root, "antigravity/agents/pstack-panel-alt.md"), "---\nname: pstack-panel-alt\ntools:\n  - read_file\n---\n")
	write(t, filepath.Join(root, "antigravity/agents/pstack-inherit.md"), "---\nname: pstack-inherit\nmodel: inherit\n---\n")
	write(t, filepath.Join(root, "seat/seats.json"), `{"seats":{"codex-astra-high":{"tool":"codex","model":"gpt-6.2-astra","effort":"high"}}}`)
	return root
}

var win = Window{From: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)}

func TestLoadDefsReadsPinsAndSkipsMultilineBodies(t *testing.T) {
	defs, err := loadDefs(defsFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := defs[Codex]["pstack-read"]; got.Model != "gpt-6.1-terra" || got.Effort != "medium" {
		t.Fatalf("Codex 定义读错：%+v", got)
	}
	if got := defs[Antigravity]["pstack-verify"]; got.Model != "gemini-helium-tiered-xhigh" || got.Effort != "xhigh" {
		t.Fatalf("pro 档应对应 Helium tiered xhigh：%+v", got)
	}
	if got := defs[Antigravity]["pstack-read"]; got.Model != "gemini-4-hydrogen-tiered-high" || got.Effort != "high" {
		t.Fatalf("未启用代理覆写时 flash 档应对应上游默认 Hydrogen tiered high：%+v", got)
	}
	if got := defs[Antigravity]["pstack-panel-alt"]; got.Model != "gemini-4-neon-xhigh" || got.Effort != "xhigh" {
		t.Fatalf("省略 frontmatter model 的 pstack-panel-alt 应锁定 Neon xhigh：%+v", got)
	}
	if !defs[Antigravity]["pstack-inherit"].Inherit {
		t.Fatal("inherit 档应跟随父会话")
	}

	overrides := map[string]string{}
	parseAgyProxyTierStatus([]byte(`{"tier_overrides":{"flash":["gemini-helium-tiered-high","gemini-4-hydrogen-tiered-high"]}}`), overrides)
	applyAgyTierOverrides(defs, overrides)
	if got := defs[Antigravity]["pstack-read"]; got.Model != "gemini-helium-tiered-high" || got.Effort != "high" {
		t.Fatalf("叠加 agy-proxy flash 覆写后应更新为 Helium tiered high：%+v", got)
	}
	if got := defs[Antigravity]["pstack-verify"]; got.Model != "gemini-helium-tiered-xhigh" || got.Effort != "xhigh" {
		t.Fatalf("未覆写的 pro 档不应受影响：%+v", got)
	}

	t.Setenv("AGY_PROXY_TIER_FLASH", "gemini-helium-tiered-high")
	if envOv := resolveAgyTierOverrides(""); envOv["flash"] != "gemini-helium-tiered-high" {
		t.Fatalf("应读取 AGY_PROXY_TIER_FLASH 环境变量：%+v", envOv)
	}
}

func TestLoadDefsFailsWithoutAgentFolders(t *testing.T) {
	if _, err := loadDefs(t.TempDir()); err == nil {
		t.Fatal("缺子代理定义目录时应报错，不能把全部派发当成非 pstack 类型")
	}
}

func byType(ds []Dispatch) map[string]Dispatch {
	m := map[string]Dispatch{}
	for _, d := range ds {
		m[d.Type+"/"+d.Child] = d
	}
	return m
}

func TestClaudeDispatchesJudgeOverridesAndMissingChildren(t *testing.T) {
	defs, _ := loadDefs(defsFixture(t))
	home := t.TempDir()
	proj := filepath.Join(home, "projects", "-ws")
	write(t, filepath.Join(proj, "p1.jsonl"),
		`{"type":"assistant","timestamp":"2026-12-10T00:00:00Z","effort":"high","message":{"model":"claude-opus-5-5","content":[`+
			`{"type":"tool_use","id":"t1","name":"Agent","input":{"subagent_type":"pstack-verify"}},`+
			`{"type":"tool_use","id":"t2","name":"Agent","input":{"subagent_type":"pstack-verify","model":"haiku"}},`+
			`{"type":"tool_use","id":"t3","name":"Agent","input":{"subagent_type":"pstack-verify"}}]}}`+"\n")
	sub := filepath.Join(proj, "p1", "subagents")
	write(t, filepath.Join(sub, "agent-a.meta.json"), `{"agentType":"pstack-verify","toolUseId":"t1"}`)
	write(t, filepath.Join(sub, "agent-a.jsonl"), `{"type":"assistant","timestamp":"2026-12-10T00:01:00Z","effort":"medium","message":{"model":"claude-opus-5-5"}}`+"\n")
	write(t, filepath.Join(sub, "agent-b.meta.json"), `{"agentType":"pstack-verify","toolUseId":"t2"}`)
	write(t, filepath.Join(sub, "agent-b.jsonl"), `{"type":"assistant","timestamp":"2026-12-10T00:02:00Z","effort":"medium","message":{"model":"claude-haiku-5-5"}}`+"\n")

	got := byType(claudeDispatches(home, win, defs))
	if d := got["pstack-verify/a"]; d.Verdict != verdictOK {
		t.Errorf("按定义跑的应符合：%+v", d)
	}
	if d := got["pstack-verify/b"]; d.Verdict != verdictMismatch || d.Override != "model=haiku" {
		t.Errorf("父会话改了模型应判不符并记下参数：%+v", d)
	}
	if d := got["pstack-verify/"]; d.Verdict != verdictMissing {
		t.Errorf("派了却没有子记录应判缺记录：%+v", d)
	}
}

func TestCodexDispatchesCheckEveryTurn(t *testing.T) {
	defs, _ := loadDefs(defsFixture(t))
	home := t.TempDir()
	day := filepath.Join(home, "sessions", "2026", "12", "10")
	write(t, filepath.Join(day, "rollout-p.jsonl"),
		`{"timestamp":"2026-12-10T00:00:00Z","type":"session_meta","payload":{"id":"P","source":"exec"}}`+"\n"+
			`{"type":"turn_context","payload":{"model":"gpt-6.2-sol","effort":"high"}}`+"\n"+
			`{"type":"response_item","payload":{"type":"function_call","name":"spawn_agent","arguments":"{\"task_name\":\"r1\",\"agent_type\":\"pstack-read\",\"model\":\"gpt-6.2-astra\"}"}}`+"\n"+
			`{"type":"response_item","payload":{"type":"function_call","name":"spawn_agent","arguments":"{\"task_name\":\"r2\",\"agent_type\":\"pstack-read\"}"}}`+"\n")
	write(t, filepath.Join(day, "rollout-c.jsonl"),
		`{"timestamp":"2026-12-10T00:01:00Z","type":"session_meta","payload":{"id":"C","source":{"subagent":{"thread_spawn":{"parent_thread_id":"P","agent_path":"/root/r1","agent_role":"pstack-read"}}}}}`+"\n"+
			`{"type":"turn_context","payload":{"model":"gpt-6.1-terra","effort":"medium"}}`+"\n"+
			`{"type":"turn_context","payload":{"model":"gpt-6.1-terra","effort":"medium"}}`+"\n"+
			`{"type":"turn_context","payload":{"model":"gpt-6.2-sol","effort":"high"}}`+"\n")
	got := byType(codexDispatches(codexSessions(home, win), win, defs))
	d := got["pstack-read/C"]
	if d.Verdict != verdictMismatch || d.Model != "gpt-6.1-terra" || d.Mixed == "" {
		t.Errorf("中途换了模型的子线程应判不符并列出多组实跑：%+v", d)
	}
	if d.Override != "model=gpt-6.2-astra" {
		t.Errorf("应记下父会话自带的模型参数：%q", d.Override)
	}
	if m := got["pstack-read/"]; m.Verdict != verdictMissing {
		t.Errorf("r2 没有子线程记录应判缺记录：%+v", m)
	}
}

func TestAgyDispatchesPairByCallIDAndDecodeQuotedArgs(t *testing.T) {
	defs, _ := loadDefs(defsFixture(t))
	home := t.TempDir()
	logs := func(id string) string {
		return filepath.Join(home, "brain", id, ".system_generated", "logs", "transcript_full.jsonl")
	}
	created := func(callID, child string) string {
		return `{"type":"GENERIC","tool_call_id":"` + callID + `","content":"Created the following subagent:\n{\n  \"conversationId\":  \"` + child + `\"\n}"}`
	}
	const (
		parent     = "11111111-1111-4111-8111-111111111111"
		c1         = "22222222-2222-4222-8222-222222222222"
		c2         = "33333333-3333-4333-8333-333333333333"
		c3         = "44444444-4444-4444-8444-444444444444"
		neonParent = "55555555-5555-4555-8555-555555555555"
		c4         = "66666666-6666-4666-8666-666666666666"
		c5         = "77777777-7777-4777-8777-777777777777"
	)
	// 调用回执倒序到达，中间还插了另一个规划步；新格式参数值再编码了一次。
	write(t, logs(parent), strings.Join([]string{
		`{"type":"PLANNER_RESPONSE","created_at":"2026-12-10T00:00:00Z","model":"gemini-4-carbon-medium","tool_calls":[` +
			`{"id":"k1","name":"invoke_subagent","args":{"TypeName":"\"pstack-verify\""}},` +
			`{"id":"k2","name":"invoke_subagent","args":{"TypeName":"pstack-panel-alt","Model":"Gemini Neon (XHigh)"}},` +
			`{"id":"k3","name":"invoke_subagent","args":{"TypeName":"pstack-inherit","Model":"pro"}}]}`,
		`{"type":"PLANNER_RESPONSE","model":"gemini-4-carbon-medium","tool_calls":[]}`,
		created("k3", c3),
		created("k2", c2),
		created("k1", c1),
	}, "\n")+"\n")
	write(t, logs(c1), `{"type":"PLANNER_RESPONSE","created_at":"2026-12-10T00:01:00Z","model":"gemini-helium-tiered-xhigh"}`+"\n")
	write(t, logs(c2), `{"type":"PLANNER_RESPONSE","created_at":"2026-12-10T00:01:00Z","model":"gemini-4-neon-xhigh"}`+"\n")
	write(t, logs(c3), `{"type":"PLANNER_RESPONSE","created_at":"2026-12-10T00:01:00Z","model":"gemini-4-carbon-medium"}`+"\n")

	// 父会话自身跑在 gemini-4-neon-xhigh 时，漏传 Model 或误传 inherit/pro 仍因偶然继承跑出 Neon xhigh，必须判不符。
	write(t, logs(neonParent), strings.Join([]string{
		`{"type":"PLANNER_RESPONSE","created_at":"2026-12-10T00:02:00Z","model":"gemini-4-neon-xhigh","tool_calls":[` +
			`{"id":"n1","name":"invoke_subagent","args":{"TypeName":"pstack-panel-alt"}},` +
			`{"id":"n2","name":"invoke_subagent","args":{"TypeName":"pstack-panel-alt","Model":"inherit"}},` +
			`{"id":"n3","name":"invoke_subagent","args":{"TypeName":"pstack-panel-alt"}}]}`,
		created("n1", c4),
		created("n2", c5),
		`{"type":"GENERIC","tool_call_id":"n3","content":"failed to create subagent"}`,
	}, "\n")+"\n")
	write(t, logs(c4), `{"type":"PLANNER_RESPONSE","created_at":"2026-12-10T00:03:00Z","model":"gemini-4-neon-xhigh"}`+"\n")
	write(t, logs(c5), `{"type":"PLANNER_RESPONSE","created_at":"2026-12-10T00:03:00Z","model":"gemini-4-neon-xhigh"}`+"\n")

	got := byType(agyDispatches(agySessions(home, win), win, defs))
	if d := got["pstack-verify/"+c1]; d.Verdict != verdictOK {
		t.Errorf("pro 档子代理应符合：%+v", d)
	}
	if d := got["pstack-panel-alt/"+c2]; d.Verdict != verdictOK || d.Override != "Model=Gemini Neon (XHigh)" {
		t.Errorf("显式传 Gemini Neon (XHigh) 的 pstack-panel-alt 应符合：%+v", d)
	}
	if d := got["pstack-inherit/"+c3]; d.Verdict != verdictOK || d.Override != "Model=pro" {
		t.Errorf("inherit 档跟随父会话模型应符合，并记下被忽略的 Model：%+v", d)
	}
	if d := got["pstack-panel-alt/"+c4]; d.Verdict != verdictMismatch {
		t.Errorf("Neon 父会话漏传 Model 派 pstack-panel-alt 不得假绿放行：%+v", d)
	}
	if d := got["pstack-panel-alt/"+c5]; d.Verdict != verdictMismatch {
		t.Errorf("传 Model=inherit 派 pstack-panel-alt 不得假绿放行：%+v", d)
	}
	if d := got["pstack-panel-alt/"]; d.Verdict != verdictMismatch {
		t.Errorf("子记录缺失但父会话已漏传 Model 时应直接判不符：%+v", d)
	}
}

func TestSeatDispatchesUseRecordedPins(t *testing.T) {
	root := defsFixture(t)
	seats, _ := loadSeats(root)
	logPath := filepath.Join(t.TempDir(), "seat.jsonl")
	write(t, logPath, strings.Join([]string{
		`{"time":"2026-12-10T00:00:00Z","from":"claude-code","role":"judge","asked":"codex-astra-high","seat":"codex-astra-high","model":"gpt-6.2-astra","effort":"high","session":"S1","ok":true}`,
		`{"time":"2026-12-10T00:00:00Z","from":"claude-code","role":"judge","asked":"codex-astra-high","seat":"codex-astra-high","model":"gpt-6.2-astra","effort":"high","session":"S2","ok":true}`,
		`{"time":"2026-12-10T00:00:00Z","from":"claude-code","role":"judge","asked":"codex-astra-high","seat":"codex-astra-high","ok":false,"failure":"limit"}`,
	}, "\n")+"\n")
	actual := func(_ Tool, id string) runs {
		var r runs
		if id == "S1" {
			r.add("gpt-6.2-astra", "high")
		} else {
			r.add("gpt-6.2-sol", "high")
		}
		return r
	}
	rows, fails := seatDispatches(logPath, win, seats, actual)
	if len(rows) != 2 || rows[0].Verdict != verdictOK || rows[1].Verdict != verdictMismatch || len(fails) != 1 {
		t.Fatalf("席位核对结果不对：%+v，失败 %d", rows, len(fails))
	}
}

func TestCodexFallsBackToThreadSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout-x.jsonl")
	write(t, path, `{"timestamp":"2026-12-10T00:00:00Z","type":"session_meta","payload":{"id":"X","source":"exec"}}`+"\n"+
		`{"type":"event_msg","payload":{"type":"thread_settings_applied","thread_settings":{"model":"gpt-6.2-sol","reasoning_effort":"high"}}}`+"\n")
	s, err := readCodexSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.runs.top(); got.model != "gpt-6.2-sol" || got.effort != "high" {
		t.Fatalf("没有 turn_context 时应取 thread_settings_applied：%+v", got)
	}
}
