package main

import (
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/cgen"
)

// Rules 11.3, 11.8 and 28.6. Compare frames with the same fixed storage
// and enough repetitions to measure growth independently of frame alignment.
//
// The limit is 4 times the cost in every compilation of 11.8, also with
// --sanitize. No compilation has -O0 for the whole file: the last one keeps
// -O2 and marks the functions that failed before. With -O0 and the
// sanitizers, frames of Apple Clang 21 grew by up to 48 times this limit.
// With -O2 and the mark (optnone) they grew about as without the sanitizers,
// for each form here by less than the limit.
func TestCompoundAssignmentFrameGrowth(t *testing.T) {
	t.Parallel()
	const extra = 64
	var source strings.Builder
	type measurement struct {
		label   string
		symbols [2]string
		limits  [2]int64
		direct  string // The same assignment to a parameter, for an indexed place.
	}
	var measurements []measurement
	addRow := func(label, params, stmt, direct string) {
		row := measurement{label: label, direct: direct}
		for i, count := range []int{1, 1 + extra} {
			name := fmt.Sprintf("work%d_%d", len(measurements), count)
			fmt.Fprintf(&source, "fn %s(%s) {\n", name, params)
			source.WriteString(strings.Repeat("    "+stmt+"\n", count))
			source.WriteString("}\n\n")
			row.symbols[i] = "chdu_" + name
		}
		measurements = append(measurements, row)
	}
	add := func(typ, ops string) {
		for _, op := range strings.Fields(ops) {
			rightTypes := []string{typ}
			if op == "<<" || op == ">>" {
				rightTypes = []string{"u8", "u16", "u32", "u64"}
			}
			for _, rhs := range rightTypes {
				addRow(fmt.Sprintf("%s %s= %s", typ, op, rhs), "v: mut "+typ+", w: "+rhs, "v "+op+"= w", "")
			}
		}
	}
	for _, typ := range strings.Fields("i8 i16 i32 i64 u8 u16 u32 u64") {
		add(typ, "+ - * / % & | ^ << >>")
	}
	for _, typ := range strings.Fields("f32 f64") {
		add(typ, "+ - * /")
	}
	for _, w := range []int{4, 8} {
		for _, typ := range strings.Fields("i32 u32") {
			add(fmt.Sprint(typ, "x", w), "+ - & | ^ >>")
		}
		for _, typ := range strings.Fields("f32 f64") {
			add(fmt.Sprint(typ, "x", w), "+ - * /")
		}
		add(fmt.Sprint("boolx", w), "& |")
	}
	for _, typ := range []string{"i32x4", "i32x8"} {
		rowType := "RowI" + typ[1:]
		fmt.Fprintf(&source, "struct %s {\n    tag: u8\n    lanes: %s\n}\n\n", rowType, typ)
		for _, place := range []struct{ name, typ, target string }{
			{"array", "[8]" + typ, "v[i]"},
			{"slice", "[]" + typ, "v[i]"},
			{"column", "soa []" + rowType, "v[i].lanes"},
			{"pool", "Pool[" + typ + "]", "v.rows[i]"},
			{"map", "Map[u8, " + typ + "]", "v.values[i]"},
		} {
			for _, op := range []struct{ text, rhs string }{{"+=", typ}, {"-=", typ}, {">>=", "u8"}} {
				direct := typ + " " + op.text + " " + op.rhs
				addRow(place.name+" "+direct, "v: mut "+place.typ+", i: u8, w: "+op.rhs, place.target+" "+op.text+" w", direct)
			}
		}
	}
	code, frames := translateStackSource(t, source.String()+"fn main() {}\n")
	for i := range measurements {
		row := &measurements[i]
		for j, symbol := range row.symbols {
			frame := frames.Symbols[symbol]
			if frame.Kind != cgen.FrameUser {
				t.Fatalf("missing frame limit for %s", symbol)
			}
			row.limits[j] = frame.Limit
			// Read the actual total even if the frame exceeds its limit.
			frame.Limit = 1 << 32
			frames.Symbols[symbol] = frame
		}
	}
	dir := t.TempDir()
	path := testFile(t, filepath.Join(dir, "compound.c"), code, 0600)
	// The C of the last compilation of 11.8, as if every function had failed.
	marked := make(map[string]bool)
	for _, row := range measurements {
		marked[row.symbols[0]], marked[row.symbols[1]] = true, true
	}
	retry := filepath.Join(dir, "retry.c")
	if err := writeStackRetry(path, retry, frames, marked); err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool)
	for _, cc := range []string{compilerName(), "clang", "gcc"} {
		driver, err := exec.LookPath(cc)
		if err != nil || seen[driver] {
			continue
		}
		seen[driver] = true
		t.Run(cc, func(t *testing.T) {
			t.Parallel()
			family, _, err := interrupts(nil).cCompilerFamily(driver, dir, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			for _, build := range []struct {
				name, source string
				flags        []string
			}{
				{"plain", path, append(cCompilerFlags(false, family, runtime.GOARCH), "-O0")},
				{"sanitize", retry, generatedCFlags(cCompilerFlags(true, family, runtime.GOARCH), family)},
			} {
				t.Run(build.name, func(t *testing.T) {
					t.Parallel()
					stem := filepath.Join(t.TempDir(), strings.TrimSuffix(filepath.Base(build.source), ".c"))
					if out, err := exec.Command(driver, append(build.flags, "-c", build.source, "-o", stem+".o")...).CombinedOutput(); err != nil {
						t.Fatalf("compile: %v: %s", err, out)
					}
					usage := make(map[string]stackUsage)
					if err := checkStackReport(stem+".su", build.source, frames, usage); err != nil {
						t.Fatal(err)
					}
					growths := make(map[string]int64)
					for _, row := range measurements {
						a, b := usage[row.symbols[0]], usage[row.symbols[1]]
						if !a.exact || !b.exact || a.err != nil || b.err != nil {
							t.Errorf("%s: invalid frame reports: %+v and %+v", row.label, a, b)
							continue
						}
						growth, budget := b.total-a.total, row.limits[1]-row.limits[0]
						growths[row.label] = growth
						t.Logf("%s: frame %d → %d, limit %d → %d (%g / %g bytes per statement)",
							row.label, a.total, b.total, row.limits[0], row.limits[1], float64(growth)/extra, float64(budget)/extra)
						if growth > budget || a.total > row.limits[0] || b.total > row.limits[1] {
							t.Errorf("%s: frame %d → %d, limit %d → %d", row.label, a.total, b.total, row.limits[0], row.limits[1])
						}
						if row.direct == "" {
							continue
						}
						// A guard against regressions, not a rule: the limit
						// can leave room for one more copy of the value.
						// A C compiler may spill more and still conform.
						direct, ok := growths[row.direct]
						if !ok {
							t.Fatalf("%s: no measurement of %s", row.label, row.direct)
						}
						if growth > direct+8*extra {
							t.Errorf("%s: frame grows by %d bytes, %d more than %s (guard: %d)", row.label, growth, growth-direct, row.direct, 8*extra)
						}
					}
				})
			}
		})
	}
}
