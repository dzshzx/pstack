package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"
)

type codexLine struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type codexMeta struct {
	ID     string          `json:"id"`
	Source json.RawMessage `json:"source"`
}

type codexSpawn struct {
	Subagent struct {
		ThreadSpawn struct {
			ParentThreadID string `json:"parent_thread_id"`
			AgentPath      string `json:"agent_path"`
			AgentRole      string `json:"agent_role"`
		} `json:"thread_spawn"`
	} `json:"subagent"`
}

type codexPayload struct {
	Type           string `json:"type"`
	ThreadSettings struct {
		Model           string `json:"model"`
		ReasoningEffort string `json:"reasoning_effort"`
	} `json:"thread_settings"`
	Model     string `json:"model"`
	Effort    string `json:"effort"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Role      string `json:"role"`
	Content   []struct {
		Text string `json:"text"`
	} `json:"content"`
}

// codexSpawnCall 是父会话里一次 spawn_agent 的参数。
type codexSpawnCall struct {
	typ, override string
}

// codexSession 汇总一份 Codex 会话记录（rollout）。每个回合的 turn_context 同时记模型与档位。
type codexSession struct {
	id                string
	start             time.Time
	runs              runs
	parent, role, tag string                    // 子线程才有：父线程、角色、spawn 时的 task_name
	spawns            map[string]codexSpawnCall // task_name → 调用参数
	spawnOrder        []string
	calls             []string // 函数调用参数原文
	userTexts         []string
}

func readCodexSession(path string) (*codexSession, error) {
	s := &codexSession{spawns: map[string]codexSpawnCall{}}
	var settings runs // 没有 turn_context 的记录退而用 thread_settings_applied
	err := eachLine(path, func(b []byte) bool {
		var l codexLine
		if !unmarshal(b, &l) {
			return true
		}
		switch l.Type {
		case "session_meta":
			var m codexMeta
			json.Unmarshal(l.Payload, &m)
			s.id, s.start = m.ID, parseTime(l.Timestamp)
			var sp codexSpawn
			if json.Unmarshal(m.Source, &sp) == nil && sp.Subagent.ThreadSpawn.ParentThreadID != "" {
				ts := sp.Subagent.ThreadSpawn
				s.parent, s.role = ts.ParentThreadID, ts.AgentRole
				s.tag = ts.AgentPath[strings.LastIndex(ts.AgentPath, "/")+1:]
			}
		case "turn_context":
			var p codexPayload
			json.Unmarshal(l.Payload, &p)
			s.runs.add(p.Model, p.Effort)
		case "event_msg":
			var p codexPayload
			json.Unmarshal(l.Payload, &p)
			if p.Type == "thread_settings_applied" {
				settings.add(p.ThreadSettings.Model, p.ThreadSettings.ReasoningEffort)
			}
		case "response_item":
			var p codexPayload
			json.Unmarshal(l.Payload, &p)
			switch {
			case p.Type == "function_call" || p.Type == "custom_tool_call":
				s.calls = append(s.calls, p.Arguments)
				if p.Name == "spawn_agent" {
					var in map[string]any
					if json.Unmarshal([]byte(p.Arguments), &in) == nil {
						if name := argString(in["task_name"]); name != "" {
							typ := argString(in["agent_type"])
							if typ == "" {
								typ = "default"
							}
							s.spawns[name] = codexSpawnCall{typ: typ, override: overrideOf(in, "model", "reasoning_effort")}
							s.spawnOrder = append(s.spawnOrder, name)
						}
					}
				}
			case p.Type == "message" && p.Role == "user":
				for _, c := range p.Content {
					s.userTexts = append(s.userTexts, c.Text)
				}
			}
		}
		return true
	})
	if len(s.runs.order) == 0 {
		s.runs = settings
	}
	return s, err
}

// codexSessions 读区间内修改过的全部 Codex 会话，按会话号索引。
func codexSessions(home string, win Window) map[string]*codexSession {
	out := map[string]*codexSession{}
	var files []string
	for _, pat := range []string{
		filepath.Join(home, "sessions", "*", "*", "*", "rollout-*.jsonl"),
		filepath.Join(home, "sessions", "*", "*", "*", "rollout-*.jsonl.zst"),
		filepath.Join(home, "archived_sessions", "rollout-*.jsonl"),
		filepath.Join(home, "archived_sessions", "rollout-*.jsonl.zst"),
	} {
		files = append(files, modifiedSince(pat, win.From)...)
	}
	for _, f := range files {
		s, err := readCodexSession(f)
		if err == nil && s.id != "" {
			out[s.id] = s
		}
	}
	return out
}

func codexDispatches(sessions map[string]*codexSession, win Window, defs Defs) []Dispatch {
	var out []Dispatch
	seen := map[string]map[string]bool{} // 父会话 → 已找到子线程的 task_name
	for _, s := range sessions {
		if s.parent == "" || !win.has(s.start) {
			continue
		}
		d := Dispatch{Tool: Codex, ChildTool: Codex, Via: "native", Time: s.start,
			Parent: s.parent, Child: s.id, Type: s.role}
		if d.Type == "" {
			d.Type = "default"
		}
		d.setRuns(s.runs)
		var parentRun modelRun
		if p := sessions[s.parent]; p != nil {
			parentRun = p.runs.top()
			d.ParentModel = parentRun.model
			d.Override = p.spawns[s.tag].override
		}
		if seen[s.parent] == nil {
			seen[s.parent] = map[string]bool{}
		}
		seen[s.parent][s.tag] = true
		judge(&d, defs, parentRun)
		out = append(out, d)
	}
	// 父会话派了 pstack 类型、却没有对应子线程记录的调用。
	for id, p := range sessions {
		if !win.has(p.start) {
			continue
		}
		for _, name := range p.spawnOrder {
			c := p.spawns[name]
			if seen[id][name] || !isPstackType(defs, Codex, c.typ) {
				continue
			}
			d := Dispatch{Tool: Codex, ChildTool: Codex, Via: "native", Time: p.start,
				Parent: id, Type: c.typ, Override: c.override}
			judge(&d, defs, p.runs.top())
			out = append(out, d)
		}
	}
	return out
}
