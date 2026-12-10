package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const base = `---
name: arena
description: "Spawn N candidates."
disable-model-invocation: true
---

# Arena

Line one.

Keep a.
Keep b.
Keep c.

Line two.
`

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func merge(t *testing.T, b, o, u string) (string, int) {
	t.Helper()
	dir := t.TempDir()
	bp, op, up := write(t, dir, "b", b), write(t, dir, "o", o), write(t, dir, "u", u)
	code, err := run([]string{bp, op, up, "7", "skills/arena/SKILL.md"})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(op)
	return string(got), code
}

func TestKeepsOurDescriptionAndMergesBody(t *testing.T) {
	ours := strings.Replace(base, `"Spawn N candidates."`, `"同题多路并行实现"`, 1)
	ours = strings.Replace(ours, "Line one.", "Line one, ours.", 1)
	upstream := strings.Replace(base, `"Spawn N candidates."`, ">-\n  Spawn N parallel candidates\n  and graft.", 1)
	upstream = strings.Replace(upstream, "Line two.", "Line two, upstream.", 1)
	got, code := merge(t, base, ours, upstream)
	if code != 0 {
		t.Fatalf("应干净合并，冲突 %d 处：\n%s", code, got)
	}
	want := strings.Replace(ours, "Line two.", "Line two, upstream.", 1)
	if got != want {
		t.Fatalf("合并结果不对：\n%s\n期望：\n%s", got, want)
	}
}

func TestBodyConflictStillReported(t *testing.T) {
	ours := strings.Replace(base, "Line one.", "Line one, ours.", 1)
	upstream := strings.Replace(base, "Line one.", "Line one, upstream.", 1)
	got, code := merge(t, base, ours, upstream)
	if code == 0 || !strings.Contains(got, "<<<<<<< ours") {
		t.Fatalf("正文冲突应照常报出，得到 code=%d：\n%s", code, got)
	}
}

// 不经驱动时同样的改动会冲突，证明驱动确有作用。
func TestPlainMergeConflictsWithoutDriver(t *testing.T) {
	dir := t.TempDir()
	ours := strings.Replace(base, `"Spawn N candidates."`, `"同题多路并行实现"`, 1)
	upstream := strings.Replace(base, `"Spawn N candidates."`, `"Spawn many."`, 1)
	op := write(t, dir, "o", ours)
	err := exec.Command("git", "merge-file", op, write(t, dir, "b", base), write(t, dir, "u", upstream)).Run()
	if err == nil {
		t.Fatal("对照组应冲突")
	}
	if _, code := merge(t, base, ours, upstream); code != 0 {
		t.Fatalf("经驱动应干净合并，冲突 %d 处", code)
	}
}
