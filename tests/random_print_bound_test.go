package tests

import (
	"fmt"
	"strings"
	"testing"
)

// The bounds of the test are its own, apart from the constants of the generator.
// 325 was the most in one function over 7,500 programs.
const (
	printBlockLimit = 64
	printFuncLimit  = 400
)

type printBlockStat struct {
	maxDirectPrintRun int
	maxDirectPrintLn  int
	maxLoopPrints     int
	maxLoopLn         int
	maxFuncPrints     int
	maxFuncLn         int
	maxFuncName       string
}

// parseFnDeclHeader returns the function name if trimmed line t begins a
// top-level function declaration (with optional @noalloc, pub, and
// export "c_name" prefixes per rules 29 and 35.1).
func parseFnDeclHeader(t string) (string, bool) {
	decl := t
	for {
		switch {
		case strings.HasPrefix(decl, "@noalloc "):
			decl = strings.TrimSpace(strings.TrimPrefix(decl, "@noalloc "))
		case strings.HasPrefix(decl, "pub "):
			decl = strings.TrimSpace(strings.TrimPrefix(decl, "pub "))
		case strings.HasPrefix(decl, "export "):
			rest := strings.TrimSpace(strings.TrimPrefix(decl, "export "))
			if len(rest) == 0 || rest[0] != '"' {
				return "", false
			}
			end, ok := skipChidoliLiteralOrComment([]byte(rest), 0)
			if !ok {
				return "", false
			}
			decl = strings.TrimSpace(rest[end:])
		default:
			if !strings.HasPrefix(decl, "fn ") {
				return "", false
			}
			rest := strings.TrimSpace(strings.TrimPrefix(decl, "fn "))
			name := rest
			if idx := strings.IndexAny(rest, "([ "); idx >= 0 {
				name = rest[:idx]
			}
			return name, name != ""
		}
	}
}

// scanPrintBlocks finds the largest consecutive run of direct print statements
// in any block, the largest number of prints in any loop body, and the largest
// number of prints in any function.
func scanPrintBlocks(src string) printBlockStat {
	type frame struct {
		kind        string // "fn", "for", "block"
		name        string
		line        int
		directRun   int
		totalPrints int
	}
	var st printBlockStat
	var stack []frame
	var pendingFnName string
	var pendingFnLine int
	lines := strings.Split(src, "\n")

	for i, raw := range lines {
		ln := i + 1
		t := strings.TrimSpace(raw)
		if t == "" || strings.HasPrefix(t, "//") {
			continue
		}
		if len(stack) == 0 && pendingFnName == "" {
			if name, ok := parseFnDeclHeader(t); ok {
				pendingFnName = name
				pendingFnLine = ln
			}
		}
		isPrint := strings.HasPrefix(t, "print(") || strings.HasPrefix(t, "defer print(")
		if len(stack) > 0 {
			top := &stack[len(stack)-1]
			if isPrint {
				top.directRun++
				if top.directRun > st.maxDirectPrintRun {
					st.maxDirectPrintRun = top.directRun
					st.maxDirectPrintLn = ln
				}
				for j := range stack {
					stack[j].totalPrints++
				}
			} else if !strings.HasPrefix(t, "}") {
				top.directRun = 0
			}
		}

		opens, closes := 0, 0
		for j := 0; j < len(t); {
			if next, ok := skipChidoliLiteralOrComment([]byte(t), j); ok {
				j = next
				continue
			}
			switch t[j] {
			case '{':
				opens++
			case '}':
				closes++
			}
			j++
		}
		if strings.HasPrefix(t, "}") && closes > 0 {
			closes--
			if len(stack) > 0 {
				f := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if f.kind == "for" && f.totalPrints > st.maxLoopPrints {
					st.maxLoopPrints = f.totalPrints
					st.maxLoopLn = f.line
				}
				if f.kind == "fn" && f.totalPrints > st.maxFuncPrints {
					st.maxFuncPrints = f.totalPrints
					st.maxFuncLn = f.line
					st.maxFuncName = f.name
				}
			}
		}
		for k := 0; k < opens; k++ {
			f := frame{kind: "block", line: ln}
			if k == 0 {
				switch {
				case len(stack) == 0 && pendingFnName != "":
					f.kind = "fn"
					f.name = pendingFnName
					f.line = pendingFnLine
					pendingFnName = ""
					pendingFnLine = 0
				case strings.HasPrefix(t, "for "):
					f.kind = "for"
				}
			}
			stack = append(stack, f)
		}
		for k := 0; k < closes; k++ {
			if len(stack) > 0 {
				f := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if f.kind == "for" && f.totalPrints > st.maxLoopPrints {
					st.maxLoopPrints = f.totalPrints
					st.maxLoopLn = f.line
				}
				if f.kind == "fn" && f.totalPrints > st.maxFuncPrints {
					st.maxFuncPrints = f.totalPrints
					st.maxFuncLn = f.line
					st.maxFuncName = f.name
				}
			}
		}
	}
	return st
}

// TestScanPrintBlocks checks scanPrintBlocks on pub fn declarations and on
// print runs interrupted by compound statements or struct literals.
func TestScanPrintBlocks(t *testing.T) {
	t.Parallel()
	const pubSrc = `pub fn exported() {
    print(1)
    print(2)
    print(3)
}
`
	st := scanPrintBlocks(pubSrc)
	if st.maxFuncPrints != 3 || st.maxFuncName != "exported" || st.maxFuncLn != 1 {
		t.Fatalf("pub fn: got prints=%d name=%q line=%d, want 3, \"exported\", 1",
			st.maxFuncPrints, st.maxFuncName, st.maxFuncLn)
	}

	const splitSrc = `fn main() {
    print(1)
    print(2)
    if true {
        print(3)
    }
    print(4)
    print(5)
    let p = P{x: 1}
    print(6)
}
`
	st = scanPrintBlocks(splitSrc)
	if st.maxDirectPrintRun != 2 {
		t.Fatalf("split print run: got maxDirectPrintRun=%d (line %d), want 2",
			st.maxDirectPrintRun, st.maxDirectPrintLn)
	}
	if st.maxFuncPrints != 6 {
		t.Fatalf("split print run: got maxFuncPrints=%d, want 6", st.maxFuncPrints)
	}

	st = scanPrintBlocks("fn main() {\n    print('}')\n    print(\"}{\") // }\n    print('{')\n    print(4)\n}\n")
	if st.maxFuncPrints != 4 || st.maxDirectPrintRun != 4 {
		t.Fatalf("quoted braces: got maxFuncPrints=%d maxDirectPrintRun=%d, want 4 and 4", st.maxFuncPrints, st.maxDirectPrintRun)
	}

	const exportSrc = `export "c_start"

export "c_work" fn work(x: i64) -> i64 {
    print(x)
    print(x + 1)
    return x
}
`
	st = scanPrintBlocks(exportSrc)
	if st.maxFuncPrints != 2 || st.maxFuncName != "work" || st.maxFuncLn != 3 {
		t.Fatalf("export fn: got prints=%d name=%q line=%d, want 2, \"work\", 3",
			st.maxFuncPrints, st.maxFuncName, st.maxFuncLn)
	}

	const noallocSrc = `@noalloc
pub export "c_fast" fn fast(x: i64) {
    print(x)
    print(x)
    print(x)
}
`
	st = scanPrintBlocks(noallocSrc)
	if st.maxFuncPrints != 3 || st.maxFuncName != "fast" || st.maxFuncLn != 2 {
		t.Fatalf("@noalloc pub export fn: got prints=%d name=%q line=%d, want 3, \"fast\", 2",
			st.maxFuncPrints, st.maxFuncName, st.maxFuncLn)
	}

	const inlineNoallocSrc = `@noalloc fn inline_fast() {
    print(1)
}
`
	st = scanPrintBlocks(inlineNoallocSrc)
	if st.maxFuncPrints != 1 || st.maxFuncName != "inline_fast" || st.maxFuncLn != 1 {
		t.Fatalf("@noalloc fn: got prints=%d name=%q line=%d, want 1, \"inline_fast\", 1",
			st.maxFuncPrints, st.maxFuncName, st.maxFuncLn)
	}

	const multilineSrc = `@noalloc
export "c_multi" fn multi(
    a: i64,
    b: i64,
)
    -> i64
{
    print(a)
    print(b)
    print(a + b)
    print(a - b)
    return a
}
`
	st = scanPrintBlocks(multilineSrc)
	if st.maxFuncPrints != 4 || st.maxFuncName != "multi" || st.maxFuncLn != 2 {
		t.Fatalf("multiline fn: got prints=%d name=%q line=%d, want 4, \"multi\", 2",
			st.maxFuncPrints, st.maxFuncName, st.maxFuncLn)
	}
}

// Long bodies take a C compiler with a sanitizer minutes (#957).
func TestRandomPrintBlockBound(t *testing.T) {
	check := func(kind string, seed uint64, idx int, src string) {
		got := scanPrintBlocks(src)
		if got.maxDirectPrintRun > printBlockLimit {
			t.Errorf("%s seed=%d idx=%d: %d prints in a row at line %d, limit %d", kind, seed, idx, got.maxDirectPrintRun, got.maxDirectPrintLn, printBlockLimit)
		}
		if got.maxLoopPrints > printBlockLimit {
			t.Errorf("%s seed=%d idx=%d: %d prints in the loop at line %d, limit %d", kind, seed, idx, got.maxLoopPrints, got.maxLoopLn, printBlockLimit)
		}
		if got.maxFuncPrints > printFuncLimit {
			t.Errorf("%s seed=%d idx=%d: %d prints in %s at line %d, limit %d", kind, seed, idx, got.maxFuncPrints, got.maxFuncName, got.maxFuncLn, printFuncLimit)
		}
	}
	for _, seed := range []uint64{1, 42, 3322, 100, 2025, 7777} {
		for idx := range 100 {
			check("program", seed, idx, generateRandomProgram(seed, idx))
			check("checks", seed, idx, generateChecksProgram(seed, idx))
			check("resources", seed, idx, generateRandomResourceProgram(seed, idx).src)
			check("attempts", seed, idx, generateRandomAttemptProgram(seed, idx))
			check("saves_bytes", seed, idx, generateSavesBytesProgram(seed, idx).src)
			m := generateRandomModuleProgram(seed, idx)
			check("main of modules", seed, idx, m.mainSrc)
			check("module", seed, idx, m.modSrc)
		}
	}
}

// Every leaf of a wide value is printed once, by helper functions, and a loop
// over columns also reads some of them directly.
func TestRandomPrintHelpersKeepLeaves(t *testing.T) {
	for _, leaves := range []int{printHelperMin - 1, printHelperMin, maxPrintBlockSize, maxPrintBlockSize + 1, 2*maxPrintBlockSize + 3} {
		fields := make([]genField, leaves)
		for i := range fields {
			fields[i] = genField{fmt.Sprintf("f%d", i), genType{kind: gkPrim, prim: intPrims[3]}}
		}
		wide := genType{kind: gkStruct}
		for _, tc := range []struct {
			name, helperExpr, inPlace string
			args                      [2]string // Of the helpers, in the first and the second dump.
			direct                    int       // Leaves that a wide value also prints in place.
			emit                      func(g *structGen)
		}{
			{"value", "x", "w", [2]string{"w", "w"}, 0, func(g *structGen) { g.emitPrintFields("w", wide, "    ") }},
			{"element of columns", "xs[i]", "c[2]", [2]string{"c, 2", "c, 2"}, 0, func(g *structGen) { g.emitPrintSoaElem("c", "2", wide, "    ") }},
			{"all of columns", "xs[i]", "c[v1]", [2]string{"c, v1", "c, v2"}, 3, func(g *structGen) { g.emitPrintAll("c", wide, true, "    ") }},
			{"all of a slice", "x", "c[v1]", [2]string{"c[v1]", "c[v2]"}, 0, func(g *structGen) { g.emitPrintAll("c", wide, false, "    ") }},
		} {
			g := &structGen{structs: []genStruct{{"W", fields}}}
			tc.emit(g)
			body, helpers := g.buf.String(), g.printHelpers.String()
			g.buf.Reset()
			tc.emit(g)
			if g.printHelpers.String() != helpers {
				t.Errorf("%s, %d leaves: the second dump adds helpers", tc.name, leaves)
			}
			bodies := [2]string{body, g.buf.String()}
			expr, src, direct := tc.inPlace, body, 0
			if leaves >= printHelperMin {
				expr, src, direct = tc.helperExpr, helpers, tc.direct
				for _, line := range strings.Split(helpers, "\n") {
					name, isFn := strings.CutPrefix(line, "fn ")
					if !isFn {
						continue
					}
					name, _, _ = strings.Cut(name, "(")
					for i, body := range bodies {
						if call := name + "(" + tc.args[i] + ")\n"; strings.Count(body, call) != 1 {
							t.Errorf("%s, %d leaves, dump %d: not one call %s", tc.name, leaves, i+1, call)
						}
					}
				}
				if n := strings.Count(body, "print("); n != direct {
					t.Errorf("%s, %d leaves: %d printed in place, want %d", tc.name, leaves, n, direct)
				}
			}
			for i := range fields {
				if n := strings.Count(src, fmt.Sprintf("print(%s.f%d)\n", expr, i)); n != 1 {
					t.Errorf("%s, %d leaves: leaf %d is printed %d times", tc.name, leaves, i, n)
				}
			}
		}
	}
}
