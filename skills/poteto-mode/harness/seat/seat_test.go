package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeCLI 写一个假命令：ok 时按该家的 JSON 格式回一句话，否则报错退出；touch 非空时先在工作目录建这个文件。
func fakeCLI(t *testing.T, tool string, ok bool, touch string) string {
	t.Helper()
	var out string
	switch {
	case tool == "codex" && ok:
		out = `{"type":"thread.started","thread_id":"T1"}` + "\n" + `{"type":"item.completed","item":{"type":"agent_message","text":"from codex"}}`
	case tool == "claude" && ok:
		out = `{"type":"result","is_error":false,"result":"from claude","session_id":"S1"}`
	case tool == "agy" && ok:
		out = `{"conversation_id":"A1","status":"SUCCESS","response":"from agy"}`
	default:
		out = `{"type":"error","message":"usage limit"}`
	}
	script := "#!/bin/sh\ncat >/dev/null\n"
	if touch != "" {
		script += "touch " + touch + "\n"
	}
	script += "cat <<'EOF'\n" + out + "\nEOF\n"
	if !ok {
		script += "exit 1\n"
	}
	p := filepath.Join(t.TempDir(), tool)
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func runSeat(t *testing.T, args ...string) (int, string, []Record) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "seat.jsonl")
	var out, errb bytes.Buffer
	code, err := run(append(args, "--log", logPath), strings.NewReader("brief"), &out, &errb)
	if err != nil {
		t.Fatalf("seat 出错：%v（%s）", err, errb.String())
	}
	var recs []Record
	if b, err := os.ReadFile(logPath); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			var r Record
			if json.Unmarshal([]byte(line), &r) == nil {
				recs = append(recs, r)
			}
		}
	}
	return code, out.String(), recs
}

func TestFallsBackInOrderAndRecordsPins(t *testing.T) {
	t.Setenv("PSTACK_SEAT_CODEX", fakeCLI(t, "codex", false, ""))
	t.Setenv("PSTACK_SEAT_AGY", fakeCLI(t, "agy", true, ""))
	code, out, recs := runSeat(t, "--from", "claude-code", "--seat", "codex-astra-high", "--role", "judge", "--cwd", t.TempDir())
	if code != 0 || out != "from agy" {
		t.Fatalf("Codex 失败后应退到 agy：code=%d out=%q", code, out)
	}
	if len(recs) != 2 || recs[0].OK || !recs[1].OK || !recs[1].Fallback || recs[1].Model != "gemini-4-hydrogen-high" || recs[1].Session != "A1" {
		t.Fatalf("记录应先失败一行、再成功一行并带上当时的模型与会话号：%+v", recs)
	}
}

func TestAllSeatsDownNamesTheNativeType(t *testing.T) {
	t.Setenv("PSTACK_SEAT_CLAUDE", fakeCLI(t, "claude", false, ""))
	t.Setenv("PSTACK_SEAT_AGY", fakeCLI(t, "agy", false, ""))
	code, out, _ := runSeat(t, "--from", "codex", "--seat", "claude-opus-high", "--role", "check", "--cwd", t.TempDir())
	if code != exitUnavailable || !strings.HasPrefix(out, "SEAT_UNAVAILABLE") || !strings.Contains(out, "pstack-panel-alt") {
		t.Fatalf("全部失败时应提示改派本工具子代理：code=%d out=%q", code, out)
	}
}

func TestWriteSeatThatEditedThenFailedDoesNotFallBack(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PSTACK_SEAT_CODEX", fakeCLI(t, "codex", false, filepath.Join(dir, "half-done")))
	t.Setenv("PSTACK_SEAT_AGY", fakeCLI(t, "agy", true, ""))
	code, out, recs := runSeat(t, "--from", "claude-code", "--seat", "codex-sol-high", "--role", "review", "--write", "--cwd", dir)
	if code != exitDirty || !strings.HasPrefix(out, "SEAT_FAILED_AFTER_EDIT") || len(recs) != 1 {
		t.Fatalf("改过文件后失败不应换席位：code=%d out=%q recs=%d", code, out, len(recs))
	}
}

func TestRefusesASeatFromTheCallersOwnVendor(t *testing.T) {
	var out, errb bytes.Buffer
	code, err := run([]string{"--from", "codex", "--seat", "codex-sol-high", "--role", "review", "--cwd", t.TempDir()},
		strings.NewReader("brief"), &out, &errb)
	if code != 2 || err == nil {
		t.Fatalf("调回本家的席位应拒绝：code=%d err=%v", code, err)
	}
}

func TestCodexReconnectThenSuccessIsNotAFailure(t *testing.T) {
	p := filepath.Join(t.TempDir(), "codex")
	script := "#!/bin/sh\ncat >/dev/null\ncat <<'EOF2'\n" +
		`{"type":"thread.started","thread_id":"T9"}` + "\n" +
		`{"type":"error","message":"Reconnecting... 1/5"}` + "\n" +
		`{"type":"item.completed","item":{"type":"agent_message","text":"recovered"}}` + "\nEOF2\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PSTACK_SEAT_CODEX", p)
	code, out, recs := runSeat(t, "--from", "antigravity", "--seat", "codex-sol-high", "--role", "review", "--cwd", t.TempDir())
	if code != 0 || out != "recovered" || len(recs) != 1 || !recs[0].OK {
		t.Fatalf("重连后拿到回复不应换席位：code=%d out=%q recs=%+v", code, out, recs)
	}
}
