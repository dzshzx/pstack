package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

// Dispatch 是一次派出的子代理或跨厂商席位：派的是哪类、实际跑在什么模型与档位上。
type Dispatch struct {
	Tool   Tool      `json:"tool"`
	Time   time.Time `json:"time"`
	Parent string    `json:"parent"`
	Child  string    `json:"child"`
	Type   string    `json:"type"`
	// Via 为 native（本工具的子代理）或 seat（经 seat 程序调用另一家命令行）。
	Via string `json:"via"`
	// ChildTool 是实际跑这次派发的工具；native 时同 Tool。
	ChildTool Tool   `json:"child_tool"`
	Model     string `json:"model"`
	Effort    string `json:"effort"`
	// Runs 是子会话实跑过的全部模型与档位组合，按请求数从多到少；Model 与 Effort 取第一组。
	Runs        []modelRun `json:"-"`
	Mixed       string     `json:"mixed,omitempty"`
	ParentModel string     `json:"parent_model,omitempty"`
	// Override 记下父会话在派发参数里自己指定的模型或档位（Claude Code 会盖过定义；Antigravity 仅在代理省略 frontmatter model 时生效）。
	Override string `json:"override,omitempty"`
	Want     string `json:"want,omitempty"`
	Verdict  string `json:"verdict"`
}

// 判定结果。
const (
	verdictOK       = "符合"
	verdictMismatch = "不符"
	verdictOther    = "非 pstack 类型"
	verdictMissing  = "缺记录"
)

// eachLine 逐行读 .jsonl 或 .jsonl.zst，回调返回 false 时停止。
func eachLine(path string, fn func([]byte) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(path, ".zst") {
		dec, err := zstd.NewReader(f)
		if err != nil {
			return err
		}
		defer dec.Close()
		r = dec
	}
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && !fn(line) {
			return nil
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// modelRun 是一组实跑的模型与档位。
type modelRun struct{ model, effort string }

// runs 按请求数记下实跑过的组合，保留首次出现的顺序。
type runs struct {
	order []modelRun
	count map[modelRun]int
}

func (r *runs) add(model, effort string) {
	if model == "" {
		return
	}
	k := modelRun{model, effort}
	if r.count == nil {
		r.count = map[modelRun]int{}
	}
	if r.count[k] == 0 {
		r.order = append(r.order, k)
	}
	r.count[k]++
}

// sorted 按请求数从多到少返回各组合；并列时先出现的在前。
func (r runs) sorted() []modelRun {
	out := append([]modelRun(nil), r.order...)
	sort.SliceStable(out, func(i, j int) bool { return r.count[out[i]] > r.count[out[j]] })
	return out
}

func (r runs) top() modelRun {
	if s := r.sorted(); len(s) > 0 {
		return s[0]
	}
	return modelRun{}
}

func (d *Dispatch) setRuns(r runs) {
	d.Runs = r.sorted()
	if len(d.Runs) == 0 {
		return
	}
	d.Model, d.Effort = d.Runs[0].model, d.Runs[0].effort
	if len(d.Runs) > 1 {
		var parts []string
		for _, x := range d.Runs {
			parts = append(parts, fmt.Sprintf("%s %s ×%d", x.model, x.effort, r.count[x]))
		}
		d.Mixed = strings.Join(parts, "；")
	}
}

// Window 是统计的时间区间，左闭右开。
type Window struct{ From, To time.Time }

func (w Window) has(t time.Time) bool { return !t.Before(w.From) && t.Before(w.To) }

// modifiedSince 列出 glob 命中且修改时间不早于 from 的文件；
// 会话文件只会在开始之后被写，修改时间早于区间起点的必然不含区间内的派发。
func modifiedSince(pattern string, from time.Time) []string {
	files, _ := filepath.Glob(pattern)
	var out []string
	for _, f := range files {
		if st, err := os.Stat(f); err == nil && !st.ModTime().Before(from) {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func unmarshal(line []byte, v any) bool { return json.Unmarshal(line, v) == nil }
