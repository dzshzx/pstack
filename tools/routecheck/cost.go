package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Share 是一个工具在区间内的总花费与子代理花费（订阅等值美元）。
type Share struct {
	Total     float64 `json:"total"`
	Subagents float64 `json:"subagents"`
	Sessions  int     `json:"sessions"`
	Spawned   int     `json:"spawned"`
}

func (s Share) Ratio() float64 {
	if s.Total == 0 {
		return 0
	}
	return s.Subagents / s.Total
}

// costShares 调 zeta-helper usage segments，按工具合计各账号的总花费与子代理花费。
// segments 与 --by-session 用同一套计价，且按请求区分主会话与子代理，故直接取它的子代理花费。
// homes 非空时一并传给 zeta-helper，让花费与派发读同一份会话记录。
func costShares(helper string, win Window, homes []string) (map[Tool]Share, error) {
	args := append([]string{"usage", "segments",
		"--since", win.From.Format(time.RFC3339), "--until", win.To.Format(time.RFC3339)}, homes...)
	cmd := exec.Command(helper, args...)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("zeta-helper usage segments: %w", err)
	}
	var doc struct {
		Sources map[string]struct {
			Segments []struct {
				Cost         float64 `json:"cost"`
				SubagentCost float64 `json:"subagent_cost"`
				Sessions     int     `json:"sessions"`
				Subagents    int     `json:"subagents"`
			} `json:"segments"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		return nil, err
	}
	res := map[Tool]Share{}
	for name, src := range doc.Sources {
		t, ok := sourceTool(name)
		if !ok {
			continue
		}
		s := res[t]
		for _, g := range src.Segments {
			s.Total += g.Cost
			s.Subagents += g.SubagentCost
			s.Sessions += g.Sessions
			s.Spawned += g.Subagents
		}
		res[t] = s
	}
	return res, nil
}

// sourceTool 把 zeta-helper 的账号名归到工具：claude-*、codex:*、agy:*。
func sourceTool(name string) (Tool, bool) {
	switch {
	case strings.HasPrefix(name, "claude"):
		return ClaudeCode, true
	case strings.HasPrefix(name, "codex"):
		return Codex, true
	case strings.HasPrefix(name, "agy"):
		return Antigravity, true
	}
	return "", false
}

// SessionCost 是 zeta-helper --by-session 的一个主会话：总花费与其中子代理的花费。
type SessionCost struct {
	Total     float64 `json:"total"`
	Subagents float64 `json:"subagents"`
}

// sessionCosts 调 zeta-helper usage history --by-session，按会话号（会话名的最后一段）合计各周期的花费。
func sessionCosts(helper string, homes []string) (map[string]SessionCost, error) {
	out, err := exec.Command(helper, append([]string{"usage", "history", "--by-session"}, homes...)...).Output()
	if err != nil {
		return nil, fmt.Errorf("zeta-helper usage history --by-session: %w", err)
	}
	var doc struct {
		Sources map[string]struct {
			Cycles []struct {
				Sessions []struct {
					Session      string   `json:"session"`
					Cost         float64  `json:"cost"`
					SubagentCost *float64 `json:"subagent_cost"`
				} `json:"sessions"`
			} `json:"cycles"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		return nil, err
	}
	res := map[string]SessionCost{}
	for _, src := range doc.Sources {
		for _, c := range src.Cycles {
			for _, s := range c.Sessions {
				if s.SubagentCost == nil {
					return nil, fmt.Errorf("这版 zeta-helper 的 --by-session 没有 subagent_cost，需要 Zeta 467a6412 之后的版本")
				}
				id := s.Session[strings.LastIndex(s.Session, "/")+1:]
				r := res[id]
				r.Total += s.Cost
				r.Subagents += *s.SubagentCost
				res[id] = r
			}
		}
	}
	return res, nil
}

// sumSessions 合计一组会话的花费。
func sumSessions(costs map[string]SessionCost, ids map[string]bool) (Share, int) {
	var s Share
	n := 0
	for id := range ids {
		c, ok := costs[id]
		if !ok {
			continue
		}
		n++
		s.Total += c.Total
		s.Subagents += c.Subagents
	}
	return s, n
}
