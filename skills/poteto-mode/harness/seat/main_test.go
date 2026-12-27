package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func envEntries(env []string, key string) []string {
	prefix := key + "="
	var vals []string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, prefix); ok {
			vals = append(vals, v)
		}
	}
	return vals
}

func readFileString(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", p, err)
	}
	return string(b)
}

func makeExecutable(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func makeFakeGoDist(t *testing.T, root string) string {
	t.Helper()
	binDir := filepath.Join(root, "bin")
	makeExecutable(t, filepath.Join(binDir, "go"))
	if err := os.MkdirAll(filepath.Join(root, "pkg", "tool"), 0o755); err != nil {
		t.Fatal(err)
	}
	return binDir
}

func realDirPath(t *testing.T, dir string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("解析目录 %q 失败：%v", dir, err)
	}
	return filepath.Clean(resolved)
}

func writeEnvDumpCodex(t *testing.T) string {
	t.Helper()
	scriptPath := filepath.Join(t.TempDir(), "codex")
	script := "#!/bin/sh\n" +
		"cd_arg=\"\"\n" +
		"has_cd=0\n" +
		"while [ \"$#\" -gt 0 ]; do\n" +
		"	case \"$1\" in\n" +
		"		-C|--cd)\n" +
		"			if [ \"$#\" -lt 2 ]; then\n" +
		"				printf 'codex: missing argument for %s\\n' \"$1\" >&2\n" +
		"				exit 2\n" +
		"			fi\n" +
		"			cd_arg=\"$2\"\n" +
		"			has_cd=1\n" +
		"			shift 2\n" +
		"			;;\n" +
		"		--cd=*)\n" +
		"			cd_arg=\"${1#--cd=}\"\n" +
		"			has_cd=1\n" +
		"			shift\n" +
		"			;;\n" +
		"		-C=*)\n" +
		"			cd_arg=\"${1#-C=}\"\n" +
		"			has_cd=1\n" +
		"			shift\n" +
		"			;;\n" +
		"		-C?*)\n" +
		"			cd_arg=\"${1#-C}\"\n" +
		"			has_cd=1\n" +
		"			shift\n" +
		"			;;\n" +
		"		-m|-c|--sandbox)\n" +
		"			if [ \"$#\" -lt 2 ]; then\n" +
		"				printf 'codex: missing argument for %s\\n' \"$1\" >&2\n" +
		"				exit 2\n" +
		"			fi\n" +
		"			shift 2\n" +
		"			;;\n" +
		"		--)\n" +
		"			shift\n" +
		"			break\n" +
		"			;;\n" +
		"		*)\n" +
		"			shift\n" +
		"			;;\n" +
		"	esac\n" +
		"done\n" +
		"while IFS= read -r line || [ -n \"$line\" ]; do :; done\n" +
		"if [ \"$has_cd\" -eq 1 ]; then\n" +
		"	if [ -z \"$cd_arg\" ]; then\n" +
		"		printf 'codex: empty -C argument\\n' >&2\n" +
		"		exit 2\n" +
		"	fi\n" +
		"	cd -- \"$cd_arg\" || {\n" +
		"		printf 'codex: cannot cd to %s\\n' \"$cd_arg\" >&2\n" +
		"		exit 2\n" +
		"	}\n" +
		"fi\n" +
		"printf '%s' \"$cd_arg\" >\"$PSTACK_TEST_DUMP_DIR/cd_arg\"\n" +
		"printf '%s' \"$(pwd -P)\" >\"$PSTACK_TEST_DUMP_DIR/pwd\"\n" +
		"if [ \"${GOROOT+set}\" = \"set\" ]; then printf 'set:%s' \"$GOROOT\" >\"$PSTACK_TEST_DUMP_DIR/goroot_state\"; else printf 'unset' >\"$PSTACK_TEST_DUMP_DIR/goroot_state\"; fi\n" +
		"if [ \"${PATH+set}\" = \"set\" ]; then printf 'set:%s' \"$PATH\" >\"$PSTACK_TEST_DUMP_DIR/path_state\"; else printf 'unset' >\"$PSTACK_TEST_DUMP_DIR/path_state\"; fi\n" +
		"printf '%s' \"$HOME\" >\"$PSTACK_TEST_DUMP_DIR/home\"\n" +
		"printf '%s' \"$PSTACK_TEST_KEEP\" >\"$PSTACK_TEST_DUMP_DIR/keep\"\n" +
		"printf '%s\\n' '{\"type\":\"thread.started\",\"thread_id\":\"T-ENV\"}'\n" +
		"printf '%s\\n' '{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"env checked\"}}'\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return scriptPath
}

func probeDirs(goDirs ...string) func([]string) bool {
	allowed := make(map[string]struct{}, len(goDirs))
	for _, d := range goDirs {
		if d == "" {
			allowed[""] = struct{}{}
			continue
		}
		allowed[filepath.Clean(d)] = struct{}{}
	}
	return func(dirs []string) bool {
		for _, d := range dirs {
			key := d
			if key != "" {
				key = filepath.Clean(key)
			}
			if _, ok := allowed[key]; ok {
				return true
			}
		}
		return false
	}
}

func TestCleanChildEnv(t *testing.T) {
	tests := []struct {
		name          string
		env           []string
		runtimeGOROOT string
		goDirs        []string
		wantPath      []string // nil 表示不应出现 PATH= 键；len==1 表示恰好一条 PATH=
		wantKeep      map[string]string
	}{
		{
			name: "strips head toolchain GOROOT and PATH entry while keeping normal entries",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64",
				"PATH=/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin:/home/testuser/.local/custom/bin:/home/testuser/.local/bin:/home/testuser/go/bin:/usr/bin:/bin",
				"GOPATH=/home/testuser/go",
				"GOROOT_FINAL=/opt/keep",
			},
			runtimeGOROOT: "/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64",
			goDirs:        []string{"/home/testuser/.local/bin"},
			wantPath:      []string{"/home/testuser/.local/custom/bin:/home/testuser/.local/bin:/home/testuser/go/bin:/usr/bin:/bin"},
			wantKeep: map[string]string{
				"HOME":         "/home/testuser",
				"GOPATH":       "/home/testuser/go",
				"GOROOT_FINAL": "/opt/keep",
			},
		},
		{
			name: "strips head custom GOROOT and nested toolchain cache bin when user go remains",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/custom-go/",
				"PATH=/tmp/fake/custom-go/bin/:/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin/:/home/testuser/.local/bin:/usr/bin:/bin",
				"EXTRA=a=b",
			},
			runtimeGOROOT: "/tmp/fake/runtime-go//",
			goDirs:        []string{"/home/testuser/.local/bin"},
			wantPath:      []string{"/home/testuser/.local/bin:/usr/bin:/bin"},
			wantKeep: map[string]string{
				"HOME":  "/home/testuser",
				"EXTRA": "a=b",
			},
		},
		{
			name: "strips head runtime GOROOT and nested toolchain cache bins when user go remains",
			env: []string{
				"HOME=/home/testuser",
				"PATH=/tmp/fake/runtime-go/bin:/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin/:/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.4.linux-amd64/bin:/home/testuser/.local/bin:/usr/bin",
			},
			runtimeGOROOT: "/tmp/fake/runtime-go//",
			goDirs:        []string{"/home/testuser/.local/bin"},
			wantPath:      []string{"/home/testuser/.local/bin:/usr/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "multi-go no switch: keeps primary SDK when duplicated before distro Go",
			env: []string{
				"HOME=/home/testuser",
				"PATH=/usr/local/go/bin:/usr/local/go/bin:/usr/bin:/bin",
			},
			runtimeGOROOT: "/usr/local/go",
			goDirs:        []string{"/usr/local/go/bin", "/usr/bin"},
			wantPath:      []string{"/usr/local/go/bin:/usr/bin:/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "multi-go switched: strips head toolchain cache and keeps primary SDK before distro Go",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64",
				"PATH=/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin:/usr/local/go/bin:/usr/bin:/bin",
			},
			runtimeGOROOT: "/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64",
			goDirs:        []string{"/usr/local/go/bin", "/usr/bin"},
			wantPath:      []string{"/usr/local/go/bin:/usr/bin:/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "dual SDKs no switch: strips only one head copy of sdk1 and keeps sdk1 before sdk2",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/opt/go-sdk1",
				"PATH=/opt/go-sdk1/bin:/opt/go-sdk1/bin:/opt/go-sdk2/bin:/usr/bin",
			},
			runtimeGOROOT: "/opt/go-sdk1",
			goDirs:        []string{"/opt/go-sdk1/bin", "/opt/go-sdk2/bin"},
			wantPath:      []string{"/opt/go-sdk1/bin:/opt/go-sdk2/bin:/usr/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "preserves sole standard Go install when duplicated by go run",
			env: []string{
				"HOME=/home/testuser",
				"PATH=/usr/local/go/bin:/usr/local/go/bin:/usr/bin:/bin",
			},
			runtimeGOROOT: "/usr/local/go",
			goDirs:        []string{"/usr/local/go/bin"},
			wantPath:      []string{"/usr/local/go/bin:/usr/bin:/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "preserves sole standard Go install without duplication",
			env: []string{
				"HOME=/home/testuser",
				"PATH=/usr/local/go/bin:/usr/bin:/bin",
			},
			runtimeGOROOT: "/usr/local/go",
			goDirs:        []string{"/usr/local/go/bin"},
			wantPath:      []string{"/usr/local/go/bin:/usr/bin:/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "preserves sole Go install in CI when GOROOT is set",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/opt/hostedtoolcache/go/1.27.5/x64",
				"PATH=/opt/hostedtoolcache/go/1.27.5/x64/bin:/usr/bin:/bin",
			},
			runtimeGOROOT: "/opt/hostedtoolcache/go/1.27.5/x64",
			goDirs:        []string{"/opt/hostedtoolcache/go/1.27.5/x64/bin"},
			wantPath:      []string{"/opt/hostedtoolcache/go/1.27.5/x64/bin:/usr/bin:/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "keeps last usable Go bin when PATH only contains consecutive toolchain bins",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/g1",
				"PATH=/tmp/fake/g1/bin:/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin",
			},
			runtimeGOROOT: "/tmp/fake/g1",
			goDirs:        []string{"/tmp/fake/g1/bin", "/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin"},
			wantPath:      []string{"/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "does not strip non-head GOROOT bin in middle of PATH",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/g1",
				"PATH=/home/testuser/.local/custom/bin:/tmp/fake/g1/bin:/home/testuser/.local/bin:/usr/bin",
			},
			runtimeGOROOT: "/tmp/fake/g1",
			goDirs:        []string{"/home/testuser/.local/bin"},
			wantPath:      []string{"/home/testuser/.local/custom/bin:/tmp/fake/g1/bin:/home/testuser/.local/bin:/usr/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "strips duplicated head GOROOT bin when original sits later in PATH",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/g1",
				"PATH=/tmp/fake/g1/bin:/home/testuser/.local/custom/bin:/tmp/fake/g1/bin:/usr/bin",
			},
			runtimeGOROOT: "/tmp/fake/g1",
			goDirs:        []string{"/tmp/fake/g1/bin"},
			wantPath:      []string{"/home/testuser/.local/custom/bin:/tmp/fake/g1/bin:/usr/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "deduplicates multiple GOROOT and PATH keys without residual duplicates",
			env: []string{
				"GOROOT=/tmp/fake/g1/",
				"PATH=/stale/bin:/usr/bin",
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/g2",
				"PATH=/tmp/fake/g2/bin:/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin:/usr/local/bin:/usr/bin",
			},
			runtimeGOROOT: "",
			goDirs:        []string{"/usr/local/bin"},
			wantPath:      []string{"/usr/local/bin:/usr/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "handles missing PATH without injecting PATH",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/g1",
			},
			runtimeGOROOT: "/tmp/fake/g1",
			wantPath:      nil,
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "preserves explicit empty PATH=",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/g1",
				"PATH=",
			},
			runtimeGOROOT: "/tmp/fake/g1",
			wantPath:      []string{""},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "normalizes single remaining empty PATH segment to dot when dot has go",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/g1",
				"PATH=/tmp/fake/g1/bin:",
			},
			runtimeGOROOT: "/tmp/fake/g1",
			goDirs:        []string{""},
			wantPath:      []string{"."},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "keeps head Go bin with trailing empty segment when dot has no go",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/g1",
				"PATH=/tmp/fake/g1/bin:",
			},
			runtimeGOROOT: "/tmp/fake/g1",
			goDirs:        nil,
			wantPath:      []string{"/tmp/fake/g1/bin:"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "preserves double empty PATH segments after stripping head Go bin",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/g1",
				"PATH=/tmp/fake/g1/bin::",
			},
			runtimeGOROOT: "/tmp/fake/g1",
			goDirs:        []string{""},
			wantPath:      []string{":"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "preserves leading empty PATH segment without stripping following Go bin",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/tmp/fake/g1",
				"PATH=:/tmp/fake/g1/bin",
			},
			runtimeGOROOT: "/tmp/fake/g1",
			goDirs:        []string{"/tmp/fake/g1/bin"},
			wantPath:      []string{":/tmp/fake/g1/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "degenerate root GOROOT does not strip /bin",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/",
				"PATH=/bin:/usr/bin",
			},
			runtimeGOROOT: "/",
			goDirs:        []string{"/usr/bin"},
			wantPath:      []string{"/bin:/usr/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "system GOROOT /usr does not strip /usr/bin",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/usr",
				"PATH=/usr/bin:/home/testuser/.local/bin",
			},
			runtimeGOROOT: "/usr",
			goDirs:        []string{"/home/testuser/.local/bin"},
			wantPath:      []string{"/usr/bin:/home/testuser/.local/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "system GOROOT /usr/local does not strip /usr/local/bin",
			env: []string{
				"HOME=/home/testuser",
				"GOROOT=/usr/local",
				"PATH=/usr/local/bin:/home/testuser/.local/bin",
			},
			runtimeGOROOT: "/usr/local",
			goDirs:        []string{"/home/testuser/.local/bin"},
			wantPath:      []string{"/usr/local/bin:/home/testuser/.local/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "only GOROOT returns non-nil empty slice so exec.Cmd does not inherit os.Environ",
			env: []string{
				"GOROOT=/tmp/fake/g1",
			},
			runtimeGOROOT: "/tmp/fake/g1",
			wantPath:      nil,
			wantKeep:      map[string]string{},
		},
		{
			name: "preserves lookalike GOPATH bin at PATH[0]",
			env: []string{
				"HOME=/home/testuser",
				"PATH=/home/testuser/go/bin:/usr/bin",
			},
			runtimeGOROOT: "",
			goDirs:        []string{"/usr/bin"},
			wantPath:      []string{"/home/testuser/go/bin:/usr/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "preserves lookalike custom-go path at PATH[0]",
			env: []string{
				"HOME=/home/testuser",
				"PATH=/home/testuser/custom-go/1.27.4/go/bin:/usr/bin",
			},
			runtimeGOROOT: "",
			goDirs:        []string{"/usr/bin"},
			wantPath:      []string{"/home/testuser/custom-go/1.27.4/go/bin:/usr/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "preserves lookalike non-golang.org toolchain@ path at PATH[0]",
			env: []string{
				"HOME=/home/testuser",
				"PATH=/tmp/other/toolchain@v0.0.1/bin:/usr/bin",
			},
			runtimeGOROOT: "",
			goDirs:        []string{"/usr/bin"},
			wantPath:      []string{"/tmp/other/toolchain@v0.0.1/bin:/usr/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "preserves lookalike empty-version golang.org/toolchain@/bin at PATH[0]",
			env: []string{
				"HOME=/home/testuser",
				"PATH=/tmp/fake/golang.org/toolchain@/bin:/usr/bin",
			},
			runtimeGOROOT: "",
			goDirs:        []string{"/usr/bin"},
			wantPath:      []string{"/tmp/fake/golang.org/toolchain@/bin:/usr/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
		{
			name: "preserves lookalike golang.org/toolchain@.../tools at PATH[0]",
			env: []string{
				"HOME=/home/testuser",
				"PATH=/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/tools:/usr/bin",
			},
			runtimeGOROOT: "",
			goDirs:        []string{"/usr/bin"},
			wantPath:      []string{"/tmp/fake/golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/tools:/usr/bin"},
			wantKeep: map[string]string{
				"HOME": "/home/testuser",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			orig := slices.Clone(tc.env)
			got := cleanChildEnvWithProbe(tc.env, tc.runtimeGOROOT, "", probeDirs(tc.goDirs...))
			if got == nil {
				t.Fatalf("cleanChildEnv 不应返回 nil 切片（exec.Cmd 会回退继承父进程环境）")
			}
			if !slices.Equal(tc.env, orig) {
				t.Fatalf("cleanChildEnv 不应修改输入切片：got=%v want=%v", tc.env, orig)
			}
			if goroots := envEntries(got, "GOROOT"); len(goroots) != 0 {
				t.Fatalf("应剥离全部 GOROOT 键，但仍残留：%v", goroots)
			}
			gotPaths := envEntries(got, "PATH")
			if !slices.Equal(gotPaths, tc.wantPath) {
				t.Fatalf("PATH 不符：got=%v want=%v", gotPaths, tc.wantPath)
			}
			for k, wantV := range tc.wantKeep {
				vals := envEntries(got, k)
				if !slices.Equal(vals, []string{wantV}) {
					t.Fatalf("环境变量 %s 不符：got=%v want=[%q]", k, vals, wantV)
				}
			}
		})
	}
}

func TestCleanChildEnvRealFilesystemAndSymlinks(t *testing.T) {
	sep := string(os.PathListSeparator)

	t.Run("strips head Go dist bin under -trimpath without GOROOT when user go remains", func(t *testing.T) {
		distRoot := filepath.Join(t.TempDir(), "dist-go")
		distBin := makeFakeGoDist(t, distRoot)
		userBin := filepath.Join(t.TempDir(), "user-bin")
		makeExecutable(t, filepath.Join(userBin, "go"))
		extraBin := filepath.Join(t.TempDir(), "extra-bin")
		if err := os.MkdirAll(extraBin, 0o755); err != nil {
			t.Fatal(err)
		}

		got := cleanChildEnv([]string{
			"HOME=/home/testuser",
			"PATH=" + strings.Join([]string{distBin, userBin, extraBin}, sep),
		}, "", "")
		wantPath := []string{strings.Join([]string{userBin, extraBin}, sep)}
		if gotPaths := envEntries(got, "PATH"); !slices.Equal(gotPaths, wantPath) {
			t.Fatalf("应剥离无 GOROOT 下的头部 Go 发行根 bin：got=%v want=%v", gotPaths, wantPath)
		}
	})

	t.Run("strips nested toolchain cache layers and preserves primary Go dist before distro Go", func(t *testing.T) {
		base := t.TempDir()
		tc1Root := filepath.Join(base, "golang.org", "toolchain@v0.0.1-go1.27.5.linux-amd64")
		tc1Bin := makeFakeGoDist(t, tc1Root)
		tc2Root := filepath.Join(base, "golang.org", "toolchain@v0.0.1-go1.27.4.linux-amd64")
		tc2Bin := makeFakeGoDist(t, tc2Root)
		primaryRoot := filepath.Join(base, "primary-go")
		primaryBin := makeFakeGoDist(t, primaryRoot)
		distroBin := filepath.Join(base, "distro-bin")
		makeExecutable(t, filepath.Join(distroBin, "go"))

		// 多 Go 切换：[toolchain@1.27.5/bin, primary, distro] -> 保留 primary 与 distro
		gotSwitched := cleanChildEnv([]string{
			"HOME=/home/testuser",
			"GOROOT=" + tc1Root,
			"PATH=" + strings.Join([]string{tc1Bin, primaryBin, distroBin}, sep),
		}, tc1Root, "")
		if goroots := envEntries(gotSwitched, "GOROOT"); len(goroots) != 0 {
			t.Fatalf("应剥离 GOROOT：got=%v", goroots)
		}
		wantSwitched := []string{strings.Join([]string{primaryBin, distroBin}, sep)}
		if gotPaths := envEntries(gotSwitched, "PATH"); !slices.Equal(gotPaths, wantSwitched) {
			t.Fatalf("切换工具链时应仅剥离头部工具链缓存并保留主用 Go：got=%v want=%v", gotPaths, wantSwitched)
		}

		// 多 Go 不切换：[primary, primary, distro] -> 仅剥离 1 份 primary，保留 primary 与 distro
		gotNoSwitch := cleanChildEnv([]string{
			"HOME=/home/testuser",
			"PATH=" + strings.Join([]string{primaryBin, primaryBin, distroBin}, sep),
		}, primaryRoot, "")
		if gotPaths := envEntries(gotNoSwitch, "PATH"); !slices.Equal(gotPaths, wantSwitched) {
			t.Fatalf("不切换时多 Go 并存应仅剥离 1 份 primary：got=%v want=%v", gotPaths, wantSwitched)
		}

		// -trimpath 无 GOROOT 双 SDK：[sdk1, sdk1, sdk2] -> 仅剥离 1 份 sdk1，保留 sdk1 与 sdk2
		sdk2Bin := makeFakeGoDist(t, filepath.Join(base, "sdk2-go"))
		gotTrimpath := cleanChildEnv([]string{
			"HOME=/home/testuser",
			"PATH=" + strings.Join([]string{primaryBin, primaryBin, sdk2Bin}, sep),
		}, "", "")
		wantDualSDK := []string{strings.Join([]string{primaryBin, sdk2Bin}, sep)}
		if gotPaths := envEntries(gotTrimpath, "PATH"); !slices.Equal(gotPaths, wantDualSDK) {
			t.Fatalf("-trimpath 双 SDK 并存应仅剥离 1 份 sdk1：got=%v want=%v", gotPaths, wantDualSDK)
		}

		// 嵌套 go run 工具链缓存：[tc1, tc2, primary, distro] -> 剥离两层 toolchain@ 并保留 primary 与 distro
		gotNested := cleanChildEnv([]string{
			"HOME=/home/testuser",
			"GOROOT=" + tc1Root,
			"PATH=" + strings.Join([]string{tc1Bin, tc2Bin, primaryBin, distroBin}, sep),
		}, tc1Root, "")
		if gotPaths := envEntries(gotNested, "PATH"); !slices.Equal(gotPaths, wantSwitched) {
			t.Fatalf("嵌套工具链缓存层应全部剥离并保留主用 Go：got=%v want=%v", gotPaths, wantSwitched)
		}
	})

	t.Run("preserves sole standard Go install with and without go run duplicate", func(t *testing.T) {
		stdRoot := filepath.Join(t.TempDir(), "std-go")
		stdBin := makeFakeGoDist(t, stdRoot)
		otherBin := filepath.Join(t.TempDir(), "other-bin")
		if err := os.MkdirAll(otherBin, 0o755); err != nil {
			t.Fatal(err)
		}

		for _, tc := range []struct {
			name   string
			goroot string
			path   string
		}{
			{
				name:   "duplicated head without GOROOT env",
				goroot: "",
				path:   strings.Join([]string{stdBin, stdBin, otherBin}, sep),
			},
			{
				name:   "single head without GOROOT env",
				goroot: "",
				path:   strings.Join([]string{stdBin, otherBin}, sep),
			},
			{
				name:   "CI with GOROOT env set",
				goroot: stdRoot,
				path:   strings.Join([]string{stdBin, otherBin}, sep),
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				env := []string{"HOME=/home/testuser", "PATH=" + tc.path}
				if tc.goroot != "" {
					env = append(env, "GOROOT="+tc.goroot)
				}
				got := cleanChildEnv(env, stdRoot, "")
				wantPath := []string{strings.Join([]string{stdBin, otherBin}, sep)}
				if gotPaths := envEntries(got, "PATH"); !slices.Equal(gotPaths, wantPath) {
					t.Fatalf("绝不能删空用户唯一 Go：got=%v want=%v", gotPaths, wantPath)
				}
			})
		}
	})

	t.Run("strips symlinked GOROOT and symlinked GOROOT/bin targets symmetrically", func(t *testing.T) {
		base := t.TempDir()
		userBin := filepath.Join(base, "user-bin")
		makeExecutable(t, filepath.Join(userBin, "go"))

		// 场景 1：<GOROOT> 本身为软链
		realRoot := filepath.Join(base, "real-go")
		realBin := filepath.Join(realRoot, "bin")
		if err := os.MkdirAll(realBin, 0o755); err != nil {
			t.Fatal(err)
		}
		linkRoot := filepath.Join(base, "link-go")
		if err := os.Symlink(realRoot, linkRoot); err != nil {
			t.Fatal(err)
		}

		got1 := cleanChildEnv([]string{
			"GOROOT=" + linkRoot,
			"PATH=" + strings.Join([]string{realBin, userBin}, sep),
		}, "", "")
		if gotPaths := envEntries(got1, "PATH"); !slices.Equal(gotPaths, []string{userBin}) {
			t.Fatalf("GOROOT 软链应解析并剥离真实 bin：got=%v want=[%q]", gotPaths, userBin)
		}

		got2 := cleanChildEnv([]string{
			"GOROOT=" + realRoot,
			"PATH=" + strings.Join([]string{filepath.Join(linkRoot, "bin"), userBin}, sep),
		}, "", "")
		if gotPaths := envEntries(got2, "PATH"); !slices.Equal(gotPaths, []string{userBin}) {
			t.Fatalf("PATH 软链应解析并匹配真实 GOROOT/bin：got=%v want=[%q]", gotPaths, userBin)
		}

		// 场景 2：<GOROOT>/bin 本身为软链指向非 bin 名目录
		pkgRoot := filepath.Join(base, "pkg-go")
		if err := os.MkdirAll(pkgRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		storeBin := filepath.Join(base, "store-go-executables")
		if err := os.MkdirAll(storeBin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(storeBin, filepath.Join(pkgRoot, "bin")); err != nil {
			t.Fatal(err)
		}
		aliasLink := filepath.Join(base, "alias-go-bin")
		if err := os.Symlink(storeBin, aliasLink); err != nil {
			t.Fatal(err)
		}

		got3 := cleanChildEnv([]string{
			"GOROOT=" + pkgRoot,
			"PATH=" + strings.Join([]string{storeBin, userBin}, sep),
		}, "", "")
		if gotPaths := envEntries(got3, "PATH"); !slices.Equal(gotPaths, []string{userBin}) {
			t.Fatalf("<GOROOT>/bin 软链真实目标应被剥离：got=%v want=[%q]", gotPaths, userBin)
		}

		got4 := cleanChildEnv([]string{
			"GOROOT=" + pkgRoot,
			"PATH=" + strings.Join([]string{aliasLink, userBin}, sep),
		}, "", "")
		if gotPaths := envEntries(got4, "PATH"); !slices.Equal(gotPaths, []string{userBin}) {
			t.Fatalf("指向 <GOROOT>/bin 同一真实目标的另一软链应被剥离：got=%v want=[%q]", gotPaths, userBin)
		}

		// 场景 3：唯一 Go 的软链重复副本只剥离 1 份，保留剩余可用项
		soleRoot := filepath.Join(base, "sole-go")
		soleBin := makeFakeGoDist(t, soleRoot)
		soleBinLink := filepath.Join(base, "sole-go-bin-link")
		if err := os.Symlink(soleBin, soleBinLink); err != nil {
			t.Fatal(err)
		}
		otherBin := filepath.Join(base, "other-bin")
		if err := os.MkdirAll(otherBin, 0o755); err != nil {
			t.Fatal(err)
		}
		got5 := cleanChildEnv([]string{
			"GOROOT=" + soleRoot,
			"PATH=" + strings.Join([]string{soleBin, soleBinLink, otherBin}, sep),
		}, soleRoot, "")
		want5 := []string{strings.Join([]string{soleBinLink, otherBin}, sep)}
		if gotPaths := envEntries(got5, "PATH"); !slices.Equal(gotPaths, want5) {
			t.Fatalf("软链重复副本应剥离头部 1 份并保留后续软链：got=%v want=%v", gotPaths, want5)
		}

		// 场景 4：指向系统根目录或 /bin 的退化软链绝不能剥离 /bin 或 /usr/bin
		linkToRoot := filepath.Join(base, "link-to-root")
		if err := os.Symlink("/", linkToRoot); err != nil {
			t.Fatal(err)
		}
		got6 := cleanChildEnv([]string{
			"GOROOT=" + linkToRoot,
			"PATH=" + strings.Join([]string{"/bin", "/usr/bin", userBin}, sep),
		}, linkToRoot, "")
		want6 := []string{strings.Join([]string{"/bin", "/usr/bin", userBin}, sep)}
		if gotPaths := envEntries(got6, "PATH"); !slices.Equal(gotPaths, want6) {
			t.Fatalf("退化根软链不应剥离系统目录：got=%v want=%v", gotPaths, want6)
		}

		sysBinLinkRoot := filepath.Join(base, "sysbin-link-root")
		if err := os.MkdirAll(sysBinLinkRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		sysBinLink := filepath.Join(sysBinLinkRoot, "bin")
		if err := os.Symlink("/bin", sysBinLink); err != nil {
			t.Fatal(err)
		}
		got7 := cleanChildEnv([]string{
			"GOROOT=" + sysBinLinkRoot,
			"PATH=" + strings.Join([]string{"/usr/bin", "/bin", userBin}, sep),
		}, sysBinLinkRoot, "")
		want7 := []string{strings.Join([]string{"/usr/bin", "/bin", userBin}, sep)}
		if gotPaths := envEntries(got7, "PATH"); !slices.Equal(gotPaths, want7) {
			t.Fatalf("<GOROOT>/bin 软链指向 /bin 时不应剥离系统目录：got=%v want=%v", gotPaths, want7)
		}

		// 场景 5：<GOROOT>/bin -> /bin 自身置 PATH[0]（无独立 /bin 项）时，软链路径本身亦不得进入 stripBins 或被剥离
		got8 := cleanChildEnv([]string{
			"GOROOT=" + sysBinLinkRoot,
			"PATH=" + strings.Join([]string{sysBinLink, userBin}, sep),
		}, sysBinLinkRoot, "")
		want8 := []string{strings.Join([]string{sysBinLink, userBin}, sep)}
		if gotPaths := envEntries(got8, "PATH"); !slices.Equal(gotPaths, want8) {
			t.Fatalf("<GOROOT>/bin -> /bin 置 PATH[0] 时不应剥离该软链本身：got=%v want=%v", gotPaths, want8)
		}

		// 场景 5b：<GOROOT>/bin -> /usr/bin 置 PATH[0] 亦不得剥离
		usrBinLinkRoot := filepath.Join(base, "usrbin-link-root")
		if err := os.MkdirAll(usrBinLinkRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		usrBinLink := filepath.Join(usrBinLinkRoot, "bin")
		if err := os.Symlink("/usr/bin", usrBinLink); err != nil {
			t.Fatal(err)
		}
		got8b := cleanChildEnv([]string{
			"GOROOT=" + usrBinLinkRoot,
			"PATH=" + strings.Join([]string{usrBinLink, userBin}, sep),
		}, usrBinLinkRoot, "")
		want8b := []string{strings.Join([]string{usrBinLink, userBin}, sep)}
		if gotPaths := envEntries(got8b, "PATH"); !slices.Equal(gotPaths, want8b) {
			t.Fatalf("<GOROOT>/bin -> /usr/bin 置 PATH[0] 时不应剥离该软链本身：got=%v want=%v", gotPaths, want8b)
		}
	})

	t.Run("system bin dir guard protects all standard dirs and blocks isGoDistBin", func(t *testing.T) {
		sysDirs := systemBinDirSet()
		for _, p := range []string{"", ".", "/", "/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/local/bin", "/usr/local/sbin"} {
			if !isSystemBinDir(p, "", sysDirs) {
				t.Fatalf("isSystemBinDir(%q) 应为 true", p)
			}
			if isGoDistBin(p, "", sysDirs) {
				t.Fatalf("isGoDistBin(%q) 不应对系统目录返回 true", p)
			}
		}

		// 模拟系统目录（如 /usr/local）下存在 Go 发行特征（bin/go + pkg/tool）：isGoDistBin 仍须拒绝
		base := t.TempDir()
		fakeSysRoot := filepath.Join(base, "fake-usr-local")
		fakeSysBin := makeFakeGoDist(t, fakeSysRoot)
		if !isGoDistBin(fakeSysBin, "", sysDirs) {
			t.Fatalf("前置条件失败：普通目录 %q 应被识别为 Go 发行 bin", fakeSysBin)
		}
		customSysDirs := make(map[string]struct{}, len(sysDirs)+2)
		for k := range sysDirs {
			customSysDirs[k] = struct{}{}
		}
		customSysDirs[filepath.Clean(fakeSysBin)] = struct{}{}
		if resolved, err := filepath.EvalSymlinks(fakeSysBin); err == nil && resolved != "" {
			customSysDirs[filepath.Clean(resolved)] = struct{}{}
		}
		if isGoDistBin(fakeSysBin, "", customSysDirs) {
			t.Fatalf("isGoDistBin 应对系统目录集合中的 %q 返回 false", fakeSysBin)
		}
		linkToFakeSys := filepath.Join(base, "link-to-fake-sys-bin")
		if err := os.Symlink(fakeSysBin, linkToFakeSys); err != nil {
			t.Fatal(err)
		}
		if isGoDistBin(linkToFakeSys, "", customSysDirs) {
			t.Fatalf("isGoDistBin 应对指向系统目录的软链 %q 返回 false", linkToFakeSys)
		}
	})

	t.Run("resolves symlink before .. per POSIX semantics in both directions", func(t *testing.T) {
		base := t.TempDir()
		userBin := filepath.Join(base, "user-bin")
		makeExecutable(t, filepath.Join(userBin, "go"))

		// 6a 正向：x/link -> real/sub，real/go/bin/go 为唯一真 Go，x/go/bin 为空目录，绝不能误判重复而剥离唯一 Go
		realSub := filepath.Join(base, "sym-parent", "real", "sub")
		if err := os.MkdirAll(realSub, 0o755); err != nil {
			t.Fatal(err)
		}
		realGoRoot := filepath.Join(base, "sym-parent", "real", "go")
		realGoBin := makeFakeGoDist(t, realGoRoot)
		xDir := filepath.Join(base, "sym-parent", "x")
		emptyXGoBin := filepath.Join(xDir, "go", "bin")
		if err := os.MkdirAll(emptyXGoBin, 0o755); err != nil {
			t.Fatal(err)
		}
		xLink := filepath.Join(xDir, "link")
		if err := os.Symlink(realSub, xLink); err != nil {
			t.Fatal(err)
		}
		symParentRoot := xLink + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "go"
		symParentBin := symParentRoot + string(os.PathSeparator) + "bin"

		gotForward := cleanChildEnv([]string{
			"GOROOT=" + symParentRoot,
			"PATH=" + strings.Join([]string{symParentBin, emptyXGoBin}, sep),
		}, symParentRoot, "")
		wantForward := []string{strings.Join([]string{symParentBin, emptyXGoBin}, sep)}
		if gotPaths := envEntries(gotForward, "PATH"); !slices.Equal(gotPaths, wantForward) {
			t.Fatalf("x/link/../go/bin 与空目录 x/go/bin 并非同一路径，绝不能误判重复剥离唯一 Go：got=%v want=%v", gotPaths, wantForward)
		}

		// 6b 反向：GOROOT 含 x/link/../go，PATH 为 real/go/bin:<userBin>，应正确解析到 real/go/bin 并剥离
		gotReverse := cleanChildEnv([]string{
			"GOROOT=" + symParentRoot,
			"PATH=" + strings.Join([]string{realGoBin, userBin}, sep),
		}, "", "")
		if gotPaths := envEntries(gotReverse, "PATH"); !slices.Equal(gotPaths, []string{userBin}) {
			t.Fatalf("GOROOT 含 <symlink>/.. 时应按真实解析目标剥离 real/go/bin：got=%v want=[%q]", gotPaths, userBin)
		}

		// 6c 反向二：GOROOT 为 real/go，PATH 头部为 x/link/../go/bin:<userBin>，应正确匹配并剥离
		gotReverse2 := cleanChildEnv([]string{
			"GOROOT=" + realGoRoot,
			"PATH=" + strings.Join([]string{symParentBin, userBin}, sep),
		}, realGoRoot, "")
		if gotPaths := envEntries(gotReverse2, "PATH"); !slices.Equal(gotPaths, []string{userBin}) {
			t.Fatalf("PATH 头部含 <symlink>/.. 时应解析至 real/go/bin 并剥离：got=%v want=[%q]", gotPaths, userBin)
		}

		// 6d pathEntryInList 禁止拿未解析的词法折叠路径与已存在目录误判重复
		missingSymBin := xLink + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "missing-go" + string(os.PathSeparator) + "bin"
		existingLexTarget := filepath.Join(xDir, "missing-go", "bin")
		if err := os.MkdirAll(existingLexTarget, 0o755); err != nil {
			t.Fatal(err)
		}
		if pathEntryInList(missingSymBin, []string{existingLexTarget}, "") {
			t.Fatalf("EvalSymlinks 失败的 <symlink>/.. 路径不应与词法折叠后的现存目录判重")
		}
	})

	t.Run("does not treat empty or relative PATH segments as safe fallback go", func(t *testing.T) {
		base := t.TempDir()
		distRoot := filepath.Join(base, "dist-go")
		distBin := makeFakeGoDist(t, distRoot)
		dotDir := filepath.Join(base, "dot-cwd")
		makeExecutable(t, filepath.Join(dotDir, "go"))
		makeExecutable(t, filepath.Join(dotDir, "bin", "go"))

		t.Chdir(dotDir)
		rawTrailing := distBin + sep
		gotTrailing := cleanChildEnv([]string{
			"GOROOT=" + distRoot,
			"PATH=" + rawTrailing,
		}, distRoot, dotDir)
		if gotPaths := envEntries(gotTrailing, "PATH"); !slices.Equal(gotPaths, []string{rawTrailing}) {
			t.Fatalf("尾部空段即使当前目录存在 ./go 也不得作为安全兜底剥离唯一绝对路径 Go：got=%v want=[%q]", gotPaths, rawTrailing)
		}

		rawRel := strings.Join([]string{distBin, "bin"}, sep)
		gotRel := cleanChildEnv([]string{
			"GOROOT=" + distRoot,
			"PATH=" + rawRel,
		}, distRoot, dotDir)
		if gotPaths := envEntries(gotRel, "PATH"); !slices.Equal(gotPaths, []string{rawRel}) {
			t.Fatalf("相对路径 PATH 项即使存在 ./bin/go 也不得作为安全兜底剥离唯一绝对路径 Go：got=%v want=[%q]", gotPaths, rawRel)
		}

		// 绝对路径头部项不应被指向同一目录的相对路径后续项视为安全重复副本
		rawAbsThenRel := strings.Join([]string{distBin, filepath.Join("dist-go", "bin")}, sep)
		gotAbsThenRel := cleanChildEnv([]string{
			"GOROOT=" + distRoot,
			"PATH=" + rawAbsThenRel,
		}, distRoot, base)
		if gotPaths := envEntries(gotAbsThenRel, "PATH"); !slices.Equal(gotPaths, []string{rawAbsThenRel}) {
			t.Fatalf("绝对路径 Go 不应被相对路径同名目录视为安全重复副本：got=%v want=[%q]", gotPaths, rawAbsThenRel)
		}
	})

	t.Run("resolves relative PATH[0] against cwd rather than process cwd", func(t *testing.T) {
		base := t.TempDir()
		procDir := filepath.Join(base, "proc-cwd")
		if err := os.MkdirAll(procDir, 0o755); err != nil {
			t.Fatal(err)
		}
		targetCwd := filepath.Join(base, "target-cwd")
		makeFakeGoDist(t, filepath.Join(targetCwd, "rel-go"))
		userBin := filepath.Join(base, "user-bin")
		makeExecutable(t, filepath.Join(userBin, "go"))

		t.Chdir(procDir)
		// targetCwd 下有 rel-go（Go 发行根），进程 cwd 下无：基于 cwd 解析应剥离 rel-go/bin 并保留 userBin
		gotFromTarget := cleanChildEnv([]string{
			"PATH=" + strings.Join([]string{filepath.Join("rel-go", "bin"), userBin}, sep),
		}, "", targetCwd)
		if gotPaths := envEntries(gotFromTarget, "PATH"); !slices.Equal(gotPaths, []string{userBin}) {
			t.Fatalf("应基于传入的 cwd 解析相对路径 Go 发行根：got=%v want=[%q]", gotPaths, userBin)
		}

		// 反之进程 cwd 有 rel-go 而 targetCwd 无：基于 targetCwd 解析不应误剥
		emptyCwd := filepath.Join(base, "empty-cwd")
		if err := os.MkdirAll(emptyCwd, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(targetCwd)
		rawRelHead := strings.Join([]string{filepath.Join("rel-go", "bin"), userBin}, sep)
		gotFromEmpty := cleanChildEnv([]string{
			"PATH=" + rawRelHead,
		}, "", emptyCwd)
		if gotPaths := envEntries(gotFromEmpty, "PATH"); !slices.Equal(gotPaths, []string{rawRelHead}) {
			t.Fatalf("targetCwd 不含 rel-go 时不应按进程 cwd 误剥相对路径：got=%v want=[%q]", gotPaths, rawRelHead)
		}
	})

	t.Run("non-executable go file (0644, 0655) or directory does not count as executable go", func(t *testing.T) {
		base := t.TempDir()
		distRoot := filepath.Join(base, "dist-go")
		distBin := makeFakeGoDist(t, distRoot)
		dirWithGoDir := filepath.Join(base, "dir-with-go-subdir")
		if err := os.MkdirAll(filepath.Join(dirWithGoDir, "go"), 0o755); err != nil {
			t.Fatal(err)
		}
		dirWithNonExec := filepath.Join(base, "dir-with-nonexec-go")
		if err := os.MkdirAll(dirWithNonExec, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirWithNonExec, "go"), []byte("not exec"), 0o644); err != nil {
			t.Fatal(err)
		}

		rawPath := strings.Join([]string{distBin, dirWithGoDir, dirWithNonExec}, sep)
		got := cleanChildEnv([]string{"PATH=" + rawPath}, distRoot, "")
		if gotPaths := envEntries(got, "PATH"); !slices.Equal(gotPaths, []string{rawPath}) {
			t.Fatalf("目录或 0644 不可执行文件不应视为可用 go，头部唯一 Go 应保留：got=%v want=[%q]", gotPaths, rawPath)
		}

		if os.Geteuid() != 0 {
			dirWith0655 := filepath.Join(base, "dir-with-0655-go")
			if err := os.MkdirAll(dirWith0655, 0o755); err != nil {
				t.Fatal(err)
			}
			go0655 := filepath.Join(dirWith0655, "go")
			if err := os.WriteFile(go0655, []byte("#!/bin/sh\nexit 0\n"), 0o655); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(go0655, 0o655); err != nil {
				t.Fatal(err)
			}
			raw0655 := strings.Join([]string{distBin, dirWith0655}, sep)
			got0655 := cleanChildEnv([]string{"PATH=" + raw0655}, distRoot, "")
			if gotPaths := envEntries(got0655, "PATH"); !slices.Equal(gotPaths, []string{raw0655}) {
				t.Fatalf("属主无 x 位的 0655 文件对当前进程不可执行，绝不能剥离头部唯一可执行 Go：got=%v want=[%q]", gotPaths, raw0655)
			}
		}
	})

	t.Run("preserves explicit empty PATH=", func(t *testing.T) {
		got := cleanChildEnv([]string{
			"HOME=/home/testuser",
			"GOROOT=/tmp/fake/g1",
			"PATH=",
		}, "/tmp/fake/g1", "")
		if gotPaths := envEntries(got, "PATH"); !slices.Equal(gotPaths, []string{""}) {
			t.Fatalf("显式空 PATH= 应保留为空串而非省略：got=%v want=[\"\"]", gotPaths)
		}
	})

	t.Run("anchors relative paths and relative cwd for system dir guard, stripBins, and pathEntryInList", func(t *testing.T) {
		addSysDir := func(m map[string]struct{}, p string) {
			m[filepath.Clean(p)] = struct{}{}
			if resolved, err := filepath.EvalSymlinks(p); err == nil && resolved != "" {
				m[filepath.Clean(resolved)] = struct{}{}
			}
		}

		// 1. 真实 /usr 下相对路径与相对 --cwd：校验根保护（.. -> /）、../bin、local/bin 与 --cwd local 下的 bin
		t.Run("real /usr relative paths and root protection", func(t *testing.T) {
			info, err := os.Stat("/usr")
			if err != nil || !info.IsDir() {
				t.Skip("/usr 不存在，跳过真实 /usr 相对路径测试")
			}
			userBin := filepath.Join(t.TempDir(), "user-bin")
			makeExecutable(t, filepath.Join(userBin, "go"))
			sysDirs := systemBinDirSet()

			t.Chdir("/usr")
			if !isSystemBinDir("..", ".", sysDirs) {
				t.Fatalf("在 /usr 且 cwd=. 下 isSystemBinDir(\"..\", \".\") 应受根目录保护返回 true")
			}
			if !isSystemBinDir("../bin", ".", sysDirs) {
				t.Fatalf("在 /usr 且 cwd=. 下 isSystemBinDir(\"../bin\", \".\") 应命中 /bin 或 /usr/bin 返回 true")
			}
			if !isSystemBinDir("local/bin", ".", sysDirs) {
				t.Fatalf("在 /usr 且 cwd=. 下 isSystemBinDir(\"local/bin\", \".\") 应命中 /usr/local/bin 返回 true")
			}
			if !isSystemBinDir("bin", "local", sysDirs) {
				t.Fatalf("在 /usr 且 cwd=local 下 isSystemBinDir(\"bin\", \"local\") 应命中 /usr/local/bin 返回 true")
			}

			rawParentBin := strings.Join([]string{"../bin", userBin}, sep)
			gotParentBin := cleanChildEnv([]string{
				"GOROOT=..",
				"PATH=" + rawParentBin,
			}, "..", ".")
			if gotPaths := envEntries(gotParentBin, "PATH"); !slices.Equal(gotPaths, []string{rawParentBin}) {
				t.Fatalf("在 /usr 下 GOROOT=.. 与 --cwd . 不得绕过根保护剥离 ../bin：got=%v want=[%q]", gotPaths, rawParentBin)
			}

			rawLocalBin := strings.Join([]string{"local/bin", userBin}, sep)
			gotLocalBin := cleanChildEnv([]string{
				"GOROOT=local",
				"PATH=" + rawLocalBin,
			}, "local", ".")
			if gotPaths := envEntries(gotLocalBin, "PATH"); !slices.Equal(gotPaths, []string{rawLocalBin}) {
				t.Fatalf("在 /usr 下 --cwd . 不得剥离 local/bin：got=%v want=[%q]", gotPaths, rawLocalBin)
			}

			rawBinInLocal := strings.Join([]string{"bin", userBin}, sep)
			gotBinInLocal := cleanChildEnv([]string{
				"GOROOT=local",
				"PATH=" + rawBinInLocal,
			}, "local", "local")
			if gotPaths := envEntries(gotBinInLocal, "PATH"); !slices.Equal(gotPaths, []string{rawBinInLocal}) {
				t.Fatalf("在 /usr 下 --cwd local 不得剥离 bin：got=%v want=[%q]", gotPaths, rawBinInLocal)
			}
		})

		// 2. 合成模型分别验证非 usrmerge 与 usrmerge（含 !hasDotDotSegment 回退分支）相对 --cwd 系统目录防护
		t.Run("non-usrmerge relative system dirs", func(t *testing.T) {
			baseRaw := t.TempDir()
			base, err := filepath.EvalSymlinks(baseRaw)
			if err != nil {
				base = baseRaw
			}
			nonUMRoot := filepath.Join(base, "non-usrmerge")
			nonUMBin := makeFakeGoDist(t, nonUMRoot)
			nonUMUsr := filepath.Join(nonUMRoot, "usr")
			nonUMUsrBin := filepath.Join(nonUMUsr, "bin")
			nonUMUsrLocalBin := filepath.Join(nonUMUsr, "local", "bin")
			for _, d := range []string{nonUMUsrBin, nonUMUsrLocalBin} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			nonUMSysDirs := make(map[string]struct{})
			addSysDir(nonUMSysDirs, nonUMBin)
			addSysDir(nonUMSysDirs, nonUMUsrBin)
			addSysDir(nonUMSysDirs, nonUMUsrLocalBin)

			t.Chdir(nonUMUsr)
			if !isSystemBinDir("../bin", ".", nonUMSysDirs) {
				t.Fatalf("非 usrmerge 模型下 isSystemBinDir(\"../bin\", \".\") 应返回 true")
			}
			if isGoDistBin("../bin", ".", nonUMSysDirs) {
				t.Fatalf("非 usrmerge 模型下 isGoDistBin(\"../bin\", \".\") 不应对系统目录返回 true")
			}
			if !isSystemBinDir("local/bin", ".", nonUMSysDirs) {
				t.Fatalf("非 usrmerge 模型下 isSystemBinDir(\"local/bin\", \".\") 应返回 true")
			}
			if !isSystemBinDir("bin", "local", nonUMSysDirs) {
				t.Fatalf("非 usrmerge 模型下 isSystemBinDir(\"bin\", \"local\") 应返回 true")
			}
		})

		t.Run("usrmerge relative system dirs and fallback", func(t *testing.T) {
			baseRaw := t.TempDir()
			base, err := filepath.EvalSymlinks(baseRaw)
			if err != nil {
				base = baseRaw
			}
			umRoot := filepath.Join(base, "usrmerge")
			umUsr := filepath.Join(umRoot, "usr")
			umUsrBin := filepath.Join(umUsr, "bin")
			umStoreBin := filepath.Join(umRoot, "store-bin")
			for _, d := range []string{umUsrBin, umStoreBin, filepath.Join(umUsr, "local")} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			umBinLink := filepath.Join(umRoot, "bin")
			if err := os.Symlink(filepath.Join("usr", "bin"), umBinLink); err != nil {
				t.Fatal(err)
			}
			umUsrLocalBinLink := filepath.Join(umUsr, "local", "bin")
			if err := os.Symlink(umStoreBin, umUsrLocalBinLink); err != nil {
				t.Fatal(err)
			}
			umSysDirs := make(map[string]struct{})
			addSysDir(umSysDirs, umBinLink)
			addSysDir(umSysDirs, umUsrBin)
			// 仅登记软链路径 umUsrLocalBinLink（不登记 umStoreBin），专测 !hasDotDotSegment(probe) 回退分支的绝对锚定
			umSysDirs[filepath.Clean(umUsrLocalBinLink)] = struct{}{}

			t.Chdir(umUsr)
			if !isSystemBinDir("../bin", ".", umSysDirs) {
				t.Fatalf("usrmerge 模型下 isSystemBinDir(\"../bin\", \".\") 应返回 true")
			}
			if !isSystemBinDir("local/bin", ".", umSysDirs) {
				t.Fatalf("usrmerge 模型下 isSystemBinDir(\"local/bin\", \".\") 应经 !hasDotDotSegment 绝对锚定返回 true")
			}
			if !isSystemBinDir("bin", "local", umSysDirs) {
				t.Fatalf("usrmerge 模型下 isSystemBinDir(\"bin\", \"local\") 应经 !hasDotDotSegment 绝对锚定返回 true")
			}
		})

		// 3. 相对 --cwd sub 下绝对 GOROOT 与相对 PATH[0]=sdk/bin 的 stripBins 与 pathEntryInList 一致性
		t.Run("relative cwd sub matches absolute GOROOT in stripBins and pathEntryInList", func(t *testing.T) {
			relBase := t.TempDir()
			sdkRoot := filepath.Join(relBase, "sub", "sdk")
			sdkBin := makeFakeGoDist(t, sdkRoot)
			userBin := filepath.Join(relBase, "user-bin")
			makeExecutable(t, filepath.Join(userBin, "go"))

			t.Chdir(relBase)
			gotSub := cleanChildEnv([]string{
				"GOROOT=" + sdkRoot,
				"PATH=" + strings.Join([]string{filepath.Join("sdk", "bin"), userBin}, sep),
			}, sdkRoot, "sub")
			if gotPaths := envEntries(gotSub, "PATH"); !slices.Equal(gotPaths, []string{userBin}) {
				t.Fatalf("相对 --cwd sub 下绝对 GOROOT 应锚定并剥离相对 sdk/bin：got=%v want=[%q]", gotPaths, userBin)
			}
			if !pathEntryInList(filepath.Join("sdk", "bin"), []string{sdkBin}, "sub") {
				t.Fatalf("相对 --cwd sub 下 pathEntryInList(\"sdk/bin\", [<abs>/sub/sdk/bin], \"sub\") 应返回 true")
			}
			if pathEntryInList(sdkBin, []string{filepath.Join("sdk", "bin")}, "sub") {
				t.Fatalf("绝对头部项绝不能将相对后续候选判为安全重复副本")
			}
		})

		// 4. 相对 --cwd 含软链且 raw 含 .. 时，anchorRaw 绝不得提前词法折叠 <symlink>/..
		t.Run("relative cwd with symlink preserves POSIX .. semantics", func(t *testing.T) {
			symBase := t.TempDir()
			realSub := filepath.Join(symBase, "real", "sub")
			if err := os.MkdirAll(realSub, 0o755); err != nil {
				t.Fatal(err)
			}
			realGoRoot := filepath.Join(symBase, "real", "go")
			makeFakeGoDist(t, realGoRoot)
			xDir := filepath.Join(symBase, "x")
			emptyXGoBin := filepath.Join(xDir, "go", "bin")
			if err := os.MkdirAll(emptyXGoBin, 0o755); err != nil {
				t.Fatal(err)
			}
			xLink := filepath.Join(xDir, "link")
			if err := os.Symlink(filepath.Join("..", "real", "sub"), xLink); err != nil {
				t.Fatal(err)
			}
			symUserBin := filepath.Join(symBase, "user-bin")
			makeExecutable(t, filepath.Join(symUserBin, "go"))

			t.Chdir(symBase)
			relSymCwd := filepath.Join("x", "link")
			relParentGoBin := filepath.Join("..", "go", "bin")
			gotRelSymStrip := cleanChildEnv([]string{
				"GOROOT=" + realGoRoot,
				"PATH=" + strings.Join([]string{relParentGoBin, symUserBin}, sep),
			}, realGoRoot, relSymCwd)
			if gotPaths := envEntries(gotRelSymStrip, "PATH"); !slices.Equal(gotPaths, []string{symUserBin}) {
				t.Fatalf("相对 --cwd x/link 与 ../go/bin 应按 POSIX 解析到 real/go/bin 并剥离：got=%v want=[%q]", gotPaths, symUserBin)
			}

			rawRelSymSole := strings.Join([]string{relParentGoBin, emptyXGoBin}, sep)
			gotRelSymKeep := cleanChildEnv([]string{
				"GOROOT=" + realGoRoot,
				"PATH=" + rawRelSymSole,
			}, realGoRoot, relSymCwd)
			if gotPaths := envEntries(gotRelSymKeep, "PATH"); !slices.Equal(gotPaths, []string{rawRelSymSole}) {
				t.Fatalf("相对 --cwd x/link 与 ../go/bin 不得因词法折叠误判与空目录 x/go/bin 重复而剥离唯一 Go：got=%v want=[%q]", gotPaths, rawRelSymSole)
			}
		})
	})

	t.Run("resolves relative GOROOT and runtimeGOROOT against process cwd rather than child cwd", func(t *testing.T) {
		base := t.TempDir()
		procCwd := filepath.Join(base, "proc-cwd")
		procMyGoRoot := filepath.Join(procCwd, "my-go")
		procMyGoBin := makeFakeGoDist(t, procMyGoRoot)

		targetCwd := filepath.Join(base, "target-cwd")
		targetMyGoRoot := filepath.Join(targetCwd, "my-go")
		targetMyGoBin := makeFakeGoDist(t, targetMyGoRoot)

		emptyTargetCwd := filepath.Join(base, "empty-target-cwd")
		if err := os.MkdirAll(emptyTargetCwd, 0o755); err != nil {
			t.Fatal(err)
		}
		distroBin := filepath.Join(base, "distro-bin")
		makeExecutable(t, filepath.Join(distroBin, "go"))

		t.Chdir(procCwd)
		relGOROOT := "." + string(os.PathSeparator) + "my-go"

		for _, src := range []struct {
			name          string
			envGOROOT     string
			runtimeGOROOT string
		}{
			{name: "env GOROOT", envGOROOT: relGOROOT, runtimeGOROOT: ""},
			{name: "runtime GOROOT", envGOROOT: "", runtimeGOROOT: relGOROOT},
		} {
			t.Run(src.name, func(t *testing.T) {
				buildEnv := func(pathVal string) []string {
					env := []string{"HOME=/home/testuser", "PATH=" + pathVal}
					if src.envGOROOT != "" {
						env = append(env, "GOROOT="+src.envGOROOT)
					}
					return env
				}

				// 正向保护：进程 cwd 与 targetCwd 各有 my-go，绝不能误按 targetCwd 解析 ./my-go 剥离目标仓 Go SDK
				rawTarget := strings.Join([]string{targetMyGoBin, distroBin}, sep)
				for _, childCwd := range []string{targetCwd, filepath.Join("..", "target-cwd")} {
					gotKeep := cleanChildEnv(buildEnv(rawTarget), src.runtimeGOROOT, childCwd)
					if gotPaths := envEntries(gotKeep, "PATH"); !slices.Equal(gotPaths, []string{rawTarget}) {
						t.Fatalf("相对 GOROOT 应按进程 cwd 解析，不得误剥 --cwd(%q) 的 my-go/bin：got=%v want=[%q]", childCwd, gotPaths, rawTarget)
					}
				}

				// 反向剥离：targetCwd 不含 my-go（或含不同 my-go）时，仍应按进程 cwd 锚定并剥离 <procCwd>/my-go/bin
				rawProc := strings.Join([]string{procMyGoBin, distroBin}, sep)
				for _, childCwd := range []string{emptyTargetCwd, targetCwd, filepath.Join("..", "empty-target-cwd")} {
					gotStrip := cleanChildEnv(buildEnv(rawProc), src.runtimeGOROOT, childCwd)
					if gotPaths := envEntries(gotStrip, "PATH"); !slices.Equal(gotPaths, []string{distroBin}) {
						t.Fatalf("相对 GOROOT 应按进程 cwd 剥离 <procCwd>/my-go/bin（--cwd=%q）：got=%v want=[%q]", childCwd, gotPaths, distroBin)
					}
				}
			})
		}
	})
}

func TestCleanChildEnvGetwdFailureFailClosed(t *testing.T) {
	sep := string(os.PathListSeparator)
	sysDirs := systemBinDirSet()

	brokenGetwds := []struct {
		name  string
		getwd func() (string, error)
	}{
		{
			name: "getwd returns error",
			getwd: func() (string, error) {
				return "", errors.New("permission denied")
			},
		},
		{
			name: "getwd returns empty string",
			getwd: func() (string, error) {
				return "", nil
			},
		},
		{
			name: "getwd returns relative path",
			getwd: func() (string, error) {
				return "relative/working/dir", nil
			},
		},
	}

	t.Run("isProtectedDir rejects non-absolute paths fail-closed", func(t *testing.T) {
		for _, rel := range []string{"", ".", "..", "../bin", "../usr/bin", "local/bin", "bin", "rel/go/bin"} {
			if !isProtectedDir(rel, sysDirs) {
				t.Fatalf("isProtectedDir(%q) 应对非绝对路径 fail-closed 返回 true", rel)
			}
		}
		if isProtectedDir("/tmp/custom-go/bin", sysDirs) {
			t.Fatalf("isProtectedDir 不应误拦截普通绝对路径")
		}
	})

	for _, gw := range brokenGetwds {
		t.Run(gw.name, func(t *testing.T) {
			r := pathResolver{getwd: gw.getwd}

			t.Run("anchorRaw, canonicalPath, isSystemBinDir, isGoDistBin, and pathEntryInList fail closed", func(t *testing.T) {
				base := t.TempDir()
				relGoRoot := filepath.Join(base, "rel-go")
				makeFakeGoDist(t, relGoRoot)
				t.Chdir(base)

				for _, cwd := range []string{"", ".", "local"} {
					for _, raw := range []string{"..", "../bin", "../usr/bin", "local/bin", "bin", filepath.Join("rel-go", "bin")} {
						if got, ok := r.anchorRaw(raw, cwd); ok || got != "" {
							t.Fatalf("getwd 失败时 anchorRaw(%q, %q) 应返回 (\"\", false)，实际 (%q, %v)", raw, cwd, got, ok)
						}
						if canon, ok := r.canonicalPath(raw, cwd); ok || canon != "" {
							t.Fatalf("getwd 失败时 canonicalPath(%q, %q) 应返回 (\"\", false)，实际 (%q, %v)", raw, cwd, canon, ok)
						}
						if !r.isSystemBinDir(raw, cwd, sysDirs) {
							t.Fatalf("getwd 失败时 isSystemBinDir(%q, %q) 应 fail-closed 返回 true", raw, cwd)
						}
						if r.isGoDistBin(raw, cwd, sysDirs) {
							t.Fatalf("getwd 失败时 isGoDistBin(%q, %q) 应 fail-closed 返回 false", raw, cwd)
						}
					}

					if r.pathEntryInList("rel-a", []string{"rel-b"}, cwd) {
						t.Fatalf("getwd 失败时 pathEntryInList(%q, [\"rel-b\"], %q) 不应把空串误判相等", "rel-a", cwd)
					}
					if r.pathEntryInList("rel-a", []string{"rel-a"}, cwd) {
						t.Fatalf("getwd 失败时 pathEntryInList(%q, [\"rel-a\"], %q) 不应把未锚定相对路径判为安全重复", "rel-a", cwd)
					}
					if r.pathEntryInList("rel-a", []string{"/abs/bin"}, cwd) {
						t.Fatalf("getwd 失败时 pathEntryInList(%q, [\"/abs/bin\"], %q) 应返回 false", "rel-a", cwd)
					}
					if !r.pathEntryInList("/abs/bin", []string{"/abs/bin"}, cwd) {
						t.Fatalf("绝对路径 pathEntryInList 不应受 getwd 失败影响")
					}
				}

				// 绝对 raw 与绝对 cwd 均不依赖 getwd
				if got, ok := r.anchorRaw("/usr/bin", "."); !ok || got != "/usr/bin" {
					t.Fatalf("绝对 raw 不依赖 getwd：got=(%q, %v)", got, ok)
				}
				if got, ok := r.anchorRaw("bin", "/usr"); !ok || got != "/usr/bin" {
					t.Fatalf("绝对 cwd 下相对 raw 不依赖 getwd：got=(%q, %v)", got, ok)
				}
				if !r.isSystemBinDir("bin", "/usr", sysDirs) {
					t.Fatalf("绝对 cwd=/usr 下 isSystemBinDir(\"bin\", \"/usr\") 应返回 true")
				}
				if r.isSystemBinDir("custom-bin", base, sysDirs) {
					t.Fatalf("绝对非系统 cwd 下普通目录不应误判系统目录")
				}
			})

			t.Run("real /usr relative GOROOT and PATH stay unstripped when getwd fails", func(t *testing.T) {
				info, err := os.Stat("/usr")
				if err != nil || !info.IsDir() {
					t.Skip("/usr 不存在，跳过真实 /usr 测试")
				}
				userBin := filepath.Join(t.TempDir(), "user-bin")
				makeExecutable(t, filepath.Join(userBin, "go"))
				t.Chdir("/usr")

				cases := []struct {
					name    string
					goroot  string
					cwd     string
					pathBin string
				}{
					{name: "GOROOT=.. (root) cwd=.", goroot: "..", cwd: ".", pathBin: "../bin"},
					{name: "GOROOT=.. (root) cwd=empty", goroot: "..", cwd: "", pathBin: "../bin"},
					{name: "GOROOT=../usr cwd=.", goroot: "../usr", cwd: ".", pathBin: "../usr/bin"},
					{name: "GOROOT=../usr cwd=empty", goroot: "../usr", cwd: "", pathBin: "../usr/bin"},
					{name: "GOROOT=local cwd=.", goroot: "local", cwd: ".", pathBin: "local/bin"},
					{name: "GOROOT=local cwd=local", goroot: "local", cwd: "local", pathBin: "bin"},
				}
				for _, tc := range cases {
					t.Run(tc.name, func(t *testing.T) {
						rawPath := strings.Join([]string{tc.pathBin, userBin}, sep)
						gotEnv := r.cleanChildEnv([]string{
							"HOME=/home/testuser",
							"GOROOT=" + tc.goroot,
							"PATH=" + rawPath,
						}, "", tc.cwd, defaultHasGoInPath)
						if goroots := envEntries(gotEnv, "GOROOT"); len(goroots) != 0 {
							t.Fatalf("仍应剥离 GOROOT 键，实际：%v", goroots)
						}
						if gotPaths := envEntries(gotEnv, "PATH"); !slices.Equal(gotPaths, []string{rawPath}) {
							t.Fatalf("getwd 失败时相对 env GOROOT=%q 与 cwd=%q 不得剥离 %q：got=%v want=[%q]", tc.goroot, tc.cwd, tc.pathBin, gotPaths, rawPath)
						}

						gotRT := r.cleanChildEnv([]string{
							"HOME=/home/testuser",
							"PATH=" + rawPath,
						}, tc.goroot, tc.cwd, defaultHasGoInPath)
						if gotPaths := envEntries(gotRT, "PATH"); !slices.Equal(gotPaths, []string{rawPath}) {
							t.Fatalf("getwd 失败时相对 runtimeGOROOT=%q 与 cwd=%q 不得剥离 %q：got=%v want=[%q]", tc.goroot, tc.cwd, tc.pathBin, gotPaths, rawPath)
						}
					})
				}
			})

			t.Run("synthetic relative GOROOT, dist fallback, and toolchain cache stay unstripped while absolute still works", func(t *testing.T) {
				base := t.TempDir()
				fakeRoot := filepath.Join(base, "fake-root")
				fakeUsr := filepath.Join(fakeRoot, "usr")
				for _, d := range []string{
					filepath.Join(fakeRoot, "bin"),
					filepath.Join(fakeUsr, "bin"),
					filepath.Join(fakeUsr, "local", "bin"),
					filepath.Join(fakeUsr, "golang.org", "toolchain@v0.0.1-go1.27.5.linux-amd64", "bin"),
				} {
					if err := os.MkdirAll(d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				makeFakeGoDist(t, filepath.Join(fakeUsr, "rel-go"))
				absGoRoot := filepath.Join(base, "abs-go")
				absGoBin := makeFakeGoDist(t, absGoRoot)
				userBin := filepath.Join(base, "user-bin")
				makeExecutable(t, filepath.Join(userBin, "go"))

				t.Chdir(fakeUsr)

				// 1. 相对 GOROOT 指向模拟 / 或 /usr 且 cwd 为空或相对：不得入 stripBins，也不得剥离 PATH
				for _, tc := range []struct {
					goroot  string
					cwd     string
					pathBin string
				}{
					{goroot: "..", cwd: ".", pathBin: "../bin"},
					{goroot: "..", cwd: "", pathBin: "../bin"},
					{goroot: "../usr", cwd: ".", pathBin: "../usr/bin"},
					{goroot: "local", cwd: "local", pathBin: "bin"},
					{goroot: "rel-go", cwd: ".", pathBin: "rel-go/bin"},
				} {
					rawPath := strings.Join([]string{tc.pathBin, userBin}, sep)
					got := r.cleanChildEnv([]string{
						"GOROOT=" + tc.goroot,
						"PATH=" + rawPath,
					}, tc.goroot, tc.cwd, defaultHasGoInPath)
					if gotPaths := envEntries(got, "PATH"); !slices.Equal(gotPaths, []string{rawPath}) {
						t.Fatalf("getwd 失败时相对 GOROOT=%q cwd=%q 不得剥离 %q：got=%v want=[%q]", tc.goroot, tc.cwd, tc.pathBin, gotPaths, rawPath)
					}
				}

				// 2. 无 GOROOT 时 dist fallback 与相对 toolchain cache 在相对/空 cwd 下均 fail-closed 不剥离
				for _, cwd := range []string{"", "."} {
					rawDist := strings.Join([]string{"rel-go/bin", userBin}, sep)
					gotDist := r.cleanChildEnv([]string{"PATH=" + rawDist}, "", cwd, defaultHasGoInPath)
					if gotPaths := envEntries(gotDist, "PATH"); !slices.Equal(gotPaths, []string{rawDist}) {
						t.Fatalf("getwd 失败且 cwd=%q 时 dist fallback 不得剥离相对路径：got=%v want=[%q]", cwd, gotPaths, rawDist)
					}

					rawTC := strings.Join([]string{"golang.org/toolchain@v0.0.1-go1.27.5.linux-amd64/bin", userBin}, sep)
					gotTC := r.cleanChildEnv([]string{"PATH=" + rawTC}, "", cwd, defaultHasGoInPath)
					if gotPaths := envEntries(gotTC, "PATH"); !slices.Equal(gotPaths, []string{rawTC}) {
						t.Fatalf("getwd 失败且 cwd=%q 时不得剥离相对 toolchain cache 路径：got=%v want=[%q]", cwd, gotPaths, rawTC)
					}
				}

				// 3. 正向对照：绝对 GOROOT + 绝对 PATH（即使 cwd="."），以及绝对 GOROOT + 绝对 cwd + 相对 PATH，均不依赖 getwd
				gotAbs := r.cleanChildEnv([]string{
					"GOROOT=" + absGoRoot,
					"PATH=" + strings.Join([]string{absGoBin, userBin}, sep),
				}, absGoRoot, ".", defaultHasGoInPath)
				if gotPaths := envEntries(gotAbs, "PATH"); !slices.Equal(gotPaths, []string{userBin}) {
					t.Fatalf("绝对 GOROOT 与绝对 PATH 不依赖 getwd，应正常剥离：got=%v want=[%q]", gotPaths, userBin)
				}

				gotAbsCwd := r.cleanChildEnv([]string{
					"GOROOT=" + filepath.Join(fakeUsr, "rel-go"),
					"PATH=" + strings.Join([]string{"rel-go/bin", userBin}, sep),
				}, filepath.Join(fakeUsr, "rel-go"), fakeUsr, defaultHasGoInPath)
				if gotPaths := envEntries(gotAbsCwd, "PATH"); !slices.Equal(gotPaths, []string{userBin}) {
					t.Fatalf("绝对 GOROOT 与绝对 cwd 下相对 PATH 不依赖 getwd，应正常剥离：got=%v want=[%q]", gotPaths, userBin)
				}
			})
		})
	}
}

func TestCallPassesCleanEnvToChild(t *testing.T) {
	sep := string(os.PathListSeparator)

	t.Run("strips non-pattern GOROOT and nested toolchain cache while keeping user go", func(t *testing.T) {
		base := t.TempDir()
		dumpDir := t.TempDir()

		fakeGOROOT := filepath.Join(base, "custom-go")
		fakeGOROOTBin := filepath.Join(fakeGOROOT, "bin")
		if err := os.MkdirAll(fakeGOROOTBin, 0o755); err != nil {
			t.Fatal(err)
		}
		fakeToolchainBin := filepath.Join(base, "golang.org", "toolchain@v0.0.1-go1.27.5.linux-amd64", "bin")
		if err := os.MkdirAll(fakeToolchainBin, 0o755); err != nil {
			t.Fatal(err)
		}
		userBin := filepath.Join(base, "user-bin")
		makeExecutable(t, filepath.Join(userBin, "go"))
		otherBin := filepath.Join(base, "other-bin")
		if err := os.MkdirAll(otherBin, 0o755); err != nil {
			t.Fatal(err)
		}

		t.Setenv("GOROOT", fakeGOROOT)
		t.Setenv("PATH", strings.Join([]string{fakeGOROOTBin, fakeToolchainBin, userBin, otherBin}, sep))
		t.Setenv("PSTACK_TEST_DUMP_DIR", dumpDir)
		t.Setenv("PSTACK_TEST_KEEP", "preserved-value")
		t.Setenv("PSTACK_SEAT_CODEX", writeEnvDumpCodex(t))

		code, out, recs := runSeat(t, "--from", "claude-code", "--seat", "codex-sol-high", "--role", "check", "--cwd", t.TempDir())
		if code != 0 || out != "env checked" || len(recs) != 1 || !recs[0].OK {
			t.Fatalf("调用假席位失败：code=%d out=%q recs=%+v", code, out, recs)
		}

		if got := readFileString(t, filepath.Join(dumpDir, "goroot_state")); got != "unset" {
			t.Fatalf("子进程不应继承 GOROOT，实际：%q", got)
		}
		wantPath := "set:" + strings.Join([]string{userBin, otherBin}, sep)
		if got := readFileString(t, filepath.Join(dumpDir, "path_state")); got != wantPath {
			t.Fatalf("子进程 PATH 应仅剥离头部 GOROOT/嵌套工具链并保留用户路径：got=%q want=%q", got, wantPath)
		}
		if got := readFileString(t, filepath.Join(dumpDir, "home")); got != os.Getenv("HOME") {
			t.Fatalf("子进程 HOME 被改坏：got=%q want=%q", got, os.Getenv("HOME"))
		}
		if got := readFileString(t, filepath.Join(dumpDir, "keep")); got != "preserved-value" {
			t.Fatalf("子进程其他环境变量丢失：got=%q", got)
		}
	})

	t.Run("preserves head Go when process cwd has relative go but --cwd does not", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			suffix string
		}{
			{name: "relative bin segment", suffix: "bin"},
			{name: "trailing empty segment", suffix: ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				base := t.TempDir()
				dumpDir := t.TempDir()
				procCwd := filepath.Join(base, "proc-cwd")
				makeExecutable(t, filepath.Join(procCwd, "go"))
				makeExecutable(t, filepath.Join(procCwd, "bin", "go"))
				targetCwd := filepath.Join(base, "target-cwd")
				if err := os.MkdirAll(targetCwd, 0o755); err != nil {
					t.Fatal(err)
				}
				stdRoot := filepath.Join(base, "std-go")
				stdBin := makeFakeGoDist(t, stdRoot)

				t.Chdir(procCwd)
				rawPath := stdBin + sep + tc.suffix
				t.Setenv("GOROOT", stdRoot)
				t.Setenv("PATH", rawPath)
				t.Setenv("PSTACK_TEST_DUMP_DIR", dumpDir)
				t.Setenv("PSTACK_TEST_KEEP", "cwd-check")
				t.Setenv("PSTACK_SEAT_CODEX", writeEnvDumpCodex(t))

				code, out, recs := runSeat(t, "--from", "claude-code", "--seat", "codex-sol-high", "--role", "check", "--cwd", targetCwd)
				if code != 0 || out != "env checked" || len(recs) != 1 || !recs[0].OK {
					t.Fatalf("调用假席位失败：code=%d out=%q recs=%+v", code, out, recs)
				}
				wantPath := "set:" + rawPath
				if got := readFileString(t, filepath.Join(dumpDir, "path_state")); got != wantPath {
					t.Fatalf("--cwd 无 go 时不应因进程 cwd 含相对/空段 go 剥离唯一 Go：got=%q want=%q", got, wantPath)
				}
			})
		}
	})

	t.Run("preserves sole standard Go install with and without go run duplicate", func(t *testing.T) {
		for _, dup := range []bool{true, false} {
			name := "single"
			if dup {
				name = "duplicated"
			}
			t.Run(name, func(t *testing.T) {
				base := t.TempDir()
				dumpDir := t.TempDir()
				stdRoot := filepath.Join(base, "std-go")
				stdBin := makeFakeGoDist(t, stdRoot)
				otherBin := filepath.Join(base, "other-bin")
				if err := os.MkdirAll(otherBin, 0o755); err != nil {
					t.Fatal(err)
				}

				pathParts := []string{stdBin, otherBin}
				if dup {
					pathParts = []string{stdBin, stdBin, otherBin}
				}
				t.Setenv("GOROOT", stdRoot)
				t.Setenv("PATH", strings.Join(pathParts, sep))
				t.Setenv("PSTACK_TEST_DUMP_DIR", dumpDir)
				t.Setenv("PSTACK_TEST_KEEP", "std-go")
				t.Setenv("PSTACK_SEAT_CODEX", writeEnvDumpCodex(t))

				code, out, recs := runSeat(t, "--from", "claude-code", "--seat", "codex-sol-high", "--role", "check", "--cwd", t.TempDir())
				if code != 0 || out != "env checked" || len(recs) != 1 || !recs[0].OK {
					t.Fatalf("调用假席位失败：code=%d out=%q recs=%+v", code, out, recs)
				}
				if got := readFileString(t, filepath.Join(dumpDir, "goroot_state")); got != "unset" {
					t.Fatalf("子进程不应继承 GOROOT，实际：%q", got)
				}
				wantPath := "set:" + strings.Join([]string{stdBin, otherBin}, sep)
				if got := readFileString(t, filepath.Join(dumpDir, "path_state")); got != wantPath {
					t.Fatalf("标准单 Go 安装应保留唯一 Go bin：got=%q want=%q", got, wantPath)
				}
			})
		}
	})

	t.Run("forwards --cwd to cleanChildEnv for relative toolchain cache symlink", func(t *testing.T) {
		t.Run("strips relative toolchain symlink present only in --cwd", func(t *testing.T) {
			base := t.TempDir()
			dumpDir := t.TempDir()
			procCwd := filepath.Join(base, "proc-cwd")
			targetCwd := filepath.Join(base, "target-cwd")
			tcBin := filepath.Join(base, "cache", "golang.org", "toolchain@v0.0.1-go1.27.5.linux-amd64", "bin")
			userBin := filepath.Join(base, "user-bin")
			for _, d := range []string{procCwd, targetCwd, tcBin} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			makeExecutable(t, filepath.Join(userBin, "go"))
			if err := os.Symlink(tcBin, filepath.Join(targetCwd, "tc-link")); err != nil {
				t.Fatal(err)
			}

			t.Chdir(procCwd)
			t.Setenv("GOROOT", "")
			t.Setenv("PATH", strings.Join([]string{"tc-link", userBin}, sep))
			t.Setenv("PSTACK_TEST_DUMP_DIR", dumpDir)
			t.Setenv("PSTACK_TEST_KEEP", "cwd-tc-strip")
			t.Setenv("PSTACK_SEAT_CODEX", writeEnvDumpCodex(t))

			code, out, recs := runSeat(t, "--from", "claude-code", "--seat", "codex-sol-high", "--role", "check", "--cwd", targetCwd)
			if code != 0 || out != "env checked" || len(recs) != 1 || !recs[0].OK {
				t.Fatalf("调用假席位失败：code=%d out=%q recs=%+v", code, out, recs)
			}
			if got := readFileString(t, filepath.Join(dumpDir, "goroot_state")); got != "unset" {
				t.Fatalf("子进程不应继承 GOROOT，实际：%q", got)
			}
			wantPath := "set:" + userBin
			if got := readFileString(t, filepath.Join(dumpDir, "path_state")); got != wantPath {
				t.Fatalf("call() 应透传 --cwd 以剥离仅存在于 targetCwd 的工具链软链：got=%q want=%q", got, wantPath)
			}
		})

		t.Run("keeps relative toolchain symlink present only in process cwd", func(t *testing.T) {
			base := t.TempDir()
			dumpDir := t.TempDir()
			procCwd := filepath.Join(base, "proc-cwd")
			targetCwd := filepath.Join(base, "target-cwd")
			tcBin := filepath.Join(base, "cache", "golang.org", "toolchain@v0.0.1-go1.27.5.linux-amd64", "bin")
			userBin := filepath.Join(base, "user-bin")
			for _, d := range []string{procCwd, filepath.Join(targetCwd, "tc-link"), tcBin} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			makeExecutable(t, filepath.Join(userBin, "go"))
			if err := os.Symlink(tcBin, filepath.Join(procCwd, "tc-link")); err != nil {
				t.Fatal(err)
			}

			t.Chdir(procCwd)
			rawPath := strings.Join([]string{"tc-link", userBin}, sep)
			t.Setenv("GOROOT", "")
			t.Setenv("PATH", rawPath)
			t.Setenv("PSTACK_TEST_DUMP_DIR", dumpDir)
			t.Setenv("PSTACK_TEST_KEEP", "cwd-tc-keep")
			t.Setenv("PSTACK_SEAT_CODEX", writeEnvDumpCodex(t))

			code, out, recs := runSeat(t, "--from", "claude-code", "--seat", "codex-sol-high", "--role", "check", "--cwd", targetCwd)
			if code != 0 || out != "env checked" || len(recs) != 1 || !recs[0].OK {
				t.Fatalf("调用假席位失败：code=%d out=%q recs=%+v", code, out, recs)
			}
			if got := readFileString(t, filepath.Join(dumpDir, "goroot_state")); got != "unset" {
				t.Fatalf("子进程不应继承 GOROOT，实际：%q", got)
			}
			wantPath := "set:" + rawPath
			if got := readFileString(t, filepath.Join(dumpDir, "path_state")); got != wantPath {
				t.Fatalf("call() 应透传 --cwd，不得因进程 cwd 存在工具链软链而误剥 targetCwd 的普通目录：got=%q want=%q", got, wantPath)
			}
		})
	})

	t.Run("forwards --cwd to cleanChildEnv for absolute GOROOT with relative PATH", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			relativeCwd bool
		}{
			{name: "absolute --cwd", relativeCwd: false},
			{name: "relative --cwd", relativeCwd: true},
		} {
			t.Run("strips matching relative PATH under "+tc.name, func(t *testing.T) {
				base := t.TempDir()
				dumpDir := t.TempDir()
				procCwd := filepath.Join(base, "proc-cwd")
				targetCwd := filepath.Join(base, "target-cwd")
				cwdArg := targetCwd
				if tc.relativeCwd {
					targetCwd = filepath.Join(procCwd, "sub-target")
					cwdArg = "sub-target"
				}
				relGoRoot := filepath.Join(targetCwd, "rel-go")
				if err := os.MkdirAll(filepath.Join(relGoRoot, "bin"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(procCwd, 0o755); err != nil {
					t.Fatal(err)
				}
				userBin := filepath.Join(base, "user-bin")
				makeExecutable(t, filepath.Join(userBin, "go"))

				t.Chdir(procCwd)
				t.Setenv("GOROOT", relGoRoot)
				t.Setenv("PATH", strings.Join([]string{filepath.Join("rel-go", "bin"), userBin}, sep))
				t.Setenv("PSTACK_TEST_DUMP_DIR", dumpDir)
				t.Setenv("PSTACK_TEST_KEEP", "cwd-goroot-strip")
				t.Setenv("PSTACK_SEAT_CODEX", writeEnvDumpCodex(t))

				code, out, recs := runSeat(t, "--from", "claude-code", "--seat", "codex-sol-high", "--role", "check", "--cwd", cwdArg)
				if code != 0 || out != "env checked" || len(recs) != 1 || !recs[0].OK {
					t.Fatalf("调用假席位失败：code=%d out=%q recs=%+v", code, out, recs)
				}
				if got, want := readFileString(t, filepath.Join(dumpDir, "pwd")), realDirPath(t, targetCwd); got != want {
					t.Fatalf("codex 子进程解析 -C 后的真实目录不符（--cwd=%q）：got=%q want=%q", cwdArg, got, want)
				}
				if got := readFileString(t, filepath.Join(dumpDir, "goroot_state")); got != "unset" {
					t.Fatalf("子进程不应继承 GOROOT，实际：%q", got)
				}
				wantPath := "set:" + userBin
				if got := readFileString(t, filepath.Join(dumpDir, "path_state")); got != wantPath {
					t.Fatalf("call() 应透传 --cwd(%q) 剥离匹配绝对 GOROOT 的相对 PATH：got=%q want=%q", cwdArg, got, wantPath)
				}
			})
		}

		t.Run("keeps relative PATH in --cwd when absolute GOROOT belongs to process cwd", func(t *testing.T) {
			base := t.TempDir()
			dumpDir := t.TempDir()
			procCwd := filepath.Join(base, "proc-cwd")
			targetCwd := filepath.Join(base, "target-cwd")
			procRelGo := filepath.Join(procCwd, "rel-go")
			for _, d := range []string{filepath.Join(procRelGo, "bin"), filepath.Join(targetCwd, "rel-go", "bin")} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			userBin := filepath.Join(base, "user-bin")
			makeExecutable(t, filepath.Join(userBin, "go"))

			t.Chdir(procCwd)
			rawPath := strings.Join([]string{filepath.Join("rel-go", "bin"), userBin}, sep)
			t.Setenv("GOROOT", procRelGo)
			t.Setenv("PATH", rawPath)
			t.Setenv("PSTACK_TEST_DUMP_DIR", dumpDir)
			t.Setenv("PSTACK_TEST_KEEP", "cwd-goroot-keep")
			t.Setenv("PSTACK_SEAT_CODEX", writeEnvDumpCodex(t))

			code, out, recs := runSeat(t, "--from", "claude-code", "--seat", "codex-sol-high", "--role", "check", "--cwd", targetCwd)
			if code != 0 || out != "env checked" || len(recs) != 1 || !recs[0].OK {
				t.Fatalf("调用假席位失败：code=%d out=%q recs=%+v", code, out, recs)
			}
			if got, want := readFileString(t, filepath.Join(dumpDir, "pwd")), realDirPath(t, targetCwd); got != want {
				t.Fatalf("codex 子进程解析 -C 后的真实目录不符：got=%q want=%q", got, want)
			}
			if got := readFileString(t, filepath.Join(dumpDir, "goroot_state")); got != "unset" {
				t.Fatalf("子进程不应继承 GOROOT，实际：%q", got)
			}
			wantPath := "set:" + rawPath
			if got := readFileString(t, filepath.Join(dumpDir, "path_state")); got != wantPath {
				t.Fatalf("call() 应透传 --cwd，不得因进程 cwd 匹配 GOROOT 误剥 targetCwd 下的相对 PATH：got=%q want=%q", got, wantPath)
			}
		})
	})
}

func TestCallCodexCwdDoesNotDoubleResolve(t *testing.T) {
	runCase := func(t *testing.T, procCwd, cwdArg, wantTarget string) {
		t.Helper()
		dumpDir := t.TempDir()
		t.Chdir(procCwd)
		t.Setenv("PSTACK_TEST_DUMP_DIR", dumpDir)
		t.Setenv("PSTACK_TEST_KEEP", "codex-cwd")
		t.Setenv("PSTACK_SEAT_CODEX", writeEnvDumpCodex(t))
		t.Setenv("PSTACK_SEAT_AGY", fakeCLI(t, "agy", false, ""))

		code, out, recs := runSeat(t, "--from", "claude-code", "--seat", "codex-sol-high", "--role", "check", "--cwd", cwdArg)
		if code != 0 || out != "env checked" || len(recs) != 1 || !recs[0].OK {
			t.Fatalf("调用假 codex 席位失败（--cwd=%q）：code=%d out=%q recs=%+v", cwdArg, code, out, recs)
		}
		if got, want := readFileString(t, filepath.Join(dumpDir, "pwd")), realDirPath(t, wantTarget); got != want {
			t.Fatalf("codex 实际工作目录不符（--cwd=%q）：got=%q want=%q", cwdArg, got, want)
		}
		if got := readFileString(t, filepath.Join(dumpDir, "cd_arg")); got != "." {
			t.Fatalf("codex 应接收 -C .（而非重复传 %q）：got=%q", cwdArg, got)
		}
	}

	t.Run("absolute --cwd", func(t *testing.T) {
		base := t.TempDir()
		procCwd := filepath.Join(base, "proc")
		targetCwd := filepath.Join(base, "target")
		for _, d := range []string{procCwd, targetCwd} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		runCase(t, procCwd, targetCwd, targetCwd)
	})

	t.Run("relative --cwd sub-target without nested dir", func(t *testing.T) {
		base := t.TempDir()
		procCwd := filepath.Join(base, "proc")
		targetCwd := filepath.Join(procCwd, "sub-target")
		if err := os.MkdirAll(targetCwd, 0o755); err != nil {
			t.Fatal(err)
		}
		runCase(t, procCwd, "sub-target", targetCwd)
	})

	t.Run("relative --cwd sub-target does not descend into nested decoy sub-target/sub-target", func(t *testing.T) {
		base := t.TempDir()
		procCwd := filepath.Join(base, "proc")
		targetCwd := filepath.Join(procCwd, "sub-target")
		nestedDecoy := filepath.Join(targetCwd, "sub-target")
		if err := os.MkdirAll(nestedDecoy, 0o755); err != nil {
			t.Fatal(err)
		}
		runCase(t, procCwd, "sub-target", targetCwd)
	})

	t.Run("relative --cwd .. stays in parent rather than grandparent", func(t *testing.T) {
		base := t.TempDir()
		parentDir := filepath.Join(base, "parent")
		childDir := filepath.Join(parentDir, "child")
		if err := os.MkdirAll(childDir, 0o755); err != nil {
			t.Fatal(err)
		}
		runCase(t, childDir, "..", parentDir)
	})

	t.Run("relative and absolute --cwd with symlink/.. preserve POSIX resolution", func(t *testing.T) {
		base := t.TempDir()
		realSub := filepath.Join(base, "real", "sub")
		realTarget := filepath.Join(base, "real", "target")
		decoyTarget := filepath.Join(base, "x", "target")
		for _, d := range []string{realSub, realTarget, decoyTarget} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		xLink := filepath.Join(base, "x", "link")
		if err := os.Symlink(filepath.Join("..", "real", "sub"), xLink); err != nil {
			t.Fatal(err)
		}

		relSymCwd := filepath.Join("x", "link") + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "target"
		absSymCwd := xLink + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "target"

		t.Run("relative symlink/..", func(t *testing.T) {
			runCase(t, base, relSymCwd, realTarget)
		})
		t.Run("absolute symlink/..", func(t *testing.T) {
			runCase(t, base, absSymCwd, realTarget)
		})
	})
}

func TestCallPassesRuntimeGOROOTToChild(t *testing.T) {
	sep := string(os.PathListSeparator)
	if os.Getenv("PSTACK_TEST_RT_GOROOT_HELPER") == "1" {
		wantRoot := os.Getenv("PSTACK_TEST_RT_GOROOT_WANT")
		if got := runtime.GOROOT(); got != wantRoot {
			t.Fatalf("子测试进程 runtime.GOROOT() 不符：got=%q want=%q", got, wantRoot)
		}
		if err := os.Unsetenv("GOROOT"); err != nil {
			t.Fatal(err)
		}
		base := t.TempDir()
		dumpDir := t.TempDir()
		userBin := filepath.Join(base, "user-bin")
		makeExecutable(t, filepath.Join(userBin, "go"))
		otherBin := filepath.Join(base, "other-bin")
		if err := os.MkdirAll(otherBin, 0o755); err != nil {
			t.Fatal(err)
		}
		rtBin := filepath.Join(wantRoot, "bin")

		t.Setenv("PATH", strings.Join([]string{rtBin, userBin, otherBin}, sep))
		t.Setenv("PSTACK_TEST_DUMP_DIR", dumpDir)
		t.Setenv("PSTACK_TEST_KEEP", "rt-check")
		t.Setenv("PSTACK_SEAT_CODEX", writeEnvDumpCodex(t))

		code, out, recs := runSeat(t, "--from", "claude-code", "--seat", "codex-sol-high", "--role", "check", "--cwd", t.TempDir())
		if code != 0 || out != "env checked" || len(recs) != 1 || !recs[0].OK {
			t.Fatalf("调用假席位失败：code=%d out=%q recs=%+v", code, out, recs)
		}
		if got := readFileString(t, filepath.Join(dumpDir, "goroot_state")); got != "unset" {
			t.Fatalf("子进程不应继承 GOROOT，实际：%q", got)
		}
		wantPath := "set:" + strings.Join([]string{userBin, otherBin}, sep)
		if got := readFileString(t, filepath.Join(dumpDir, "path_state")); got != wantPath {
			t.Fatalf("call() 未将 runtime.GOROOT() 传给 cleanChildEnv 剥离 %q：got=%q want=%q", rtBin, got, wantPath)
		}
		return
	}

	rtRoot := filepath.Join(t.TempDir(), "rt-custom-go")
	if err := os.MkdirAll(filepath.Join(rtRoot, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCallPassesRuntimeGOROOTToChild$")
	env := make([]string, 0, len(os.Environ())+3)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOROOT=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"GOROOT="+rtRoot,
		"PSTACK_TEST_RT_GOROOT_HELPER=1",
		"PSTACK_TEST_RT_GOROOT_WANT="+rtRoot,
	)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("子测试进程验证 runtime.GOROOT() 失败：%v\n%s", err, out)
	}
}
