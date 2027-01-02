package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

var parallelDiagnostic = regexp.MustCompile(`^(compile-error|stop) ([ER][0-9]{4})(?: ([^ ]+))? line ([0-9]+) column ([0-9]+)$`)

type parallelCase struct {
	exit   int
	stdout string
	stderr []string
}

func parallelExpectation(t *testing.T, base string, source []byte) parallelCase {
	t.Helper()
	var want parallelCase
	var stdout strings.Builder
	var terminal string
	inOutput := false
	for _, line := range strings.Split(string(source), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if inOutput {
			if line == "// end" {
				break
			}
			if line != "//" {
				value, ok := strings.CutPrefix(line, "// ")
				if !ok {
					t.Fatalf("invalid stdout line %q", line)
				}
				stdout.WriteString(value)
			}
			stdout.WriteByte('\n')
			continue
		}
		if line == "// stdout:" {
			inOutput = true
			continue
		}
		if !strings.HasPrefix(line, "//") {
			break
		}

		directive, text, ok := strings.Cut(line, ": ")
		if !ok || (directive != "// expect" && directive != "// caught") || text == "run" {
			continue
		}
		fields := parallelDiagnostic.FindStringSubmatch(text)
		if fields == nil {
			t.Fatalf("invalid diagnostic header %q", line)
		}
		file := fields[3]
		if file == "" {
			file = base
		}
		if fields[1] == "compile-error" {
			want.exit = 1
			want.stderr = append(want.stderr, fmt.Sprintf("error[%s] %s:%s:%s: ", fields[2], file, fields[4], fields[5]))
		} else {
			stop := fmt.Sprintf("stop[%s] %s:%s:%s: ", fields[2], file, fields[4], fields[5])
			if directive == "// caught" {
				want.stderr = append(want.stderr, stop)
			} else {
				want.exit, terminal = 101, stop
			}
		}
	}
	if terminal != "" {
		want.stderr = append(want.stderr, terminal)
	}
	want.stdout = stdout.String()
	return want
}

func (want parallelCase) check(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil || want.exit != 0 {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != want.exit {
			t.Fatalf("%v: %v, want exit %d\n%s", cmd.Args, err, want.exit, &stderr)
		}
	}
	lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
	var diagnostics []string
	for _, line := range lines {
		if line != "" && !(want.exit == 1 && strings.HasPrefix(strings.TrimSpace(line), "help:")) {
			diagnostics = append(diagnostics, line)
		}
	}
	if string(out) != want.stdout || len(diagnostics) != len(want.stderr) {
		t.Fatalf("%v: stdout %q, stderr %q, want %q and %q", cmd.Args, out, &stderr, want.stdout, want.stderr)
	}
	for i, prefix := range want.stderr {
		if !strings.HasPrefix(diagnostics[i], prefix) {
			t.Fatalf("%v: diagnostic %q, want prefix %q", cmd.Args, diagnostics[i], prefix)
		}
	}
}

func parallelCFlags(t *testing.T, sanitizer string) []string {
	t.Helper()
	cc := compilerName()
	var diagnostics bytes.Buffer
	family, exit, err := interrupts(nil).cCompilerFamily(cc, t.TempDir(), &diagnostics)
	if exit != 0 || err != nil {
		t.Fatalf("identify %s: %d, %v: %s", cc, exit, err, &diagnostics)
	}
	flags := generatedCFlags(cCompilerFlags(false, family, runtime.GOARCH), family)
	if sanitizer != "" {
		flags = append(flags, "-g", "-fsanitize="+sanitizer)
	}
	if sanitizer == "thread" {
		// The deepest checked call chains exceed the sanitizer's shadow stack.
		// Keep memory accesses and synchronization instrumented.
		switch family {
		case clangCompiler:
			flags = append(flags, "-mllvm", "-tsan-instrument-func-entry-exit=false")
		case gccCompiler:
			const param = "tsan-instrument-func-entry-exit=0"
			cmd := testCommand(t, cc, "--param", param, "-Werror", "-x", "c", "-c", "-o", filepath.Join(t.TempDir(), "probe.o"), "-")
			cmd.Stdin = strings.NewReader("int main(void) { return 0; }\n")
			if cmd.Run() == nil {
				flags = append(flags, "--param", param)
			}
		}
	}
	if sanitizer != "address" && runtime.GOOS == "darwin" {
		flags = append(flags, "-Wl,-stack_size,0x14800000")
	}
	return flags
}

func TestParallelConformance(t *testing.T) {
	bin := testCLI(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	threads := []string{"1", "4"}
	if os.Getenv("CHIDOLI_TEST_THREAD_MATRIX") == "1" {
		threads = []string{"1", "2", "3", "4", "8"}
	}
	if count := os.Getenv("CHIDOLI_THREADS"); count != "" {
		threads = []string{count}
	}
	orders := []string{"reverse", "mixed"}
	if order := os.Getenv("CHIDOLI_PARTS"); order != "" {
		orders = []string{order}
	}
	tsan := os.Getenv("CHIDOLI_TEST_TSAN") == "1"
	var flags []string
	if tsan {
		flags = parallelCFlags(t, "thread")
	}
	root := filepath.Join("..", "..", "..")
	list, err := os.ReadFile(filepath.Join(root, "compiler", "conformance.txt"))
	if err != nil {
		t.Fatal(err)
	}
	selected := 0
	for _, rel := range strings.Split(string(list), "\n") {
		name, ok := strings.CutPrefix(rel, "v0.7.0/39/")
		if !ok {
			continue
		}
		selected++
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(root, "tests", filepath.FromSlash(rel))
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			base := filepath.Base(path)
			want := parallelExpectation(t, base, source)
			dir := t.TempDir()
			exe, cFile := filepath.Join(dir, "program"), filepath.Join(dir, "program.c")
			build := []string{"build", "--virtual-clock", base, "-o", exe}
			if want.exit == 1 {
				cmd := testCommand(t, bin, build...)
				cmd.Dir = filepath.Dir(path)
				want.check(t, cmd)
				return
			}

			if tsan {
				build = append(build, "--emit-c", cFile)
			}
			cmd := testCommand(t, bin, build...)
			cmd.Dir = filepath.Dir(path)
			parallelCase{}.check(t, cmd)
			if tsan {
				args := append(append([]string{}, flags...), cFile, "-lm", "-o", exe)
				parallelCase{}.check(t, testCommand(t, compilerName(), args...))
			}
			for _, count := range threads {
				for _, order := range orders {
					t.Run(count+"/"+order, func(t *testing.T) {
						cmd := testCommand(t, exe)
						cmd.Env = append(os.Environ(), "CHIDOLI_THREADS="+count, "CHIDOLI_PARTS="+order)
						if tsan {
							cmd.Env = append(cmd.Env, "TSAN_OPTIONS=halt_on_error=1:exitcode=66:atexit_sleep_ms=0")
						}
						want.check(t, cmd)
					})
				}
			}
		})
	}
	t.Logf("section 39 conformance list contains %d cases", selected)
	if selected == 0 {
		t.Fatal("no listed section 39 cases")
	}
}
