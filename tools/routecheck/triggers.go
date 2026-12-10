package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

// watched 是会派多席位或跨厂商席位的 pstack 入口；eval 指 poteto-mode 的 Eval 剧本。
var watched = []string{"arena", "interrogate", "show-me-your-work", "no-prose", "eval"}

// Triggers 按工具与入口记下触发过的主会话。
type Triggers map[Tool]map[string][]string

func (t Triggers) add(tool Tool, session string, hits map[string]bool) {
	if t[tool] == nil {
		t[tool] = map[string][]string{}
	}
	for k := range hits {
		t[tool][k] = append(t[tool][k], session)
	}
}

// sessions 返回某工具触发过任一入口的主会话。
func (t Triggers) sessions(tool Tool) map[string]bool {
	out := map[string]bool{}
	for _, ids := range t[tool] {
		for _, id := range ids {
			out[id] = true
		}
	}
	return out
}

// skillPath 判断读的文件是否为某入口的正文。
func skillPath(p string) string {
	p = filepath.ToSlash(p)
	if strings.HasSuffix(p, "/poteto-mode/playbooks/eval.md") {
		return "eval"
	}
	for _, s := range watched {
		if strings.HasSuffix(p, "/"+s+"/SKILL.md") {
			return s
		}
	}
	return ""
}

// slashHits 找出用户消息里以斜杠命令（Codex 还认 $name）触发的入口。
func slashHits(texts []string, hits map[string]bool) {
	for _, txt := range texts {
		for _, s := range watched {
			if s == "eval" {
				continue
			}
			for _, pre := range []string{"<command-name>/" + s + "<", "<command-name>/pstack:" + s + "<", "$" + s} {
				if strings.Contains(txt, pre) {
					hits[s] = true
				}
			}
			if strings.HasPrefix(strings.TrimSpace(stripTags(txt)), "/"+s) {
				hits[s] = true
			}
		}
	}
}

// stripTags 去掉 Antigravity 包在用户请求外的 <USER_REQUEST> 标签。
func stripTags(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "<USER_REQUEST>")
	return s
}

func claudeTriggers(home string, win Window, out Triggers) {
	for _, f := range modifiedSince(filepath.Join(home, "projects", "*", "*.jsonl"), win.From) {
		s, err := readClaudeSession(f)
		if err != nil || !win.has(s.start) {
			continue
		}
		hits := map[string]bool{}
		slashHits(s.userTexts, hits)
		for _, tu := range s.toolUses {
			var in struct {
				Skill    string `json:"skill"`
				FilePath string `json:"file_path"`
			}
			json.Unmarshal(tu.Input, &in)
			switch tu.Name {
			case "Skill":
				name := strings.TrimPrefix(in.Skill, "pstack:")
				for _, w := range watched {
					if name == w {
						hits[w] = true
					}
				}
			case "Read":
				if k := skillPath(in.FilePath); k != "" {
					hits[k] = true
				}
			}
		}
		out.add(ClaudeCode, strings.TrimSuffix(filepath.Base(f), ".jsonl"), hits)
	}
}

func codexTriggers(sessions map[string]*codexSession, win Window, out Triggers) {
	for _, s := range sessions {
		if s.parent != "" || !win.has(s.start) {
			continue
		}
		hits := map[string]bool{}
		slashHits(s.userTexts, hits)
		for _, c := range s.calls {
			for _, w := range watched {
				needle := "/" + w + "/SKILL.md"
				if w == "eval" {
					needle = "/poteto-mode/playbooks/eval.md"
				}
				if strings.Contains(c, needle) {
					hits[w] = true
				}
			}
		}
		out.add(Codex, s.id, hits)
	}
}

func agyTriggers(sessions map[string]*agySession, win Window, out Triggers) {
	children := map[string]bool{}
	for _, s := range sessions {
		for _, sp := range s.spawns {
			children[sp.child] = true
		}
	}
	for id, s := range sessions {
		if children[id] || !win.has(s.start) {
			continue
		}
		hits := map[string]bool{}
		slashHits(s.userTexts, hits)
		for _, p := range s.readPaths {
			if k := skillPath(p); k != "" {
				hits[k] = true
			}
		}
		out.add(Antigravity, id, hits)
	}
}
