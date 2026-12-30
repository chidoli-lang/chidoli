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
func TestCompoundAssignmentFrameGrowth(t *testing.T) {
	const extra = 64
	var source strings.Builder
	type measurement struct {
		label   string
		symbols [2]string
		limits  [2]int64
	}
	var measurements []measurement
	addRow := func(label, params, stmt string) {
		row := measurement{label: label}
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
				addRow(fmt.Sprintf("%s %s= %s", typ, op, rhs), "v: mut "+typ+", w: "+rhs, "v "+op+"= w")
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
	source.WriteString("struct Row {\n    tag: u8\n    lanes: i32x8\n}\n\n")
	for _, place := range []struct{ name, typ, target string }{
		{"array", "[8]i32x8", "v[i]"},
		{"slice", "[]i32x8", "v[i]"},
		{"column", "soa []Row", "v[i].lanes"},
		{"pool", "Pool[i32x8]", "v.rows[i]"},
		{"map", "Map[u8, i32x8]", "v.values[i]"},
	} {
		for _, op := range []struct{ text, rhs string }{{"+=", "i32x8"}, {"-=", "i32x8"}, {">>=", "u8"}} {
			addRow(place.name+" "+op.text+" "+op.rhs, "v: mut "+place.typ+", i: u8, w: "+op.rhs, place.target+" "+op.text+" w")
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
	seen := make(map[string]bool)
	for _, cc := range []string{compilerName(), "clang", "gcc"} {
		driver, err := exec.LookPath(cc)
		if err != nil || seen[driver] {
			continue
		}
		seen[driver] = true
		t.Run(cc, func(t *testing.T) {
			family, _, err := interrupts(nil).cCompilerFamily(driver, dir, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			flags := cCompilerFlags(false, family, runtime.GOARCH)
			object := filepath.Join(dir, "compound.o")
			if out, err := exec.Command(driver, append(flags, "-O0", "-c", path, "-o", object)...).CombinedOutput(); err != nil {
				t.Fatalf("compile: %v: %s", err, out)
			}
			usage := make(map[string]stackUsage)
			if err := checkStackReport(filepath.Join(dir, "compound.su"), path, frames, usage); err != nil {
				t.Fatal(err)
			}
			for _, row := range measurements {
				a, b := usage[row.symbols[0]], usage[row.symbols[1]]
				if !a.exact || !b.exact || a.err != nil || b.err != nil {
					t.Errorf("%s: invalid frame reports: %+v and %+v", row.label, a, b)
					continue
				}
				growth, budget := b.total-a.total, row.limits[1]-row.limits[0]
				t.Logf("%s: frame %d → %d, limit %d → %d (%g / %g bytes per statement)",
					row.label, a.total, b.total, row.limits[0], row.limits[1], float64(growth)/extra, float64(budget)/extra)
				if growth > budget || a.total > row.limits[0] || b.total > row.limits[1] {
					t.Errorf("%s: frame %d → %d, limit %d → %d", row.label, a.total, b.total, row.limits[0], row.limits[1])
				}
			}
		})
	}
}
