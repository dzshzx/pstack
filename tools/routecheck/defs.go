package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Tool 标识一种工具；会话记录、子代理定义与花费行都按它分组。
type Tool string

const (
	ClaudeCode  Tool = "claude-code"
	Codex       Tool = "codex"
	Antigravity Tool = "antigravity"
)

var tools = []Tool{ClaudeCode, Codex, Antigravity}

// Want 是一次派发应跑的模型与档位。Codex 与 Antigravity 写完整模型名，
// Claude Code 写系列别名（opus、sonnet、haiku、fable）。
// Antigravity 定义为 `inherit` 的代理只置 Inherit，跟随父会话。
type Want struct {
	Model     string
	Effort    string
	Tier      string
	CallModel string
	Inherit   bool
}

// Defs 按工具列出 pstack 的子代理类型及其应跑的模型。
type Defs map[Tool]map[string]Want

// agyTiers 是 Antigravity 服务端为自定义代理各档位实际下发的默认模型与思考档位
// （抓包所得；档位名本身不进请求，本地经 agy-proxy 覆写时由 applyAgyTierOverrides 叠加）。
var agyTiers = map[string]Want{
	"flash_lite": {Model: "gemini-3.5-flash-lite", Effort: "low"},
	"flash":      {Model: "gemini-4-hydrogen-tiered-high", Effort: "high"},
	"pro":        {Model: "gemini-helium-tiered-xhigh", Effort: "xhigh"},
	"inherit":    {Inherit: true},
}

// agyCallModels 是 Antigravity 自定义代理因 frontmatter 仅接受档位名而省略 model 字段、
// 改由父会话 invoke_subagent 显式传 Model 参数锁定的模型与思考档位。
var agyCallModels = map[string]Want{
	"pstack-panel-alt": {
		Model:     "gemini-4-neon-xhigh",
		Effort:    "xhigh",
		CallModel: "Gemini Neon (XHigh)",
	},
}

// loadDefs 读 poteto-mode 的 harness 目录下三种子代理定义：
// claude-code/agents/*.md、codex/agents/*.toml、antigravity/agents/*.md。
func loadDefs(root string) (Defs, error) {
	defs := Defs{}
	for _, t := range tools {
		defs[t] = map[string]Want{}
		ext := ".md"
		if t == Codex {
			ext = ".toml"
		}
		dir := filepath.Join(root, string(t), "agents")
		if _, err := os.Stat(dir); err != nil {
			return nil, fmt.Errorf("缺子代理定义目录（--defs 指向 poteto-mode/harness）：%w", err)
		}
		files, err := filepath.Glob(filepath.Join(dir, "*"+ext))
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			kv, err := readKeys(f, t == Codex)
			if err != nil {
				return nil, err
			}
			name := kv["name"]
			if name == "" {
				return nil, fmt.Errorf("%s: no name", f)
			}
			var w Want
			switch t {
			case ClaudeCode:
				w = Want{Model: kv["model"], Effort: kv["effort"]}
			case Codex:
				w = Want{Model: kv["model"], Effort: kv["model_reasoning_effort"]}
			case Antigravity:
				var ok bool
				if kv["model"] == "" {
					w, ok = agyCallModels[name]
					if !ok {
						return nil, fmt.Errorf("%s: missing Antigravity model tier (and no call-time pin for %q)", f, name)
					}
				} else {
					w, ok = agyTiers[kv["model"]]
					if !ok {
						return nil, fmt.Errorf("%s: unknown Antigravity tier %q", f, kv["model"])
					}
					w.Tier = kv["model"]
				}
			}
			if !w.Inherit && (w.Model == "" || w.Effort == "") {
				return nil, fmt.Errorf("%s: model and effort must both be pinned", f)
			}
			defs[t][name] = w
		}
	}
	return defs, nil
}

// readKeys 读 YAML frontmatter 的顶层 `key: value` 行或 TOML 的 `key = "value"` 行；
// 子代理定义只用到平铺的字符串键。
func readKeys(path string, isTOML bool) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	kv := map[string]string{}
	sc := bufio.NewScanner(f)
	inFront, inMultiline := false, false
	for n := 0; sc.Scan(); n++ {
		line := strings.TrimRight(sc.Text(), "\r")
		if isTOML {
			// 多行字符串的正文不是键，原样跳过直到收尾的 """。
			if strings.Count(line, `"""`)%2 == 1 {
				wasIn := inMultiline
				inMultiline = !inMultiline
				if wasIn {
					continue
				}
			} else if inMultiline {
				continue
			}
		} else {
			if line == "---" {
				if n == 0 {
					inFront = true
					continue
				}
				break
			}
			if !inFront {
				break
			}
		}
		sep := ":"
		if isTOML {
			sep = "="
		}
		k, v, ok := strings.Cut(line, sep)
		if !ok || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		kv[strings.TrimSpace(k)] = v
	}
	return kv, sc.Err()
}

// matches 判断实跑的模型与档位是否符合 w；parent 是父会话的模型与档位，
// 供 Antigravity 的 `inherit` 比较。
func (w Want) matches(tool Tool, model, effort string, parent modelRun) bool {
	if w.Inherit {
		return model == parent.model
	}
	if tool == ClaudeCode {
		return strings.HasPrefix(model, "claude-"+w.Model+"-") && effort == w.Effort
	}
	return model == w.Model && effort == w.Effort
}

func (w Want) String() string {
	if w.Inherit {
		return "inherit"
	}
	return w.Model + " " + w.Effort
}

func (w Want) matchesAgyCallModel(override string) bool {
	if w.CallModel == "" {
		return true
	}
	return override == "Model="+w.CallModel || override == "Model="+w.Model
}

// applyAgyTierOverrides 将本地代理（如 agy-proxy）配置的档位覆写叠加到 Antigravity 期望表。
// overrides 的键为 "pro"、"flash"、"flash_lite"，值可为逗号分隔的模型列表（取首项）。
func applyAgyTierOverrides(defs Defs, overrides map[string]string) {
	if len(overrides) == 0 {
		return
	}
	for name, w := range defs[Antigravity] {
		if w.Tier == "" {
			continue
		}
		id := firstModelID(overrides[w.Tier])
		if eff := agyEffort(id); id != "" && eff != "" {
			w.Model = id
			w.Effort = eff
			defs[Antigravity][name] = w
		}
	}
}

func firstModelID(raw string) string {
	for part := range strings.SplitSeq(raw, ",") {
		if id := strings.TrimSpace(part); id != "" {
			return id
		}
	}
	return ""
}
