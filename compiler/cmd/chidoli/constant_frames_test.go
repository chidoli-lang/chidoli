package main

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/cgen"
)

const fillLibrary = `let values: [1024]i64 = filled(7)

export "demo_start"

export "demo_read" fn read(i: i64) -> i64 {
    return values[i]
}
`

func translateFillLibrary(t *testing.T, source string, out io.Writer) cgen.StackFrames {
	t.Helper()
	opts := options{source: "fill.chi", library: true}
	program, d, err := loadProgram(opts.source, []byte(source), nil)
	if d != nil || err != nil {
		t.Fatalf("load: %v, %v", d, err)
	}
	frames, d, err := translateSource(opts, program, nil, func() (io.Writer, error) { return out, nil })
	if d != nil || err != nil {
		t.Fatalf("translate: %v, %v", d, err)
	}
	return frames
}

// 11.8, 35.10. Use the actual symbol table, including the assembly labels.
func TestConstantFrames(t *testing.T) {
	frames := translateFillLibrary(t, fillLibrary, io.Discard)
	for _, tc := range []struct {
		name               string
		start, piece       int
		qualifier, failure string
	}{
		{"exact", 16352, 8192 - 48, "dynamic,bounded", ""},
		{"one over", 16352, 8192 - 47, "static", "49152"},
		{"fillers alone over", 0, 49152, "static", "49152"},
		{"start alone over", 16353, 0, "static", "16384"},
		{"unbounded", 0, 0, "dynamic", "unbounded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := fmt.Sprintf("x:1:demo_start\t%d\tstatic\nx:1:demo_start.cold\t0\tstatic\n"+
				"x:1:chdu_read\t0\tstatic\nx:1:demo_read\t0\tstatic\n"+
				"x:1:chd_init_globals\t8192\tstatic\nx:1:chd_init_0\t16384\tstatic\nx:1:chd_init_0.part.1\t%d\t%s\n", tc.start, tc.piece, tc.qualifier)
			path := testFile(t, filepath.Join(t.TempDir(), "fill.su"), report, 0600)
			failures, err := checkStackReports(frames, "fill.c", path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.failure == "" {
				if len(failures) != 0 {
					t.Fatalf("at limit: %v", failures)
				}
			} else if len(failures) != 1 || failures[0].name != "chd_library_start" || !strings.Contains(failures[0].err.Error(), tc.failure) {
				t.Fatalf("want start failure containing %q, got %v", tc.failure, failures)
			}
		})
	}
}

// 35.6, 35.10. Count actual fills, including repeated writes of the same value.
func TestConstantStart(t *testing.T) {
	dir := t.TempDir()
	var code bytes.Buffer
	translateFillLibrary(t, fillLibrary, &code)
	const init = "static void chd_init_globals(void) {"
	source := strings.Replace(code.String(), init, "static int fills;\n"+init+" ++fills;", 1) + `
#include <assert.h>
int main(void) {
    assert(chd_lock());
    assert(chd_library_start(NULL, 0, 1000000) == -1);
    chd_unlock(0);
    assert(chd_library_start(NULL, -1, 1000000) == -4);
    assert(chd_library_start(NULL, 1, 1000000) == -3);
    assert(chd_library_start(NULL, 0, 0) == -8);
    assert(fills == 0 && chdu_values.e[0] == 0);
    assert(chd_library_start(NULL, 0, 1000000) == 0);
    assert(fills == 1 && chdu_values.e[1023] == 7);
    assert(chd_library_start(NULL, 0, 2000000) == 0);
    assert(fills == 1);
}
`
	file := testFile(t, filepath.Join(dir, "fill.c"), source, 0600)
	exe := filepath.Join(dir, "host")
	args := []string{"-std=c11", file, "-o", exe}
	if runtime.GOOS == "linux" {
		args = append(args, "-lm")
	}
	if out, err := exec.Command("clang", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile: %v: %s", err, out)
	}
	if out, err := exec.Command(exe).CombinedOutput(); err != nil {
		t.Fatalf("host: %v: %s", err, out)
	}
}

// 35.10. Neither the unreported middle function nor the sibling may
// hide the leaf. Both paths share the same leaf.
func TestConstantBranches(t *testing.T) {
	fillers := []cgen.ConstantFiller{
		{Name: "leaf"},
		{Name: "middle", Calls: []string{"leaf"}},
		{Name: "left", Calls: []string{"middle"}},
		{Name: "right", Calls: []string{"leaf"}},
		{Name: cgen.GlobalInit, Calls: []string{"left", "right"}},
	}
	for _, extra := range []int64{0, 1} {
		usage := map[string]stackUsage{
			cgen.LibraryStart: {total: 1024}, cgen.GlobalInit: {total: 1024},
			"left": {total: 32000}, "right": {total: 31000}, "leaf": {total: 15104 + extra},
		}
		if err := checkConstantFrames(fillers, usage); (err != nil) != (extra != 0) {
			t.Fatalf("extra %d: %v", extra, err)
		}
	}
}

// 5.6, 12.6, 35.10. Reach depth 1000 with nearly 64 MiB of constants.
func TestDeepConstantFrames(t *testing.T) {
	var src strings.Builder
	src.WriteString("let a0: [1]i32 = [7]\n")
	prev := "[1]i32"
	const n = 999
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&src, "struct S%d {\n    x: i32\n    prev: %s\n", i, prev)
		for j := 1; j < 32; j++ {
			fmt.Fprintf(&src, "    f%d: i32\n", j)
		}
		fmt.Fprintf(&src, "}\nlet a%d = S%d{x: %d, prev: copy(a%d)", i, i, i, i-1)
		// Reusing the same scalars hundreds of declarations apart
		// used to make Clang spill over 60 KiB in chd_init_globals.
		for j := 1; j < 32; j++ {
			fmt.Fprintf(&src, ", f%d: %d", j, i%499*32+j)
		}
		src.WriteString("}\n")
		prev = fmt.Sprintf("S%d", i)
	}
	src.WriteString("\nexport \"demo_start\"\n\nexport \"demo_read\" fn read(i: i64) -> i32 {\n    var s: i32 = 0\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&src, "    s += a%d.x\n", i)
	}
	fmt.Fprintf(&src, "    return s + a%d%s[0]\n}\n", n, strings.Repeat(".prev", n))
	buildConstants(t, src.String(), n*(n+1)/2+7)
}

// Question 0025. Each table calls its row filler twice.
func TestSiblingConstantFrames(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	const n = 1100
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&src, "let a%d: [8][64]i32 = [filled(%d), filled(2), filled(3), filled(4), filled(5), filled(6), filled(7), filled(8)]\nlet b%d: [2][8][64]i32 = [copy(a%d), copy(a%d)]\n", i, i, i, i, i)
	}
	src.WriteString("\nexport \"demo_start\"\n\nexport \"demo_read\" fn read(i: i64) -> i32 {\n    var s: i32 = 0\n")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&src, "    s += b%d[i][0][0]\n", i)
	}
	src.WriteString("    return s\n}\n")
	buildConstants(t, src.String(), n*(n+1)/2)
}

// 35.10. Each table is small, but all of them inlined into one
// function would keep the values that come back live and spill them.
func TestRepeatedTableFrames(t *testing.T) {
	var src strings.Builder
	const tables, width, period = 120, 200, 60
	sum := 0
	for i := range tables {
		fmt.Fprintf(&src, "let a%d: Option[[%d]f64] = Some([", i, width)
		for j := range width {
			if j > 0 {
				src.WriteString(", ")
			}
			fmt.Fprintf(&src, "%d.5", i%period*width+j+1)
		}
		src.WriteString("])\n")
		sum += i%period*width + 2
	}
	src.WriteString("\nexport \"demo_start\"\n\nexport \"demo_read\" fn read(i: i64) -> i32 {\n    var s: f64 = 0.0\n")
	for i := range tables {
		fmt.Fprintf(&src, "    if copy(a%d) is Some(row) {\n        s += row[i]\n    }\n", i)
	}
	src.WriteString("    return i32(s)\n}\n")
	buildConstants(t, src.String(), sum+tables/2)
}

// 12.6, 35.10. The filler of one table is split, and every part runs.
func TestSplitTable(t *testing.T) {
	var src strings.Builder
	src.WriteString("let a: Option[[1000]i32] = Some([1")
	for i := 1; i < 1000; i++ {
		fmt.Fprintf(&src, ", %d", i+1)
	}
	src.WriteString(`])

export "demo_start"

export "demo_read" fn read(i: i64) -> i32 {
    var s: i32 = 0
    if copy(a) is Some(row) {
        for j in 0..1000 {
            s += row[j]
        }
    }
    return s
}
`)
	frames := buildConstants(t, src.String(), 1000*1001/2)
	for _, f := range frames.Fillers {
		if f.Name != cgen.GlobalInit && len(f.Calls) >= 2 && strings.HasPrefix(f.Calls[0], "chd_init_part_") {
			return
		}
	}
	t.Fatal("table filler did not split")
}

// 21.2, 35.10. Columns above the shared fillers repeat their first element.
func TestDeepColumns(t *testing.T) {
	buildConstants(t, `struct S {
    x: i32
    deep: [1][1][1][1][1][1][1][1][2]i32
}

let a: soa [3]S = filled(S{x: 4, deep: filled(filled(filled(filled(filled(filled(filled(filled(filled(5)))))))))})

export "demo_start"

export "demo_read" fn read(i: i64) -> i32 {
    return a[i + 1].x + a[i + 1].deep[0][0][0][0][0][0][0][0][i]
}
`, 9)
}

func buildConstants(t *testing.T, source string, want int) cgen.StackFrames {
	t.Helper()
	dir := t.TempDir()
	var code bytes.Buffer
	frames := translateFillLibrary(t, source, &code)
	// Every call in the C counts, also one of a filler that others call.
	calls := map[string][]string{}
	for _, f := range regexp.MustCompile(`(?ms)^static [^\n]*void (chd_init_\w+)\([^\n]*\{\n(.*?)^\}`).FindAllStringSubmatch(code.String(), -1) {
		for _, c := range regexp.MustCompile(`(?m)^(chd_init_\w+)\(`).FindAllStringSubmatch(f[2], -1) {
			calls[f[1]] = append(calls[f[1]], c[1])
		}
	}
	depth := map[string]int{}
	for _, f := range frames.Fillers {
		if !slices.Equal(f.Calls, calls[f.Name]) {
			t.Fatalf("%s calls %v in the C, recorded %v", f.Name, calls[f.Name], f.Calls)
		}
		d := 1
		for _, child := range f.Calls {
			if depth[child] == 0 {
				t.Fatalf("missing callee %s", child)
			}
			d = max(d, 1+depth[child])
		}
		depth[f.Name] = d
	}
	if d := depth[cgen.GlobalInit]; d < 2 || d > 18 {
		t.Fatalf("initializer depth %d", d)
	}
	file := testFile(t, filepath.Join(dir, "fill.c"), code.String(), 0600)
	obj := filepath.Join(dir, "fill.o")
	cc := compilerName()
	family, _, err := interrupts(nil).cCompilerFamily(cc, dir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	flags := generatedCFlags(cCompilerFlags(false, family, runtime.GOARCH), family)
	args := append(flags, "-fPIC", "-c", file, "-o", obj)
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile: %v: %s", err, out)
	}
	failures, err := checkStackReports(frames, file, filepath.Join(dir, "fill.su"), filepath.Join(dir, "fill-fill.su"))
	if err != nil {
		t.Fatal(err)
	}
	for _, failure := range failures {
		t.Fatal(failure.err)
	}
	host := testFile(t, filepath.Join(dir, "host.c"), fmt.Sprintf(`
#include <stdint.h>
#include <assert.h>
int32_t demo_start(void *, int64_t, int64_t);
int32_t demo_read(int64_t, int32_t *);
int main(void) {
    int32_t n = 0;
    assert(demo_start(0, 0, 67108864) == 0);
    assert(demo_read(1, &n) == 0 && n == %d);
}
`, want), 0600)
	exe := filepath.Join(dir, "host")
	if out, err := exec.Command(cc, host, obj, "-lm", "-o", exe).CombinedOutput(); err != nil {
		t.Fatalf("link: %v: %s", err, out)
	}
	if out, err := exec.Command(exe).CombinedOutput(); err != nil {
		t.Fatalf("host: %v: %s", err, out)
	}
	return frames
}

// 35.10. A forward reference puts the first copy inside a repeated
// element. Its nested writes have to precede the loop and the later copy.
func TestNestedConstantFrames(t *testing.T) {
	const source = `struct Box[T] {
    x: T
}

union Item {
    Empty
    Value([1][1][1][1][1][1][1][1][1024]i32)
}

let items: [2]Box[Option[Item]] = filled(Box{x: Some(Item.Value(copy(row)))})
let row: [1][1][1][1][1][1][1][1][1024]i32 = filled(filled(filled(filled(filled(filled(filled(filled(filled(7)))))))))

export "demo_start"

export "demo_read" fn read(i: i64) -> i32 {
    match copy(items[i].x) {
        Some(v) {
            match copy(v) {
                Item.Value(x) {
                    return x[0][0][0][0][0][0][0][0][i] + row[0][0][0][0][0][0][0][0][i]
                }
                Item.Empty {
                    return 0
                }
            }
        }
        None {
            return 0
        }
    }
}
`
	buildConstants(t, source, 14)
}
