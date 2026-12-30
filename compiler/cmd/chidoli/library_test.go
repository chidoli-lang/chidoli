package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/cgen"
)

// 34.3-5, 35.7-8 and 35.10. Cross the six-word boundary on each call path.
func TestLibraryExportArguments(t *testing.T) {
	bin := testCLI(t)
	t.Chdir(t.TempDir())
	var source strings.Builder
	source.WriteString(`struct World {
    items: Pool[i64]
}

export "lib_start"

export "lib_open" fn open(a: mut Arena, b: i64, c: i64, d: i64, e: i64, f: i64) -> World {
    return World{items: alloc_pool(mut a, b + c + d + e + f)}
}

export "lib_count" fn count(w: ref World) -> i64 {
    return w.items.rows.len
}
`)
	// The seventh word controls the second number, including in recursion.
	for _, form := range []struct{ name, param, step, arg string }{
		{"six", "", "2", ""},
		{"seven", ", step: i64", "step", ", 2"},
	} {
		fmt.Fprintf(&source, `
export "lib_%[1]s" fn %[1]s(
    w: mut World, x: mut i64, y: mut i64, s: mut []i64, depth: i64%[2]s,
) -> i64 {
    if depth > 0 {
        return %[1]s(mut w, mut x, mut y, mut s, depth - 1%[4]s) + 10
    }
    x += 1
    y += %[3]s
    s[0] += 3
    s[1] += 4
    let h = insert(mut w.items, x)
    if depth < 0 {
        w.items.rows[0] = 99
        assert(false)
    }
    return w.items.rows.len
}

export "run_%[1]s" fn run_%[1]s(w: mut World, x: mut i64, y: mut i64, s: mut []i64) -> i64 {
    let n = %[1]s(mut w, mut x, mut y, mut s, 1%[4]s)
    assert(n == 12)
    arena a(4096) {
        match attempt(mut a, %[1]s(mut w, mut x, mut y, mut s, -1%[4]s)) {
            Ok(v) {
                return -1
            }
            Err(stop) {
                assert(stop.code == 301)
            }
        }
        assert(x == 2 and y == 4 and s[0] == 6 and s[1] == 8)
        assert(w.items.rows.len == 2 and w.items.rows[0] == 1 and w.items.rows[1] == 2)
        match attempt(mut a, %[1]s(mut w, mut x, mut y, mut s, 0%[4]s)) {
            Ok(v) {
                assert(w.items.rows[2] == 3)
                return v
            }
            Err(stop) {
                return -2
            }
        }
    }
}
`, form.name, form.param, form.step, form.arg)
	}
	var params, args, checks []string
	for i := 1; i <= 127; i++ {
		params = append(params, fmt.Sprintf("p%d: i64", i))
		args = append(args, fmt.Sprint(i))
		checks = append(checks, fmt.Sprintf("    assert(p%d == %d)", i, i))
	}
	fmt.Fprintf(&source, `
export "lib_many" fn many(
    %s,
) -> i64 {
%s
    return p127
}

export "run_many" fn run_many() -> i64 {
    let n = many(%s)
    arena a(0) {
        match attempt(mut a, many(%[3]s)) {
            Ok(v) {
                return n + v
            }
            Err(stop) {
                return -1
            }
        }
    }
}
`, strings.Join(params, ",\n    "), strings.Join(checks, "\n"), strings.Join(args, ", "))
	testFile(t, "lib.chi", source.String(), 0600)
	run := func(tool string, args ...string) string {
		t.Helper()
		out, err := testCommand(t, tool, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", tool, args, err, out)
		}
		return string(out)
	}
	testFile(t, "lib.h", run(bin, "check", "--c-header", "lib.chi"), 0600)
	run(bin, "build", "--library", "--no-cache", "lib.chi")
	testFile(t, "host.c", `#include "lib.h"
#include <assert.h>
#include <stdlib.h>

int main(void) {
    void *work = malloc(4096), *block = malloc(4096);
    assert(work && block && lib_start(work, 4096, 1048576) == 0);
    int64_t r = 0;
    assert(run_many(&r) == 0 && r == 254);
    for (int words = 6; words <= 7; ++words) {
        struct World *w;
        assert(lib_open(block, 4096, 1, 1, 1, 1, 1, &w) == 0);
        int64_t x = 0, y = 0, s[2] = {0};
        if (words == 6) {
            assert(lib_six(w, &x, &x, s, 2, 0, &r) == -6);
            assert(lib_six(w, &x, &y, s, 2, 0, &r) == 0 && r == 1);
            assert(run_six(w, &x, &y, s, 2, &r) == 0 && r == 3);
        } else {
            assert(lib_seven(w, &x, &x, s, 2, 0, 2, &r) == -6);
            assert(lib_seven(w, &x, &y, s, 2, 0, 2, &r) == 0 && r == 1);
            assert(run_seven(w, &x, &y, s, 2, &r) == 0 && r == 3);
        }
        assert(x == 3 && y == 6 && s[0] == 9 && s[1] == 12);
        assert(lib_count(w, &r) == 0 && r == 3);
        // An uncaught stop leaves the writes in place and closes the world.
        if (words == 6) {
            assert(lib_six(w, &x, &y, s, 2, -1, &r) == 301);
        } else {
            assert(lib_seven(w, &x, &y, s, 2, -1, 2, &r) == 301);
        }
        assert(r == 3 && x == 4 && y == 8 && s[0] == 12 && s[1] == 16);
        assert(lib_count(w, &r) == -7);
    }
    free(block);
    free(work);
    return 0;
}
`, 0600)
	run("clang", "-std=c11", "host.c", "lib.o", "-lm", "-o", "host")
	if got := run("./host"); strings.Count(got, "stop[R0301] ") != 4 {
		t.Fatalf("caught and uncaught stops: %q", got)
	}
}

func TestLibraryC(t *testing.T) {
	bin := testCLI(t)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	sources, err := filepath.Abs("testdata/library")
	if err != nil {
		t.Fatal(err)
	}
	run := func(tool string, args ...string) string {
		t.Helper()
		cmd := testCommand(t, tool, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", tool, args, err, out)
		}
		return string(out)
	}
	for _, name := range []string{"stack", "game", "other"} {
		source := filepath.Join(sources, name+".chi")
		testFile(t, filepath.Join(dir, name+".h"), run(bin, "check", "--c-header", source), 0600)
		run(bin, "build", "--library", "--virtual-clock", "--no-cache", "--emit-c", name+".generated.c", source)
	}
	flags := []string{"-std=c11", "-Wall", "-Wextra", "-Werror", "-pthread", "-I", dir}
	host := func(name, image string, objects ...string) {
		t.Helper()
		args := slices.Concat(flags, []string{filepath.Join(sources, name+".c"), "-o", image}, objects)
		if runtime.GOOS == "linux" {
			args = append(args, "-lm")
		}
		run(clang, args...)
	}
	host("stack", "deep", "stack.o")
	var stderr bytes.Buffer
	deep := testCommand(t, filepath.Join(dir, "deep"))
	deep.Stderr = &stderr
	if err := deep.Run(); err != nil || strings.Count(stderr.String(), "stop[R0401] ") != 3 {
		t.Fatalf("35.6 stack: %v, stderr %s", err, &stderr)
	}
	generatedFlags := generatedCFlags(cCompilerFlags(false, clangCompiler, runtime.GOARCH), clangCompiler)
	// Check the budget directly so the test needs no large stack or deep recursion.
	const capHost = `#include "stack.generated.c"
#include <assert.h>

int main(void) {
    const int64_t limit = INT64_C(64) << 20;
    assert(chd_library_start(NULL, 0, 65536 + 4 * (limit + 1)) == 0);
    assert(chd_budget == (uint64_t)limit);
    return 0;
}
`
	testFile(t, filepath.Join(dir, "cap.c"), capHost, 0600)
	capArgs := slices.Concat(generatedFlags, []string{"cap.c", "-o", "cap"})
	if runtime.GOOS == "linux" {
		capArgs = append(capArgs, "-lm")
	}
	run(clang, capArgs...)
	run(filepath.Join(dir, "cap"))
	// 34.5 and 35.8. Catch a stop after populating an initially empty map.
	const mapSource = `export "map_start"

fn overfill(m: mut Map[i64, i64]) -> i64 {
    let first = put(mut m, 1, 10)
    let second = put(mut m, 2, 20)
    return m.keys.len
}

export "map_test" fn map_test() -> i64 {
    arena a(88) {
        var m: Map[i64, i64] = alloc_map(mut a, 1)
        match attempt(mut a, overfill(mut m)) {
            Ok(n) {
                return -1
            }
            Err(s) {
                assert(s.code == 508 and m.keys.len == 0)
            }
        }
        match put(mut m, 1, 30) {
            Some(old) {
                return -2
            }
            None {
                return m.values[0]
            }
        }
    }
}
`
	mapLibrary := testFile(t, filepath.Join(dir, "map.chi"), mapSource, 0600)
	testFile(t, filepath.Join(dir, "map.h"), run(bin, "check", "--c-header", mapLibrary), 0600)
	run(bin, "build", "--library", "--no-cache", mapLibrary)
	const mapHost = `#include "map.h"
#include <assert.h>

int main(void) {
    _Alignas(16) unsigned char work[88];
    int64_t result = 0;
    assert(map_start(work, sizeof work, 1048576) == 0);
    assert(map_test(&result) == 0 && result == 30);
    return 0;
}
`
	testFile(t, filepath.Join(dir, "map_host.c"), mapHost, 0600)
	run(clang, slices.Concat(flags, []string{"map_host.c", "map.o", "-o", "map_host"})...)
	if got := run(filepath.Join(dir, "map_host")); !strings.HasPrefix(got, "stop[R0508] ") {
		t.Fatalf("35.8 map stop: %q", got)
	}
	down, err := os.ReadFile(filepath.Join(sources, "stack.chi"))
	if err != nil {
		t.Fatal(err)
	}
	const byteFunctions = `
fn decode[T](data: ref []u8, value: T) {
    var at = 0
    let result: Option[[1][1][1]u8] = read_bytes(data, mut at)
}

fn unused_generic[T](data: ref []u8, value: T) {
    var at = 0
    let result: Option[[1][1][1][1][1]u8] = read_bytes(data, mut at)
}

fn unused(data: ref []u8) {
    decode(data, 0)
}
`
	byteLibrary := testFile(t, filepath.Join(dir, "bytes.chi"), string(down)+byteFunctions, 0600)
	run(bin, "build", "--library", "--no-cache", byteLibrary)
	host("stack", "bytes", "-DCHD_TEST_BYTE_RESERVE", "bytes.o")
	run(filepath.Join(dir, "bytes"))
	var localePath string
	checkRun := func(image string) bool {
		t.Helper()
		var diagnostics bytes.Buffer
		cmd := testCommand(t, filepath.Join(dir, image))
		if localePath != "" {
			cmd.Env = append(cmd.Environ(), "LOCPATH="+localePath)
		}
		cmd.Stderr = &diagnostics
		out, err := cmd.Output()
		const want = "1.25\n-2.5\n3.0517578125e-05\n1e+20\n"
		if err != nil || string(out) != want {
			t.Fatalf("%s: %v, stdout %q, stderr %s", image, err, out, &diagnostics)
		}
		for code, count := range map[string]int{"0301": 2, "0501": 2, "0502": 6, "0503": 1, "0506": 1} {
			if got := strings.Count(diagnostics.String(), "stop[R"+code+"] "); got != count {
				t.Errorf("%s: R%s count %d, want %d\n%s", image, code, got, count, &diagnostics)
			}
		}
		return strings.Contains(diagnostics.String(), "decimal comma tested")
	}
	host("game", "linked", "game.o", "other.o")
	comma := checkRun("linked")
	if _, ci := os.LookupEnv("CI"); !comma && ci && runtime.GOOS == "linux" {
		path := t.TempDir()
		cmd := testCommand(t, "localedef", "-i", "de_DE", "-f", "UTF-8", filepath.Join(path, "de_DE.UTF-8"))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Logf("35.10 localedef could not create a decimal-comma locale: %v\n%s", err, out)
		} else {
			localePath = path
			comma = checkRun("linked")
		}
	}
	if comma {
		t.Log("35.10 decimal-comma locale exercised")
	} else {
		t.Log("35.10 no usable decimal-comma locale found")
	}
	run(bin, "build", "--library", "--no-cache", filepath.Join(sources, "pattern.chi"))
	allowed := strings.Fields("bcmp bzero clock_gettime memchr memcmp memcpy memmove memset memset_pattern16 snprintf sprintf sqrt sqrtf strcpy strlen trunc truncf write writev")
	for _, library := range []struct {
		name, external, exports string
	}{
		{"game", "host_call host_empty", "game_big game_big_check game_border game_clock game_empty game_frame game_host game_inspect game_oops game_open game_other game_output game_print game_room game_start game_step game_try game_twice"},
		{"other", "", "EOF other_open other_start"},
		{"pattern", "", "pattern_fill pattern_read pattern_start"},
		{"stack", "", "demo_down demo_start"},
	} {
		symbols := run("nm", "-g", "-P", library.name+".o")
		externals := strings.Fields(library.external)
		var defined, undefined []string
		for _, line := range strings.Split(strings.TrimSpace(symbols), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				t.Fatalf("unexpected nm line %q", line)
			}
			name := fields[0]
			if runtime.GOOS == "darwin" {
				name = strings.TrimPrefix(name, "_")
			}
			if fields[1] == "U" {
				undefined = append(undefined, name)
				if !strings.HasPrefix(name, "_") && !slices.Contains(externals, name) && !slices.Contains(allowed, name) {
					t.Errorf("35.4 %s needs %s", library.name, name)
				}
			} else {
				defined = append(defined, name)
			}
		}
		slices.Sort(defined)
		if strings.Join(defined, " ") != library.exports {
			t.Errorf("35.4 %s symbols:\n%s", library.name, symbols)
		}
		for _, name := range externals {
			if !slices.Contains(undefined, name) {
				t.Errorf("35.4 %s is missing external symbol %s", library.name, name)
			}
		}
		t.Logf("%s undefined symbols on %s: %v", library.name, runtime.GOOS, undefined)
	}

	for _, variant := range []struct {
		name  string
		flags []string
	}{
		{name: "standalone"},
		{name: "sanitized", flags: []string{"-fsanitize=address,undefined", "-fno-sanitize-recover=all", "-DCHD_TEST_ASAN"}},
	} {
		game, other := variant.name+"-game.o", variant.name+"-other.o"
		args := slices.Concat(generatedFlags, variant.flags, []string{"-fPIC", "-c"})
		run(clang, slices.Concat(args, []string{"game.generated.c", "-o", game})...)
		run(clang, slices.Concat(args, []string{"other.generated.c", "-o", other})...)
		host("game", variant.name, slices.Concat(variant.flags, []string{game, other})...)
		checkRun(variant.name)
	}
}

// Rules 35.10 and 11.8. Each frame is charged 16 bytes beyond its reported size.
func TestLibraryStackReport(t *testing.T) {
	const source = `struct Row {
    n: i64
}

export "rows_start"

export "rows_get" fn read_row(i: i64) -> i64 {
    var rows: soa [2]Row = filled(Row{n: 1})
    return rows[i].n
}
`
	opts := options{source: "rows.chi", library: true}
	program, diagnostic, err := loadProgram(opts.source, []byte(source), nil)
	if diagnostic != nil || err != nil {
		t.Fatalf("load: %v, %v", diagnostic, err)
	}
	frames, diagnostic, err := translateSource(opts, program, nil, func() (io.Writer, error) { return io.Discard, nil })
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	var helpers []string
	for name, frame := range frames.Symbols {
		if frame.Kind == cgen.FrameColumn || frame.Kind == cgen.FrameBytes {
			helpers = append(helpers, name)
		}
	}
	if len(helpers) != 1 {
		t.Fatalf("expected one column helper, got %v", helpers)
	}
	for _, tc := range []struct{ kind, symbol string }{
		{"export", "rows_get"},
		{"column", helpers[0]},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			report := filepath.Join(t.TempDir(), "rows.su")
			for _, size := range []int{16*1024 - 16, 16*1024 - 15} {
				testFile(t, report, fmt.Sprintf("rows.c:1:1:%s\t%d\tstatic\n", tc.symbol, size), 0600)
				usage := make(map[string]stackUsage)
				if err := checkStackReport(report, "rows.c", frames, usage); err != nil {
					t.Fatal(err)
				}
				name := tc.symbol
				if export := frames.ExportLabels[name]; export != "" {
					name = export
				}
				got := usage[name]
				wantOK := size+16 <= 16*1024
				if !got.exact || (got.err == nil) != wantOK {
					t.Errorf("%s at %d reported bytes: exact=%t, error=%v, want accepted=%t", name, size, got.exact, got.err, wantOK)
				}
			}
		})
	}
}

// Rules 11.8 and 35.10. The limits come from the generated frames: 4 KiB for
// each helper, but 16 KiB for a column helper of a library.
func TestHelperFrameLimits(t *testing.T) {
	const source = `struct Row {
    n: i64
}

%s fn read_row(i: i64) -> i64 {
    var rows: soa [2]Row = filled(Row{n: 1})
    return rows[i].n
}

%s fn decode(data: ref []u8) -> i64 {
    var at: i64 = 0
    let row: Option[Row] = read_bytes(data, mut at)
    return at
}
%s`
	for _, library := range []bool{false, true} {
		name, text := "program", fmt.Sprintf(source, "", "", "\nfn main() {}\n")
		if library {
			name, text = "library", fmt.Sprintf(source, `export "rows_get"`, `export "rows_decode"`, "\nexport \"rows_start\"\n")
		}
		t.Run(name, func(t *testing.T) {
			opts := options{source: "rows.chi", library: library}
			program, diagnostic, err := loadProgram(opts.source, []byte(text), nil)
			if diagnostic != nil || err != nil {
				t.Fatalf("load: %v, %v", diagnostic, err)
			}
			frames, diagnostic, err := translateSource(opts, program, nil, func() (io.Writer, error) { return io.Discard, nil })
			if diagnostic != nil || err != nil {
				t.Fatalf("translate: %v, %v", diagnostic, err)
			}
			report := filepath.Join(t.TempDir(), "rows.su")
			var columns, bytes int
			for symbol, frame := range frames.Symbols {
				limit := 4 << 10
				switch frame.Kind {
				case cgen.FrameColumn:
					columns++
					if library {
						limit = 16 << 10
					}
				case cgen.FrameBytes:
					bytes++
				default:
					continue
				}
				for _, over := range []int{0, 1} {
					testFile(t, report, fmt.Sprintf("rows.c:1:1:%s\t%d\tstatic\n", symbol, limit-16+over), 0600)
					usage := make(map[string]stackUsage)
					if err := checkStackReport(report, "rows.c", frames, usage); err != nil {
						t.Fatal(err)
					}
					if got := usage[symbol]; !got.exact || (got.err == nil) != (over == 0) {
						t.Errorf("%s, %d bytes over: exact=%t, error=%v", symbol, over, got.exact, got.err)
					}
				}
			}
			if columns == 0 || bytes == 0 {
				t.Fatalf("%d column and %d byte helpers", columns, bytes)
			}
		})
	}
}

// Rules 11.8, 19.2, 34.9 and 35.10 limit the reports of these functions. So
// that no limit is skipped, the check also fails if a function of a real
// translation has no report, or an unbounded one. A copy or a piece is enough,
// but not for a user function (11.8 item 1), nor for the function of an attempt,
// whose reports count toward its user function. The runtime and the functions
// that fill constants need no report.
func TestRequiredStackReports(t *testing.T) {
	const source = `extern "host_next" fn next(i: i64) -> i64

struct Row {
    n: i64
}

%s fn read_row(i: i64) -> i64 {
    var rows: soa [2]Row = filled(Row{n: next(i)})
    return rows[i].n
}

%s fn decode(data: ref []u8) -> i64 {
    var at: i64 = 0
    let row: Option[Row] = read_bytes(data, mut at)
    return at
}

fn try_row(a: mut Arena) {
    let r = attempt(mut a, read_row(0))
}
%s`
	for _, library := range []bool{false, true} {
		name, text := "program", fmt.Sprintf(source, "", "", "\nfn main() {}\n")
		kinds := map[cgen.FrameKind]int{cgen.FrameUser: 0, cgen.FrameExternal: 0, cgen.FrameColumn: 0, cgen.FrameBytes: 0, cgen.FrameAttempt: 0}
		if library {
			name, text = "library", fmt.Sprintf(source, `export "rows_get"`, `export "rows_decode"`, "\nexport \"rows_start\"\n")
			kinds[cgen.FrameExport] = 0
		}
		t.Run(name, func(t *testing.T) {
			opts := options{source: "rows.chi", library: library}
			program, diagnostic, err := loadProgram(opts.source, []byte(text), nil)
			if diagnostic != nil || err != nil {
				t.Fatalf("load: %v, %v", diagnostic, err)
			}
			frames, diagnostic, err := translateSource(opts, program, nil, func() (io.Writer, error) { return io.Discard, nil })
			if diagnostic != nil || err != nil {
				t.Fatalf("translate: %v, %v", diagnostic, err)
			}
			report := filepath.Join(t.TempDir(), "rows.su")
			// check gives every function a small report, but symbol only line.
			check := func(symbol, line string) []stackFrameFailure {
				var lines strings.Builder
				lines.WriteString(line)
				for other := range frames.Symbols {
					if other != symbol {
						fmt.Fprintf(&lines, "rows.c:1:1:%s\t0\tstatic\n", other)
					}
				}
				testFile(t, report, lines.String(), 0600)
				failures, err := checkStackReports(frames, "rows.c", report)
				if err != nil {
					t.Fatal(err)
				}
				return failures
			}
			if failures := check("", ""); len(failures) != 0 {
				t.Fatalf("every report is small, but got %v", failures)
			}
			for symbol, frame := range frames.Symbols {
				if frame.Kind == cgen.FrameRuntime || frame.Kind == cgen.FrameFiller {
					continue
				}
				if _, ok := kinds[frame.Kind]; !ok {
					t.Fatalf("%s: unexpected kind %d", symbol, frame.Kind)
				}
				kinds[frame.Kind]++
				owner := symbol
				if frame.Kind == cgen.FrameAttempt {
					owner = frame.Owner
				}
				exact := frame.Kind == cgen.FrameUser || frame.Kind == cgen.FrameAttempt
				for _, tc := range []struct {
					what, line string
					fails      bool
				}{
					{"no report", "", true},
					{"an unbounded report", "rows.c:1:1:" + symbol + "\t0\tdynamic\n", true},
					{"only a piece", "rows.c:1:1:" + symbol + ".cold\t0\tstatic\n", exact},
				} {
					failures := check(symbol, tc.line)
					named := len(failures) != 0
					for _, f := range failures {
						named = named && f.name == owner
					}
					if named != tc.fails || !tc.fails && len(failures) != 0 {
						t.Errorf("%s with %s: %v, want failure=%t for %s", symbol, tc.what, failures, tc.fails, owner)
					}
				}
			}
			for kind, n := range kinds {
				if n == 0 {
					t.Errorf("no function of kind %d", kind)
				}
			}
		})
	}
}

func TestLibraryOptions(t *testing.T) {
	for _, args := range [][]string{
		{"run", "--library"}, {"check", "--library"}, {"fmt", "--library"},
		{"build", "--library", "--library"}, {"build", "--library", "--sanitize"},
		{"build", "--library", "--c-header"},
		{"build", "--library", "--record", "trace"}, {"build", "--library", "--replay", "trace"},
	} {
		if _, err := parseOptions(append(args, "a.chi")); err == nil {
			t.Errorf("12.2 accepted %v", args)
		}
	}
	dir := t.TempDir()
	source := testFile(t, filepath.Join(dir, "bad.chi"), "fn call() {\n    main()\n}\n", 0600)
	output := filepath.Join(dir, "output.o")
	generated := filepath.Join(dir, "output.c")
	var diagnostics bytes.Buffer
	if code := run([]string{"build", "--library", "-o", output, "--emit-c", generated, source}, &diagnostics); code != 1 ||
		!strings.HasPrefix(diagnostics.String(), "error[E3013] "+source+":1:1:") ||
		!strings.Contains(diagnostics.String(), "Write `export \"c_name\" fn`") ||
		!strings.Contains(diagnostics.String(), "error[E3001]") {
		t.Fatalf("35.4 missing exports: %d, %s", code, &diagnostics)
	}
	checkAbsent(t, output)
	checkAbsent(t, generated)
	good := testFile(t, filepath.Join(dir, "good.chi"), exports, 0600)
	link := testFile(t, filepath.Join(dir, "external.c"), "void external(void) {}\n", 0600)
	diagnostics.Reset()
	if code := run([]string{"build", "--link", link, "--library", good}, &diagnostics); code != 2 ||
		diagnostics.String() != "usage error: --library conflicts with --link and --sanitize\n" {
		t.Fatalf("35.4 --link: %d, %s", code, &diagnostics)
	}
	diagnostics.Reset()
	if code := run([]string{"build", "--library", "-o", output, "--emit-c", output, good}, &diagnostics); code != 2 {
		t.Fatalf("12.2 output conflict: %d, %s", code, &diagnostics)
	}
	checkAbsent(t, output)
	diagnostics.Reset()
	if code := run([]string{"build", "--library", "--no-cache", "-o", output, good}, &diagnostics); code != 0 {
		t.Fatalf("35.4 -o: %d, %s", code, &diagnostics)
	}
	if info, err := os.Stat(output); err != nil || info.Size() == 0 || info.Mode()&0111 != 0 {
		t.Fatalf("object output: %v, %v", info, err)
	}
}

func TestLibraryStackRetryAndStoredObject(t *testing.T) {
	const source = `export "retry_start"

fn leaf(n: i64) -> i64 {
    return n + 1
}

export "retry_body" fn body(n: i64) -> i64 {
    let input = n
    return leaf(input)
}
`
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	cache := setupResults(t)
	t.Setenv("REAL_CC", clang)
	testFile(t, "p.chi", source, 0600)
	testFile(t, os.Getenv("CC"), `#!/bin/sh
set -eu
if [ "$1" = --version ]; then exec "$REAL_CC" "$@"; fi
compile=no
pic=no
for arg do
    case "$arg" in
        -c) compile=yes ;;
        -fPIC) pic=yes ;;
        -lm|-Wl,-stack_size*) exit 1 ;;
        *.c) file=$arg ;;
        *.o) image=$arg ;;
    esac
done
test "$compile/$pic" = yes/yes
"$REAL_CC" "$@"
case "$TMPDIR" in
    */retry/retry)
        grep -q '^CHD_STACK_UNOPTIMIZED .*noinline.* chdu_body(' "$file"
        printf 4 >> calls
        exit 0
        ;;
    */retry)
        grep -q '^static .*noinline.* chdu_leaf(' "$file"
        printf 3 >> calls
        ;;
    */inline)
        grep -q '^static .*always_inline.* chdu_leaf(' "$file"
        grep -q '^static .*noinline.* chdu_body(' "$file"
        printf 1 >> calls
        ;;
    *)
        cp "$file" first.c
        printf 2 >> calls
        ;;
esac
printf 'p.chi:1:chdu_body.cold\t65536\tstatic\n' >> "${image%.o}.su"
`, 0700)
	buildResult(t, "first.o", "--library")
	buildResult(t, "second.o", "--library")
	requireFileContents(t, "calls", "1234")
	resultEntries(t, cache, 1)
	original, err := os.ReadFile("first.c")
	if err != nil {
		t.Fatal(err)
	}
	requireFileContents(t, "first.o.c", string(original))
	requireFileContents(t, "second.o.c", string(original))
	object, err := os.ReadFile("first.o")
	if err != nil || len(object) == 0 {
		t.Fatalf("first object: %v, %d bytes", err, len(object))
	}
	requireFileContents(t, "second.o", string(object))
}

// 35.7 and 35.8. Empty ranges contain no bytes, and a failed stop
// diagnostic leaves the status and the result slot alone.
func TestLibraryEmptyOverlapAndClosedStderr(t *testing.T) {
	const source = `export "lib_start"

export "empty_first" fn empty_first(empty: ref []i64, values: mut []i64) {
    values[0] += empty.len + 1
}

export "empty_last" fn empty_last(values: mut []i64, empty: ref []i64) {
    values[0] += empty.len + 1
}

export "fail" fn fail() -> i64 {
    assert(false)
    return 0
}
`
	const host = `#include "lib.h"
#include <assert.h>
#include <stdlib.h>
#include <unistd.h>

int main(void) {
    void *work = malloc(64);
    assert(work && lib_start(work, 64, 1048576) == 0);
    int64_t values[3] = {0};
    assert(empty_first(values + 1, 0, values, 3) == 0 && values[0] == 1);
    assert(empty_last(values, 3, values + 1, 0) == 0 && values[0] == 2);

    int saved = dup(STDERR_FILENO);
    assert(saved >= 0 && close(STDERR_FILENO) == 0);
    int64_t result = -1;
    int status = fail(&result);
    assert(dup2(saved, STDERR_FILENO) == STDERR_FILENO && close(saved) == 0);
    assert(status == 301 && result == -1);
    free(work);
    return 0;
}
`
	bin := testCLI(t)
	t.Chdir(t.TempDir())
	command := func(tool string, args ...string) string {
		t.Helper()
		out, err := testCommand(t, tool, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", tool, args, err, out)
		}
		return string(out)
	}
	testFile(t, "lib.chi", source, 0600)
	testFile(t, "lib.h", command(bin, "check", "--c-header", "lib.chi"), 0600)
	command(bin, "build", "--library", "--no-cache", "lib.chi")
	testFile(t, "host.c", host, 0600)
	command("clang", "-std=c11", "host.c", "lib.o", "-lm", "-o", "host")
	if got := command("./host"); got != "" {
		t.Fatalf("host output %q, want empty", got)
	}
}
