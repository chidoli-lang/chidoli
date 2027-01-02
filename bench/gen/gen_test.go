package gen

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestDeterminism(t *testing.T) {
	if !bytes.Equal(Program(1000), Program(1000)) {
		t.Fatal("Program(1000) is not deterministic")
	}
	if !bytes.Equal(LongFunction(300), LongFunction(300)) {
		t.Fatal("LongFunction(300) is not deterministic")
	}
	if !bytes.Equal(SliceLoops(125), SliceLoops(125)) {
		t.Fatal("SliceLoops(125) is not deterministic")
	}
	if !bytes.Equal(LateError(1000), LateError(1000)) {
		t.Fatal("LateError(1000) is not deterministic")
	}
	a, b := Modules(1000), Modules(1000)
	if len(a) != len(b) {
		t.Fatalf("Modules(1000) file count %d != %d", len(a), len(b))
	}
	for i := range a {
		if a[i].Name != b[i].Name || !bytes.Equal(a[i].Src, b[i].Src) {
			t.Fatalf("Modules(1000) file %d is not deterministic", i)
		}
	}
	if !bytes.Equal(Lanes(1000), Lanes(1000)) {
		t.Fatal("Lanes(1000) is not deterministic")
	}
	if !bytes.Equal(LaneKinds(1000), LaneKinds(1000)) {
		t.Fatal("LaneKinds(1000) is not deterministic")
	}
	if !bytes.Equal(AllocFilled(200), AllocFilled(200)) {
		t.Fatal("AllocFilled(200) is not deterministic")
	}
	if !bytes.Equal(TryChain(200), TryChain(200)) {
		t.Fatal("TryChain(200) is not deterministic")
	}
	if !bytes.Equal(ArrayLiteral(500), ArrayLiteral(500)) {
		t.Fatal("ArrayLiteral(500) is not deterministic")
	}
	if !bytes.Equal(ManagedStructs(25), ManagedStructs(25)) {
		t.Fatal("ManagedStructs(25) is not deterministic")
	}
}

func TestLineCountsAndLimits(t *testing.T) {
	for _, n := range []int{25, 100, 1000, 5000, 10000, 50000} {
		src := Program(n)
		st := Measure(src)
		if st.Lines != n {
			t.Errorf("Program(%d): got %d non-blank lines, want %d", n, st.Lines, n)
		}
		if err := checkSourceLimits(st); err != nil {
			t.Errorf("Program(%d): %v", n, err)
		}
		checkCanonicalLayout(t, fmt.Sprintf("Program(%d)", n), src)
		if n >= 100 {
			checkFuncLengths(t, fmt.Sprintf("Program(%d)", n), src, 20, 50)
		}
	}

	for _, n := range []int{300, 3000} {
		src := LongFunction(n)
		checkCanonicalLayout(t, fmt.Sprintf("LongFunction(%d)", n), src)
		maxLen := maxFuncLength(src)
		if maxLen != n {
			t.Errorf("LongFunction(%d): largest function has %d lines, want %d", n, maxLen, n)
		}
	}

	for _, n := range []int{0, 1, 125, 250} {
		src := SliceLoops(n)
		st := Measure(src)
		if err := checkSourceLimits(st); err != nil {
			t.Errorf("SliceLoops(%d): %v", n, err)
		}
		checkCanonicalLayout(t, fmt.Sprintf("SliceLoops(%d)", n), src)
	}

	for _, n := range []int{4, 100, 1000, 10000} {
		src := LateError(n)
		st := Measure(src)
		if st.Lines != n {
			t.Errorf("LateError(%d): got %d non-blank lines, want %d", n, st.Lines, n)
		}
		checkCanonicalLayout(t, fmt.Sprintf("LateError(%d)", n), src)
	}

	checkCanonicalLayout(t, "AppendixA", AppendixA())
	checkCanonicalLayout(t, "AppendixB", AppendixB())
	checkCanonicalLayout(t, "AppendixC", AppendixC())
	checkCanonicalLayout(t, "AppendixD", AppendixD())
	checkCanonicalLayout(t, "AppendixE", AppendixE())
	for _, f := range AppendixF() {
		checkCanonicalLayout(t, "AppendixF/"+f.Name, f.Src)
	}
	checkCanonicalLayout(t, "AppendixG", AppendixG())
	for _, f := range AppendixH() {
		checkCanonicalLayout(t, "AppendixH/"+f.Name, f.Src)
	}
	for _, f := range AppendixHToJ() {
		checkCanonicalLayout(t, "AppendixHToJ/"+f.Name, f.Src)
	}
	checkCanonicalLayout(t, "AppendixK", AppendixK())
	for _, f := range AppendixL() {
		checkCanonicalLayout(t, "AppendixL/"+f.Name, f.Src)
	}
	checkCanonicalLayout(t, "AppendixN", AppendixN())

	for _, n := range []int{200, 1000} {
		src := AllocFilled(n)
		st := Measure(src)
		if st.Lines != n {
			t.Errorf("AllocFilled(%d): got %d non-blank lines, want %d", n, st.Lines, n)
		}
		if err := checkSourceLimits(st); err != nil {
			t.Errorf("AllocFilled(%d): %v", n, err)
		}
		checkCanonicalLayout(t, fmt.Sprintf("AllocFilled(%d)", n), src)
		if !bytes.Contains(src, []byte("let xs = alloc_filled(")) {
			t.Errorf("AllocFilled(%d): missing untyped let xs = alloc_filled(...)", n)
		}
	}

	for _, n := range []int{200, 1000} {
		src := Lanes(n)
		st := Measure(src)
		if st.Lines != n {
			t.Errorf("Lanes(%d): got %d non-blank lines, want %d", n, st.Lines, n)
		}
		if err := checkSourceLimits(st); err != nil {
			t.Errorf("Lanes(%d): %v", n, err)
		}
		checkCanonicalLayout(t, fmt.Sprintf("Lanes(%d)", n), src)
		checkFuncLengths(t, fmt.Sprintf("Lanes(%d)", n), src, 10, 50)
	}

	minLaneKinds := Measure(LaneKinds(1)).Lines
	if !bytes.Equal(LaneKinds(0), LaneKinds(minLaneKinds)) {
		t.Errorf("LaneKinds(0) differs from LaneKinds(%d)", minLaneKinds)
	}
	// Every size where the parts of a small program change, and some larger ones.
	laneKindsSizes := []int{1000, 2000}
	for n := minLaneKinds; n <= 250; n++ {
		laneKindsSizes = append(laneKindsSizes, n)
	}
	for _, n := range laneKindsSizes {
		src := LaneKinds(n)
		st := Measure(src)
		if st.Lines != n {
			t.Errorf("LaneKinds(%d): got %d non-blank lines, want %d", n, st.Lines, n)
		}
		if err := checkSourceLimits(st); err != nil {
			t.Errorf("LaneKinds(%d): %v", n, err)
		}
		checkCanonicalLayout(t, fmt.Sprintf("LaneKinds(%d)", n), src)
		checkFuncLengths(t, fmt.Sprintf("LaneKinds(%d)", n), src, 10, 50)
		checkAllFuncsReached(t, fmt.Sprintf("LaneKinds(%d)", n), src)
	}

	for _, n := range []int{0, 1, 100, 200, 3000} {
		src := TryChain(n)
		if err := checkSourceLimits(Measure(src)); err != nil {
			t.Errorf("TryChain(%d): %v", n, err)
		}
		checkCanonicalLayout(t, fmt.Sprintf("TryChain(%d)", n), src)
		if n > 0 {
			checkAllFuncsReached(t, fmt.Sprintf("TryChain(%d)", n), src)
		}
	}

	for _, n := range []int{0, 1, 500, 2000} {
		src := ArrayLiteral(n)
		if err := checkSourceLimits(Measure(src)); err != nil {
			t.Errorf("ArrayLiteral(%d): %v", n, err)
		}
		checkCanonicalLayout(t, fmt.Sprintf("ArrayLiteral(%d)", n), src)
		checkAllFuncsReached(t, fmt.Sprintf("ArrayLiteral(%d)", n), src)
	}

	for _, n := range []int{0, 1, 15, 45} {
		src := ManagedStructs(n)
		if err := checkSourceLimits(Measure(src)); err != nil {
			t.Errorf("ManagedStructs(%d): %v", n, err)
		}
		checkCanonicalLayout(t, fmt.Sprintf("ManagedStructs(%d)", n), src)
		checkAllFuncsReached(t, fmt.Sprintf("ManagedStructs(%d)", n), src)
	}

	for _, n := range []int{200, 10000} {
		files := Modules(n)
		st := MeasureFiles(files)
		if st.Lines != n {
			t.Errorf("Modules(%d): got %d non-blank lines, want %d", n, st.Lines, n)
		}
		for _, f := range files {
			if err := checkSourceLimits(Measure(f.Src)); err != nil {
				t.Errorf("Modules(%d)/%s: %v", n, f.Name, err)
			}
			checkCanonicalLayout(t, fmt.Sprintf("Modules(%d)/%s", n, f.Name), f.Src)
		}
	}
}

// TestLaneKindsCoverage checks for each kind of lanes that the worker functions
// contain its loads, its stores, `select` and the operations listed for its
// type. A part of a worker belongs to the
// lanes of its first line, up to the end of its loop. The patterns name the
// lanes' variables, so that the loops and other scalar code do not count.
func TestLaneKindsCoverage(t *testing.T) {
	src := string(LaneKinds(1000))
	start := strings.Index(src, "fn lane_kind_work_0(")
	if start < 0 {
		t.Fatal("LaneKinds(1000): missing worker function lane_kind_work_0")
	}
	parts := map[string]string{}
	re := regexp.MustCompile(`(?ms)^    let (?:im|um|fl)\d+: (\w+) = .*?^    }$`)
	for _, m := range re.FindAllStringSubmatch(src[start:], -1) {
		parts[m[1]] += m[0] + "\n"
	}
	// i32 and u32 share the names of their variables.
	const v, cmp = `[abvw]\d+`, ` [a-z]+\d+`
	// The parts with 4 and with 8 lanes have these operations together.
	operations := map[string][]string{
		"i32": {
			v + ` \+ ` + v, `\) - \(` + v, `v\d+ \+= `, `v\d+ -= `, `v\d+ &= `, `v\d+ \^= `, `v\d+ >>= `, `, -v\d+`,
			`wrapping_add\(v`, `wrapping_sub\(`, `wrapping_mul\(a`, `wrapping_shl\(a`,
			` & im\d+`, `v\d+ \| b\d+`, `~v\d+`, `a\d+ >> `, `m\d+ \|= `, `m\d+ &= ~\(`,
			v + ` ==` + cmp, v + ` !=` + cmp, v + ` <=` + cmp, v + ` >` + cmp,
			`any_of\(m`, `all_of\(m`, `count_of\(m`,
		},
		"u32": {
			`\) \+ bias\d+`, v + ` - ` + v, `v\d+ \+= `, `v\d+ -= `, `v\d+ &= `, `v\d+ \|= `, `v\d+ >>= `,
			`wrapping_add\(wrapping`, `wrapping_sub\(`, `wrapping_mul\(b`, `wrapping_shl\(b`,
			` & um\d+`, `w\d+ \| b\d+`, `\) \^ b\d+`, `~b\d+`, `b\d+ >> `, `m\d+ \|= `, `\) & ~\(`,
			v + ` !=` + cmp, v + ` <` + cmp, v + ` >` + cmp, v + ` >=` + cmp,
			`any_of\(m`, `count_of\(m`,
		},
		"f64": {
			`x\d+ \+ y\d+`, `x\d+ \* x\d+`, `\) / two\d+`, `= -d\d+`, `sqrt\(x`, `sqrt\(y`,
			`d\d+ \+= `, `d\d+ -= `, `r\d+ \*= `, `r\d+ /= `, `\) \| \(`, `\) & \(`,
			`x\d+ ==` + cmp, `neg\d+ !=` + cmp, `neg\d+ <` + cmp, `d\d+ <=` + cmp, `r\d+ >` + cmp, `x\d+ >=` + cmp,
			`any_of\(m`, `all_of\(m`, `count_of\(m`,
		},
	}
	check := func(kind, text string, patterns []string) {
		for _, p := range patterns {
			if !regexp.MustCompile(p).MatchString(text) {
				t.Errorf("LaneKinds(1000): no %q in the parts with lanes of %s", p, kind)
			}
		}
	}
	for elem, patterns := range operations {
		for _, n := range []string{"4", "8"} {
			check(elem+"x"+n, parts[elem+"x"+n], []string{`load` + n + `\(`, `store` + n + `\(`, `select\(m\d+, `})
		}
		check(elem, parts[elem+"x4"]+parts[elem+"x8"], patterns)
	}
}

// TestFormsV06Coverage checks that the v0.6.0 / v0.6.1 form generators emit
// each required form: n `s = f(s)?` lines, an array literal with n written
// elements, and n structs with list and slice fields whose functions use
// `drop f(x)`, `if ... is Some(x) {`, `if ... is None {`, and `Result[E]` with
// `Ok`.
func TestFormsV06Coverage(t *testing.T) {
	// Shape (a): one function with n lines `s = f(s)?`.
	for _, n := range []int{0, 1, 12, 200} {
		src := string(TryChain(n))
		inWorker := false
		workerFound := false
		count := 0
		for _, line := range strings.Split(src, "\n") {
			if strings.HasPrefix(line, "fn run_steps(") {
				inWorker = true
				workerFound = true
				continue
			}
			if inWorker {
				if line == "}" {
					inWorker = false
					continue
				}
				if line == "    s = step(s)?" {
					count++
				}
			}
		}
		if !workerFound {
			t.Fatalf("TryChain(%d): missing run_steps function", n)
		}
		if count != n {
			t.Errorf("TryChain(%d): got %d `s = step(s)?` lines, want %d", n, count, n)
		}
	}

	// Shape (b): an array literal with n written elements.
	reElem := regexp.MustCompile(`^        \d+,$`)
	for _, n := range []int{1, 12, 500} {
		src := string(ArrayLiteral(n))
		header := fmt.Sprintf("    let values: [%d]i64 = [", n)
		inLit := false
		litFound := false
		elems := 0
		for _, line := range strings.Split(src, "\n") {
			if line == header {
				inLit = true
				litFound = true
				continue
			}
			if inLit {
				if line == "    ]" {
					inLit = false
					continue
				}
				if !reElem.MatchString(line) {
					t.Errorf("ArrayLiteral(%d): unexpected line in array literal: %q", n, line)
				}
				elems++
			}
		}
		if !litFound {
			t.Fatalf("ArrayLiteral(%d): missing array literal header %q", n, header)
		}
		if elems != n {
			t.Errorf("ArrayLiteral(%d): got %d written elements, want %d", n, elems, n)
		}
	}

	// Shape (c): n structs with list and slice fields, and a function per struct
	// using drop f(x), if e is Some(x) {, if e is None {, and Result[E] with Ok.
	reStruct := regexp.MustCompile(`(?ms)^struct (Store\d+) \{\n(.*?)^\}`)
	reListField := regexp.MustCompile(`(?m)^    [A-Za-z_]\w*: List\[[^\]]+\]$`)
	reSliceField := regexp.MustCompile(`(?m)^    [A-Za-z_]\w*: \[\][A-Za-z_]\w*$`)
	reUpdateFn := regexp.MustCompile(`(?ms)^fn update_(\d+)\(st: mut (Store\d+), [^)]+\) -> (Result\[[^,\]]+\]) \{\n(.*?)^\}`)
	reDrop := regexp.MustCompile(`(?m)^ +drop [A-Za-z_]\w*\(`)
	reIsSome := regexp.MustCompile(`(?m)^ +if .+ is Some\([A-Za-z_]\w*\) \{$`)
	reIsNone := regexp.MustCompile(`(?m)^ +if .+ is None \{$`)
	reReturnOk := regexp.MustCompile(`(?m)^ +return Ok$`)
	for _, n := range []int{1, 4, 25} {
		src := string(ManagedStructs(n))
		structs := reStruct.FindAllStringSubmatch(src, -1)
		if len(structs) != n {
			t.Fatalf("ManagedStructs(%d): got %d structs, want %d", n, len(structs), n)
		}
		for _, m := range structs {
			name, body := m[1], m[2]
			if !reListField.MatchString(body) {
				t.Errorf("ManagedStructs(%d): %s missing List field", n, name)
			}
			if !reSliceField.MatchString(body) {
				t.Errorf("ManagedStructs(%d): %s missing slice field", n, name)
			}
		}
		fns := reUpdateFn.FindAllStringSubmatch(src, -1)
		if len(fns) != n {
			t.Fatalf("ManagedStructs(%d): got %d update functions returning Result[E], want %d", n, len(fns), n)
		}
		for _, m := range fns {
			id, body := m[1], m[4]
			if !reDrop.MatchString(body) {
				t.Errorf("ManagedStructs(%d): update_%s missing drop f(x)", n, id)
			}
			if !reIsSome.MatchString(body) {
				t.Errorf("ManagedStructs(%d): update_%s missing `if ... is Some(x) {`", n, id)
			}
			if !reIsNone.MatchString(body) {
				t.Errorf("ManagedStructs(%d): update_%s missing `if ... is None {`", n, id)
			}
			if !reReturnOk.MatchString(body) {
				t.Errorf("ManagedStructs(%d): update_%s missing `return Ok`", n, id)
			}
		}
	}
}

func TestMeasureStringTokens(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want int
	}{
		{"string with space", `print("no level")`, 4},
		{"empty string", `print("")`, 4},
		{"string with comment slashes", `print("a // b")`, 4},
		{"escaped quote inside string", `print("a \"b\" c")`, 4},
		{"escaped backslash before closing quote", "print(\"a\\\\\")\nlet x = 1\n", 8},
		{"string with slashes followed by real comment", "let s = \"http://x\" // comment\n", 4},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Measure([]byte(tc.src)).Tokens; got != tc.want {
				t.Fatalf("Measure(%q).Tokens = %d, want %d", tc.src, got, tc.want)
			}
		})
	}
}

// TestMeasureNoallocToken checks 29.1: @noalloc is one token, while
// @ noalloc and @noallocs are not the mark.
func TestMeasureNoallocToken(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want int
	}{
		{"mark alone", "@noalloc\n", 1},
		{"mark at EOF", "@noalloc", 1},
		{"mark before fn", "@noalloc\nfn f() {}\n", 7},
		{"mark with trailing comment", "@noalloc // ok\nfn f() {}\n", 7},
		{"space after at-sign is not the mark", "@ noalloc\n", 2},
		{"letter after noalloc is not the mark", "@noallocs\n", 2},
		{"digit after noalloc is not the mark", "@noalloc0\n", 2},
		{"underscore after noalloc is not the mark", "@noalloc_x\n", 2},
		{"plain identifier noalloc", "let noalloc = 1\n", 4},
		{"mark inside a string", "\"a @noalloc b\"\n", 1},
		{"mark inside a comment", "// @noalloc\n", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Measure([]byte(tc.src)).Tokens; got != tc.want {
				t.Fatalf("Measure(%q).Tokens = %d, want %d", tc.src, got, tc.want)
			}
		})
	}
}

const (
	maxSourceBytes  = 4 * 1024 * 1024
	maxSourceTokens = 1_000_000
)

func checkSourceLimits(st Stats) error {
	if st.Bytes > maxSourceBytes {
		return fmt.Errorf("%d bytes exceeds 4 MiB limit", st.Bytes)
	}
	if st.Tokens > maxSourceTokens {
		return fmt.Errorf("%d tokens exceeds 1,000,000 limit", st.Tokens)
	}
	return nil
}

func TestSourceLimitsBoundary(t *testing.T) {
	if err := checkSourceLimits(Stats{Bytes: maxSourceBytes, Tokens: maxSourceTokens}); err != nil {
		t.Errorf("exact 4 MiB and 1,000,000 tokens rejected (12.6 allows both): %v", err)
	}
	if err := checkSourceLimits(Stats{Bytes: maxSourceBytes + 1, Tokens: maxSourceTokens}); err == nil {
		t.Error("4 MiB + 1 byte accepted, want error")
	}
	if err := checkSourceLimits(Stats{Bytes: maxSourceBytes, Tokens: maxSourceTokens + 1}); err == nil {
		t.Error("1,000,001 tokens accepted, want error")
	}
}

func TestAppendixBMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.0.2", "appendix-b-flocking-sample.md")
	blocks := fencedBlocks(t, specPath)
	if !bytes.Equal(AppendixB(), blocks[0]) {
		t.Fatalf("AppendixB() differs from first code block in %s", specPath)
	}
}

// TestAppendixCMatchesSpec checks that the sample of v0.0.3 and its C file
// are the two code blocks of Appendix C.
func TestAppendixCMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.0.3", "appendix-c-room-sample.md")
	blocks := fencedBlocks(t, specPath)
	if len(blocks) != 2 {
		t.Fatalf("%s: %d code blocks, want 2", specPath, len(blocks))
	}
	if !bytes.Equal(AppendixC(), blocks[0]) {
		t.Fatalf("AppendixC() differs from first code block in %s", specPath)
	}
	if !bytes.Equal(AppendixCLink(), blocks[1]) {
		t.Fatalf("AppendixCLink() differs from second code block in %s", specPath)
	}
}

// TestAppendixDMatchesSpec checks that the sample of v0.0.4 is the code block
// of Appendix D.
func TestAppendixDMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.0.4", "appendix-d-bodies-sample.md")
	blocks := fencedBlocks(t, specPath)
	if len(blocks) != 1 {
		t.Fatalf("%s: %d code blocks, want 1", specPath, len(blocks))
	}
	if !bytes.Equal(AppendixD(), blocks[0]) {
		t.Fatalf("AppendixD() differs from first code block in %s", specPath)
	}
}

// TestAppendixEMatchesSpec checks that the sample of v0.0.5 is the code block
// of Appendix E.
func TestAppendixEMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.0.5", "appendix-e-columns-sample.md")
	blocks := fencedBlocks(t, specPath)
	if len(blocks) != 1 {
		t.Fatalf("%s: %d code blocks, want 1", specPath, len(blocks))
	}
	if !bytes.Equal(AppendixE(), blocks[0]) {
		t.Fatalf("AppendixE() differs from first code block in %s", specPath)
	}
}

// TestAppendixFMatchesSpec checks that the sample of v0.0.6 and its C file are
// the four code blocks of Appendix F (level.chi, pools.chi, main.chi, level.c).
func TestAppendixFMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.0.6", "appendix-f-level-sample.md")
	blocks := fencedBlocks(t, specPath)
	if len(blocks) != 4 {
		t.Fatalf("%s: %d code blocks, want 4", specPath, len(blocks))
	}
	files := AppendixF()
	if len(files) != 3 {
		t.Fatalf("AppendixF() returned %d files, want 3", len(files))
	}
	byName := map[string][]byte{}
	for _, f := range files {
		byName[f.Name] = f.Src
	}
	for i, name := range []string{"level.chi", "pools.chi", "main.chi"} {
		if !bytes.Equal(byName[name], blocks[i]) {
			t.Fatalf("AppendixF() %s differs from code block %d in %s", name, i, specPath)
		}
	}
	if !bytes.Equal(AppendixFLink(), blocks[3]) {
		t.Fatalf("AppendixFLink() differs from fourth code block in %s", specPath)
	}
}

// TestAppendixGMatchesSpec checks that the sample of v0.0.7 is the code block
// of Appendix G.
func TestAppendixGMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.0.7", "appendix-g-lanes-sample.md")
	blocks := fencedBlocks(t, specPath)
	if len(blocks) != 1 {
		t.Fatalf("%s: %d code blocks, want 1", specPath, len(blocks))
	}
	if !bytes.Equal(AppendixG(), blocks[0]) {
		t.Fatalf("AppendixG() differs from first code block in %s", specPath)
	}
}

// TestAppendixHMatchesSpec checks that the sample of v0.1.0 and its C file are
// the code blocks of Appendices H (level.chi, game.chi) and I (draw.chi,
// main.chi, screen.c).
func TestAppendixHMatchesSpec(t *testing.T) {
	specH := filepath.Join("..", "..", "spec", "v0.1.0", "appendix-h-game-sample.md")
	blocksH := fencedBlocks(t, specH)
	if len(blocksH) != 2 {
		t.Fatalf("%s: %d code blocks, want 2", specH, len(blocksH))
	}
	specI := filepath.Join("..", "..", "spec", "v0.1.0", "appendix-i-game-sample-screen.md")
	blocksI := fencedBlocks(t, specI)
	if len(blocksI) != 3 {
		t.Fatalf("%s: %d code blocks, want 3", specI, len(blocksI))
	}
	files := AppendixH()
	if len(files) != 4 {
		t.Fatalf("AppendixH() returned %d files, want 4", len(files))
	}
	if files[0].Name != "main.chi" {
		t.Fatalf("AppendixH()[0].Name = %q, want main.chi", files[0].Name)
	}
	byName := map[string][]byte{}
	for _, f := range files {
		byName[f.Name] = f.Src
	}
	wantFiles := []struct {
		name  string
		spec  string
		block []byte
	}{
		{"level.chi", specH, blocksH[0]},
		{"game.chi", specH, blocksH[1]},
		{"draw.chi", specI, blocksI[0]},
		{"main.chi", specI, blocksI[1]},
	}
	for _, tc := range wantFiles {
		if !bytes.Equal(byName[tc.name], tc.block) {
			t.Fatalf("AppendixH() %s differs from %s", tc.name, tc.spec)
		}
	}
	if !bytes.Equal(AppendixHLink(), blocksI[2]) {
		t.Fatalf("AppendixHLink() differs from third code block in %s", specI)
	}
}

// TestAppendixHToJMatchesSpec checks that the sample of v0.2.0 and its C file
// are the code blocks of Appendices H (level.chi, game.chi), I (draw.chi,
// screen.c) and J (saved.chi, main.chi).
func TestAppendixHToJMatchesSpec(t *testing.T) {
	specH := filepath.Join("..", "..", "spec", "v0.2.0", "appendix-h-game-sample.md")
	blocksH := fencedBlocks(t, specH)
	if len(blocksH) != 2 {
		t.Fatalf("%s: %d code blocks, want 2", specH, len(blocksH))
	}
	specI := filepath.Join("..", "..", "spec", "v0.2.0", "appendix-i-game-sample-screen.md")
	blocksI := fencedBlocks(t, specI)
	if len(blocksI) != 2 {
		t.Fatalf("%s: %d code blocks, want 2", specI, len(blocksI))
	}
	specJ := filepath.Join("..", "..", "spec", "v0.2.0", "appendix-j-game-sample-saves.md")
	blocksJ := fencedBlocks(t, specJ)
	if len(blocksJ) != 2 {
		t.Fatalf("%s: %d code blocks, want 2", specJ, len(blocksJ))
	}
	files := AppendixHToJ()
	if len(files) != 5 {
		t.Fatalf("AppendixHToJ() returned %d files, want 5", len(files))
	}
	if files[0].Name != "main.chi" {
		t.Fatalf("AppendixHToJ()[0].Name = %q, want main.chi", files[0].Name)
	}
	byName := map[string][]byte{}
	for _, f := range files {
		byName[f.Name] = f.Src
	}
	wantFiles := []struct {
		name  string
		spec  string
		block []byte
	}{
		{"level.chi", specH, blocksH[0]},
		{"game.chi", specH, blocksH[1]},
		{"draw.chi", specI, blocksI[0]},
		{"saved.chi", specJ, blocksJ[0]},
		{"main.chi", specJ, blocksJ[1]},
	}
	for _, tc := range wantFiles {
		if !bytes.Equal(byName[tc.name], tc.block) {
			t.Fatalf("AppendixHToJ() %s differs from %s", tc.name, tc.spec)
		}
	}
	if !bytes.Equal(AppendixHToJLink(), blocksI[1]) {
		t.Fatalf("AppendixHToJLink() differs from second code block in %s", specI)
	}
}

// TestAppendixKMatchesSpec checks that the sample of v0.3.0 is the code block
// of Appendix K.
func TestAppendixKMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.3.0", "appendix-k-order-book-sample.md")
	blocks := fencedBlocks(t, specPath)
	if len(blocks) != 1 {
		t.Fatalf("%s: %d code blocks, want 1", specPath, len(blocks))
	}
	if !bytes.Equal(AppendixK(), blocks[0]) {
		t.Fatalf("AppendixK() differs from first code block in %s", specPath)
	}
}

// TestAppendixLMatchesSpec checks that the sample of v0.4.0 is play.chi from
// Appendix L together with level.chi and game.chi from Appendix H.
func TestAppendixLMatchesSpec(t *testing.T) {
	specL := filepath.Join("..", "..", "spec", "v0.4.0", "appendix-l-screen-sample.md")
	blocksL := fencedBlocks(t, specL)
	if len(blocksL) < 1 {
		t.Fatalf("%s: %d code blocks, want at least 1", specL, len(blocksL))
	}
	specH := filepath.Join("..", "..", "spec", "v0.4.0", "appendix-h-game-sample.md")
	blocksH := fencedBlocks(t, specH)
	if len(blocksH) != 2 {
		t.Fatalf("%s: %d code blocks, want 2", specH, len(blocksH))
	}
	files := AppendixL()
	if len(files) != 3 {
		t.Fatalf("AppendixL() returned %d files, want 3", len(files))
	}
	if files[0].Name != "play.chi" {
		t.Fatalf("AppendixL()[0].Name = %q, want play.chi", files[0].Name)
	}
	byName := map[string][]byte{}
	for _, f := range files {
		byName[f.Name] = f.Src
	}
	wantFiles := []struct {
		name  string
		spec  string
		block []byte
	}{
		{"play.chi", specL, blocksL[0]},
		{"level.chi", specH, blocksH[0]},
		{"game.chi", specH, blocksH[1]},
	}
	for _, tc := range wantFiles {
		if !bytes.Equal(byName[tc.name], tc.block) {
			t.Fatalf("AppendixL() %s differs from %s", tc.name, tc.spec)
		}
	}
}

// TestAppendixNMatchesSpec checks that the sample of v0.5.0 is the code block
// of Appendix N.
func TestAppendixNMatchesSpec(t *testing.T) {
	specPath := filepath.Join("..", "..", "spec", "v0.5.0", "appendix-n-picture-sample.md")
	blocks := fencedBlocks(t, specPath)
	if len(blocks) != 1 {
		t.Fatalf("%s: %d code blocks, want 1", specPath, len(blocks))
	}
	if !bytes.Equal(AppendixN(), blocks[0]) {
		t.Fatalf("AppendixN() differs from first code block in %s", specPath)
	}
}

func TestLateError4KeepsTotalDecl(t *testing.T) {
	src := string(LateError(4))
	want := "fn main() {\n    var total: i64 = true\n    print(total)\n}\n"
	if src != want {
		t.Fatalf("LateError(4) =\n%s\nwant:\n%s", src, want)
	}
}

func TestSliceLoopsCount(t *testing.T) {
	for _, n := range []int{0, 1, 12, 125, 250} {
		src := string(SliceLoops(n))
		inWorker := false
		workerFound := false
		loops := 0
		for _, line := range strings.Split(src, "\n") {
			if strings.HasPrefix(line, "fn slice_loops(") {
				inWorker = true
				workerFound = true
				continue
			}
			if inWorker {
				if line == "}" {
					inWorker = false
					continue
				}
				if line == "    for i in 0..xs.len {" {
					loops++
				} else if strings.HasPrefix(strings.TrimSpace(line), "for ") {
					t.Fatalf("SliceLoops(%d): unexpected loop in slice_loops: %q", n, line)
				}
			}
		}
		if !workerFound {
			t.Fatalf("SliceLoops(%d): worker function slice_loops not found", n)
		}
		if loops != n {
			t.Errorf("SliceLoops(%d): slice_loops has %d loops, want %d", n, loops, n)
		}
	}
}

// fencedBlocks returns the contents of the fenced code blocks of a
// specification file, each ending with a newline.
func fencedBlocks(t *testing.T, path string) [][]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var blocks [][]byte
	start := -1
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "```") {
			continue
		}
		if start == -1 {
			start = i + 1
			continue
		}
		blocks = append(blocks, []byte(strings.Join(lines[start:i], "\n")+"\n"))
		start = -1
	}
	if len(blocks) == 0 {
		t.Fatalf("%s: no fenced code block found", path)
	}
	return blocks
}

func checkCanonicalLayout(t *testing.T, name string, src []byte) {
	t.Helper()
	if len(src) == 0 || src[len(src)-1] != '\n' {
		t.Errorf("%s: file must end with LF", name)
		return
	}
	if len(src) >= 2 && src[len(src)-2] == '\n' {
		t.Errorf("%s: file ends with multiple newlines", name)
	}
	if bytes.Contains(src, []byte{'\r'}) {
		t.Errorf("%s: contains CR", name)
	}

	lines := strings.Split(string(src[:len(src)-1]), "\n")
	depth := 0
	prevTopKind := ""
	blankRun := 0

	for i, line := range lines {
		lineNo := i + 1
		if strings.HasSuffix(line, " ") || strings.HasSuffix(line, "\t") {
			t.Errorf("%s:%d: trailing whitespace", name, lineNo)
			return
		}
		if strings.Contains(line, "\t") {
			t.Errorf("%s:%d: contains tab", name, lineNo)
			return
		}
		if line == "" {
			blankRun++
			if blankRun > 1 {
				t.Errorf("%s:%d: consecutive blank lines", name, lineNo)
				return
			}
			continue
		}

		trimmed := strings.TrimLeft(line, " ")
		indent := len(line) - len(trimmed)

		effectiveDepth := depth
		if strings.HasPrefix(trimmed, "}") || strings.HasPrefix(trimmed, "]") {
			effectiveDepth--
		}
		if i > 0 && strings.HasSuffix(lines[i-1], " or") {
			effectiveDepth++
		}
		if indent != effectiveDepth*4 {
			t.Errorf("%s:%d: indent %d, want %d (%q)", name, lineNo, indent, effectiveDepth*4, line)
			return
		}

		if depth == 0 {
			kind := topDeclKind(trimmed)
			if prevTopKind != "" {
				if (prevTopKind == "let" && kind == "let") || (prevTopKind == "import" && kind == "import") {
					// Zero or one blank line allowed between consecutive global lets or imports (16.2).
				} else if prevTopKind == "comment" {
					// Top-level comments attach directly to the following line.
				} else if prevTopKind == "mark" {
					// A @noalloc mark stands directly before its declaration (16.2, 29.1).
					if blankRun != 0 {
						t.Errorf("%s:%d: want 0 blank lines after @noalloc, got %d", name, lineNo, blankRun)
						return
					}
				} else if blankRun != 1 {
					t.Errorf("%s:%d: want 1 blank line before top-level decl, got %d", name, lineNo, blankRun)
					return
				}
			}
			prevTopKind = kind
		}
		blankRun = 0

		// Update block depth.
		if strings.HasPrefix(trimmed, "}") || strings.HasPrefix(trimmed, "]") {
			depth--
		}
		if (strings.HasSuffix(trimmed, "{") && !strings.HasSuffix(trimmed, "{}")) || strings.HasSuffix(trimmed, "[") {
			depth++
		}
	}
	if depth != 0 {
		t.Errorf("%s: unbalanced braces (final depth %d)", name, depth)
	}
}

func topDeclKind(trimmed string) string {
	switch {
	case strings.HasPrefix(trimmed, "import "):
		return "import"
	case strings.HasPrefix(trimmed, "fn "), strings.HasPrefix(trimmed, "pub fn "):
		return "fn"
	case strings.HasPrefix(trimmed, "struct "), strings.HasPrefix(trimmed, "pub struct "):
		return "struct"
	case strings.HasPrefix(trimmed, "let "), strings.HasPrefix(trimmed, "pub let "):
		return "let"
	case strings.HasPrefix(trimmed, "//"):
		return "comment"
	case trimmed == "@noalloc":
		return "mark"
	default:
		return "other"
	}
}

func funcLengths(src []byte) []int {
	var lens []int
	inFn := false
	count := 0
	for _, line := range strings.Split(string(src), "\n") {
		if strings.HasPrefix(line, "fn ") {
			inFn = true
			count = 1
			if strings.HasSuffix(line, "{}") {
				lens = append(lens, count)
				inFn = false
			}
			continue
		}
		if inFn {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" && !strings.HasPrefix(trimmed, "//") {
				count++
			}
			if line == "}" {
				lens = append(lens, count)
				inFn = false
			}
		}
	}
	return lens
}

func checkFuncLengths(t *testing.T, name string, src []byte, minL, maxL int) {
	t.Helper()
	for i, n := range funcLengths(src) {
		if n < minL || n > maxL {
			t.Errorf("%s: function #%d has %d lines, want %d..%d", name, i, n, minL, maxL)
		}
	}
}

func maxFuncLength(src []byte) int {
	best := 0
	for _, n := range funcLengths(src) {
		if n > best {
			best = n
		}
	}
	return best
}

func buildCompiler(t *testing.T) string {
	t.Helper()
	root := filepath.Join("..", "..")
	bin := filepath.Join(t.TempDir(), "chidoli")
	cmd := exec.Command("go", "build", "-o", bin, "./compiler/cmd/chidoli")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build compiler: %v\n%s", err, out)
	}
	return bin
}

func TestCompilerAcceptsAndRejectsWorkloads(t *testing.T) {
	bin := buildCompiler(t)
	tmp := t.TempDir()

	valid := []struct {
		name string
		src  []byte
		want string
	}{
		{"appendix_a.chi", AppendixA(), "799.200378\n"},
		{"appendix_b.chi", AppendixB(), "mean velocity at the start\n-0.0299999993\n0\nmean velocity after 100 steps\n-0.0358538516\n0.0204267167\n"},
		{"p1k.chi", Program(1000), "24269\n"},
		{"p5k.chi", Program(5000), "138090\n"},
		{"p10k.chi", Program(10000), "284697\n"},
		{"lf300.chi", LongFunction(300), "9406\n"},
		{"lf3000.chi", LongFunction(3000), "94609\n"},
		{"sl125.chi", SliceLoops(125), "8865623203529502397\n"},
		{"sl250.chi", SliceLoops(250), "445622377857533883\n"},
	}

	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			srcPath := filepath.Join(tmp, tc.name)
			exePath := filepath.Join(tmp, strings.TrimSuffix(tc.name, ".chi"))
			if err := os.WriteFile(srcPath, tc.src, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "build", tc.name, "-o", exePath)
			cmd.Dir = tmp
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli build %s failed: %v\n%s", tc.name, err, out)
			}
			runCmd := exec.Command(exePath)
			out, err := runCmd.CombinedOutput()
			if err != nil {
				t.Fatalf("running %s failed: %v\n%s", tc.name, err, out)
			}
			if string(out) != tc.want {
				t.Fatalf("%s printed %q, want %q", tc.name, out, tc.want)
			}
		})
	}

	t.Run("appendix_c.chi", func(t *testing.T) {
		for name, src := range map[string][]byte{"appendix_c.chi": AppendixC(), "appendix_c_link.c": AppendixCLink()} {
			if err := os.WriteFile(filepath.Join(tmp, name), src, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		exePath := filepath.Join(tmp, "appendix_c")
		cmd := exec.Command(bin, "build", "appendix_c.chi", "-o", exePath, "--link", "appendix_c_link.c")
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build appendix_c.chi failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_c failed: %v\n%s", err, out)
		}
		// The output that Appendix C gives.
		want := "room read\n8\n200\nroom read\na door without a number\nroom read\n120\n"
		if string(out) != want {
			t.Fatalf("appendix_c printed %q, want %q", out, want)
		}
	})

	t.Run("appendix_d.chi", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(tmp, "appendix_d.chi"), AppendixD(), 0o644); err != nil {
			t.Fatal(err)
		}
		exePath := filepath.Join(tmp, "appendix_d")
		cmd := exec.Command(bin, "build", "appendix_d.chi", "-o", exePath)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build appendix_d.chi failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_d failed: %v\n%s", err, out)
		}
		// The output that Appendix D gives.
		want := "0\n0\n1\n1\n1\n0\n2\nthe ship is gone\n"
		if string(out) != want {
			t.Fatalf("appendix_d printed %q, want %q", out, want)
		}
	})

	t.Run("appendix_e.chi", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(tmp, "appendix_e.chi"), AppendixE(), 0o644); err != nil {
			t.Fatal(err)
		}
		exePath := filepath.Join(tmp, "appendix_e")
		cmd := exec.Command(bin, "build", "appendix_e.chi", "-o", exePath)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build appendix_e.chi failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_e failed: %v\n%s", err, out)
		}
		// The output that Appendix E gives.
		want := "true\n1.125\ntrue\n1.875\n0.375\n2\n"
		if string(out) != want {
			t.Fatalf("appendix_e printed %q, want %q", out, want)
		}
	})

	t.Run("appendix_f", func(t *testing.T) {
		appFDir := filepath.Join(tmp, "appf")
		if err := os.MkdirAll(appFDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range AppendixF() {
			p := filepath.Join(appFDir, f.Name)
			if err := os.WriteFile(p, f.Src, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "fmt", "--check", f.Name)
			cmd.Dir = appFDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli fmt --check %s failed: %v\n%s", f.Name, err, out)
			}
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, f.Src) {
				t.Fatalf("chidoli fmt --check modified %s (err=%v)", f.Name, err)
			}
		}
		if err := os.WriteFile(filepath.Join(appFDir, "level.c"), AppendixFLink(), 0o644); err != nil {
			t.Fatal(err)
		}
		exePath := filepath.Join(appFDir, "appendix_f")
		cmd := exec.Command(bin, "build", "main.chi", "-o", exePath, "--link", "level.c")
		cmd.Dir = appFDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build Appendix F failed: %v\n%s", err, out)
		}
		// Without level.txt, Appendix F prints "no level".
		runNoFile := exec.Command(exePath)
		runNoFile.Dir = appFDir
		out, err := runNoFile.CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_f (no level.txt) failed: %v\n%s", err, out)
		}
		if string(out) != "no level\n" {
			t.Fatalf("appendix_f (no level.txt) printed %q, want %q", out, "no level\n")
		}
		// With level.txt containing "E.C.E\n", Appendix F prints 1, 0, 4, 2.
		if err := os.WriteFile(filepath.Join(appFDir, "level.txt"), []byte("E.C.E\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runWithFile := exec.Command(exePath)
		runWithFile.Dir = appFDir
		out, err = runWithFile.CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_f (with level.txt) failed: %v\n%s", err, out)
		}
		if want := "1\n0\n4\n2\n"; string(out) != want {
			t.Fatalf("appendix_f (with level.txt) printed %q, want %q", out, want)
		}
	})

	t.Run("appendix_g.chi", func(t *testing.T) {
		p := filepath.Join(tmp, "appendix_g.chi")
		if err := os.WriteFile(p, AppendixG(), 0o644); err != nil {
			t.Fatal(err)
		}
		fmtCmd := exec.Command(bin, "fmt", "--check", "appendix_g.chi")
		fmtCmd.Dir = tmp
		if out, err := fmtCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli fmt --check appendix_g.chi failed: %v\n%s", err, out)
		}
		chkCmd := exec.Command(bin, "check", "appendix_g.chi")
		chkCmd.Dir = tmp
		if out, err := chkCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli check appendix_g.chi failed: %v\n%s", err, out)
		}
		exePath := filepath.Join(tmp, "appendix_g")
		cmd := exec.Command(bin, "build", "appendix_g.chi", "-o", exePath)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build appendix_g.chi failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_g failed: %v\n%s", err, out)
		}
		// The output that Appendix G gives.
		want := "129\n129\n8\n8\n11\n11\ntrue\n"
		if string(out) != want {
			t.Fatalf("appendix_g printed %q, want %q", out, want)
		}
	})

	t.Run("appendix_h", func(t *testing.T) {
		appHDir := filepath.Join(tmp, "apph")
		if err := os.MkdirAll(appHDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range AppendixH() {
			p := filepath.Join(appHDir, f.Name)
			if err := os.WriteFile(p, f.Src, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "fmt", "--check", f.Name)
			cmd.Dir = appHDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli fmt --check %s failed: %v\n%s", f.Name, err, out)
			}
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, f.Src) {
				t.Fatalf("chidoli fmt --check modified %s (err=%v)", f.Name, err)
			}
		}
		if err := os.WriteFile(filepath.Join(appHDir, "screen.c"), AppendixHLink(), 0o644); err != nil {
			t.Fatal(err)
		}
		exePath := filepath.Join(appHDir, "appendix_h")
		cmd := exec.Command(bin, "build", "main.chi", "-o", exePath, "--link", "screen.c")
		cmd.Dir = appHDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build Appendices H and I failed: %v\n%s", err, out)
		}
		// Appendix I writes every tenth picture to CHIDOLI_FRAMES when set.
		runCmd := exec.Command(exePath)
		runCmd.Env = append(os.Environ(), "CHIDOLI_FRAMES=")
		out, err := runCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_h failed: %v\n%s", err, out)
		}
		// The output that Appendix H gives.
		want := "4\n321\n50\n0\n27\n3458353707\n"
		if string(out) != want {
			t.Fatalf("appendix_h printed %q, want %q", out, want)
		}
	})

	t.Run("appendix_h_to_j", func(t *testing.T) {
		appDir := filepath.Join(tmp, "apphtoj")
		if err := os.MkdirAll(appDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, f := range AppendixHToJ() {
			p := filepath.Join(appDir, f.Name)
			if err := os.WriteFile(p, f.Src, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "fmt", "--check", f.Name)
			cmd.Dir = appDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli fmt --check %s failed: %v\n%s", f.Name, err, out)
			}
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, f.Src) {
				t.Fatalf("chidoli fmt --check modified %s (err=%v)", f.Name, err)
			}
		}
		if err := os.WriteFile(filepath.Join(appDir, "screen.c"), AppendixHToJLink(), 0o644); err != nil {
			t.Fatal(err)
		}
		exePath := filepath.Join(appDir, "appendix_h_to_j")
		cmd := exec.Command(bin, "build", "main.chi", "-o", exePath, "--link", "screen.c")
		cmd.Dir = appDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build Appendices H to J failed: %v\n%s", err, out)
		}
		runCmd := exec.Command(exePath)
		runCmd.Env = append(os.Environ(), "CHIDOLI_FRAMES=")
		out, err := runCmd.CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_h_to_j failed: %v\n%s", err, out)
		}
		// The output that v0.2.0 Appendix H gives.
		want := "4\n277\n85\n85\n792\n1200\n960\n11\n24\n301222018\n"
		if string(out) != want {
			t.Fatalf("appendix_h_to_j printed %q, want %q", out, want)
		}
	})

	t.Run("appendix_k", func(t *testing.T) {
		src := AppendixK()
		p := filepath.Join(tmp, "book.chi")
		if err := os.WriteFile(p, src, 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(bin, "fmt", "--check", p).CombinedOutput(); err != nil {
			t.Fatalf("chidoli fmt --check book.chi failed: %v\n%s", err, out)
		}
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("chidoli fmt --check modified book.chi (err=%v)", err)
		}
		exePath := filepath.Join(tmp, "appendix_k")
		if out, err := exec.Command(bin, "build", p, "-o", exePath).CombinedOutput(); err != nil {
			t.Fatalf("chidoli build Appendix K failed: %v\n%s", err, out)
		}
		var stdout, stderr bytes.Buffer
		runCmd := exec.Command(exePath)
		runCmd.Stdout = &stdout
		runCmd.Stderr = &stderr
		if err := runCmd.Run(); err != nil {
			t.Fatalf("running appendix_k failed: %v\nstderr:\n%s", err, stderr.String())
		}
		wantOut := "40\n0\n0\n40\n4\n6\n13387340002287522798\ntrue\n"
		if stdout.String() != wantOut {
			t.Fatalf("appendix_k printed %q, want %q", stdout.String(), wantOut)
		}
		errLines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
		wantCodes := []string{"R0301", "R0506", "R0101", "R0301", "R0506", "R0101"}
		if len(errLines) != len(wantCodes) {
			t.Fatalf("appendix_k stderr had %d lines, want %d:\n%s", len(errLines), len(wantCodes), stderr.String())
		}
		for i, code := range wantCodes {
			wantPrefix := "stop[" + code + "] "
			if !strings.HasPrefix(errLines[i], wantPrefix) {
				t.Fatalf("appendix_k stderr line %d = %q, want prefix %q", i, errLines[i], wantPrefix)
			}
		}
	})

	t.Run("appendix_l", func(t *testing.T) {
		appLDir := filepath.Join(tmp, "appl")
		if err := os.MkdirAll(appLDir, 0o755); err != nil {
			t.Fatal(err)
		}
		files := AppendixL()
		for _, f := range files {
			p := filepath.Join(appLDir, f.Name)
			if err := os.WriteFile(p, f.Src, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "fmt", "--check", f.Name)
			cmd.Dir = appLDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli fmt --check %s failed: %v\n%s", f.Name, err, out)
			}
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, f.Src) {
				t.Fatalf("chidoli fmt --check modified %s (err=%v)", f.Name, err)
			}
		}
		objPath := filepath.Join(appLDir, "play.o")
		libCmd := exec.Command(bin, "build", "--library", files[0].Name, "-o", objPath)
		libCmd.Dir = appLDir
		if out, err := libCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build --library Appendix L failed: %v\n%s", err, out)
		}
		if info, err := os.Stat(objPath); err != nil || info.Size() == 0 {
			t.Fatalf("play.o missing or empty: err=%v", err)
		}
		exePath := filepath.Join(appLDir, "appendix_l")
		exeCmd := exec.Command(bin, "build", files[0].Name, "-o", exePath)
		exeCmd.Dir = appLDir
		if out, err := exeCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build Appendix L failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_l failed: %v\n%s", err, out)
		}
		want := "1200\n960\n11\n24\n3664240265\n"
		if string(out) != want {
			t.Fatalf("appendix_l printed %q, want %q", out, want)
		}
	})

	t.Run("appendix_n", func(t *testing.T) {
		src := AppendixN()
		p := filepath.Join(tmp, "picture.chi")
		if err := os.WriteFile(p, src, 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(bin, "fmt", "--check", p).CombinedOutput(); err != nil {
			t.Fatalf("chidoli fmt --check picture.chi failed: %v\n%s", err, out)
		}
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("chidoli fmt --check modified picture.chi (err=%v)", err)
		}
		exePath := filepath.Join(tmp, "appendix_n")
		if out, err := exec.Command(bin, "build", p, "-o", exePath).CombinedOutput(); err != nil {
			t.Fatalf("chidoli build Appendix N failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running appendix_n failed: %v\n%s", err, out)
		}
		want := "158880\n158880\n3978275672\n3978275672\n77.578125\n77.578125\n4004.259521484375\n4004.259521484375\ntrue\n"
		if string(out) != want {
			t.Fatalf("appendix_n printed %q, want %q", out, want)
		}
	})

	t.Run("alloc_filled_200.chi", func(t *testing.T) {
		src := AllocFilled(200)
		p := filepath.Join(tmp, "alloc_filled_200.chi")
		if err := os.WriteFile(p, src, 0o644); err != nil {
			t.Fatal(err)
		}
		fmtCmd := exec.Command(bin, "fmt", "--check", "alloc_filled_200.chi")
		fmtCmd.Dir = tmp
		if out, err := fmtCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli fmt --check alloc_filled_200.chi failed: %v\n%s", err, out)
		}
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("chidoli fmt --check modified alloc_filled_200.chi (err=%v)", err)
		}
		chkCmd := exec.Command(bin, "check", "alloc_filled_200.chi")
		chkCmd.Dir = tmp
		if out, err := chkCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli check alloc_filled_200.chi failed: %v\n%s", err, out)
		}
		exePath := filepath.Join(tmp, "alloc_filled_200")
		cmd := exec.Command(bin, "build", "alloc_filled_200.chi", "-o", exePath)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build alloc_filled_200.chi failed: %v\n%s", err, out)
		}
		if out, err := exec.Command(exePath).CombinedOutput(); err != nil || len(bytes.TrimSpace(out)) == 0 {
			t.Fatalf("running alloc_filled_200 failed: err=%v, out=%q", err, out)
		}
	})

	for _, tc := range []struct {
		name string
		src  []byte
		want string
	}{
		{"try_chain_100.chi", TryChain(100), "101\n"},
		{"try_chain_200.chi", TryChain(200), "201\n"},
		{"try_chain_3k.chi", TryChain(3000), "3001\n"},
		{"array_lit_500.chi", ArrayLiteral(500), "232750\n"},
		{"array_lit_2k.chi", ArrayLiteral(2000), "999000\n"},
		{"managed_15.chi", ManagedStructs(15), "135\n"},
		{"managed_45.chi", ManagedStructs(45), "1080\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(tmp, tc.name)
			if err := os.WriteFile(p, tc.src, 0o644); err != nil {
				t.Fatal(err)
			}
			fmtCmd := exec.Command(bin, "fmt", "--check", tc.name)
			fmtCmd.Dir = tmp
			if out, err := fmtCmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli fmt --check %s failed: %v\n%s", tc.name, err, out)
			}
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, tc.src) {
				t.Fatalf("chidoli fmt --check modified %s (err=%v)", tc.name, err)
			}
			chkCmd := exec.Command(bin, "check", tc.name)
			chkCmd.Dir = tmp
			if out, err := chkCmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli check %s failed: %v\n%s", tc.name, err, out)
			}
			exePath := filepath.Join(tmp, strings.TrimSuffix(tc.name, ".chi"))
			cmd := exec.Command(bin, "build", tc.name, "-o", exePath)
			cmd.Dir = tmp
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli build %s failed: %v\n%s", tc.name, err, out)
			}
			out, err := exec.Command(exePath).CombinedOutput()
			if err != nil {
				t.Fatalf("running %s failed: %v\n%s", tc.name, err, out)
			}
			if string(out) != tc.want {
				t.Fatalf("%s printed %q, want %q", tc.name, out, tc.want)
			}
		})
	}

	t.Run("lanes_1k.chi", func(t *testing.T) {
		src := Lanes(1000)
		p := filepath.Join(tmp, "lanes_1k.chi")
		if err := os.WriteFile(p, src, 0o644); err != nil {
			t.Fatal(err)
		}
		fmtCmd := exec.Command(bin, "fmt", "--check", "lanes_1k.chi")
		fmtCmd.Dir = tmp
		if out, err := fmtCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli fmt --check lanes_1k.chi failed: %v\n%s", err, out)
		}
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("chidoli fmt --check modified lanes_1k.chi (err=%v)", err)
		}
		chkCmd := exec.Command(bin, "check", "lanes_1k.chi")
		chkCmd.Dir = tmp
		if out, err := chkCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli check lanes_1k.chi failed: %v\n%s", err, out)
		}
		exePath := filepath.Join(tmp, "lanes_1k")
		cmd := exec.Command(bin, "build", "lanes_1k.chi", "-o", exePath)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build lanes_1k.chi failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running lanes_1k failed: %v\n%s", err, out)
		}
		// The compiler and the interpreter gave the same; floats are the same on
		// every target (22.1, 28.2).
		if want := "5580\n191.28125\n"; string(out) != want {
			t.Fatalf("lanes_1k printed %q, want %q", out, want)
		}
	})

	t.Run("lane_kinds_1k.chi", func(t *testing.T) {
		src := LaneKinds(1000)
		p := filepath.Join(tmp, "lane_kinds_1k.chi")
		if err := os.WriteFile(p, src, 0o644); err != nil {
			t.Fatal(err)
		}
		fmtCmd := exec.Command(bin, "fmt", "--check", "lane_kinds_1k.chi")
		fmtCmd.Dir = tmp
		if out, err := fmtCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli fmt --check lane_kinds_1k.chi failed: %v\n%s", err, out)
		}
		got, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("chidoli fmt --check modified lane_kinds_1k.chi (err=%v)", err)
		}
		chkCmd := exec.Command(bin, "check", "lane_kinds_1k.chi")
		chkCmd.Dir = tmp
		if out, err := chkCmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli check lane_kinds_1k.chi failed: %v\n%s", err, out)
		}
		exePath := filepath.Join(tmp, "lane_kinds_1k")
		cmd := exec.Command(bin, "build", "lane_kinds_1k.chi", "-o", exePath)
		cmd.Dir = tmp
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build lane_kinds_1k.chi failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running lane_kinds_1k failed: %v\n%s", err, out)
		}
		// Floats and lane operations are the same on every target (22.1, 28.2).
		if want := "304193\n19815\n15181\n61.974073989574158\n"; string(out) != want {
			t.Fatalf("lane_kinds_1k printed %q, want %q", out, want)
		}
	})

	t.Run("modules_10k", func(t *testing.T) {
		modDir := filepath.Join(tmp, "mod10k")
		if err := os.MkdirAll(modDir, 0o755); err != nil {
			t.Fatal(err)
		}
		files := Modules(10000)
		for _, f := range files {
			p := filepath.Join(modDir, f.Name)
			if err := os.WriteFile(p, f.Src, 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, "fmt", "--check", f.Name)
			cmd.Dir = modDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("chidoli fmt --check %s failed: %v\n%s", f.Name, err, out)
			}
			got, err := os.ReadFile(p)
			if err != nil || !bytes.Equal(got, f.Src) {
				t.Fatalf("chidoli fmt --check modified %s (err=%v)", f.Name, err)
			}
		}
		if err := os.WriteFile(filepath.Join(modDir, "vault.c"), ModulesLink(), 0o644); err != nil {
			t.Fatal(err)
		}
		exePath := filepath.Join(modDir, "mod10k")
		cmd := exec.Command(bin, "build", files[0].Name, "-o", exePath, "--link", "vault.c")
		cmd.Dir = modDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chidoli build Modules(10000) failed: %v\n%s", err, out)
		}
		out, err := exec.Command(exePath).CombinedOutput()
		if err != nil {
			t.Fatalf("running mod10k failed: %v\n%s", err, out)
		}
		if want := "152537\n"; string(out) != want {
			t.Fatalf("mod10k printed %q, want %q", out, want)
		}
	})

	for _, n := range []int{4, 1000, 10000} {
		t.Run(fmt.Sprintf("late_error_%d", n), func(t *testing.T) {
			src := LateError(n)
			wantLine := LateErrorLine(src)
			if wantLine == 0 {
				t.Fatalf("LateErrorLine returned 0 for LateError(%d)", n)
			}
			name := fmt.Sprintf("late_%d.chi", n)
			if err := os.WriteFile(filepath.Join(tmp, name), src, 0o644); err != nil {
				t.Fatal(err)
			}
			exePath := filepath.Join(tmp, fmt.Sprintf("late_%d", n))
			cmd := exec.Command(bin, "build", name, "-o", exePath)
			cmd.Dir = tmp
			out, err := cmd.CombinedOutput()
			exitErr, ok := err.(*exec.ExitError)
			if !ok || exitErr.ExitCode() != 1 {
				t.Fatalf("expected exit code 1, got err=%v\n%s", err, out)
			}
			wantPrefix := fmt.Sprintf("error[E4001] %s:%d:", name, wantLine)
			if !strings.HasPrefix(string(out), wantPrefix) {
				t.Fatalf("stderr = %q, want prefix %q", string(out), wantPrefix)
			}
			if got := strings.Count(string(out), "error["); got != 1 {
				t.Fatalf("expected 1 error, got %d:\n%s", got, out)
			}
		})
	}
}

var (
	reFnDecl = regexp.MustCompile(`(?m)^fn ([A-Za-z_]\w*)\(`)
	reCall   = regexp.MustCompile(`\b([A-Za-z_]\w*)\(`)
)

// checkAllFuncsReached verifies that every function declared in src is
// reachable from main through direct calls.
func checkAllFuncsReached(t *testing.T, label string, src []byte) {
	t.Helper()
	text := string(src)
	matches := reFnDecl.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		t.Fatalf("%s: no functions found", label)
	}
	bodies := make(map[string]string, len(matches))
	order := make([]string, 0, len(matches))
	for i, m := range matches {
		name := text[m[2]:m[3]]
		bodyStart := m[1]
		bodyEnd := len(text)
		if i+1 < len(matches) {
			bodyEnd = matches[i+1][0]
		}
		bodies[name] = text[bodyStart:bodyEnd]
		order = append(order, name)
	}
	if _, ok := bodies["main"]; !ok {
		t.Fatalf("%s: missing main", label)
	}
	visited := map[string]bool{"main": true}
	queue := []string{"main"}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, cm := range reCall.FindAllStringSubmatch(bodies[cur], -1) {
			callee := cm[1]
			if _, defined := bodies[callee]; defined && !visited[callee] {
				visited[callee] = true
				queue = append(queue, callee)
			}
		}
	}
	for _, name := range order {
		if !visited[name] {
			t.Errorf("%s: function %s is never reached from main", label, name)
		}
	}
}
