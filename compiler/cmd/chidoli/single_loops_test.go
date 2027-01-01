package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/cgen"
)

const singleLoopHeader = "for (int64_t chdu_i = "

// buildThirdTime builds and runs a program after two attempts in which the
// report of each named function is too large. The third uses the real report.
// It returns the C of the three attempts and what the program did.
func buildThirdTime(t *testing.T, source string, failing []string, flags ...string) (attempts []string, code int, output string) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("REAL_CC", compilerName())
	t.Setenv("FAILING", strings.Join(failing, " "))
	t.Setenv("KEEP", t.TempDir())
	t.Setenv("CC", testFile(t, "./cc", `#!/bin/sh
set -eu
if [ "$1" = --version ]; then exec "$REAL_CC" "$@"; fi
"$REAL_CC" "$@"
source=
while [ "$1" != -o ]; do
    case "$1" in */program.c) source=$1 ;; esac
    shift
done
if [ -z "$source" ]; then exit 0; fi
case "$TMPDIR" in
    */retry/retry) cp "$source" "$KEEP/2"; exit 0 ;;
    */retry) cp "$source" "$KEEP/1" ;;
    *) cp "$source" "$KEEP/0" ;;
esac
for name in $FAILING; do
    printf 'p.chi:1:%s\t99999999\tstatic\n' "$name" >> "${2%.o}.su"
done
`, 0700))
	testFile(t, "p.chi", source, 0600)
	var stderr bytes.Buffer
	args := append([]string{"build", "p.chi", "-o", "out", "--emit-c", "out.c", "--no-cache"}, flags...)
	code = run(args, &stderr)
	for i := range 3 {
		c, err := os.ReadFile(filepath.Join(os.Getenv("KEEP"), fmt.Sprint(i)))
		if err != nil {
			t.Fatalf("attempt %d: %v; exit %d, %s", i+1, err, code, &stderr)
		}
		attempts = append(attempts, string(c))
	}
	if code != 0 {
		return attempts, code, stderr.String()
	}
	requireFileContents(t, "out.c", attempts[0])
	cmd := exec.Command("./out")
	out, err := cmd.CombinedOutput()
	if err != nil && cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return attempts, cmd.ProcessState.ExitCode(), string(out)
}

// loopCopies counts the loops with the counter i in the C of a function.
func loopCopies(t *testing.T, code, name string) int {
	t.Helper()
	definition := regexp.MustCompile(`(?m) ` + name + `\(const \w+ \*chd_args\) \{$`).FindStringIndex(code)
	if definition == nil {
		t.Fatalf("no definition of %s", name)
	}
	body := code[definition[1]:]
	if next := regexp.MustCompile(`(?m)^.*chd_args\) \{$|^int main\(`).FindStringIndex(body); next != nil {
		body = body[:next[0]]
	}
	return strings.Count(body, singleLoopHeader)
}

// Rules 11.8 and 21.9. In the third attempt only the failing functions have
// their loops once, with every check, and they do what the first attempt does.
func TestThirdAttemptHasLoopsOnce(t *testing.T) {
	const source = `struct P {
    x: i64
    y: i64
    z: i64
}

fn slow(ps: mut soa []P, n: i64) {
    for i in 0..n {
        ps[i].x = i
    }
    for i in 0..n {
        ps[i].y += ps[i].x
    }
}

fn some[T](ps: mut soa []P, n: i64, last: T) -> T {
    for i in 0..n {
        if i == 1 {
            continue
        }
        ps[i] = P{x: ps[i].y, y: i, z: i}
    }
    return copy(last)
}

fn fast(ps: mut soa []P, n: i64) {
    for i in 0..n {
        ps[i].x += 2 * i
    }
}

fn main() {
    arena work(256) {
        var ps: soa []P = alloc_zeroed(mut work, 3)
        slow(mut ps, 3)
        slow(mut ps, 3)
        fast(mut ps, 3)
        print(ps[2].x)
        print(ps[2].y)
        print(some(mut ps, 3, true))
        print(ps[2].x)
        print(ps[1].x)
        print(some(mut ps, 2, 9))
        slow(mut ps, 4)
    }
}
`
	const want = "6\n4\ntrue\n4\n3\n9\nstop[R0201] p.chi:9:11: index out of bounds\n"
	loopFunction := regexp.MustCompile(`(?m)^static inline __attribute__\(\(always_inline\)\) void (chdg_[0-9]+_chdu_slow)\(`)
	for _, flags := range [][]string{nil, {"--sanitize"}, {"--virtual-clock"}} {
		t.Run(strings.Join(append([]string{"build"}, flags...), " "), func(t *testing.T) {
			attempts, code, output := buildThirdTime(t, source, []string{"chdu_slow", "chdg_1_chdu_some"}, flags...)
			if code != 101 || output != want {
				t.Errorf("exit %d, output %q, want 101 and %q", code, output, want)
			}
			for i, failing := range []int{2, 2, 1} {
				helpers := loopFunction.FindAllStringSubmatch(attempts[i], -1)
				wantHelpers := failing - 1
				if len(helpers) != wantHelpers {
					t.Errorf("attempt %d has %d loop functions, want %d", i+1, len(helpers), wantHelpers)
				}
				for _, helper := range helpers {
					if strings.Count(attempts[i], helper[1]+"(") != 2 {
						t.Errorf("attempt %d should define and call %s once", i+1, helper[1])
					}
				}
				for name, want := range map[string]int{"chdu_slow": 2*failing - wantHelpers, "chdg_1_chdu_some": failing, "chdg_2_chdu_some": 2, "chdu_fast": 2} {
					if got := loopCopies(t, attempts[i], name); got != want {
						t.Errorf("attempt %d has the loop of %s %d times, want %d", i+1, name, got, want)
					}
				}
				virtual := strings.Contains(attempts[i], "#define CHD_VIRTUAL_CLOCK 1\n")
				if virtual != slices.Contains(flags, "--virtual-clock") {
					t.Errorf("attempt %d has the virtual clock: %t", i+1, virtual)
				}
				if marked := strings.Contains(attempts[i], "CHD_STACK_UNOPTIMIZED static"); marked != (i == 2) {
					t.Errorf("attempt %d marks a function: %t", i+1, marked)
				}
			}
		})
	}
}

// Rule 11.8 (#913). With both copies of the loop the frame of this function is
// over the limit in the third attempt too, at least with Clang for ARM64.
func TestThirdAttemptPasses(t *testing.T) {
	source := "struct D {\n    a: u8\n}\n\nfn work(ps: mut soa []D, n: i64, o: mut u8) {\n    for i in 0..n {\n        ps[i].a = 7\n" +
		strings.Repeat("        o = u8(1.0)\n", 300) + "    }\n}\n\nfn main() {\n    arena space(64) {\n" +
		"        var ps: soa []D = alloc_zeroed(mut space, 2)\n        var o: u8 = 0\n        work(mut ps, 2, mut o)\n" +
		"        print(o)\n        print(ps[1].a)\n    }\n}\n"
	attempts, code, output := buildThirdTime(t, source, []string{"chdu_work"})
	if code != 0 || output != "1\n7\n" {
		t.Errorf("exit %d, output %q", code, output)
	}
	for i, want := range []int{2, 2, 1} {
		if got := loopCopies(t, attempts[i], "chdu_work"); got != want {
			t.Errorf("attempt %d has the loop %d times, want %d", i+1, got, want)
		}
	}
}

// Rule 11.8. Except for the loops, a second translation is the first one.
func TestSecondTranslationIsTheSame(t *testing.T) {
	var paths []string
	for _, section := range []string{"21", "28", "34"} {
		programs, err := filepath.Glob("../../../tests/v0.6.0/" + section + "/*.chi")
		if err != nil || len(programs) == 0 {
			t.Fatalf("no programs of section %s: %v", section, err)
		}
		paths = append(paths, programs...)
	}
	translated := 0
	for _, path := range paths {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for i, opts := range []options{{}, {virtualClock: true}, {record: "r"}, {replay: "r"}} {
			opts.source = path
			loader := programLoader{hashRecord: opts.record != "" || opts.replay != ""}
			program, diagnostic, err := loader.loadProgram(path, source, nil)
			var first bytes.Buffer
			if diagnostic == nil && err == nil {
				_, diagnostic, err = translateSource(opts, program, nil, func() (io.Writer, error) { return &first, nil })
			}
			if diagnostic != nil || err != nil {
				if i == 0 {
					break // Not a program that can be translated.
				}
				t.Fatalf("%s with %+v: %v, %v", path, opts, diagnostic, err)
			}
			second := filepath.Join(t.TempDir(), "second.c")
			if _, err := translateSingleLoops(opts, program)(second, nil); err != nil {
				t.Fatal(err)
			}
			requireFileContents(t, second, first.String())
			translated++
		}
	}
	if translated == 0 {
		t.Error("no program was translated")
	}
}

// Rules 11.3, 11.8 and 21.9. A statement in a loop over columns fits its frame
// in the third attempt however often it is there, without a count of its own.
// Some of these loops are never there twice, since the budget excludes them.
func TestThirdAttemptFrames(t *testing.T) {
	t.Parallel()
	type row struct {
		name, params, stmt string
		repeats            []int
	}
	rows := []row{
		{"constant-conversion", "o: mut u8", "o = u8(1.0)", []int{49, 300, 3000}},
		{"conversion", "o: mut u8, d: f64", "o = u8(d)", []int{49, 300, 3000}},
		{"column-conversion", "", "ps[i].a = u8(ps[i].d)", []int{49, 300, 2000}},
		{"signed-conversion", "o: mut i64", "o = i64(ps[i].d)", []int{49, 300, 2000}},
		{"integer-conversion", "o: mut u8, k: i64", "o = u8(k)", []int{300, 3000}},
		{"negation", "o: mut i8, k: i8", "o = -k", []int{286, 3000}},
		{"division", "o: mut i8, k: i8", "o = k / k", []int{300, 3000}},
		{"shift", "o: mut u8, k: u8", "o = k << k", []int{300, 3000}},
		{"nested-select", "f: bool, k: u8", "ps[i].a = select(f, select(f, k, 1), select(f, 2, k))", []int{16, 300, 1000}},
		{"swizzle", "w: Vec4", "ps[i].v = w.xy", []int{16, 300}},
		{"lanes", "l: f32x8, o: mut f32x8", "o += l", []int{4, 16, 300}},
	}
	var laneRows []row
	for _, typ := range []string{"i32x4", "i32x8", "u32x4", "u32x8", "f64x4", "f64x8"} {
		for _, op := range []string{"+=", "=", ">>="} {
			rhs := typ
			if op == ">>=" {
				if strings.HasPrefix(typ, "f64x") {
					continue
				}
				rhs = "u8"
			}
			laneRows = append(laneRows, row{typ + "/" + op, "l: " + rhs + ", o: mut " + typ, "o " + op + " l", []int{4, 16, 300}})
		}
	}
	prepare := func(rows []row) (string, cgen.StackFrames, []string) {
		var source strings.Builder
		source.WriteString("struct D {\n    a: u8\n    d: f64\n    v: Vec2\n}\n\nfn nop() {}\n\n")
		var names []string
		for _, row := range rows {
			for _, repeats := range row.repeats {
				params := "ps: mut soa []D, n: i64"
				if row.params != "" {
					params += ", " + row.params
				}
				fmt.Fprintf(&source, "fn work%d(%s) {\n%s    for i in 0..n {\n        ps[i].a = 1\n%s    }\n}\n\n", len(names), params,
					strings.Repeat("    nop()\n", dedicatedCallCount), strings.Repeat("        "+row.stmt+"\n", repeats))
				names = append(names, fmt.Sprintf("%s/%d", row.name, repeats))
			}
		}
		source.WriteString("fn main() {}\n")
		path, frames := thirdAttemptSource(t, source.String(), len(names))
		return path, frames, names
	}
	measure := func(t *testing.T, target frameTarget, path string, frames cgen.StackFrames, names []string) {
		t.Helper()
		usage := thirdAttemptUsage(t, path, frames, target)
		for i, name := range names {
			symbol := fmt.Sprintf("chdu_work%d", i)
			u, limit := usage[symbol], frames.Symbols[symbol].Limit
			if !u.exact || u.err != nil {
				t.Errorf("%s: exact=%t, %v", name, u.exact, u.err)
			} else {
				t.Logf("%s: %d of %d (%d %%)", name, u.total, limit, 100*u.total/limit)
			}
		}
	}
	// The C and frame limits are independent of architecture and sanitizer.
	existingPath, existingFrames, existingNames := prepare(rows)
	lanePath, laneFrames, laneNames := prepare(laneRows)
	for _, target := range thirdAttemptTargets(t) {
		t.Run(target.name, func(t *testing.T) {
			t.Parallel()
			t.Run("existing", func(t *testing.T) {
				t.Parallel()
				measure(t, target, existingPath, existingFrames, existingNames)
			})
			t.Run("lanes", func(t *testing.T) {
				t.Parallel()
				measure(t, target, lanePath, laneFrames, laneNames)
			})
		})
	}
}

type frameTarget struct {
	cc, name string
	flags    []string
}

func thirdAttemptTargets(t *testing.T) []frameTarget {
	t.Helper()
	cc := compilerName()
	arches := [][2]string{{runtime.GOARCH, ""}}
	if runtime.GOOS == "darwin" {
		cc, arches = "clang", [][2]string{{"arm64", "arm64-apple-macos14"}, {"amd64", "x86_64-apple-macos14"}}
	}
	family, _, err := interrupts(nil).cCompilerFamily(cc, t.TempDir(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var targets []frameTarget
	for _, arch := range arches {
		for _, sanitize := range []bool{false, true} {
			flags := generatedCFlags(cCompilerFlags(sanitize, family, arch[0]), family)
			if arch[1] != "" {
				flags = append(flags, "-target", arch[1])
			}
			targets = append(targets, frameTarget{cc, fmt.Sprintf("%s/sanitize=%t", arch[0], sanitize), flags})
		}
	}
	return targets
}

// Generate the marked C for a third attempt where the work functions fail
// the earlier stack checks.
func thirdAttemptSource(t *testing.T, source string, count int) (string, cgen.StackFrames) {
	t.Helper()
	loader := programLoader{}
	program, diagnostic, err := loader.loadProgram("p.chi", []byte(source), nil)
	if diagnostic != nil || err != nil {
		t.Fatalf("load: %v, %v", diagnostic, err)
	}
	opts := options{source: "p.chi"}
	marked := make(map[string]bool)
	for i := range count {
		marked[fmt.Sprintf("chdu_work%d", i)] = true
	}
	dir := t.TempDir()
	single, path := filepath.Join(dir, "single.c"), filepath.Join(dir, "program.c")
	frames, err := translateSingleLoops(opts, program)(single, marked)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeStackRetry(single, path, frames, marked); err != nil {
		t.Fatal(err)
	}
	return path, frames
}

func thirdAttemptUsage(t *testing.T, path string, frames cgen.StackFrames, target frameTarget) map[string]stackUsage {
	t.Helper()
	dir := t.TempDir()
	object := filepath.Join(dir, "program.o")
	args := append(slices.Clone(target.flags), "-c", path, "-o", object)
	if out, err := exec.Command(target.cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile: %v: %s", err, out)
	}
	usage := make(map[string]stackUsage)
	if err := checkStackReport(filepath.Join(dir, "program.su"), path, frames, usage); err != nil {
		t.Fatal(err)
	}
	return usage
}

// Rules 11.8, 21.9 and 33.6. Removing a loop copy changes which calls
// fit in the 128 parts of f, and hence which helpers must report a frame.
func TestThirdAttemptByteHelpers(t *testing.T) {
	first := `struct E {
    x: i32
    y: i32
}

fn f(out: mut List[u8], ps: ref soa []E, v: ref [16]bool, n: i64) -> i32 {
` + strings.Repeat("    append_bytes(mut out, v)\n", 7) + `    var sum: i32 = 0
    for i in 0..n {
        append_bytes(mut out, v)
        sum += ps[i].x
    }
    return sum
}

fn main() {
    arena a(4096) {
        var out: List[u8] = alloc_list(mut a, 1024)
        var ps: soa []E = alloc_zeroed(mut a, 3)
        ps[1].x = 5
        let v: [16]bool = zeroed()
        print(f(mut out, ps, v, 3))
        print(out.len)
    }
}
`
	// Two copies leave 8 parts, one leaves 12. Fitting the 12-part
	// call in the last build pushes the 8-part call out.
	second := strings.NewReplacer(
		"    var sum", `    let small: [4]bool = zeroed()
    let large: [12]bool = zeroed()
    let last: [8]bool = zeroed()
    var sum`,
		"        append_bytes(mut out, v)", "        append_bytes(mut out, small)",
		"    return sum", `    append_bytes(mut out, large)
    append_bytes(mut out, last)
    return sum`,
	).Replace(first)
	part := regexp.MustCompile(`chd_bytes_[0-9]+_part`)
	for _, tc := range []struct {
		name, program, output string
		appears               bool
	}{
		{"disappears", first, "5\n160\n", false},
		{"appears", second, "5\n144\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts, code, output := buildThirdTime(t, tc.program, []string{"chdu_f"})
			if code != 0 || output != tc.output {
				t.Fatalf("exit %d, output %q, want 0 and %q", code, output, tc.output)
			}
			before, after := part.FindString(attempts[0]), part.FindString(attempts[2])
			if before == "" || before == after || (after != "") != tc.appears {
				t.Errorf("unexpected change in byte helpers: %q to %q", before, after)
			}
		})
	}
}
