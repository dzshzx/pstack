package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// claudeLine 是 Claude Code 会话记录里用到的字段。模型与档位记在同一条 assistant 行上。
type claudeLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Effort    string `json:"effort"`
	Message   struct {
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type claudeBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// claudeSession 汇总一份会话记录：开始时间、实跑的模型与档位组合，以及派子代理的调用参数。
type claudeSession struct {
	start      time.Time
	runs       runs
	agentCalls map[string]map[string]any // tool_use id → Agent 的输入
	callOrder  []string
	toolUses   []claudeBlock
	userTexts  []string
}

func readClaudeSession(path string) (*claudeSession, error) {
	s := &claudeSession{agentCalls: map[string]map[string]any{}}
	err := eachLine(path, func(b []byte) bool {
		var l claudeLine
		if !unmarshal(b, &l) {
			return true
		}
		if s.start.IsZero() && l.Timestamp != "" {
			s.start = parseTime(l.Timestamp)
		}
		if l.Type == "assistant" && l.Message.Model != "" && l.Message.Model != "<synthetic>" {
			s.runs.add(l.Message.Model, l.Effort)
		}
		if len(l.Message.Content) == 0 {
			return true
		}
		if l.Type == "user" {
			var text string
			if json.Unmarshal(l.Message.Content, &text) == nil {
				s.userTexts = append(s.userTexts, text)
				return true
			}
		}
		var blocks []claudeBlock
		if json.Unmarshal(l.Message.Content, &blocks) != nil {
			return true
		}
		for _, bl := range blocks {
			if bl.Type == "text" && l.Type == "user" {
				s.userTexts = append(s.userTexts, bl.Text)
			}
			if bl.Type != "tool_use" {
				continue
			}
			s.toolUses = append(s.toolUses, bl)
			if bl.Name == "Agent" || bl.Name == "Task" {
				var in map[string]any
				if json.Unmarshal(bl.Input, &in) == nil {
					s.agentCalls[bl.ID] = in
					s.callOrder = append(s.callOrder, bl.ID)
				}
			}
		}
		return true
	})
	return s, err
}

type claudeMeta struct {
	AgentType string `json:"agentType"`
	ToolUseID string `json:"toolUseId"`
}

// claudeDispatches 从区间内的主会话出发：<home>/projects/<slug>/<session>.jsonl 里的每次 Agent 调用，
// 对上 <session>/subagents/agent-*.meta.json 的 toolUseId。pstack 类型的调用找不到子记录时记为缺记录。
func claudeDispatches(home string, win Window, defs Defs) []Dispatch {
	var out []Dispatch
	for _, f := range modifiedSince(filepath.Join(home, "projects", "*", "*.jsonl"), win.From) {
		sessDir := strings.TrimSuffix(f, ".jsonl")
		metas, _ := filepath.Glob(filepath.Join(sessDir, "subagents", "agent-*.meta.json"))
		parent, err := readClaudeSession(f)
		if err != nil || (len(metas) == 0 && len(parent.agentCalls) == 0) {
			continue
		}
		parentID := filepath.Base(sessDir)
		seen := map[string]bool{}
		for _, m := range metas {
			var meta claudeMeta
			if b, err := os.ReadFile(m); err == nil {
				json.Unmarshal(b, &meta)
			}
			child, err := readClaudeSession(strings.TrimSuffix(m, ".meta.json") + ".jsonl")
			if err != nil || !win.has(child.start) {
				continue
			}
			seen[meta.ToolUseID] = true
			d := Dispatch{
				Tool: ClaudeCode, ChildTool: ClaudeCode, Via: "native", Time: child.start, Parent: parentID,
				Child: strings.TrimPrefix(strings.TrimSuffix(filepath.Base(m), ".meta.json"), "agent-"),
				Type:  meta.AgentType, ParentModel: parent.runs.top().model,
			}
			d.setRuns(child.runs)
			if in := parent.agentCalls[meta.ToolUseID]; in != nil {
				d.Override = overrideOf(in, "model", "effort")
			}
			judge(&d, defs, parent.runs.top())
			out = append(out, d)
		}
		// 父会话派了 pstack 类型、却没有对应子记录的调用。
		for _, id := range parent.callOrder {
			in := parent.agentCalls[id]
			typ, _ := in["subagent_type"].(string)
			if seen[id] || !isPstackType(defs, ClaudeCode, typ) || !win.has(parent.start) {
				continue
			}
			d := Dispatch{Tool: ClaudeCode, ChildTool: ClaudeCode, Via: "native", Time: parent.start,
				Parent: parentID, Type: typ, Override: overrideOf(in, "model", "effort")}
			judge(&d, defs, parent.runs.top())
			out = append(out, d)
		}
	}
	return out
}

func isPstackType(defs Defs, t Tool, typ string) bool {
	_, ok := defs[t][typ]
	return ok
}

// overrideOf 把派发参数里父会话自己写的模型或档位拼成一行，没写时为空。
func overrideOf(in map[string]any, keys ...string) string {
	var parts []string
	for _, k := range keys {
		if v := argString(in[k]); v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	return strings.Join(parts, " ")
}

// argString 取字符串参数；Antigravity 有的版本把参数值再 JSON 编码一次（"\"self\""），这里解开。
func argString(v any) string {
	s, _ := v.(string)
	if len(s) >= 2 && s[0] == '"' {
		var inner string
		if json.Unmarshal([]byte(s), &inner) == nil {
			return inner
		}
	}
	return s
}

// judge 按 d.ChildTool 的定义给出应派与判定；实跑过的每一组模型与档位都要符合。
// 对省略 frontmatter model 而由调用期 Model 参数锁定的 Antigravity 子代理，同时核对 d.Override。
func judge(d *Dispatch, defs Defs, parent modelRun) {
	w, ok := defs[d.ChildTool][d.Type]
	if ok {
		d.Want = w.String()
	}
	callMismatch := ok && d.ChildTool == Antigravity && d.Via == "native" && !w.matchesAgyCallModel(d.Override)
	switch {
	case len(d.Runs) == 0:
		d.Verdict = verdictMissing
		if !ok {
			d.Verdict = verdictOther
		} else if callMismatch {
			d.Verdict = verdictMismatch
		}
	case !ok:
		d.Verdict = verdictOther
	default:
		d.Verdict = verdictOK
		if callMismatch {
			d.Verdict = verdictMismatch
		}
		for _, r := range d.Runs {
			if !w.matches(d.ChildTool, r.model, r.effort, parent) {
				d.Verdict = verdictMismatch
			}
		}
	}
}
