package tests

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/interp"
)

type rpInterpRun struct {
	exitCode    int
	stdout      string
	caughtStops []rpStopLoc
	uncaught    *rpStopLoc
}

func runParallelInInterp(t *testing.T, src string) rpInterpRun {
	t.Helper()
	toks, err := interp.Lex([]byte(src))
	if err != nil {
		t.Fatalf("interp lex: %v", err)
	}
	prog, err := interp.Parse(toks)
	if err != nil {
		t.Fatalf("interp parse: %v", err)
	}
	cp, err := interp.Check(prog)
	if err != nil {
		t.Fatalf("interp check: %v", err)
	}
	var out bytes.Buffer
	var caught []rpStopLoc
	stop := interp.Run(cp, interp.RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			out.Write(b)
			return nil
		},
		OnStop: func(se *interp.StopError) {
			caught = append(caught, rpStopLoc{
				Code: se.Code,
				Line: se.Pos.Line,
				Col:  se.Pos.Col,
			})
		},
	})
	res := rpInterpRun{
		stdout:      out.String(),
		caughtStops: caught,
	}
	if stop != nil {
		if stop.IsInternal {
			t.Fatalf("interp internal error: %s", stop.Msg)
		}
		res.exitCode = 101
		res.uncaught = &rpStopLoc{
			Code: stop.Code,
			Line: stop.Pos.Line,
			Col:  stop.Pos.Col,
		}
	}
	return res
}

func sameStopLocs(a, b []rpStopLoc) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameStopLocPtr(a, b *rpStopLoc) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func selectRandomParallelCases(cfg randomConfig) []randomParallelCase {
	if cfg.hasOnly {
		c, _ := genRandomParallelCase(cfg.seed, cfg.only)
		return []randomParallelCase{c}
	}
	count := cfg.count
	if testing.Short() && os.Getenv("CHIDOLI_RANDOM_COUNT") == "" {
		count = min(count, 8)
	}
	return randomParallelPrograms(cfg.seed, count)
}

// TestRandomParallelInterp runs generated parallel programs in the reference
// interpreter in both orders (CHIDOLI_PARTS unset and "reverse") and checks
// that both orders agree on output and stop locations and match the Go model.
func TestRandomParallelInterp(t *testing.T) {
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}
	selected := selectRandomParallelCases(cfg)

	// Phase 1: normal order (CHIDOLI_PARTS unset).
	t.Setenv("CHIDOLI_PARTS", "")
	normalRuns := make([]rpInterpRun, len(selected))
	for i, c := range selected {
		normalRuns[i] = runParallelInInterp(t, c.Source)
	}

	// Phase 2: reverse order (CHIDOLI_PARTS=reverse).
	t.Setenv("CHIDOLI_PARTS", "reverse")
	for i, c := range selected {
		rev := runParallelInInterp(t, c.Source)
		norm := normalRuns[i]

		// 1) Normal and reverse orders must produce identical output and stops.
		if norm.exitCode != rev.exitCode ||
			norm.stdout != rev.stdout ||
			!sameStopLocs(norm.caughtStops, rev.caughtStops) ||
			!sameStopLocPtr(norm.uncaught, rev.uncaught) {
			t.Fatalf("order mismatch (seed=%d index=%d):\nnormal: exit=%d caught=%v uncaught=%v\nreverse: exit=%d caught=%v uncaught=%v\nstdout diff:\n%s\nprogram:\n%s",
				c.Seed, c.Index,
				norm.exitCode, norm.caughtStops, norm.uncaught,
				rev.exitCode, rev.caughtStops, rev.uncaught,
				diffOutput(norm.stdout, rev.stdout), c.Source)
		}

		// 2) Interpreter result must match the Go specification model (including stop code, line, column).
		if norm.exitCode != c.Want.ExitCode ||
			norm.stdout != c.Want.Stdout ||
			!sameStopLocs(norm.caughtStops, c.Want.CaughtStops) ||
			!sameStopLocPtr(norm.uncaught, c.Want.Uncaught) {
			t.Fatalf("model mismatch (seed=%d index=%d):\nwant: exit=%d caught=%v uncaught=%v\ngot:  exit=%d caught=%v uncaught=%v\nstdout diff:\n%s\nprogram:\n%s",
				c.Seed, c.Index,
				c.Want.ExitCode, c.Want.CaughtStops, c.Want.Uncaught,
				norm.exitCode, norm.caughtStops, norm.uncaught,
				diffOutput(c.Want.Stdout, norm.stdout), c.Source)
		}
	}
}

// TestRandomParallelOverlap checks 39.12 per statement:
//   - for every non-stopping statement with a mut piece and >= 2 parts, extending
//     each non-final part by one element in that statement alone must change stdout;
//   - for every non-stopping statement with >= 1 part, running part 0 twice in
//     that statement alone must change stdout.
func TestRandomParallelOverlap(t *testing.T) {
	t.Parallel()
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}
	selected := selectRandomParallelCases(cfg)
	overlapChecked := 0
	repeatChecked := 0
	for _, c := range selected {
		for _, st := range c.Stmts {
			if st.HasMutPiece && st.NumParts >= 2 {
				overlapChecked++
				ov := randomParallelOverlapStmtModel(c.Seed, c.Index, st.ID)
				if ov.Stdout == c.Want.Stdout {
					t.Fatalf("seed=%d index=%d stmt=%d (%s): overlapping-by-one partition produced identical output\nunits=%s\nstdout:\n%s",
						c.Seed, c.Index, st.ID, st.Name, c.UnitOrder, c.Want.Stdout)
				}
			}
			if st.NumParts >= 1 {
				repeatChecked++
				rep := randomParallelRepeatStmtModel(c.Seed, c.Index, st.ID)
				if rep.Stdout == c.Want.Stdout {
					t.Fatalf("seed=%d index=%d stmt=%d (%s): running part 0 twice produced identical output\nunits=%s\nstdout:\n%s",
						c.Seed, c.Index, st.ID, st.Name, c.UnitOrder, c.Want.Stdout)
				}
			}
		}
	}
	if !cfg.hasOnly && len(selected) >= defaultRandomCount && (overlapChecked == 0 || repeatChecked == 0) {
		t.Fatalf("seed=%d: expected checked statements (overlap=%d, repeat=%d)", cfg.seed, overlapChecked, repeatChecked)
	}
}

// TestRandomParallelCovers checks determinism, index overflow safety,
// structural variation, and verifies that every combination of the list,
// element type, range shape, and stop kind occurs across one default run.
func TestRandomParallelCovers(t *testing.T) {
	t.Parallel()
	const sampleN = defaultRandomCount
	var tot [rpCovCount]int
	unitCounts := make(map[int]int)
	unitOrders := make(map[string]int)

	for i := range sampleN {
		c, cov := genRandomParallelCase(defaultRandomSeed, i)
		if c.UnitCount < 3 || c.UnitCount > 8 {
			t.Fatalf("seed=%d index=%d: UnitCount=%d, want 3..8", defaultRandomSeed, i, c.UnitCount)
		}
		unitCounts[c.UnitCount]++
		unitOrders[c.UnitOrder]++
		if i < 4 {
			c2, _ := genRandomParallelCase(defaultRandomSeed, i)
			if c.Source != c2.Source || c.Want.Stdout != c2.Want.Stdout ||
				c.Want.ExitCode != c2.Want.ExitCode ||
				!sameStopLocs(c.Want.CaughtStops, c2.Want.CaughtStops) ||
				!sameStopLocPtr(c.Want.Uncaught, c2.Want.Uncaught) {
				t.Fatalf("non-deterministic parallel program for seed=%d index=%d", defaultRandomSeed, i)
			}
		}
		for k := rpCovKind(0); k < rpCovCount; k++ {
			tot[k] += cov[k]
		}
	}
	if len(unitCounts) < 3 {
		t.Errorf("expected varied unit counts in 3..8, got %v", unitCounts)
	}
	if len(unitOrders) < sampleN/2 {
		t.Errorf("expected varied unit orders across %d programs, got %d distinct orders", sampleN, len(unitOrders))
	}

	c0, _ := genRandomParallelCase(1, 0)
	c1, _ := genRandomParallelCase(1, 1)
	c2, _ := genRandomParallelCase(2, 0)
	if c0.Source == c1.Source || c0.Source == c2.Source {
		t.Fatal("expected distinct parallel programs for different indices/seeds")
	}

	// Verify large index does not overflow or allocate preceding indices.
	cMax, _ := genRandomParallelCase(defaultRandomSeed, math.MaxInt)
	if cMax.Index != math.MaxInt || cMax.UnitCount < 3 || cMax.UnitCount > 8 {
		t.Fatalf("unexpected case for math.MaxInt index: index=%d units=%d", cMax.Index, cMax.UnitCount)
	}

	var summary []string
	for k := rpCovKind(0); k < rpCovCount; k++ {
		summary = append(summary, fmt.Sprintf("%s=%d", rpCovNames[k], tot[k]))
		if tot[k] == 0 {
			t.Errorf("parallel generator never covered %s in %d programs", rpCovNames[k], sampleN)
		}
	}
	t.Logf("parallel coverage over %d programs (unitCounts=%v, distinctOrders=%d): %s",
		sampleN, unitCounts, len(unitOrders), strings.Join(summary, ", "))
}

// randomParallelFaultCase holds a program with one injected parallel fault and
// the diagnostic code, line, and column required by section 39.
type randomParallelFaultCase struct {
	Name         string
	Seed         uint64
	Index        int
	WantCode     string
	WantLine     int
	WantCol      int
	InterpChecks string // "parse", "check", "run_borrow", or "none"
	Source       string
}

// randomParallelFaultPrograms injects one fault into a valid generated program
// from seed. Each fault exercises a static rule of section 39 with its
// expected diagnostic code, line, and column.
func randomParallelFaultPrograms(seed uint64) []randomParallelFaultCase {
	base, _ := genRandomParallelCaseOpts(seed, 2, rpGenOpts{allDataUnits: true})
	src := base.Source

	replaceOnce := func(old, repl string) string {
		if !strings.Contains(src, old) {
			panic(fmt.Sprintf("fault anchor not found: %q", old))
		}
		return strings.Replace(src, old, repl, 1)
	}

	addHelper := func(helper, old, repl string) string {
		s := replaceOnce(old, repl)
		const mainAnchor = "fn main() {"
		if !strings.Contains(s, mainAnchor) {
			panic("main anchor not found")
		}
		return strings.Replace(s, mainAnchor, helper+"\n\n"+mainAnchor, 1)
	}

	mkCase := func(name, wantCode, interpChecks, mutated, lineSubstr, afterSubstr, token string) randomParallelFaultCase {
		var line, col int
		if afterSubstr != "" {
			line, col = findSourcePosAfter(mutated, lineSubstr, afterSubstr, token)
		} else {
			line, col = findSourcePos(mutated, lineSubstr, token)
		}
		return randomParallelFaultCase{
			Name:         name,
			Seed:         seed,
			Index:        2,
			WantCode:     wantCode,
			WantLine:     line,
			WantCol:      col,
			InterpChecks: interpChecks,
			Source:       mutated,
		}
	}

	const chainCall = "par_i64_via_generic(mut s1_list[part], s1_dst[part], "
	const loopCall = "par_i64_add_from(mut s1_box.xs[part], s1_list[part], step + 1)"
	const elemCall = "par_i64_elem_add(mut s2_outer.inner.arr[part.index], "
	const arrCopyCall = "generic_swap(mut s2_arr1[part], mut s2_arr2[part])"
	const mapCall = "par_map_kv(mut s4_map.values[part], s4_map.keys[part],"
	const soaCall = "par_soa_cols(mut s4_dots.x[part], mut s4_dots.y[part], mut s4_dots.tag[part], s4_rtag[part], part.start)"

	return []randomParallelFaultCase{
		mkCase(
			"mut_piece_also_ref", "E5009", "run_borrow",
			replaceOnce(chainCall, "par_i64_via_generic(mut s1_list[part], s1_list[part], "),
			"par_i64_via_generic(mut s1_list[part], s1_list[part], ", "", "mut",
		),
		mkCase(
			"mut_piece_and_len", "E5009", "run_borrow",
			replaceOnce(loopCall, "par_i64_add_from(mut s1_box.xs[part], s1_list[part], s1_box.xs.len)"),
			"par_i64_add_from(mut s1_box.xs[part], s1_list[part], s1_box.xs.len)", "", "mut",
		),
		mkCase(
			"mut_whole_place", "E5020", "check",
			replaceOnce(elemCall, "par_i64_elem_add(mut s2_outer.bias, "),
			"par_i64_elem_add(mut s2_outer.bias, ", "", "mut",
		),
		mkCase(
			"mut_elem_part_index_base", "E5020", "check",
			replaceOnce(arrCopyCall, "par_i64_elem_add(mut s2_grid[part.index][part.index], s2_outer.inner.arr[part.index], 1)"),
			"par_i64_elem_add(mut s2_grid[part.index][part.index], ", "", "mut",
		),
		mkCase(
			"mut_piece_part_index_base", "E4042", "check",
			replaceOnce(arrCopyCall, "generic_copy(mut s2_grid[part.index][part], s2_outer.inner.arr[part])"),
			"generic_copy(mut s2_grid[part.index][part], ", "s2_grid[", "part",
		),
		mkCase(
			"callee_prints", "E5021", "none",
			addHelper(
				"fn fault_print(xs: mut []i64) {\n    print(xs.len)\n}",
				loopCall,
				"fault_print(mut s1_box.xs[part])",
			),
			"fault_print(mut s1_box.xs[part])", "", "fault_print",
		),
		mkCase(
			"callee_allocates", "E5021", "none",
			addHelper(
				"fn fault_alloc(xs: mut []i64) {\n    arena tmp(256) {\n        var ys: []i64 = alloc_zeroed(mut tmp, 2)\n        xs[0] = ys[0]\n    }\n}",
				loopCall,
				"fault_alloc(mut s1_box.xs[part])",
			),
			"fault_alloc(mut s1_box.xs[part])", "", "fault_alloc",
		),
		mkCase(
			"nested_parallel", "E5021", "none",
			addHelper(
				"fn fault_nested(xs: mut []i64, src: ref []i64) {\n    parallel inner in parts(xs.len, 1) {\n        generic_copy(mut xs[inner], src[inner])\n    }\n}",
				loopCall,
				"fault_nested(mut s1_box.xs[part], s1_list[part])",
			),
			"fault_nested(mut s1_box.xs[part], s1_list[part])", "", "fault_nested",
		),
		mkCase(
			"part_name_alone", "E4042", "check",
			replaceOnce(loopCall, "par_i64_add_from(mut s1_box.xs[part], s1_list[part], part)"),
			"par_i64_add_from(mut s1_box.xs[part], s1_list[part], part)", ", part)", "part",
		),
		mkCase(
			"piece_of_whole_soa", "E4042", "check",
			addHelper(
				"fn fault_soa(xs: ref []Dot) {\n    let n = xs.len\n}",
				soaCall,
				"fault_soa(s4_dots[part])",
			),
			"fault_soa(s4_dots[part])", "s4_dots[", "part",
		),
		mkCase(
			"mut_map_keys", "E5003", "check",
			replaceOnce(mapCall, "par_map_kv(mut s4_map.keys[part], s4_map.values[part],"),
			"par_map_kv(mut s4_map.keys[part], s4_map.values[part],", "mut ", "s4_map",
		),
		mkCase(
			"call_in_arg", "E2013", "parse",
			replaceOnce(loopCall, "par_i64_add_from(mut s1_box.xs[part], s1_list[part], i64(part.start))"),
			"par_i64_add_from(mut s1_box.xs[part], s1_list[part], i64(part.start))", "s1_list[part], ", "i64",
		),
		mkCase(
			"builtin_callee", "E4041", "check",
			replaceOnce(loopCall, "print(part.start)"),
			"print(part.start)", "", "print",
		),
		mkCase(
			"result_callee", "E4017", "check",
			replaceOnce(loopCall, "step_calc(1, part.index, part.start, part.len)"),
			"step_calc(1, part.index, part.start, part.len)", "", "step_calc",
		),
	}
}

func matchesInterpErr(err error, code string, line, col int) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	wantLoc := fmt.Sprintf("at %d:%d", line, col)
	_, after, ok := strings.Cut(msg, wantLoc)
	return strings.Contains(msg, code) && ok && (after == "" || after[0] < '0' || after[0] > '9')
}

// TestRandomParallelFaults injects one fault at a time into a valid generated
// program and checks every fault that the reference interpreter enforces
// (including exact code, line, and column). For faults with InterpChecks
// "none", either no error or the exact intended diagnostic passes.
func TestRandomParallelFaults(t *testing.T) {
	t.Parallel()
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}
	// An internal error of the interpreter has no place (run_borrow below). The
	// program without a fault runs without one, so it is the injected call.
	base, _ := genRandomParallelCaseOpts(cfg.seed, 2, rpGenOpts{allDataUnits: true})
	toks, err := interp.Lex([]byte(base.Source))
	if err != nil {
		t.Fatal(err)
	}
	prog, err := interp.Parse(toks)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := interp.Check(prog)
	if err != nil {
		t.Fatal(err)
	}
	quiet := interp.RunOptions{VirtualClock: true, WriteLine: func([]byte) error { return nil }}
	if stop := interp.Run(cp, quiet); stop != nil && stop.IsInternal {
		t.Fatalf("seed=%d: the program without a fault: %+v\n%s", cfg.seed, stop, base.Source)
	}
	faults := randomParallelFaultPrograms(cfg.seed)
	for _, fc := range faults {
		fc := fc
		t.Run(fc.Name, func(t *testing.T) {
			t.Parallel()
			if fc.WantLine <= 0 || fc.WantCol <= 0 {
				t.Fatalf("seed=%d fault=%s: invalid WantLine=%d WantCol=%d", fc.Seed, fc.Name, fc.WantLine, fc.WantCol)
			}
			toks, err := interp.Lex([]byte(fc.Source))
			if err != nil {
				t.Fatalf("seed=%d fault=%s: unexpected lex error: %v\n%s", fc.Seed, fc.Name, err, fc.Source)
			}
			prog, err := interp.Parse(toks)
			if fc.InterpChecks == "parse" {
				if !matchesInterpErr(err, fc.WantCode, fc.WantLine, fc.WantCol) {
					t.Fatalf("seed=%d fault=%s: parse got %v, want %s at %d:%d\n%s",
						fc.Seed, fc.Name, err, fc.WantCode, fc.WantLine, fc.WantCol, fc.Source)
				}
				return
			}
			if err != nil {
				t.Fatalf("seed=%d fault=%s: unexpected parse error: %v\n%s", fc.Seed, fc.Name, err, fc.Source)
			}
			cp, err := interp.Check(prog)
			if fc.InterpChecks == "check" {
				if !matchesInterpErr(err, fc.WantCode, fc.WantLine, fc.WantCol) {
					t.Fatalf("seed=%d fault=%s: check got %v, want %s at %d:%d\n%s",
						fc.Seed, fc.Name, err, fc.WantCode, fc.WantLine, fc.WantCol, fc.Source)
				}
				return
			}
			if fc.InterpChecks == "none" {
				if err != nil && !matchesInterpErr(err, fc.WantCode, fc.WantLine, fc.WantCol) {
					t.Fatalf("seed=%d fault=%s: check got %v, want nil or %s at %d:%d\n%s",
						fc.Seed, fc.Name, err, fc.WantCode, fc.WantLine, fc.WantCol, fc.Source)
				}
				return
			}
			if fc.InterpChecks == "run_borrow" {
				if err != nil {
					if !matchesInterpErr(err, fc.WantCode, fc.WantLine, fc.WantCol) {
						t.Fatalf("seed=%d fault=%s: check got %v, want %s at %d:%d\n%s",
							fc.Seed, fc.Name, err, fc.WantCode, fc.WantLine, fc.WantCol, fc.Source)
					}
					return
				}
				stop := interp.Run(cp, interp.RunOptions{VirtualClock: true})
				if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "borrow") {
					t.Fatalf("seed=%d fault=%s: run got stop %+v, want runtime borrow conflict\n%s", fc.Seed, fc.Name, stop, fc.Source)
				}
			}
		})
	}
}
