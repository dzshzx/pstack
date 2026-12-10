package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type agyStep struct {
	Type       string `json:"type"`
	CreatedAt  string `json:"created_at"`
	Model      string `json:"model"`
	Content    string `json:"content"`
	ToolCallID string `json:"tool_call_id"`
	ToolCalls  []struct {
		ID   string         `json:"id"`
		Name string         `json:"name"`
		Args map[string]any `json:"args"`
	} `json:"tool_calls"`
}

// agySpawn 是父会话里一次 invoke_subagent 及其创建出的子会话（没创建成功时 child 为空）。
type agySpawn struct {
	child, typeName, override string
	at                        time.Time
	parentModel               string
}

type agySession struct {
	id        string
	start     time.Time
	runs      runs
	spawns    []agySpawn
	readPaths []string
	userTexts []string
}

var agyCreated = regexp.MustCompile(`Created the following subagent:\s*\{\s*"conversationId":\s*"([0-9a-f-]{36})"`)

// agyEffort 从模型名取思考档位；Flash Lite 只有 LOW 一档。
func agyEffort(model string) string {
	if strings.Contains(model, "flash-lite") {
		return "low"
	}
	switch v := model[strings.LastIndex(model, "-")+1:]; v {
	case "low", "medium", "high", "xhigh":
		return v
	}
	return ""
}

// agyTranscript 返回会话的完整记录，没有时退回精简记录。
func agyTranscript(home, id string) string {
	dir := filepath.Join(home, "brain", id, ".system_generated", "logs")
	full := filepath.Join(dir, "transcript_full.jsonl")
	if _, err := os.Stat(full); err == nil {
		return full
	}
	return filepath.Join(dir, "transcript.jsonl")
}

// readAgySession 读一份记录。工具结果带 tool_call_id 时按号配对；旧格式没有调用号，
// 按「规划步的调用顺序 = 之后工具结果的顺序」配对。
func readAgySession(path string) (*agySession, error) {
	s := &agySession{}
	// 派发时刻与当时的父会话模型随调用记下：子记录缺失时用它定时间，inherit 档按它核对。
	type pending struct {
		id, name, typeName, override string
		at                           time.Time
		parentModel                  string
	}
	var queue []pending
	byID := map[string]pending{}
	err := eachLine(path, func(b []byte) bool {
		var st agyStep
		if !unmarshal(b, &st) {
			return true
		}
		if s.start.IsZero() && st.CreatedAt != "" {
			s.start = parseTime(st.CreatedAt)
		}
		switch st.Type {
		case "USER_INPUT":
			s.userTexts = append(s.userTexts, st.Content)
		case "PLANNER_RESPONSE":
			s.runs.add(st.Model, agyEffort(st.Model))
			for _, tc := range st.ToolCalls {
				p := pending{id: tc.ID, name: tc.Name, at: parseTime(st.CreatedAt), parentModel: st.Model}
				switch tc.Name {
				case "invoke_subagent":
					p.typeName = argString(tc.Args["TypeName"])
					p.override = overrideOf(tc.Args, "Model")
				case "read_file", "view_file":
					for _, k := range []string{"AbsolutePath", "Path", "path", "file_path"} {
						if v := argString(tc.Args[k]); v != "" {
							s.readPaths = append(s.readPaths, v)
						}
					}
				}
				if p.id != "" {
					byID[p.id] = p
				} else {
					queue = append(queue, p)
				}
			}
		case "GENERIC":
			var p pending
			var ok bool
			if st.ToolCallID != "" {
				p, ok = byID[st.ToolCallID]
				delete(byID, st.ToolCallID)
			} else if len(queue) > 0 {
				p, ok, queue = queue[0], true, queue[1:]
			}
			if !ok || p.name != "invoke_subagent" {
				return true
			}
			sp := agySpawn{typeName: p.typeName, override: p.override, at: p.at, parentModel: p.parentModel}
			if m := agyCreated.FindStringSubmatch(st.Content); m != nil {
				sp.child = m[1]
			}
			s.spawns = append(s.spawns, sp)
		}
		return true
	})
	return s, err
}

// agySessions 读区间内写过的全部 Antigravity 会话（按记录文件本身的修改时间筛），按会话号索引。
func agySessions(home string, win Window) map[string]*agySession {
	out := map[string]*agySession{}
	for _, name := range []string{"transcript_full.jsonl", "transcript.jsonl"} {
		for _, f := range modifiedSince(filepath.Join(home, "brain", "*", ".system_generated", "logs", name), win.From) {
			id := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(f))))
			if _, done := out[id]; done || agyTranscript(home, id) != f {
				continue
			}
			if s, err := readAgySession(f); err == nil {
				s.id = id
				out[id] = s
			}
		}
	}
	return out
}

func agyDispatches(sessions map[string]*agySession, win Window, defs Defs) []Dispatch {
	var out []Dispatch
	for _, p := range sessions {
		for _, sp := range p.spawns {
			d := Dispatch{
				Tool: Antigravity, ChildTool: Antigravity, Via: "native",
				Parent: p.id, Child: sp.child, Type: sp.typeName, Override: sp.override,
				ParentModel: sp.parentModel, Time: sp.at,
			}
			if d.ParentModel == "" {
				d.ParentModel = p.runs.top().model
			}
			if d.Time.IsZero() {
				d.Time = p.start
			}
			if c := sessions[sp.child]; c != nil {
				d.Time = c.start
				d.setRuns(c.runs)
			}
			if !win.has(d.Time) {
				continue
			}
			judge(&d, defs, modelRun{model: d.ParentModel})
			out = append(out, d)
		}
	}
	return out
}
