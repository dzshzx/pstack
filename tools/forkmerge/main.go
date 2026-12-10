// forkmerge 是合并上游 pstack 时给 SKILL.md 用的 Git 合并驱动。
//
// 本 fork 把每个技能 frontmatter 的 description 换成了中文，上游一改 description 就会和我们冲突。
// 驱动先把基线与上游两侧的 description 换成我们这一侧的，再交给 git merge-file 做普通三方合并：
// description 永远保留我们的中文，其余内容照常合并、照常报冲突。上游改了 description 时在标准错误
// 输出提示，提醒人工核对中文简介是否需要跟着改。
//
// 用法（.gitattributes 已为 skills/*/SKILL.md 指定 merge=pstack-skill）：
//
//	git -c merge.pstack-skill.driver='go -C tools/forkmerge run . %O %A %B %L %P' merge upstream/main
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func main() {
	code, err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "forkmerge:", err)
		os.Exit(2)
	}
	os.Exit(code)
}

// run 返回 git merge-file 的退出码：0 为干净合并，正数为冲突块数。
func run(args []string) (int, error) {
	if len(args) != 5 {
		return 0, fmt.Errorf("需要 5 个参数 %%O %%A %%B %%L %%P，实际 %d 个", len(args))
	}
	basePath, oursPath, theirsPath, marker, name := args[0], args[1], args[2], args[3], args[4]
	read := func(p string) ([]byte, error) { return os.ReadFile(p) }
	base, err := read(basePath)
	if err != nil {
		return 0, err
	}
	ours, err := read(oursPath)
	if err != nil {
		return 0, err
	}
	theirs, err := read(theirsPath)
	if err != nil {
		return 0, err
	}
	desc, ok := description(ours)
	if ok {
		if old, ok := description(base); ok {
			if now, ok := description(theirs); ok && !bytes.Equal(old, now) {
				fmt.Fprintf(os.Stderr, "forkmerge: 上游改了 %s 的 description，已保留中文版；请核对中文简介是否要跟着改：\n%s", name, now)
			}
		}
		base = withDescription(base, desc)
		theirs = withDescription(theirs, desc)
	}
	dir, err := os.MkdirTemp("", "forkmerge-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	b, t := dir+"/base", dir+"/theirs"
	if err := os.WriteFile(b, base, 0o600); err != nil {
		return 0, err
	}
	if err := os.WriteFile(t, theirs, 0o600); err != nil {
		return 0, err
	}
	cmd := exec.Command("git", "merge-file", "--marker-size="+marker,
		"-L", "ours", "-L", "base", "-L", "upstream", oursPath, b, t)
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() > 0 && ee.ExitCode() < 128 {
		return ee.ExitCode(), nil
	}
	return 0, err
}

// fieldSpan 找出 frontmatter 里顶层 description 字段占的字节区间（含多行块标量的续行）。
func fieldSpan(doc []byte) (start, end int, ok bool) {
	lines := strings.SplitAfter(string(doc), "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], "\r\n") != "---" {
		return 0, 0, false
	}
	pos := len(lines[0])
	start = -1
	for _, line := range lines[1:] {
		bare := strings.TrimRight(line, "\r\n")
		if start >= 0 {
			// 续行是缩进行或块标量里的空行；碰到下一个顶层键或 frontmatter 结束就停。
			if bare == "" || bare[0] == ' ' || bare[0] == '\t' {
				pos += len(line)
				continue
			}
			return start, pos, true
		}
		if bare == "---" {
			return 0, 0, false
		}
		if strings.HasPrefix(bare, "description:") {
			start = pos
		}
		pos += len(line)
	}
	return 0, 0, false
}

func description(doc []byte) ([]byte, bool) {
	s, e, ok := fieldSpan(doc)
	if !ok {
		return nil, false
	}
	return doc[s:e], true
}

func withDescription(doc, desc []byte) []byte {
	s, e, ok := fieldSpan(doc)
	if !ok {
		return doc
	}
	out := append([]byte{}, doc[:s]...)
	out = append(out, desc...)
	return append(out, doc[e:]...)
}
