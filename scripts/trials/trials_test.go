package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestFaultsOf(t *testing.T) {
	const source = `package p

const outside = 1 + 2

func f(a, b int, s []int) bool {
	if a < b || a == 7 {
		g()
	}
	x := a - 1
	x = b
	s[0], s[0] = 1, 1
	return true
}

func (t T) m() { x += 0x10 }
`
	faults, err := faultsOf("p.go", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range faults {
		changed := strings.Split(string(f.apply([]byte(source))), "\n")
		got = append(got, f.Change+": "+strings.TrimSpace(changed[f.Line-1]))
	}
	want := []string{
		"condition never holds: if (a < b || a == 7) && false {",
		"|| to &&: if a < b && a == 7 {",
		"< to <=: if a <= b || a == 7 {",
		"== to !=: if a < b || a != 7 {",
		"7 plus 1: if a < b || a == 8 {",
		"statement left out: ",
		"- to +: x := a + 1",
		"1 plus 1: x := a - 2",
		"statement left out: ",
		"statement left out: ",
		"0 plus 1: s[1], s[0] = 1, 1",
		"0 plus 1 (2): s[0], s[1] = 1, 1",
		"1 plus 1: s[0], s[0] = 2, 1",
		"1 plus 1 (2): s[0], s[0] = 1, 2",
		"true to false: return false",
		"statement left out: func (t T) m() {  }",
		"0x10 plus 1: func (t T) m() { x += 17 }",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A change anywhere in a function makes its faults others, one outside does not.
func TestKeys(t *testing.T) {
	keys := func(source string) (keys []string) {
		faults, err := faultsOf("p.go", []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range faults {
			keys = append(keys, f.key())
		}
		return keys
	}
	const source = "package p\n\nfunc f(a int) bool {\n\treturn a > 1 ||\n\t\ta < -1\n}\n"
	before := keys(source)
	if after := keys(strings.Replace(source, "\n\nfunc", "\n\nvar x = 1\n\nfunc", 1)); !slices.Equal(before, after) {
		t.Errorf("before %q, after %q", before, after)
	}
	for i, key := range keys(strings.Replace(source, "< -1", "< -2", 1)) {
		if slices.Contains(before, key) {
			t.Errorf("fault %d is still %q", i, key)
		}
	}
	if slices.Sort(before); len(slices.Compact(before)) != 5 {
		t.Errorf("keys %q", before)
	}
}

func TestKnownFaults(t *testing.T) {
	a := fault{File: "a.go", Function: "f", Change: "1 plus 1", Text: "return 1"}
	b := fault{File: "a.go", Function: "g", Change: "1 plus 1", Text: "return 1"}
	path := filepath.Join(t.TempDir(), "equal.txt")
	read := func(text string) (knownFaults, error) {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return readKnown(path)
	}
	known, err := read("# About the file.\n\n# A reason.\n" + b.key() + "\nold.go | f | 1 plus 1 | x\n")
	if err != nil {
		t.Fatal(err)
	}
	faults, stale := known.remove([]fault{a, b})
	if !reflect.DeepEqual(faults, []fault{a}) || !slices.Equal(stale, []string{"old.go | f | 1 plus 1 | x"}) {
		t.Errorf("faults %v, stale %q", faults, stale)
	}
	for _, text := range []string{b.key(), "# About the file.\n\n" + b.key(), "# A reason.\na.go: f\n"} {
		if _, err := read(text); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
	if _, err := readKnown("equal.txt"); err != nil {
		t.Error(err)
	}
}

func TestShuffle(t *testing.T) {
	order := func(seed uint64) (lines []int) {
		faults := make([]fault, 20)
		for i := range faults {
			faults[i].Line = i
		}
		shuffle(faults, seed)
		for _, f := range faults {
			lines = append(lines, f.Line)
		}
		return lines
	}
	if !slices.Equal(order(1), order(1)) {
		t.Error("the same seed gives another order")
	}
	if slices.Equal(order(1), order(2)) {
		t.Error("another seed gives the same order")
	}
}

// passing is a test of ./tests that notices nothing.
const passing = "package tests\n\nimport \"testing\"\n\nfunc TestNothing(t *testing.T) {}\n"

// module writes a small module with the layout that the stages expect.
func module(t *testing.T, change map[string]string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "a checkout")
	files := map[string]string{
		"go.mod": "module example\n\ngo 1.27\n",
		// No test sees Unseen. Strings have no minus, and main without its
		// statement has an unused import: neither compiles.
		"compiler/c.go": "package compiler\n\nfunc Seen() int { return 1 }\n\nfunc Unseen() int { return 1 }\n\n" +
			"func Built() int { return 1 }\n\nfunc Known() int { return 1 }\n\nfunc Sibling() int { return 1 }\n\n" +
			"func Plus() string { return \"too many open files\" + \"a\" }\n",
		"compiler/c_test.go":       "package compiler\n\nimport \"testing\"\n\nfunc TestSeen(t *testing.T) {\n\tif Seen() != 1 {\n\t\tt.Fatal()\n\t}\n}\n",
		"compiler/c_other.go":      "//go:build never\n\npackage compiler\n\nfunc Never() int { return 1 }\n",
		"compiler/cmd/main.go":     "package main\n\nimport \"example/compiler\"\n\nfunc main() { print(compiler.Built()) }\n",
		"compiler/sib/s.go":        "package sib\n",
		"compiler/sib/s_test.go":   "package sib\n\nimport (\n\t\"example/compiler\"\n\t\"testing\"\n)\n\nfunc TestSibling(t *testing.T) {\n\tif compiler.Sibling() != 1 {\n\t\tt.Fatal()\n\t}\n}\n",
		"interp/i.go":              "package interp\n\nfunc Typed() any { return [1]int{} }\n",
		"interp/i_test.go":         "package interp\n\nimport \"testing\"\n\nfunc TestTyped(t *testing.T) { _ = Typed().([1]int) }\n",
		"tests/t.go":               "package tests\n",
		"scripts/trials/equal.txt": "",
		// Like the real tests, this one builds the program itself.
		"tests/t_test.go": "package tests\n\nimport (\n\t\"os/exec\"\n\t\"testing\"\n)\n\nfunc TestBuilt(t *testing.T) {\n" +
			"\tout, err := exec.Command(\"go\", \"run\", \"../compiler/cmd\").CombinedOutput()\n" +
			"\tif err != nil || string(out) != \"1\" {\n\t\tt.Fatal(string(out), err)\n\t}\n}\n",
	}
	known, err := faultsOf("compiler/c.go", []byte(files["compiler/c.go"]))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range known {
		if strings.HasPrefix(f.Function, "Known@") {
			files["scripts/trials/equal.txt"] += "# A reason.\n" + f.key() + "\n"
		}
	}
	for name, text := range change {
		files[name] = text
	}
	for name, text := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func trial(root string, o options) (r *report, saved int) {
	if o.limit == 0 {
		o.limit = 5 * time.Minute
	}
	o.log, o.save = io.Discard, func(*report) error { saved++; return nil }
	return run(root, o), saved
}

func TestRun(t *testing.T) {
	// Inherited flags must not hide a failure.
	t.Setenv("GOFLAGS", "-run=TestOther")
	root := module(t, nil)
	// Neither must a workspace around the checkout change what is tried.
	for name, text := range map[string]string{"../go.work": "go 1.27\n\nuse (\n\t\"./a checkout\"\n\t./other\n)\n", "../other/go.mod": "module other\n\ngo 1.27\n"} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, saved := trial(root, options{seed: 1})
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	got := make(map[string]string)
	for _, res := range r.Results {
		if res.Noticed != (res.By != "") {
			t.Errorf("%v: noticed %t by %q", res.Fault, res.Noticed, res.By)
		}
		name, _, _ := strings.Cut(res.Fault.Function, "@")
		got[name] = res.By
	}
	want := map[string]string{
		"Seen":    "example/compiler TestSeen",
		"Unseen":  "",
		"Built":   "example/tests TestBuilt",
		"Sibling": "example/compiler/sib TestSibling",
		"Typed":   "example/interp TestTyped",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if r.NoProgram != 2 || r.Places != 7 || len(r.Stale) != 0 || r.CPUSeconds <= 0 || r.Seconds <= 0 || saved != 8 || (r.Memory > 0) != (runtime.GOOS == "linux") {
		t.Errorf("%d saved, report %+v", saved, r)
	}
	text := r.markdown()
	for _, part := range []string{"4 of 5 noticed (80 %)", "compiler/c.go | Unseen@", "# line 5\n"} {
		if !strings.Contains(text, part) {
			t.Errorf("no %q in\n%s", part, text)
		}
	}
	if strings.Contains(text, "| Seen@") || strings.Contains(text, "failed") {
		t.Errorf("wrong report:\n%s", text)
	}
}

func TestRunCountAndSeed(t *testing.T) {
	quiet := map[string]string{"tests/t_test.go": passing, "compiler/sib/s_test.go": "package sib\n"}
	root := module(t, quiet)
	first := make(map[string]bool)
	for seed := range uint64(6) {
		r, _ := trial(root, options{seed: seed, count: 1})
		if r.Error != "" || len(r.Results) != 1 || r.Seed != seed {
			t.Fatalf("seed %d: report %+v", seed, r)
		}
		first[r.Results[0].Fault.key()] = true
	}
	if len(first) < 2 {
		t.Error("every seed tries the same fault first")
	}
}

func TestRunErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		change map[string]string
		want   string
	}{
		"a failing test":          {map[string]string{"interp/i_test.go": "package interp\n\nimport \"testing\"\n\nfunc TestNo(t *testing.T) { t.Fatal(\"why\") }\n"}, "why"},
		"a broken test":           {map[string]string{"interp/i_test.go": "package interp\n\nvar x int = nil\n"}, "tests without a fault"},
		"a broken build":          {map[string]string{"tests/t.go": "package tests\n\nvar x int = nil\n"}, "build without a fault"},
		"no module":               {map[string]string{"go.mod": "what\n"}, "go list"},
		"no test":                 {map[string]string{"interp/i_test.go": "//go:build never\n\npackage interp\n"}, "no test of interp"},
		"no test of the compiler": {map[string]string{"compiler/c_test.go": "package compiler\n", "compiler/sib/s_test.go": "package sib\n"}, "no test of compiler"},
		"only a test of another directory with the name": {map[string]string{"interp/i_test.go": "package interp\n", "compiler/interp/i_test.go": strings.Replace(passing, "tests", "interp", 1)}, "no test of interp"},
		"only a skipped test":                            {map[string]string{"tests/t_test.go": "package tests\n\nimport \"testing\"\n\nfunc TestSkipped(t *testing.T) { t.Skip() }\n"}, "no test of tests"},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := trial(module(t, tc.change), options{seed: 1})
			if !strings.Contains(r.Error, tc.want) || len(r.Results) != 0 || r.Seconds <= 0 {
				t.Errorf("no %q in %+v", tc.want, r)
			}
			if text := r.markdown(); !strings.Contains(text, "The run failed") || !strings.Contains(text, tc.want) {
				t.Errorf("wrong report:\n%s", text)
			}
		})
	}
}

// A run whose time is over before the first fault was tried says nothing.
func TestNothingTried(t *testing.T) {
	root := module(t, nil)
	all, err := findFaults(root, []string{"compiler/c.go", "interp/i.go"})
	if err != nil {
		t.Fatal(err)
	}
	// Only two faults that do not compile are left, one here and one in main.
	known := ""
	for _, f := range all {
		if !strings.HasPrefix(f.Function, "Plus@") {
			known += "# A reason.\n" + f.key() + "\n"
		}
	}
	if err := os.WriteFile(filepath.Join(root, "scripts/trials/equal.txt"), []byte(known), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, _ := trial(root, options{seed: 1}); !strings.Contains(r.Error, "no fault was tried") || r.NoProgram != 2 {
		t.Errorf("report %+v", r)
	}
	g := &goCommand{ctx: context.Background(), root: root}
	r := &report{}
	save := func(*report) error {
		// After the first of the two, every command finds the time over.
		over, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
		cancel()
		g.ctx = over
		return nil
	}
	err = try(r, g, options{seed: 1, save: save, log: io.Discard}, func() {})
	if err == nil || !strings.Contains(err.Error(), "no fault was tried") || r.NoProgram != 1 {
		t.Errorf("error %v, report %+v", err, r)
	}
}

// The output of a test is read while it runs, and only its end is kept.
func TestEvents(t *testing.T) {
	crash := "no event\n" +
		`{"Action":"output","Package":"p","Output":"pan"}` + "\n" +
		`{"Action":"output","Package":"q","Output":"a line that never ends "}` + "\n" +
		`{"Action":"output","Package":"p","Output":"ic: over\n"}` + "\n" +
		`{"Action":"output","Package":"q","Output":"panic: in its middle\n"}` + "\n" +
		`{"Action":"output","Package":"q","Output":"SIG` + strings.Repeat("A", 80) + `"}` + "\n" +
		`{"Action":"output","Package":"q","Output":": ordinary\n"}` + "\n" +
		`{"Action":"fail","Package":"q"}` + "\n" +
		`{"Action":"fail","Package":"p"}` + "\n"
	again := strings.Repeat(`{"Action":"output","Package":"p","Test":"TestA","Output":"again and again\n"}`+"\n", 100_000)
	for size, stream := range map[int]string{7: crash, 1000: again + crash} {
		e := newEvents()
		for part := range slices.Chunk([]byte(stream), size) {
			if written, err := e.Write(part); written != len(part) || err != nil {
				t.Fatal(written, err)
			}
		}
		if e.first != "p" || !strings.HasSuffix(string(e.output), ": ordinary\n") || len(e.output) > 17*most || cap(e.output) > 40*most {
			t.Errorf("parts of %d: first %q, %d bytes of %d kept", size, e.first, len(e.output), cap(e.output))
		}
	}
}

// A tool that fails is told apart from source that does not compile.
func TestBuildFailures(t *testing.T) {
	const located = "# example/compiler\ncompiler/c.go:3:5: undefined: x\n"
	const tool = "# example/interp\n/usr/lib/go/pkg/tool/linux_amd64/link: input/output error\n"
	for text, want := range map[string]bool{
		located: true,
		"# example/compiler\n./a checkout/c.go:3: undefined: x\n":                true,
		"# example/compiler\noriginal.chi:22: \"too many open files\" - \"a\"\n": true,
		"compiler/c.go:3:5: package x is not in std\n":                           true,
		"# example/compiler\nopen /tmp/b001/x.a: too many open files\n":          false,
		tool:           false,
		located + tool: false,
		tool + located: false,
		"":             false,
		"# example/compiler\ncompiler/c.go:2:8: could not import fmt (open /missing/archive.a: no such file or directory)\n": false,
	} {
		if got := onlyInSource(text); got != want {
			t.Errorf("%q: %t", text, got)
		}
	}
	// Without its C compiler, the go command fails and names no line.
	t.Setenv("CGO_ENABLED", "1")
	t.Setenv("CC", filepath.Join(t.TempDir(), "none"))
	const c = "package interp\n\nimport \"C\"\n"
	g := &goCommand{ctx: context.Background(), root: module(t, map[string]string{"interp/c.go": c})}
	if outcome, detail, err := g.build(); err == nil {
		t.Errorf("build: %v, %q", outcome, detail)
	}
	// A package beside it that does not compile must not hide that.
	const wrong = "package compiler\n\nvar x int = nil\n"
	for _, change := range []map[string]string{{"interp/c.go": c}, {"interp/c.go": c, "compiler/c_test.go": wrong}} {
		g.root = module(t, change)
		if outcome, detail, err := g.test(packages); err == nil {
			t.Errorf("test: %v, %q", outcome, detail)
		}
	}
}

// What was tried before the time is over stays in the report.
func TestTimeOver(t *testing.T) {
	g := &goCommand{root: module(t, nil)}
	var cancel context.CancelFunc
	g.ctx, cancel = context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	r := &report{}
	save := func(r *report) error {
		if len(r.Results) == 2 {
			// From here on every command finds the time over.
			g.ctx, cancel = context.WithDeadline(context.Background(), time.Unix(0, 0))
		}
		return nil
	}
	if err := try(r, g, options{seed: 1, save: save, log: io.Discard}, func() {}); err != nil || len(r.Results) != 2 {
		t.Errorf("error %v, report %+v", err, r)
	}
	path := filepath.Join(t.TempDir(), "r.json")
	if err := r.write(path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var read report
	if err := json.Unmarshal(data, &read); err != nil || len(read.Results) != 2 || read.Results[0].Fault.key() != r.Results[0].Fault.key() {
		t.Errorf("error %v, read %+v", err, read)
	}
}

// What a test starts in a process group of its own ends too, whether the time
// is over, the test fails or it passes.
func TestLeftOver(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("looks in /proc")
	}
	for name, end := range map[string]string{"time over": "time.Sleep(time.Minute)", "failure": "t.Fatal()", "success": ""} {
		t.Run(name, func(t *testing.T) {
			pid := filepath.Join(t.TempDir(), "pid")
			root := module(t, map[string]string{"interp/i_test.go": "package interp\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n\t\"strconv\"\n\t\"syscall\"\n\t\"testing\"\n\t\"time\"\n)\n\n" +
				"var _ = time.Minute\n\nfunc TestStart(t *testing.T) {\n\tc := exec.Command(\"sleep\", \"300\")\n\tc.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}\n" +
				"\tif err := c.Start(); err != nil {\n\t\tt.Fatal(err)\n\t}\n" +
				"\t_ = os.WriteFile(" + strconv.Quote(pid) + ", []byte(strconv.Itoa(c.Process.Pid)), 0o600)\n\t" + end + "\n}\n"})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			started := make(chan int, 1)
			go func() {
				for range 6000 {
					data, _ := os.ReadFile(pid)
					if n, err := strconv.Atoi(string(data)); err == nil {
						started <- n
						if name == "time over" {
							cancel()
						}
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				started <- 0
				cancel()
			}()
			g := &goCommand{ctx: ctx, root: root}
			outcome, _, err := g.test([]string{"./interp/..."})
			if name == "time over" && err == nil || name == "failure" && (err != nil || outcome != failed) || name == "success" && (err != nil || outcome != passed) {
				t.Errorf("outcome %v, error %v", outcome, err)
			}
			n := <-started
			if n == 0 {
				t.Fatal("the test started nothing")
			}
			for range 200 {
				state, err := os.ReadFile("/proc/" + strconv.Itoa(n) + "/stat")
				if err != nil || strings.Contains(string(state), ") Z ") {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Error("the process is still running")
		})
	}
}

// A program can leave the process group, and clear its environment or make it
// unreadable. It is ended all the same (#1078).
func TestLeftOverWithoutMark(t *testing.T) {
	linuxOnly(t)
	const child = `package interp

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const file, clear = FILE, CLEAR

func TestStart(t *testing.T) {
	if os.Getenv("CHILD") != "" {
		if !clear {
			const setDumpable = 4 // PR_SET_DUMPABLE of linux/prctl.h
			if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, setDumpable, 0, 0); errno != 0 {
				t.Fatal(errno)
			}
		}
		_ = os.WriteFile(file+".new", []byte(strconv.Itoa(os.Getpid())), 0o600)
		_ = os.Rename(file+".new", file)
		time.Sleep(5 * time.Minute)
		return
	}
	c := exec.Command(os.Args[0], "-test.run=TestStart")
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Env = []string{"CHILD=1"}
	if !clear {
		c.Env = append(os.Environ(), c.Env...)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	for range 3000 {
		if _, err := os.Stat(file); err == nil {
			text, err := os.ReadFile("/proc/" + strconv.Itoa(c.Process.Pid) + "/environ")
			if os.Getuid() != 0 && (err == nil) != clear || strings.Contains(string(text), "MARKER=") && clear {
				t.Fatalf("environment %q, error %v", text, err)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the child did not start")
}
`
	for name, clear := range map[string]bool{"unreadable": false, "cleared": true} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "pid")
			text := strings.NewReplacer("FILE", strconv.Quote(file), "CLEAR", strconv.FormatBool(clear), "MARKER", marker).Replace(child)
			g := &goCommand{ctx: context.Background(), root: module(t, map[string]string{"interp/i_test.go": text})}
			defer func() { _ = cleanUp(noMark) }() // If run leaves it.
			if outcome, by, err := g.test([]string{"./interp/..."}); outcome != passed || err != nil {
				t.Errorf("outcome %v, %s, error %v", outcome, by, err)
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(string(data))
			if err != nil {
				t.Fatal(err)
			}
			// run has waited for its end and taken its result.
			if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Errorf("the child is still there: %v", err)
			}
		})
	}
}

// noMark leaves only what comes from this process: no entry of an environment
// can contain a zero byte.
const noMark = "\x00"

// A process that does not end is an error, not left without a word, also if
// /proc does not show it.
func TestKillRefused(t *testing.T) {
	proc, killWait = t.TempDir(), 50*time.Millisecond
	defer func() { proc, killWait = "/proc", 10*time.Second }()
	if err := cleanUp("M=1"); err != nil {
		t.Errorf("without a process: %v", err)
	}
	if runtime.GOOS == "linux" {
		hidden := exec.Command("sleep", "300")
		if err := hidden.Start(); err != nil {
			t.Fatal(err)
		}
		err := cleanUp("M=1")
		_ = hidden.Process.Kill()
		_ = hidden.Wait()
		if err == nil || !strings.Contains(err.Error(), "does not end, 0 found") {
			t.Errorf("with a child that is not listed: error %v", err)
		}
	}
	// No process has this number, so ending it changes nothing in the list.
	dir := filepath.Join(proc, strconv.Itoa(1<<30))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "environ"), []byte("M=1\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cleanUp("M=1"); err == nil || !strings.Contains(err.Error(), "does not end") {
		t.Errorf("error %v", err)
	}
}

// Only a failed test or a crash of the test program notices a fault.
func TestOutcomes(t *testing.T) {
	const head = "package interp\n\nimport (\n\t\"os\"\n\t\"syscall\"\n\t\"testing\"\n)\n\nvar _, _ = os.Exit, syscall.Kill\n\n"
	for name, tc := range map[string]struct {
		test string
		want outcome
		err  string
	}{
		"passes":         {"func TestA(t *testing.T) {}\n", passed, ""},
		"fails":          {"func TestA(t *testing.T) { t.Fatal() }\n", failed, ""},
		"panics":         {"func TestA(t *testing.T) { panic(1) }\n", failed, ""},
		"panics outside": {"func init() { panic(1) }\n\nfunc TestA(t *testing.T) {}\n", failed, ""},
		"is no program":  {"func TestA(t *testing.T) { nothing() }\n", notBuilt, ""},
		"is ended":       {"func TestMain(m *testing.M) { _ = syscall.Kill(os.Getpid(), syscall.SIGKILL) }\n\nfunc TestA(t *testing.T) {}\n", passed, "no test"},
	} {
		t.Run(name, func(t *testing.T) {
			root := module(t, map[string]string{"interp/i_test.go": head + tc.test})
			g := &goCommand{ctx: context.Background(), root: root}
			if outcome, detail, err := g.build(); outcome != passed || err != nil {
				t.Fatalf("build: %v, %q, %v", outcome, detail, err)
			}
			got, detail, err := g.test([]string{"./interp/..."})
			if got != tc.want || (err != nil) != (tc.err != "") || err != nil && !strings.Contains(err.Error(), tc.err) {
				t.Errorf("outcome %v, %q, error %v", got, detail, err)
			}
		})
	}
}

// The report before survives a write that fails, and the run says so.
func TestSaveFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "r.json")
	if err := (&report{Seed: 1}).write(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".new", 0o700); err != nil {
		t.Fatal(err)
	}
	r := run(module(t, map[string]string{"tests/t_test.go": passing}), options{seed: 1, limit: 5 * time.Minute, log: io.Discard, save: func(r *report) error { return r.write(path) }})
	if r.Error == "" || len(r.Results)+r.NoProgram != 1 {
		t.Errorf("report %+v", r)
	}
	if data, err := os.ReadFile(path); err != nil || !strings.Contains(string(data), `"seed": 1`) {
		t.Errorf("error %v, the report before is now %q", err, data)
	}
}

// linuxOnly skips a test of what is read from /proc.
func linuxOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has /proc")
	}
}

// A fault that takes memory without end is noticed at the limit, also in a
// program that a test starts in a process group of its own, and nothing of it
// is left. The run goes on after it.
func TestMemoryWithoutEnd(t *testing.T) {
	linuxOnly(t)
	// Without the limit it stays at 3 GiB for 20 seconds and then fails with
	// another message, so a broken limit does not take the whole machine.
	const grow = "package compiler\n\nimport \"example/held\"\n\nfunc Seen() (n int) {\n\tfor i := 0; i < 1; i += 1 {\n\t\theld.More()\n\t\tn++\n\t}\n\treturn n\n}\n"
	const held = "package held\n\nimport \"time\"\n\nvar all [][]byte\n\nfunc More() {\n\tif len(all) == 768 {\n\t\ttime.Sleep(20 * time.Second)\n\t\tpanic(\"no limit\")\n\t}\n" +
		"\tblock := make([]byte, 4<<20)\n\tfor k := range block {\n\t\tblock[k] = 1\n\t}\n\tall = append(all, block)\n}\n"
	root := module(t, map[string]string{
		"compiler/c.go":            grow,
		"compiler/c_test.go":       strings.Replace(passing, "tests", "compiler", 1),
		"compiler/cmd/main.go":     "package main\n\nimport \"example/compiler\"\n\nfunc main() { print(compiler.Seen()) }\n",
		"held/h.go":                held,
		"compiler/sib/s_test.go":   "package sib\n",
		"scripts/trials/equal.txt": "",
		"tests/t_test.go": "package tests\n\nimport (\n\t\"os/exec\"\n\t\"syscall\"\n\t\"testing\"\n)\n\nfunc TestBuilt(t *testing.T) {\n" +
			"\tcmd := exec.Command(\"go\", \"run\", \"../compiler/cmd\")\n\tcmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}\n" +
			"\tif out, err := cmd.CombinedOutput(); err != nil || string(out) != \"1\" {\n\t\tt.Fatal(string(out), err)\n\t}\n}\n",
	})
	const limit = 2 << 30
	r, _ := trial(root, options{seed: 1, memory: limit})
	if r.Error != "" || r.Memory <= 0 || r.Memory > limit {
		t.Fatalf("report %+v", r)
	}
	by := make(map[string]string)
	for _, res := range r.Results {
		by[res.Fault.Change+": "+res.Fault.Text] = res.By
	}
	if got := by["statement left out: for i := 0; i < 1; i += 1 {"]; got != "the limit on memory" {
		t.Errorf("noticed by %q; all: %q", got, by)
	}
	if len(by) < 4 {
		t.Errorf("only %q tried", by)
	}
	if left, _ := marked(fmt.Sprintf("%s=%d", marker, os.Getpid())); len(left) != 0 {
		t.Errorf("processes %v are left", left)
	}
}

// Only tests with a fault may reach the limit; elsewhere it ends the run, and
// so does a system that cannot be watched. The end of the time goes first.
func TestMemoryLimitElsewhere(t *testing.T) {
	linuxOnly(t)
	root := module(t, nil)
	if r, _ := trial(root, options{seed: 1, memory: 1}); !strings.Contains(r.Error, "the limit on memory") || len(r.Results) != 0 {
		t.Errorf("without a fault: report %+v", r)
	}
	overlay := filepath.Join(t.TempDir(), "overlay.json")
	if err := os.WriteFile(overlay, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := &goCommand{ctx: context.Background(), root: root, overlay: overlay, memory: 1}
	if _, _, err := g.build(); !errors.Is(err, errMemory) {
		t.Errorf("a build with a fault: error %v", err)
	}
	if got, by, err := g.test(packages); got != failed || by != "the limit on memory" || err != nil {
		t.Errorf("tests with a fault: %v, %q, error %v", got, by, err)
	}
	g.overlay = ""
	if _, _, err := g.test(packages); !errors.Is(err, errMemory) {
		t.Errorf("tests without a fault: error %v", err)
	}
	over, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer cancel()
	g.ctx, g.overlay = over, overlay
	if _, _, err := g.test(packages); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("after the end of the time: error %v", err)
	}
	proc = t.TempDir()
	defer func() { proc = "/proc" }()
	g = &goCommand{ctx: context.Background(), root: root, overlay: overlay}
	if _, _, err := g.test(packages); err == nil || !strings.Contains(err.Error(), "the memory of a process") {
		t.Errorf("without /proc: error %v", err)
	}
}

// A command that has started and does not end is ended with the time, and at
// once if /proc cannot be read any more, which is then the error.
func TestWatchOfEndlessTest(t *testing.T) {
	linuxOnly(t)
	overlay := filepath.Join(t.TempDir(), "overlay.json")
	if err := os.WriteFile(overlay, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	mark := fmt.Sprintf("%s=%d", marker, os.Getpid())
	defer func() { _ = cleanUp(mark) }()
	defer func() { proc = "/proc" }()
	for name, want := range map[string]string{
		"the time ends":        context.Canceled.Error(),
		"no process is listed": "the memory of a process",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			started, link := filepath.Join(dir, "started"), filepath.Join(dir, "proc")
			root := module(t, map[string]string{"interp/i_test.go": "package interp\n\nimport (\n\t\"os\"\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestA(t *testing.T) {\n" +
				"\t_ = os.WriteFile(" + strconv.Quote(started) + ", nil, 0o600)\n\ttime.Sleep(5 * time.Minute)\n}\n"})
			if err := os.Symlink("/proc", link); err != nil {
				t.Fatal(err)
			}
			proc = link
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
			defer cancel()
			ready := make(chan time.Time, 1)
			go func() {
				for ctx.Err() == nil {
					if _, err := os.Stat(started); err == nil {
						ready <- time.Now()
						if name == "the time ends" {
							cancel()
						} else {
							_ = os.Remove(link)
						}
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				ready <- time.Time{}
			}()
			g := &goCommand{ctx: ctx, root: root, overlay: overlay, memory: 8 << 30}
			_, _, err := g.test([]string{"./interp/..."})
			ended := time.Now()
			began := <-ready
			if began.IsZero() {
				t.Fatalf("the test did not start: error %v", err)
			}
			if err == nil || !strings.Contains(err.Error(), want) || ended.Sub(began) > 30*time.Second {
				t.Errorf("error %v after %v", err, ended.Sub(began))
			}
			proc = "/proc"
			// A process that was ended is listed for a moment.
			for i := 0; ; i++ {
				left, err := marked(mark)
				if err == nil && len(left) == 0 {
					return
				}
				if i == 200 {
					t.Fatalf("processes %v are left, error %v", left, err)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

// A process whose parent ends stays below this one, so it is ended after a
// command, also without the mark, and leaves nothing behind.
func TestOrphans(t *testing.T) {
	linuxOnly(t)
	g := &goCommand{ctx: context.Background(), root: module(t, nil)}
	run := func() {
		t.Helper()
		if stderr, err := g.run(io.Discard, "env", "GOOS"); err != nil {
			t.Fatalf("%v: %s", err, stderr)
		}
	}
	run()
	// The sleep has other outputs than the shell, which would wait for them.
	out, err := exec.Command("sh", "-c", "sleep 300 >/dev/null 2>&1 & echo $!").Output()
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cleanUp(noMark) }() // If run leaves it.
	above, err := parent(orphan)
	if ours, unread := descends(orphan); above != os.Getpid() || err != nil || !ours || unread != nil {
		t.Errorf("the parent of the orphan is %d, errors %v, %v", above, err, unread)
	}
	run()
	if err := syscall.Kill(orphan, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("the orphan is still listed: %v", err)
	}
}

// A watch that failed is told also when the time is over; the limit is not.
func TestFirst(t *testing.T) {
	ended, over, unread := errors.New("ended"), context.DeadlineExceeded, errors.New("unread")
	for _, tc := range []struct{ ended, stopped, over, want error }{
		{nil, nil, nil, nil},
		{ended, nil, nil, ended},
		{ended, errMemory, nil, errMemory},
		{nil, errMemory, nil, errMemory},
		{ended, nil, over, over},
		{ended, errMemory, over, over},
		{ended, unread, over, unread},
		{nil, unread, nil, unread},
	} {
		if got := first(tc.ended, tc.stopped, tc.over); got != tc.want {
			t.Errorf("first(%v, %v, %v) = %v, want %v", tc.ended, tc.stopped, tc.over, got, tc.want)
		}
	}
}

// At the limit a package that does not compile is no fault that was noticed; one
// whose build was ended with the rest is.
func TestAtLimit(t *testing.T) {
	const broken = `{"Action":"build-output","ImportPath":"a","Output":"%s\n"}` + "\n" + `{"Action":"build-fail","ImportPath":"a"}` + "\n"
	for name, tc := range map[string]struct {
		text string
		want outcome
	}{
		"nothing else":     {"", failed},
		"does not compile": {fmt.Sprintf(broken, "a/x.go:3:5: undefined: b"), notBuilt},
		"build was ended":  {fmt.Sprintf(broken, "compile: signal: killed"), failed},
		"ended before the build was said to fail": {`{"Action":"build-output","ImportPath":"a","Output":"a/x.go:3:5: undefined: b\n"}` + "\n", notBuilt},
	} {
		e := newEvents()
		if _, err := e.Write([]byte(tc.text)); err != nil {
			t.Fatal(err)
		}
		if got, by := e.atLimit(); got != tc.want {
			t.Errorf("%s: %v, %q", name, got, by)
		}
	}
}

// The numbers of pages are those of the system; a process that has ended or has
// no mark counts nothing, and what cannot be read is an error.
func TestMemoryOf(t *testing.T) {
	proc = t.TempDir()
	defer func() { proc = "/proc" }()
	write := func(pid int, name, text string) {
		file := filepath.Join(proc, strconv.Itoa(pid), name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := memoryOf("M=1"); err == nil {
		t.Error("no error without this process")
	}
	const one, two, ended, other = 1 << 30, 1<<30 + 1, 1<<30 + 2, 1<<30 + 3
	write(os.Getpid(), "statm", "900 800 7 6 0 5 0\n")
	write(os.Getpid(), "stat", "9 (a) S 1 9 77 0\n")
	for pid, environment := range map[int]string{os.Getpid(): "M=1\x00", one: "A=2\x00M=1\x00", two: "M=1\x00", ended: "M=1\x00", other: "M=12\x00"} {
		write(pid, "environ", environment)
	}
	write(one, "statm", "100 20 7 6 0 5 0\n")
	write(two, "statm", "100 3 7 6 0 5 0\n")
	write(other, "statm", "100 50 7 6 0 5 0\n")
	page := int64(os.Getpagesize())
	if got, err := memoryOf("M=1"); got != 23*page || err != nil {
		t.Errorf("%d, error %v; want %d", got, err, 23*page)
	}
	// The first thread of a process has ended; another one shows the memory.
	write(two, "statm", "0 0 0 0 0 0 0\n")
	write(two, "task/"+strconv.Itoa(two)+"/statm", "0 0 0 0 0 0 0\n")
	write(two, "task/7/statm", "100 6 7 6 0 5 0\n")
	if got, err := memoryOf("M=1"); got != 26*page || err != nil {
		t.Errorf("without the first thread: %d, error %v; want %d", got, err, 26*page)
	}
	write(two, "task/7/statm", "x\n")
	if got, err := memoryOf("M=1"); got != 20*page || err == nil {
		t.Errorf("with a thread that cannot be read: %d, error %v; want %d and an error", got, err, 20*page)
	}
	write(two, "task/8/statm", "100 6 7 6 0 5 0\n")
	if got, err := memoryOf("M=1"); got != 26*page || err != nil {
		t.Errorf("with one of two that can be read: %d, error %v; want %d", got, err, 26*page)
	}
	// A thread that has ended meanwhile is no error, a list that cannot be read is.
	if err := os.Remove(filepath.Join(proc, strconv.Itoa(two), "task/7/statm")); err != nil {
		t.Fatal(err)
	}
	write(two, "task/8/statm", "0 0 0 0 0 0 0\n")
	if got, err := memoryOf("M=1"); got != 20*page || err != nil {
		t.Errorf("with a thread that has ended: %d, error %v; want %d", got, err, 20*page)
	}
	write(one, "statm", "0 0 0 0 0 0 0\n")
	write(one, "task", "")
	if got, err := memoryOf("M=1"); got != 0 || err == nil {
		t.Errorf("with a list of threads that cannot be read: %d, error %v; want 0 and an error", got, err)
	}
	write(one, "statm", "100 20 7 6 0 5 0\n")
	write(two, "statm", "x\n")
	if got, err := memoryOf("M=1"); got != 20*page || err == nil {
		t.Errorf("with a text that is no number: %d, error %v; want %d and an error", got, err, 20*page)
	}
	// What can be read counts for the limit, whatever the rest takes.
	for limit, want := range map[int64]bool{20*page - 1: true, 20 * page: false, 0: false} {
		g := &goCommand{memory: limit}
		if err := g.look("M=1"); err == nil || (err == errMemory) != want || g.peak != 20*page {
			t.Errorf("limit %d with a process that cannot be read: error %v, peak %d", limit, err, g.peak)
		}
	}
	write(two, "statm", "100 3 7 6 0 5 0\n")
	// The environment cannot be read: a directory in its place fails for every
	// user. The process counts if this one started it or an ancestor of it.
	// The session, the fourth entry, says nothing: GitHub's runner has another
	// process in the session of a job that cannot be read.
	const unread, middle, lost = 1<<30 + 4, 1<<30 + 5, 1<<30 + 6
	self := os.Getpid()
	write(1, "stat", "1 (init) S 0 1 1 0\n")
	write(middle, "stat", fmt.Sprintf("%d (a) S %d 9 77 0\n", middle, self))
	write(unread, "statm", "100 4 7 6 0 5 0\n")
	environ := filepath.Join(proc, strconv.Itoa(unread), "environ")
	if err := os.MkdirAll(environ, 0o700); err != nil {
		t.Fatal(err)
	}
	type origin int
	const (
		foreign origin = iota
		ours
		unknown
	)
	for _, cleared := range []bool{false, true} {
		if cleared {
			if err := os.Remove(environ); err != nil {
				t.Fatal(err)
			}
			write(unread, "environ", "")
		}
		for stat, want := range map[string]origin{
			"9 (a) S 1 9 77 0\n":                                                  foreign, // of the system, in this session
			"9 (a) b) S 1 9 77 0\n":                                               foreign,
			fmt.Sprintf("9 (a) S %d 9 77 0\n", self):                              ours,
			fmt.Sprintf("9 (a) b) S %d 9 78 0\n", self):                           ours,    // in a session of its own
			fmt.Sprintf("9 (a) S %d 9 77 0\n", middle):                            ours,    // started by what this one started
			fmt.Sprintf("9 (a) S %d 9 77 0\n", lost):                              foreign, // its parent stays hidden
			fmt.Sprintf("9 (a) Z %d 9 77 0\n", self):                              foreign, // ended, so without memory
			fmt.Sprintf("9 (a) Z %d 9 77 0 0 0 0 0 0 0 0 0 0 0 20 0 1 0\n", self): foreign,
			fmt.Sprintf("9 (a) Z %d 9 77 0 0 0 0 0 0 0 0 0 0 0 20 0 2 0\n", self): ours,    // only its first thread has ended
			fmt.Sprintf("9 (a) S %d 9 77 0\n", int(unread)):                       unknown, // a circle
			"9 (a) S\n": unknown,
		} {
			write(unread, "stat", stat)
			sum := 23 * page
			if want == ours {
				sum += 4 * page
			}
			if got, err := memoryOf("M=1"); (err != nil) != (want == unknown) || got != sum {
				t.Errorf("cleared %t, %q: %d, error %v; want %d", cleared, stat, got, err, sum)
			}
			pids, _ := marked("M=1")
			if slices.Contains(pids, unread) != (want == ours) {
				t.Errorf("cleared %t, %q: processes %v", cleared, stat, pids)
			}
		}
	}
}
