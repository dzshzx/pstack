// routecheck 读 Claude Code、Codex 与 Antigravity 的会话记录，逐次列出 pstack 派出的子代理
// 与跨厂商席位「应派什么、实际派了什么」，并给出各工具子代理花费占总花费的比例。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Report struct {
	From       time.Time      `json:"from"`
	To         time.Time      `json:"to"`
	Dispatches []Dispatch     `json:"dispatches"`
	SeatFails  []SeatRecord   `json:"seat_failures"`
	Shares     map[Tool]Share `json:"shares,omitempty"`
	Triggers   Triggers       `json:"triggers,omitempty"`
	// RunShares 是按会话合计的子代理占比：派过 pstack 子代理或席位的会话、触发过多席位入口的会话。
	RunShares map[Tool]map[string]Share `json:"run_shares,omitempty"`
	Days      float64                   `json:"days"`
	CostError string                    `json:"cost_error,omitempty"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "routecheck:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet("routecheck", flag.ContinueOnError)
	since := fs.String("since", "", "起点，本地时间 YYYY-MM-DD[ HH:MM] 或 RFC 3339（默认 14 天前）")
	until := fs.String("until", "", "终点（默认现在）")
	defsDir := fs.String("defs", filepath.Join(home, ".agents/skills/poteto-mode/harness"), "poteto-mode 的 harness 目录")
	seatLog := fs.String("seat-log", filepath.Join(home, ".local/state/pstack/seat.jsonl"), "seat 程序的调用记录")
	claudeHome := fs.String("claude-home", filepath.Join(home, ".claude"), "")
	codexHome := fs.String("codex-home", envOr("CODEX_HOME", filepath.Join(home, ".codex")), "")
	agyHome := fs.String("agy-home", envOr("AGY_HOME", filepath.Join(home, ".gemini/antigravity-cli")), "")
	agyProxy := fs.String("agy-proxy", defaultAgyProxy(home), "agy-proxy 程序（探测本地档位覆写）；空字符串表示不探测守护进程")
	helper := fs.String("zeta-helper", defaultHelper(home), "zeta-helper 程序；空字符串表示不算花费")
	triggers := fs.Bool("triggers", false, "另统计会派多席位的 pstack 入口各被多少个主会话触发")
	all := fs.Bool("all", false, "列出全部派发，不只列 pstack 类型与跨厂商席位")
	asJSON := fs.Bool("json", false, "输出 JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	now := time.Now()
	win := Window{From: now.AddDate(0, 0, -14), To: now}
	var err error
	if *since != "" {
		if win.From, err = parseLocal(*since); err != nil {
			return err
		}
	}
	if *until != "" {
		if win.To, err = parseLocal(*until); err != nil {
			return err
		}
	}
	defs, err := loadDefs(*defsDir)
	if err != nil {
		return err
	}
	applyAgyTierOverrides(defs, resolveAgyTierOverrides(*agyProxy))
	seats, err := loadSeats(*defsDir)
	if err != nil {
		return err
	}

	codexS := codexSessions(*codexHome, win)
	agyS := agySessions(*agyHome, win)
	rep := Report{From: win.From, To: win.To, Days: win.To.Sub(win.From).Hours() / 24}
	rep.Dispatches = append(rep.Dispatches, claudeDispatches(*claudeHome, win, defs)...)
	rep.Dispatches = append(rep.Dispatches, codexDispatches(codexS, win, defs)...)
	rep.Dispatches = append(rep.Dispatches, agyDispatches(agyS, win, defs)...)
	seatRows, fails := seatDispatches(*seatLog, win, seats, func(t Tool, id string) runs {
		return actualOf(t, id, *claudeHome, codexS, *agyHome)
	})
	rep.Dispatches = append(rep.Dispatches, seatRows...)
	rep.SeatFails = fails
	sort.Slice(rep.Dispatches, func(i, j int) bool { return rep.Dispatches[i].Time.Before(rep.Dispatches[j].Time) })
	var homes []string
	for flagName, v := range map[string]string{"claude-home": *claudeHome, "codex-home": *codexHome, "agy-home": *agyHome} {
		if fs.Lookup(flagName).DefValue != v {
			homes = append(homes, "--"+flagName, v)
		}
	}
	if *helper != "" {
		if rep.Shares, err = costShares(*helper, win, homes); err != nil {
			rep.CostError = err.Error()
		}
	}
	if *triggers {
		rep.Triggers = Triggers{}
		claudeTriggers(*claudeHome, win, rep.Triggers)
		codexTriggers(codexS, win, rep.Triggers)
		agyTriggers(agyS, win, rep.Triggers)
	}
	if *helper != "" {
		if costs, err := sessionCosts(*helper, homes); err != nil {
			rep.CostError = strings.TrimSpace(rep.CostError + " " + err.Error())
		} else {
			rep.RunShares = runShares(rep, costs)
		}
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", " ")
		if err := enc.Encode(rep); err != nil {
			return err
		}
	} else {
		printReport(stdout, rep, *all)
	}
	if bad := countVerdict(rep.Dispatches, verdictMismatch) + countVerdict(rep.Dispatches, verdictMissing); bad > 0 {
		return fmt.Errorf("%d 次派发不符或缺记录", bad)
	}
	return nil
}

// actualOf 找被调一方的会话记录，返回实跑过的模型与档位组合。
func actualOf(t Tool, id, claudeHome string, codexS map[string]*codexSession, agyHome string) runs {
	if id == "" {
		return runs{}
	}
	switch t {
	case Codex:
		if s := codexS[id]; s != nil {
			return s.runs
		}
	case ClaudeCode:
		files, _ := filepath.Glob(filepath.Join(claudeHome, "projects", "*", id+".jsonl"))
		if len(files) > 0 {
			if s, err := readClaudeSession(files[0]); err == nil {
				return s.runs
			}
		}
	case Antigravity:
		if s, err := readAgySession(agyTranscript(agyHome, id)); err == nil {
			return s.runs
		}
	}
	return runs{}
}

// runShares 按会话合计子代理占比，分两组：派过 pstack 子代理类型或跨厂商席位的会话，触发过多席位入口的会话。
func runShares(rep Report, costs map[string]SessionCost) map[Tool]map[string]Share {
	out := map[Tool]map[string]Share{}
	for _, t := range tools {
		pstack := map[string]bool{}
		for _, d := range rep.Dispatches {
			if d.Tool == t && d.Verdict != verdictOther && d.Parent != "" {
				pstack[d.Parent] = true
			}
		}
		out[t] = map[string]Share{}
		if s, n := sumSessions(costs, pstack); n > 0 {
			s.Sessions = n
			out[t]["pstack 派发"] = s
		}
		if rep.Triggers != nil {
			if s, n := sumSessions(costs, rep.Triggers.sessions(t)); n > 0 {
				s.Sessions = n
				out[t]["多席位入口"] = s
			}
		}
	}
	return out
}

func countVerdict(ds []Dispatch, v string) int {
	n := 0
	for _, d := range ds {
		if d.Verdict == v {
			n++
		}
	}
	return n
}

func printReport(w io.Writer, r Report, all bool) {
	const layout = "2006-01-02 15:04"
	fmt.Fprintf(w, "区间：%s 至 %s（%.1f 天，北京时间）\n\n", r.From.Local().Format(layout), r.To.Local().Format(layout), r.Days)

	fmt.Fprintln(w, "## 子代理花费占比（zeta-helper 按账号统计；跨厂商席位记在被调一方的主会话里）")
	if r.CostError != "" {
		fmt.Fprintln(w, "取不到花费：", r.CostError)
	}
	for _, t := range tools {
		if s, ok := r.Shares[t]; ok {
			fmt.Fprintf(w, "%-12s 子代理 $%.2f / 总计 $%.2f = %.1f%%（主会话 %d 个，子代理 %d 个）\n",
				t, s.Subagents, s.Total, 100*s.Ratio(), s.Sessions, s.Spawned)
		}
	}

	if len(r.RunShares) > 0 {
		fmt.Fprintln(w, "\n## 按会话合计（zeta-helper --by-session，含这些会话在区间外的花费）")
		for _, t := range tools {
			for _, k := range []string{"pstack 派发", "多席位入口"} {
				if s, ok := r.RunShares[t][k]; ok {
					fmt.Fprintf(w, "%-12s %s：%d 个会话，子代理 $%.2f / 总计 $%.2f = %.1f%%\n", t, k, s.Sessions, s.Subagents, s.Total, 100*s.Ratio())
				}
			}
		}
	}

	fmt.Fprintln(w, "\n## 派发核对")
	for _, t := range tools {
		counts := map[string]int{}
		for _, d := range r.Dispatches {
			if d.Tool == t {
				counts[d.Verdict]++
			}
		}
		fmt.Fprintf(w, "%-12s 符合 %d，不符 %d，缺记录 %d，非 pstack 类型 %d\n", t,
			counts[verdictOK], counts[verdictMismatch], counts[verdictMissing], counts[verdictOther])
	}
	fmt.Fprintln(w, "\n时间\t工具\t方式\t类型\t应派\t实派\t父会话自带参数\t判定\t多组实跑")
	for _, d := range r.Dispatches {
		if !all && d.Verdict == verdictOther {
			continue
		}
		got := strings.TrimSpace(d.Model + " " + d.Effort)
		if d.ChildTool != d.Tool {
			got = string(d.ChildTool) + " " + got
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", d.Time.Local().Format(layout), d.Tool, d.Via,
			d.Type, dash(d.Want), dash(got), dash(d.Override), d.Verdict, dash(d.Mixed))
	}
	if len(r.SeatFails) > 0 {
		fmt.Fprintln(w, "\n## 跨厂商席位失败的尝试（随后按退路顺序换席位）")
		for _, f := range r.SeatFails {
			fmt.Fprintf(w, "%s\t%s\t要 %s\t试 %s\t%s\n", f.Time.Local().Format(layout), f.From, f.Asked, f.Seat, f.Failure)
		}
	}
	if r.Triggers != nil {
		fmt.Fprintln(w, "\n## 会派多席位的入口：触发过的主会话数（括号内折算每周）")
		for _, t := range tools {
			var parts []string
			for _, k := range watched {
				n := len(r.Triggers[t][k])
				parts = append(parts, fmt.Sprintf("%s %d（%.1f）", k, n, float64(n)*7/r.Days))
			}
			fmt.Fprintf(w, "%-12s %s\n", t, strings.Join(parts, "，"))
		}
	}
}

func dash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func parseLocal(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("看不懂时间 %q", s)
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// defaultHelper 先找 PATH 里的 zeta-helper，再找 Zeta 客户端放在 ~/.cache/zeta/bin 的那份。
func defaultHelper(home string) string {
	if p, err := exec.LookPath("zeta-helper"); err == nil {
		return p
	}
	p := filepath.Join(home, ".cache", "zeta", "bin", "zeta-helper")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

// defaultAgyProxy 先找 PATH 里的 agy-proxy，再找 ~/.local/bin/agy-proxy。
func defaultAgyProxy(home string) string {
	if p, err := exec.LookPath("agy-proxy"); err == nil {
		return p
	}
	p := filepath.Join(home, ".local", "bin", "agy-proxy")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

// resolveAgyTierOverrides 先从运行中的 agy-proxy status --json 读取 tier_overrides（若可用），
// 再叠加当前进程环境变量 AGY_PROXY_TIER_{PRO,FLASH,FLASH_LITE}。
func resolveAgyTierOverrides(proxyBin string) map[string]string {
	out := map[string]string{}
	if proxyBin != "" {
		if raw, err := exec.Command(proxyBin, "status", "--json").Output(); err == nil {
			parseAgyProxyTierStatus(raw, out)
		}
	}
	for tier, envKey := range map[string]string{
		"pro":        "AGY_PROXY_TIER_PRO",
		"flash":      "AGY_PROXY_TIER_FLASH",
		"flash_lite": "AGY_PROXY_TIER_FLASH_LITE",
	} {
		if v, ok := os.LookupEnv(envKey); ok {
			out[tier] = v
		}
	}
	return out
}

func parseAgyProxyTierStatus(raw []byte, dst map[string]string) {
	var st struct {
		TierOverrides map[string][]string `json:"tier_overrides"`
	}
	if json.Unmarshal(raw, &st) != nil {
		return
	}
	for tier, list := range st.TierOverrides {
		if len(list) > 0 {
			dst[tier] = strings.Join(list, ",")
		}
	}
}
