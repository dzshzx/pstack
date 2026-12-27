// seat 把 pstack 的跨厂商席位交给另一家的命令行：按 seats.json 的模型与档位调用，
// 拿不到结果时按退路顺序换下一席；每试一席在 ~/.local/state/pstack/seat.jsonl 记一行，供 routecheck 核对。
//
// 用法：go -C <poteto-mode>/harness/seat run . --from <claude-code|codex|antigravity> --seat <席位> --role <用途> --cwd <目录> [--write] < 提示词
// 标准输出：拿到结果时是被调一方的最终回复；全部席位不可用时以 SEAT_UNAVAILABLE 开头，写明改派的子代理类型；
// 可写席位改过文件后失败时以 SEAT_FAILED_AFTER_EDIT 开头，不再换席位。go run 会把非零退出码统一改成 1，
// 调用方按标准输出的开头判断，不按退出码。
package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

//go:embed seats.json
var embeddedSeats []byte

type Seat struct {
	Tool   string `json:"tool"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

type Table struct {
	Seats    map[string]Seat                `json:"seats"`
	Fallback map[string]map[string][]string `json:"fallback"`
	Native   map[string]string              `json:"native"`
}

// Record 与 routecheck 的 SeatRecord 同一格式。
type Record struct {
	Time     time.Time `json:"time"`
	From     string    `json:"from"`
	Parent   string    `json:"parent"`
	Role     string    `json:"role"`
	Asked    string    `json:"asked"`
	Seat     string    `json:"seat"`
	Model    string    `json:"model"`
	Effort   string    `json:"effort"`
	Session  string    `json:"session"`
	OK       bool      `json:"ok"`
	Failure  string    `json:"failure,omitempty"`
	Fallback bool      `json:"fallback"`
}

// 各家命令行的程序名，可用环境变量换成别的程序（故障注入用）。
var binEnv = map[string]string{"codex": "PSTACK_SEAT_CODEX", "claude": "PSTACK_SEAT_CLAUDE", "agy": "PSTACK_SEAT_AGY"}

const (
	exitUnavailable = 3
	exitDirty       = 4
)

// vendor 是调用方工具对应的命令行；席位不能调回自己这一家。
var vendor = map[string]string{"claude-code": "claude", "codex": "codex", "antigravity": "agy"}

func main() {
	code, err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "seat:", err)
	}
	os.Exit(code)
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet("seat", flag.ContinueOnError)
	from := fs.String("from", "", "调用方工具：claude-code、codex 或 antigravity")
	asked := fs.String("seat", "", "席位名，见 seats.json")
	role := fs.String("role", "", "用途：arena、review、judge、check、eval")
	write := fs.Bool("write", false, "允许在 --cwd 里改文件（赛马候选、评审对手）；默认只读")
	cwd := fs.String("cwd", "", "被调一方的工作目录（必填；go -C 会改掉当前目录）")
	timeout := fs.Duration("timeout", 40*time.Minute, "单个席位的时限")
	seatsPath := fs.String("seats", "", "改用另一份席位表（默认内嵌的 seats.json）")
	logPath := fs.String("log", filepath.Join(home, ".local/state/pstack/seat.jsonl"), "调用记录")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	raw := embeddedSeats
	if *seatsPath != "" {
		b, err := os.ReadFile(*seatsPath)
		if err != nil {
			return 2, err
		}
		raw = b
	}
	var tab Table
	if err := json.Unmarshal(raw, &tab); err != nil {
		return 2, fmt.Errorf("席位表：%w", err)
	}
	if _, ok := tab.Native[*from]; !ok {
		return 2, fmt.Errorf("--from 只能是 claude-code、codex 或 antigravity")
	}
	if s, ok := tab.Seats[*asked]; !ok {
		return 2, fmt.Errorf("没有席位 %q", *asked)
	} else if s.Tool == vendor[*from] {
		return 2, fmt.Errorf("席位 %s 与调用方同属 %s，跨厂商席位要调另一家", *asked, s.Tool)
	}
	if *role == "" {
		return 2, errors.New("缺 --role")
	}
	if *cwd == "" {
		return 2, errors.New("缺 --cwd")
	}
	prompt, err := io.ReadAll(stdin)
	if err != nil || len(bytes.TrimSpace(prompt)) == 0 {
		return 2, errors.New("提示词从标准输入读入，不能为空")
	}

	before := treeState(*cwd)
	chain := append([]string{*asked}, tab.Fallback[*from][*asked]...)
	for i, name := range chain {
		s, ok := tab.Seats[name]
		if !ok {
			return 2, fmt.Errorf("退路里的席位 %q 不在席位表里", name)
		}
		rec := Record{Time: time.Now().UTC(), From: *from, Parent: parentSession(*from), Role: *role, Asked: *asked,
			Seat: name, Model: s.Model, Effort: s.Effort, Fallback: i > 0}
		out, session, err := call(s, string(prompt), *cwd, *write, *timeout)
		rec.Session = session
		if err == nil {
			rec.OK = true
			appendRecord(*logPath, rec, stderr)
			fmt.Fprintf(stderr, "seat: %s 完成（%s %s %s，会话 %s）\n", name, s.Tool, s.Model, s.Effort, session)
			if i > 0 {
				fmt.Fprintf(stderr, "seat: 原席位 %s 不可用，已按退路改用 %s；回复里要写明\n", *asked, name)
			}
			fmt.Fprint(stdout, out)
			return 0, nil
		}
		rec.Failure = err.Error()
		appendRecord(*logPath, rec, stderr)
		fmt.Fprintf(stderr, "seat: %s 失败：%s\n", name, err)
		// 可写席位失败前可能已改了目录；交给下一席会叠在半成品上，改动也说不清出自哪一席。
		if *write && treeState(*cwd) != before {
			fmt.Fprintf(stdout, "SEAT_FAILED_AFTER_EDIT: %s 改了 %s 里的文件后失败，没有换席位。先查看或还原这些改动，再决定是否重跑。\n", name, *cwd)
			return exitDirty, nil
		}
	}
	native := tab.Native[*from]
	fmt.Fprintf(stdout, "SEAT_UNAVAILABLE: 跨厂商席位全部不可用。改派本工具的 %s 子代理做这一席，并在回复里写一行说明。\n", native)
	return exitUnavailable, nil
}

// parentSession 按调用方工具取它的会话号；嵌套调用时外层工具的变量也在环境里，所以只看调用方自己那个。
// Codex 的命令环境里没有会话号，留空。
func parentSession(from string) string {
	return os.Getenv(map[string]string{"claude-code": "CLAUDE_CODE_SESSION_ID", "antigravity": "ANTIGRAVITY_CONVERSATION_ID"}[from])
}

func bin(tool string) string {
	if v := os.Getenv(binEnv[tool]); v != "" {
		return v
	}
	return tool
}

// call 调一家命令行跑完一席，返回最终回复与会话号；拿不到非空回复即算失败。
func call(s Seat, prompt, cwd string, write bool, timeout time.Duration) (string, string, error) {
	var args []string
	stdin := prompt
	switch s.Tool {
	case "codex":
		sandbox := "read-only"
		if write {
			sandbox = "workspace-write"
		}
		// cmd.Dir 已切入 cwd，传 -C . 避免相对 --cwd 被双重解析，也不依赖 os.Getwd() 或提前折叠 <symlink>/..。
		args = []string{"exec", "--skip-git-repo-check", "--json", "-m", s.Model,
			"-c", "model_reasoning_effort=" + s.Effort, "--sandbox", sandbox, "-C", ".", "-"}
	case "claude":
		args = []string{"-p", "--model", s.Model, "--effort", s.Effort, "--output-format", "json"}
		if write {
			args = append(args, "--permission-mode", "bypassPermissions")
		} else {
			// 只读席位只放行读文件与只读的 git 命令；-p 模式下未放行的工具直接拒绝，不会弹确认。
			args = append(args, "--permission-mode", "default", "--allowedTools", readOnlyClaudeTools)
		}
	case "agy":
		// agy 的 -p 必须放在最后，紧跟提示词；它不从标准输入读提示词。
		args = []string{"--model", s.Model, "--effort", s.Effort, "--output-format", "json"}
		if write {
			args = append(args, "--dangerously-skip-permissions")
		} else {
			args = append(args, "--sandbox")
		}
		args = append(args, "-p", prompt)
		stdin = ""
	default:
		return "", "", fmt.Errorf("未知工具 %q", s.Tool)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin(s.Tool), args...)
	cmd.Dir = cwd
	cmd.Env = cleanChildEnv(os.Environ(), runtime.GOROOT(), cwd)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	runErr := cmd.Run()
	text, session, parseErr := parse(s.Tool, out.Bytes())
	switch {
	case ctx.Err() != nil:
		return "", session, fmt.Errorf("超过时限 %s", timeout)
	case parseErr != nil:
		return "", session, parseErr
	case runErr != nil:
		return "", session, fmt.Errorf("%v：%s", runErr, lastLine(errb.String()))
	case strings.TrimSpace(text) == "":
		return "", session, errors.New("回复为空")
	}
	return text, session, nil
}

// cleanChildEnv 剥离 go run 与工具链切换注入的 GOROOT 及 PATH 头部对应的 Go 工具链 bin 项，
// 使子进程在 --cwd 仓按目标 go.mod 经正常 PATH 自选工具链，同时绝不删空或降级用户主用 Go。
func cleanChildEnv(env []string, runtimeGOROOT, cwd string) []string {
	return cleanChildEnvWithProbe(env, runtimeGOROOT, cwd, defaultHasGoInPath)
}

var standardSystemBinDirs = []string{
	"/bin",
	"/sbin",
	"/usr/bin",
	"/usr/sbin",
	"/usr/local/bin",
	"/usr/local/sbin",
}

type binSet struct {
	resolved map[string]struct{}
	fallback map[string]struct{}
}

func newBinSet() *binSet {
	return &binSet{
		resolved: make(map[string]struct{}),
		fallback: make(map[string]struct{}),
	}
}

func (b *binSet) len() int {
	return len(b.resolved) + len(b.fallback)
}

func (b *binSet) contains(canon string, resolved bool) bool {
	if resolved {
		_, ok := b.resolved[canon]
		return ok
	}
	_, ok := b.fallback[canon]
	return ok
}

func systemBinDirSet() map[string]struct{} {
	dirs := make(map[string]struct{}, len(standardSystemBinDirs)*2)
	for _, d := range standardSystemBinDirs {
		dirs[d] = struct{}{}
		if resolved, err := filepath.EvalSymlinks(d); err == nil && resolved != "" {
			dirs[filepath.Clean(resolved)] = struct{}{}
		}
	}
	return dirs
}

func joinRaw(base, elem string) string {
	if base == "" {
		return elem
	}
	sep := string(os.PathSeparator)
	trimmed := strings.TrimRight(base, sep)
	if trimmed == "" {
		return sep + elem
	}
	return trimmed + sep + elem
}

type pathResolver struct {
	getwd func() (string, error)
}

func (r pathResolver) getwdFunc() func() (string, error) {
	if r.getwd != nil {
		return r.getwd
	}
	return os.Getwd
}

// anchorRaw 将相对 raw 经 cwd（空或相对时结合 getwd）锚定为绝对原始路径；
// 全程使用 joinRaw 而非 filepath.Abs/filepath.Join，避免提前词法折叠 <symlink>/..。
// 当 raw 为空，或相对路径需要 getwd 但其失败或返回非绝对路径时返回 ("", false)（fail-closed）。
func (r pathResolver) anchorRaw(raw, cwd string) (string, bool) {
	if raw == "" {
		return "", false
	}
	if filepath.IsAbs(raw) {
		return raw, true
	}
	base := cwd
	if base == "" {
		wd, err := r.getwdFunc()()
		if err != nil || !filepath.IsAbs(wd) {
			return "", false
		}
		base = wd
	} else if !filepath.IsAbs(base) {
		wd, err := r.getwdFunc()()
		if err != nil || !filepath.IsAbs(wd) {
			return "", false
		}
		base = joinRaw(wd, base)
	}
	return joinRaw(base, raw), true
}

func hasDotDotSegment(p string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func canonicalAnchored(probe string) (string, bool) {
	if !filepath.IsAbs(probe) {
		return "", false
	}
	if resolved, err := filepath.EvalSymlinks(probe); err == nil && resolved != "" {
		clean := filepath.Clean(resolved)
		if filepath.IsAbs(clean) {
			return clean, true
		}
		return "", false
	}
	return filepath.Clean(probe), false
}

// canonicalPath 优先按 POSIX 语义对未词法清理的原始路径调用 EvalSymlinks，
// 仅在 EvalSymlinks 失败时回退 filepath.Clean，避免提前折叠 <symlink>/..；
// 无法锚定为绝对路径时返回 ("", false)。
func (r pathResolver) canonicalPath(raw, cwd string) (string, bool) {
	probe, ok := r.anchorRaw(raw, cwd)
	if !ok {
		return "", false
	}
	return canonicalAnchored(probe)
}

func isProtectedDir(clean string, sysDirs map[string]struct{}) bool {
	if clean == "" || clean == "." || !filepath.IsAbs(clean) || filepath.Dir(clean) == clean {
		return true
	}
	if _, ok := sysDirs[clean]; ok {
		return true
	}
	if base := filepath.Base(clean); base == "bin" || base == "sbin" {
		parent := filepath.Dir(clean)
		if filepath.Dir(parent) == parent {
			return true
		}
	}
	return false
}

func (r pathResolver) isSystemBinDir(raw, cwd string, sysDirs map[string]struct{}) bool {
	if raw == "" || raw == "." {
		return true
	}
	probe, ok := r.anchorRaw(raw, cwd)
	if !ok {
		return true
	}
	canon, resolved := canonicalAnchored(probe)
	if isProtectedDir(canon, sysDirs) {
		return true
	}
	if !resolved {
		return false
	}
	if !hasDotDotSegment(probe) && isProtectedDir(filepath.Clean(probe), sysDirs) {
		return true
	}
	return false
}

func isSystemBinDir(raw, cwd string, sysDirs map[string]struct{}) bool {
	return (pathResolver{getwd: os.Getwd}).isSystemBinDir(raw, cwd, sysDirs)
}

func cleanChildEnvWithProbe(env []string, runtimeGOROOT, cwd string, hasGoInPath func([]string) bool) []string {
	return (pathResolver{getwd: os.Getwd}).cleanChildEnv(env, runtimeGOROOT, cwd, hasGoInPath)
}

func (r pathResolver) cleanChildEnv(env []string, runtimeGOROOT, cwd string, hasGoInPath func([]string) bool) []string {
	if hasGoInPath == nil {
		hasGoInPath = defaultHasGoInPath
	}
	sysDirs := systemBinDirSet()
	stripBins := newBinSet()
	hasAnyGOROOT := runtimeGOROOT != ""

	addBin := func(rawBin string) bool {
		if r.isSystemBinDir(rawBin, "", sysDirs) {
			return true
		}
		canon, ok := r.canonicalPath(rawBin, "")
		if isProtectedDir(canon, sysDirs) {
			return true
		}
		if ok {
			stripBins.resolved[canon] = struct{}{}
			return true
		}
		stripBins.fallback[canon] = struct{}{}
		return false
	}
	addRoot := func(root string) {
		if root == "" || root == "." {
			return
		}
		canonRoot, rootOK := r.canonicalPath(root, "")
		if canonRoot == "" || canonRoot == "." || !filepath.IsAbs(canonRoot) || filepath.Dir(canonRoot) == canonRoot {
			return
		}
		if rootOK {
			if addBin(joinRaw(canonRoot, "bin")) {
				return
			}
			if !hasDotDotSegment(root) {
				addBin(joinRaw(root, "bin"))
			}
			return
		}
		addBin(joinRaw(root, "bin"))
	}
	addRoot(runtimeGOROOT)

	lastPathIdx := -1
	for i, kv := range env {
		if v, ok := strings.CutPrefix(kv, "GOROOT="); ok {
			if v != "" {
				hasAnyGOROOT = true
				addRoot(v)
			}
		} else if strings.HasPrefix(kv, "PATH=") {
			lastPathIdx = i
		}
	}

	allowDistFallback := stripBins.len() == 0 && !hasAnyGOROOT
	out := make([]string, 0, len(env))
	for i, kv := range env {
		if strings.HasPrefix(kv, "GOROOT=") {
			continue
		}
		if rawPath, ok := strings.CutPrefix(kv, "PATH="); ok {
			if i != lastPathIdx {
				continue
			}
			if cleaned, keep := r.filterChildPath(rawPath, stripBins, allowDistFallback, cwd, sysDirs, hasGoInPath); keep {
				out = append(out, "PATH="+cleaned)
			}
			continue
		}
		out = append(out, kv)
	}
	return out
}

func (r pathResolver) filterChildPath(rawPath string, stripBins *binSet, allowDistFallback bool, cwd string, sysDirs map[string]struct{}, hasGoInPath func([]string) bool) (string, bool) {
	if rawPath == "" {
		return "", true
	}
	if hasGoInPath == nil {
		hasGoInPath = defaultHasGoInPath
	}
	parts := filepath.SplitList(rawPath)
	i := 0
	for i < len(parts) {
		entry := parts[i]
		var matched bool
		if i == 0 {
			matched = r.isHeadGoInjection(entry, stripBins, allowDistFallback, cwd, sysDirs)
		} else {
			matched = r.isNestedToolchainInjection(entry, cwd, sysDirs)
		}
		if !matched {
			break
		}
		rest := parts[i+1:]
		if !r.pathEntryInList(entry, rest, cwd) && (len(rest) == 0 || !hasGoInPath(rest)) {
			break
		}
		i++
	}
	kept := parts[i:]
	if len(kept) == 0 {
		return "", false
	}
	if len(kept) == 1 && kept[0] == "" {
		return ".", true
	}
	return strings.Join(kept, string(os.PathListSeparator)), true
}

func (r pathResolver) isHeadGoInjection(entry string, stripBins *binSet, allowDistFallback bool, cwd string, sysDirs map[string]struct{}) bool {
	if entry == "" || r.isSystemBinDir(entry, cwd, sysDirs) {
		return false
	}
	canon, resolved := r.canonicalPath(entry, cwd)
	if canon == "" {
		return false
	}
	if stripBins != nil && stripBins.contains(canon, resolved) {
		return true
	}
	if isGoToolchainCacheBin(canon) {
		return true
	}
	if allowDistFallback {
		return r.isGoDistBin(entry, cwd, sysDirs)
	}
	return false
}

func (r pathResolver) isNestedToolchainInjection(entry, cwd string, sysDirs map[string]struct{}) bool {
	if entry == "" || r.isSystemBinDir(entry, cwd, sysDirs) {
		return false
	}
	canon, _ := r.canonicalPath(entry, cwd)
	if canon == "" {
		return false
	}
	return isGoToolchainCacheBin(canon)
}

func isGoToolchainCacheBin(clean string) bool {
	if !filepath.IsAbs(clean) {
		return false
	}
	slash := filepath.ToSlash(clean)
	// 匹配 Go 工具链缓存目录：.../golang.org/toolchain@<ver>/bin
	if path.Base(slash) != "bin" {
		return false
	}
	parent := path.Dir(slash)
	base := path.Base(parent)
	return strings.HasPrefix(base, "toolchain@") && len(base) > len("toolchain@") &&
		path.Base(path.Dir(parent)) == "golang.org"
}

// isGoDistBin 判断目录是否为 Go 发行根下的 bin 目录（<goroot>/bin 含可执行 go 且上级存在 pkg/tool 目录），
// 仅用于 -trimpath 且无工具链切换、无 GOROOT 时对 PATH[0] 的回退识别。
func (r pathResolver) isGoDistBin(dir, cwd string, sysDirs map[string]struct{}) bool {
	if r.isSystemBinDir(dir, cwd, sysDirs) {
		return false
	}
	canon, ok := r.canonicalPath(dir, cwd)
	if !ok || canon == "" || isProtectedDir(canon, sysDirs) || filepath.Base(canon) != "bin" {
		return false
	}
	parent := filepath.Dir(canon)
	if parent == canon || filepath.Dir(parent) == parent {
		return false
	}
	if !isExecutableFile(filepath.Join(canon, "go")) {
		return false
	}
	info, err := os.Stat(filepath.Join(parent, "pkg", "tool"))
	return err == nil && info.IsDir()
}

func isGoDistBin(dir, cwd string, sysDirs map[string]struct{}) bool {
	return (pathResolver{getwd: os.Getwd}).isGoDistBin(dir, cwd, sysDirs)
}

func isExecutableFile(p string) bool {
	if p == "" {
		return false
	}
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	if !strings.ContainsRune(p, os.PathSeparator) {
		p = "." + string(os.PathSeparator) + p
	}
	_, err = exec.LookPath(p)
	return err == nil
}

func defaultHasGoInPath(dirs []string) bool {
	for _, dir := range dirs {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		if isExecutableFile(joinRaw(dir, "go")) {
			return true
		}
	}
	return false
}

func (r pathResolver) pathEntryInList(entry string, list []string, cwd string) bool {
	if entry == "" {
		return false
	}
	entryAbs := filepath.IsAbs(entry)
	canonEntry, entryOK := r.canonicalPath(entry, cwd)
	if canonEntry == "" {
		return false
	}
	for _, cand := range list {
		if cand == "" {
			continue
		}
		if entryAbs && !filepath.IsAbs(cand) {
			continue
		}
		canonCand, candOK := r.canonicalPath(cand, cwd)
		if canonCand == "" || entryOK != candOK {
			continue
		}
		if canonCand == canonEntry {
			return true
		}
	}
	return false
}

func pathEntryInList(entry string, list []string, cwd string) bool {
	return (pathResolver{getwd: os.Getwd}).pathEntryInList(entry, list, cwd)
}

// parse 从各家的 JSON 输出取最终回复与会话号；输出里报了错就返回错误。
func parse(tool string, out []byte) (string, string, error) {
	switch tool {
	case "codex":
		var text, session, failure, lastErr string
		sc := bufio.NewScanner(bytes.NewReader(out))
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			var ev struct {
				Type     string `json:"type"`
				ThreadID string `json:"thread_id"`
				Message  string `json:"message"`
				Error    struct {
					Message string `json:"message"`
				} `json:"error"`
				Item struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"item"`
			}
			if json.Unmarshal(sc.Bytes(), &ev) != nil {
				continue
			}
			switch ev.Type {
			case "thread.started":
				session = ev.ThreadID
			case "item.completed":
				if ev.Item.Type == "agent_message" {
					text = ev.Item.Text
				}
			case "turn.failed":
				failure = ev.Error.Message
			case "error":
				// 重连等过程中的报错也走这个事件；只有最后没拿到回复时才算失败原因。
				lastErr = ev.Message
			}
		}
		if failure != "" {
			return "", session, errors.New(failure)
		}
		if text == "" && lastErr != "" {
			return "", session, errors.New(lastErr)
		}
		return text, session, nil
	case "claude":
		var r struct {
			IsError   bool   `json:"is_error"`
			Result    string `json:"result"`
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(lastJSON(out), &r) != nil {
			return "", "", fmt.Errorf("看不懂输出：%s", lastLine(string(out)))
		}
		if r.IsError {
			return "", r.SessionID, errors.New(lastLine(r.Result))
		}
		return r.Result, r.SessionID, nil
	case "agy":
		var r struct {
			ConversationID string `json:"conversation_id"`
			Status         string `json:"status"`
			Response       string `json:"response"`
			Error          string `json:"error"`
		}
		if json.Unmarshal(lastJSON(out), &r) != nil {
			return "", "", fmt.Errorf("看不懂输出：%s", lastLine(string(out)))
		}
		if r.Status != "SUCCESS" {
			return "", r.ConversationID, fmt.Errorf("状态 %s：%s", r.Status, lastLine(r.Error+" "+r.Response))
		}
		return r.Response, r.ConversationID, nil
	}
	return "", "", fmt.Errorf("未知工具 %q", tool)
}

// lastJSON 取输出里最后一个以 { 开头的行（各家偶尔在 JSON 前打提示行）。
func lastJSON(out []byte) []byte {
	lines := bytes.Split(bytes.TrimSpace(out), []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if bytes.HasPrefix(bytes.TrimSpace(lines[i]), []byte("{")) {
			return lines[i]
		}
	}
	return out
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	l := strings.TrimSpace(lines[len(lines)-1])
	if len(l) > 300 {
		l = l[:300]
	}
	return l
}

// appendRecord 记一行调用记录；写不进去时在标准错误提示，routecheck 会因此看不到这次调用。
func appendRecord(path string, r Record, stderr io.Writer) {
	b, _ := json.Marshal(r)
	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		var f *os.File
		if f, err = os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_, err = f.Write(append(b, '\n'))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "seat: 调用记录没写进 %s：%v\n", path, err)
	}
}

const readOnlyClaudeTools = "Read,Grep,Glob,Bash(git diff:*),Bash(git show:*),Bash(git log:*),Bash(git status:*),Bash(ls:*)"

// treeState 给目录做指纹：git 工作区取提交与未提交改动，其他目录取每个文件的路径、大小与修改时间。
func treeState(dir string) string {
	if head, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output(); err == nil {
		st, _ := exec.Command("git", "-C", dir, "status", "--porcelain=v1", "-uall").Output()
		return string(head) + string(st)
	}
	var b strings.Builder
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			fmt.Fprintf(&b, "%s %d %d\n", p, info.Size(), info.ModTime().UnixNano())
		}
		return nil
	})
	return b.String()
}
