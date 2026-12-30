package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSandboxHook(t *testing.T) {
	// M is the main checkout, W a worktree with a script of the same name.
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m, w := filepath.Join(top, "main"), filepath.Join(top, "wt")
	for _, dir := range []string{m, w} {
		if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "scripts/isolate.sh"), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(m, filepath.Join(top, "link")); err != nil {
		t.Fatal(err)
	}
	paths := strings.NewReplacer("M/", m+"/", "W/", w+"/", "L/", filepath.Join(top, "link")+"/")
	for _, c := range []struct{ command, want string }{
		{"go test ./...", "go test"},
		{"cd /tmp/wt && GOFLAGS= go test -run X ./tests 2>&1 | tail", "go test"},
		{"go -C /tmp/wt run ./bench/runtime", "go run"},
		{"/opt/homebrew/bin/go build -o x ./compiler/cmd/chidoli", "go build"},
		{"go generate ./...", "go generate"},
		{"go install ./...", "go install"},
		{"scripts/check.sh", "scripts/check.sh"},
		{"bash -x scripts/check.sh spec/x", "scripts/check.sh"},
		{"$S/bin/chidoli run a.chi", "$S/bin/chidoli"},
		{"./interp a.chi", "./interp"},
		{"\"$S/chidoli-old\" build a.chi", "$S/chidoli-old"},
		{"echo a; if ./chidoli check a.chi; then echo b; fi", "./chidoli"},
		{"for f in *.chi; do ./interp $f; done", "./interp"},
		{"echo \"n=$(go run ./x)\"", "go run"},
		{"echo `go run ./x`", "go run"},
		{"diff <(./chidoli run a) <(./interp a)", "./chidoli"},
		{"(cd x; go test)", "go test"},
		{"go vet ./... & go test ./...", "go test"},
		{"go \\\n  test ./...", "go test"},
		{"echo x # y\ngo test", "go test"},
		{"bash -c 'cd x && go test'", "go test"},
		{"sh -ec \"go test\"", "go test"},
		{"eval go test", "go test"},
		{"bash <<'E'\ngo test\nE\n", "go test"},
		{"cat > p <<E\nx\nE\ngo test", "go test"},
		{"cat <<-E\n\tx\n\tE\ngo test", "go test"},
		{"timeout 60 go test", "go test"},
		{"env -i A=b go test", "go test"},
		{"find . -name '*.chi' -exec ./interp {} \\;", "./interp"},
		{"ls | xargs -n1 ./chidoli check", "./chidoli"},
		{"ls | xargs -I {} -n 1 ./chidoli check {}", "./chidoli"},
		{"nice -n 5 env A=b timeout 2.5m go test", "go test"},
		{"scripts/orchestrate-lock.sh hold $T 60 -- go test", "go test"},
		{"scripts/isolate.sh check wt -- true && go test", "go test"},
		{"command ./chidoli run a.chi", "./chidoli"},
		{"command -p go test", "go test"},
		{"echo ${x:-$(true)} && go test", "go test"},

		{"W/scripts/isolate.sh check wt -- go test", "W/scripts/isolate.sh"},
		{"./isolate.sh check wt -- go test", "./isolate.sh"},
		{"bash W/scripts/isolate.sh check wt -- go test", "W/scripts/isolate.sh"},
		{"cd W/ && scripts/isolate.sh check . -- go test", "scripts/isolate.sh"},
		{"cd ../wt; scripts/isolate.sh check . -- go test", "scripts/isolate.sh"},
		{"cd $X; scripts/isolate.sh check . -- go test", "scripts/isolate.sh"},
		{"cd W/; (cd M/; ls); scripts/isolate.sh check . -- go test", "scripts/isolate.sh"},
		{"cd W/; bash -c 'scripts/isolate.sh check . -- go test'", "scripts/isolate.sh"},
		{"cd W/; $PWD/scripts/isolate.sh check . -- go test", "$PWD/scripts/isolate.sh"},
		{"$X/scripts/isolate.sh check . -- go test", "$X/scripts/isolate.sh"},

		{"cd W/; ../main/scripts/isolate.sh check . -- go test", ""},
		{"cd $X && M/scripts/isolate.sh check . -- go test", ""},
		{"cd $X; cd M/ && scripts/isolate.sh check . -- go test", ""},
		{"n=$(cd W/ && ls); (cd W/; ls); scripts/isolate.sh check . -- go test", ""},
		{"L/scripts/isolate.sh check . -- go test", ""},
		{"\"$PWD/scripts/isolate.sh\" check . -- go test", ""},
		{"scripts/isolate.sh check $S/wt -- go test ./tests", ""},
		{"M/scripts/isolate.sh check wt -- bash -c 'go build ./x && ./chidoli run a.chi; ./interp b'", ""},
		{"scripts/orchestrate-lock.sh hold $T 60 -- env A=b scripts/isolate.sh check wt -- go test > log 2>&1; tail log", ""},
		{"scripts/isolate.sh check wt -- \"$PWD/scripts/check.sh\" impl/x", ""},
		{"go vet ./... && go list ./... && gofmt -l . && go env GOROOT", ""},
		{"git commit -m 'go test passes; go run too'", ""},
		{"git log -- compiler/cmd/chidoli", ""},
		{"ls /home/chidoli/repo/interp", ""},
		{"cat > p.md <<'E'\ngo test ./...\n./chidoli run\nE\nls", ""},
		{"grep -rn \"go test\" docs # go test", ""},
		{"echo a >chidoli 2>& 1", ""},
		{"for d in chidoli interp; do ls $d; done", ""},
		{"cat a.go test", ""},
		{"command -v chidoli || command -V interp; command -p -v chidoli; command -pv interp", ""},
		{"find compiler interp -name '*.go' | xargs grep -l chidoli", ""},
		{"scripts/orchestrate-lock.sh run $T -- gh pr ready 1 --repo chidoli-lang/chidoli", ""},
		{"", ""},
		{"echo 'open", ""},
		{"echo \"$(", ""},
		{"cat <<", ""},
		{"echo \\", ""},
	} {
		c.command, c.want = paths.Replace(c.command), paths.Replace(c.want)
		if got := unsandboxed(c.command, place{m, filepath.Join(m, "scripts/isolate.sh")}); got != c.want {
			t.Errorf("unsandboxed(%q) = %q, want %q", c.command, got, c.want)
		}
		in, err := json.Marshal(map[string]any{"tool_name": "Bash", "cwd": m, "tool_input": map[string]string{"command": c.command}})
		if err != nil {
			t.Fatal(err)
		}
		want := 0
		if c.want != "" {
			want = 2
		}
		if status, err := sandboxHook(m, strings.NewReader(string(in))); status != want || (err != nil) != (want == 2) {
			t.Errorf("sandboxHook(%q) = %d, %v; want %d", c.command, status, err, want)
		}
	}
	for _, in := range []string{"", "{}", `{"tool_input": {}}`, `{"tool_input": {"command": 1}}`,
		`{"tool_input": {"command": "ls"}} x`, `{"tool_input": {"command": "ls"}} {}`} {
		if status, err := sandboxHook(m, strings.NewReader(in)); status != 2 || err == nil {
			t.Errorf("sandboxHook(%q) = %d, %v; want 2 and an error", in, status, err)
		}
	}
}

// A failure that the hook itself cannot turn into a refusal, such as one that
// takes too long, is Claude Code's to refuse (onFailure).
func TestSandboxHookSettings(t *testing.T) {
	text, err := os.ReadFile("../../.claude/settings.json")
	if err != nil {
		t.Fatal(err)
	}
	type hook struct{ Type, Command, OnFailure string }
	var s struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []hook
		}
	}
	if err := json.Unmarshal(text, &s); err != nil {
		t.Fatal(err)
	}
	before := s.Hooks["PreToolUse"]
	if len(before) != 1 || before[0].Matcher != "Bash|Monitor" || len(before[0].Hooks) != 1 {
		t.Fatalf("not one hook for Bash and Monitor: %+v", before)
	}
	if h := before[0].Hooks[0]; h.Type != "command" || h.OnFailure != "block" || !strings.HasSuffix(h.Command, " || exit 2") {
		t.Errorf("a failure of this hook lets the command through: %+v", h)
	}
}
