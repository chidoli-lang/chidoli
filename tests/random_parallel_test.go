package tests

import (
	"bytes"
	"fmt"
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

type rpStopLoc struct {
	code string
	line int
	col  int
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
				code: se.Code,
				line: se.Pos.Line,
				col:  se.Pos.Col,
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
			code: stop.Code,
			line: stop.Pos.Line,
			col:  stop.Pos.Col,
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

func stopLocCodes(locs []rpStopLoc) []string {
	codes := make([]string, len(locs))
	for i, l := range locs {
		codes[i] = l.code
	}
	return codes
}

// TestRandomParallelInterp runs generated parallel programs in the reference
// interpreter in both orders (CHIDOLI_PARTS unset and "reverse") and checks
// that both orders agree on output and stops and match the Go model.
func TestRandomParallelInterp(t *testing.T) {
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}
	count := cfg.count
	if testing.Short() && !cfg.hasOnly && os.Getenv("CHIDOLI_RANDOM_COUNT") == "" {
		count = min(count, 8)
	}
	if cfg.hasOnly {
		count = max(count, cfg.only+1)
	}

	cases := randomParallelPrograms(cfg.seed, count)
	var selected []randomParallelCase
	for _, c := range cases {
		if cfg.hasOnly && c.Index != cfg.only {
			continue
		}
		selected = append(selected, c)
	}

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

		// 2) Interpreter result must match the Go specification model.
		gotCaught := stopLocCodes(norm.caughtStops)
		gotUncaught := ""
		if norm.uncaught != nil {
			gotUncaught = norm.uncaught.code
		}
		if norm.exitCode != c.Want.ExitCode ||
			norm.stdout != c.Want.Stdout ||
			fmt.Sprint(gotCaught) != fmt.Sprint(c.Want.CaughtStops) ||
			gotUncaught != c.Want.StopCode {
			t.Fatalf("model mismatch (seed=%d index=%d):\nwant: exit=%d caught=%v uncaught=%q\ngot:  exit=%d caught=%v uncaught=%q\nstdout diff:\n%s\nprogram:\n%s",
				c.Seed, c.Index,
				c.Want.ExitCode, c.Want.CaughtStops, c.Want.StopCode,
				norm.exitCode, gotCaught, gotUncaught,
				diffOutput(c.Want.Stdout, norm.stdout), c.Source)
		}
	}
}

// TestRandomParallelCovers checks determinism and verifies that every required
// parallel construct, place kind, element type, range shape, and stop kind
// occurs across one default run of the generator.
func TestRandomParallelCovers(t *testing.T) {
	t.Parallel()
	const sampleN = defaultRandomCount
	var tot [rpCovCount]int
	for i := range sampleN {
		c, cov := genRandomParallelCase(defaultRandomSeed, i)
		if i < 4 {
			c2, _ := genRandomParallelCase(defaultRandomSeed, i)
			if c.Source != c2.Source || c.Want.Stdout != c2.Want.Stdout ||
				c.Want.ExitCode != c2.Want.ExitCode || c.Want.StopCode != c2.Want.StopCode {
				t.Fatalf("non-deterministic parallel program for seed=%d index=%d", defaultRandomSeed, i)
			}
		}
		for k := rpCovKind(0); k < rpCovCount; k++ {
			tot[k] += cov[k]
		}
	}
	c0, _ := genRandomParallelCase(1, 0)
	c1, _ := genRandomParallelCase(1, 1)
	c2, _ := genRandomParallelCase(2, 0)
	if c0.Source == c1.Source || c0.Source == c2.Source {
		t.Fatal("expected distinct parallel programs for different indices/seeds")
	}

	var summary []string
	for k := rpCovKind(0); k < rpCovCount; k++ {
		summary = append(summary, fmt.Sprintf("%s=%d", rpCovNames[k], tot[k]))
		if tot[k] == 0 {
			t.Errorf("parallel generator never covered %s in %d programs", rpCovNames[k], sampleN)
		}
	}
	t.Logf("parallel coverage over %d programs: %s", sampleN, strings.Join(summary, ", "))
}

// randomParallelFaultCase holds a program with one injected parallel fault and
// the diagnostic code required by section 39.
type randomParallelFaultCase struct {
	Name         string
	Seed         uint64
	Index        int
	WantCode     string
	InterpChecks string // "parse", "check", "run_borrow", or "none"
	Source       string
}

// randomParallelFaultPrograms injects one fault into valid generated programs
// from seed. Each fault exercises a static rule of section 39.
func randomParallelFaultPrograms(seed uint64) []randomParallelFaultCase {
	// Base valid program with n > 0 (index 2 has shape=2, divides, >= 2 parts).
	base, _ := genRandomParallelCase(seed, 2)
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

	const chainCall = "par_i64_via_generic(mut s1_list[part], s1_dst[part], "
	const elemCall = "par_i64_elem_add(mut s2_outer.inner.arr[part.index], "
	const swapElemCall = "generic_swap_elem(mut s2_elems[part.index], s2_outer.inner.arr[part.index])"
	const mapCall = "par_map_kv(mut s4_map.values[part], s4_map.keys[part],"
	const soaCall = "par_soa_cols(mut s4_dots.x[part], mut s4_dots.y[part], mut s4_dots.tag[part], s4_rtag[part], part.start)"

	return []randomParallelFaultCase{
		{
			Name:         "mut_piece_also_ref",
			Seed:         seed,
			Index:        2,
			WantCode:     "E5009",
			InterpChecks: "run_borrow",
			Source:       replaceOnce(chainCall, "par_i64_via_generic(mut s1_list[part], s1_list[part], "),
		},
		{
			Name:         "mut_piece_and_len",
			Seed:         seed,
			Index:        2,
			WantCode:     "E5009",
			InterpChecks: "none",
			Source:       replaceOnce("par_i64_via_generic(mut s1_box.xs[part], s1_list[part], step + 1)", "par_i64_via_generic(mut s1_box.xs[part], s1_list[part], s1_box.xs.len)"),
		},
		{
			Name:         "mut_whole_place",
			Seed:         seed,
			Index:        2,
			WantCode:     "E5020",
			InterpChecks: "check",
			Source:       replaceOnce(elemCall, "par_i64_elem_add(mut s2_outer.bias, "),
		},
		{
			Name:         "mut_elem_part_index_base",
			Seed:         seed,
			Index:        2,
			WantCode:     "E5020",
			InterpChecks: "check",
			Source:       replaceOnce(swapElemCall, "generic_swap_elem(mut s2_grid[part.index][part.index], s2_outer.inner.arr[part.index])"),
		},
		{
			Name:         "mut_piece_part_index_base",
			Seed:         seed,
			Index:        2,
			WantCode:     "E4042",
			InterpChecks: "check",
			Source:       replaceOnce(swapElemCall, "generic_copy(mut s2_grid[part.index][part], s2_outer.inner.arr[part])"),
		},
		{
			Name:         "callee_prints",
			Seed:         seed,
			Index:        2,
			WantCode:     "E5021",
			InterpChecks: "none",
			Source: addHelper(
				"fn fault_print(xs: mut []i64) {\n    print(xs.len)\n}",
				"par_i64_via_generic(mut s1_box.xs[part], s1_list[part], step + 1)",
				"fault_print(mut s1_box.xs[part])",
			),
		},
		{
			Name:         "callee_allocates",
			Seed:         seed,
			Index:        2,
			WantCode:     "E5021",
			InterpChecks: "none",
			Source: addHelper(
				"fn fault_alloc(xs: mut []i64) {\n    arena tmp(256) {\n        var ys: []i64 = alloc_zeroed(mut tmp, 2)\n        xs[0] = ys[0]\n    }\n}",
				"par_i64_via_generic(mut s1_box.xs[part], s1_list[part], step + 1)",
				"fault_alloc(mut s1_box.xs[part])",
			),
		},
		{
			Name:         "nested_parallel",
			Seed:         seed,
			Index:        2,
			WantCode:     "E5021",
			InterpChecks: "none",
			Source: addHelper(
				"fn fault_nested(xs: mut []i64, src: ref []i64) {\n    parallel inner in parts(xs.len, 1) {\n        generic_copy(mut xs[inner], src[inner])\n    }\n}",
				"par_i64_via_generic(mut s1_box.xs[part], s1_list[part], step + 1)",
				"fault_nested(mut s1_box.xs[part], s1_list[part])",
			),
		},
		{
			Name:         "part_name_alone",
			Seed:         seed,
			Index:        2,
			WantCode:     "E4042",
			InterpChecks: "check",
			Source:       replaceOnce("par_i64_via_generic(mut s1_box.xs[part], s1_list[part], step + 1)", "par_i64_via_generic(mut s1_box.xs[part], s1_list[part], part)"),
		},
		{
			Name:         "piece_of_whole_soa",
			Seed:         seed,
			Index:        2,
			WantCode:     "E4042",
			InterpChecks: "check",
			Source: addHelper(
				"fn fault_soa(xs: ref []Dot) {\n    let n = xs.len\n}",
				soaCall,
				"fault_soa(s4_dots[part])",
			),
		},
		{
			Name:         "mut_map_keys",
			Seed:         seed,
			Index:        2,
			WantCode:     "E5003",
			InterpChecks: "check",
			Source:       replaceOnce(mapCall, "par_map_kv(mut s4_map.keys[part], s4_map.values[part],"),
		},
		{
			Name:         "call_in_arg",
			Seed:         seed,
			Index:        2,
			WantCode:     "E2013",
			InterpChecks: "parse",
			Source:       replaceOnce("par_i64_via_generic(mut s1_box.xs[part], s1_list[part], step + 1)", "par_i64_via_generic(mut s1_box.xs[part], s1_list[part], i64(part.start))"),
		},
		{
			Name:         "builtin_callee",
			Seed:         seed,
			Index:        2,
			WantCode:     "E4041",
			InterpChecks: "check",
			Source:       replaceOnce("par_i64_via_generic(mut s1_box.xs[part], s1_list[part], step + 1)", "print(part.start)"),
		},
		{
			Name:         "result_callee",
			Seed:         seed,
			Index:        2,
			WantCode:     "E4017",
			InterpChecks: "check",
			Source:       replaceOnce("par_i64_via_generic(mut s1_box.xs[part], s1_list[part], step + 1)", "step_calc(1, part.index, part.start, part.len)"),
		},
	}
}

// TestRandomParallelFaults injects one fault at a time into valid generated
// programs and checks every fault that the reference interpreter enforces.
func TestRandomParallelFaults(t *testing.T) {
	t.Parallel()
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}
	faults := randomParallelFaultPrograms(cfg.seed)
	for _, fc := range faults {
		fc := fc
		t.Run(fc.Name, func(t *testing.T) {
			t.Parallel()
			toks, err := interp.Lex([]byte(fc.Source))
			if err != nil {
				t.Fatalf("seed=%d fault=%s: unexpected lex error: %v\n%s", fc.Seed, fc.Name, err, fc.Source)
			}
			prog, err := interp.Parse(toks)
			if fc.InterpChecks == "parse" {
				if err == nil || !strings.Contains(err.Error(), fc.WantCode) {
					t.Fatalf("seed=%d fault=%s: parse got %v, want %s\n%s", fc.Seed, fc.Name, err, fc.WantCode, fc.Source)
				}
				return
			}
			if err != nil {
				t.Fatalf("seed=%d fault=%s: unexpected parse error: %v\n%s", fc.Seed, fc.Name, err, fc.Source)
			}
			cp, err := interp.Check(prog)
			if fc.InterpChecks == "check" {
				if err == nil || !strings.Contains(err.Error(), fc.WantCode) {
					t.Fatalf("seed=%d fault=%s: check got %v, want %s\n%s", fc.Seed, fc.Name, err, fc.WantCode, fc.Source)
				}
				return
			}
			if err != nil {
				t.Fatalf("seed=%d fault=%s: unexpected check error: %v\n%s", fc.Seed, fc.Name, err, fc.Source)
			}
			if fc.InterpChecks == "run_borrow" {
				stop := interp.Run(cp, interp.RunOptions{VirtualClock: true})
				if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, "borrow") {
					t.Fatalf("seed=%d fault=%s: run got stop %+v, want runtime borrow conflict\n%s", fc.Seed, fc.Name, stop, fc.Source)
				}
			}
		})
	}
}
