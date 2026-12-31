package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

func wrongCallSource(n int) string {
	var src strings.Builder
	src.WriteString("fn target() {}\nfn main() {}\n")
	for i := range n {
		fmt.Fprintf(&src, "fn caller%d() {\n    targte()\n}\n", i)
	}
	return src.String()
}

func wrongFieldSource(n int) string {
	var src strings.Builder
	src.WriteString("struct Record {\n    suggestion_target: i64\n")
	for i := range n {
		fmt.Fprintf(&src, "    suggestion_f%05d: i64\n", i)
	}
	src.WriteString("}\nfn use(r: ref Record) {\n")
	for range n {
		src.WriteString("    print(r.suggestion_targte)\n")
	}
	src.WriteString("}\nfn main() {}\n")
	return src.String()
}

func discardedCallSource(n int) string {
	var src strings.Builder
	src.WriteString("fn value() -> i64 {\n    return 1\n}\nfn main() {\n    let result = 0\n")
	for i := 2; i <= n; i++ {
		fmt.Fprintf(&src, "    let result_%d = 0\n", i)
	}
	for range n {
		src.WriteString("    value()\n")
	}
	src.WriteString("}\n")
	return src.String()
}

func diagnosticHelpSteps(t *testing.T, src string) (*Diagnostics, int) {
	t.Helper()
	tree := parse(t, src)
	c := newChecker(tree, nil)
	var steps int
	c.testCounts.helpSteps = &steps
	c.diagnostic.problems = make(map[ast.Decl]lexer.Diagnostic)
	c.diagnostic.report = func(d lexer.Diagnostic) {
		if _, reported := c.diagnostic.problems[c.current]; !reported {
			c.diagnostic.problems[c.current] = d
		}
	}
	c.checkTypes(tree, nil)
	return c.diagnostics(tree), steps
}

// 12.6. Each reported diagnostic may search once, regardless of the
// number of declarations or expressions that have an error.
func TestDiagnosticHelpScaling(t *testing.T) {
	const n = 512
	for _, tc := range []struct {
		name, code, help string
		source           func(int) string
		maxSteps         int
	}{
		{"names", "E3001", "Did you mean `target`?", wrongCallSource, maxDiagnostics * (n + 256)},
		{"fields", "E4005", "Did you mean `suggestion_target`?", wrongFieldSource, n + 1},
		{"discarded", "E4017", "Write `drop f(x)` if the value is not needed, or give it a name with `let`.", discardedCallSource, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds, steps := diagnosticHelpSteps(t, tc.source(n))
			if ds == nil {
				t.Fatal("missing diagnostic")
			}
			for _, d := range append([]lexer.Diagnostic{ds.Diagnostic}, ds.Rest...) {
				if d.Code != tc.code || d.Help != tc.help {
					t.Fatalf("got %+v, want %s with help %q", d, tc.code, tc.help)
				}
			}
			if steps == 0 && tc.maxSteps != 0 || steps > tc.maxSteps {
				t.Fatalf("help took %d steps, want at most %d", steps, tc.maxSteps)
			}
		})
	}
}

func TestMissingMatchHelpOutsideReport(t *testing.T) {
	var src strings.Builder
	src.WriteString("union Choice {\n    First\n    Second\n}\nfn main() {}\n")
	for i := range maxDiagnostics {
		fmt.Fprintf(&src, "fn bad%d() {\n    print(true + false)\n}\n", i)
	}
	src.WriteString("fn use(x: Choice) {\n    match x {\n        Choice.First {}\n    }\n}\n")
	ds, steps := diagnosticHelpSteps(t, src.String())
	if ds == nil || ds.Code != "E4002" || len(ds.Rest) != maxDiagnostics-1 || ds.More != 1 || steps != 0 {
		t.Fatalf("got %+v with %d help steps, want a full report with no case help work", ds, steps)
	}
}

// 17.1 and 17.3. Later signatures are checked before the bodies whose
// diagnostics fill the report. Each suggestion uses the scope at the error.
func TestDiagnosticHelpReportOrder(t *testing.T) {
	var src strings.Builder
	src.WriteString("union Choice {\n    First\n    Second\n}\nfn main() {}\n")
	for i := range maxDiagnostics {
		switch i % 3 {
		case 0:
			fmt.Fprintf(&src, "fn use%d() {\n    if true {\n        let target = 0\n        print(targte)\n    }\n}\n", i)
		case 1:
			fmt.Fprintf(&src, "fn use%d(x: Choice) {\n    match x {\n        Choice.First {}\n    }\n}\n", i)
		case 2:
			fmt.Fprintf(&src, "fn use%d() {\n    if true {\n        let result = 0\n        value()\n    }\n    let result_2 = 0\n}\n", i)
		}
	}
	src.WriteString("fn value() -> i64 {\n    return 1\n}\n")
	for i := range maxDiagnostics {
		fmt.Fprintf(&src, "fn bad%d(x: Missing) {}\n", i)
	}
	_, ds := analyzeAll(parse(t, src.String()))
	if ds == nil || len(ds.Rest) != maxDiagnostics-1 || ds.More != maxDiagnostics {
		t.Fatalf("wrong diagnostics: %+v", ds)
	}
	help := [3]string{
		"Did you mean `target`?",
		"Write an arm for each missing case: `Second`.",
		"Write `drop f(x)` if the value is not needed, or give it a name with `let`.",
	}
	if ds.Help != help[0] {
		t.Errorf("first help = %q, want %q", ds.Help, help[0])
	}
	for i, d := range ds.Rest {
		if want := help[(i+1)%len(help)]; d.Help != want {
			t.Errorf("diagnostic %d help = %q, want %q", i+2, d.Help, want)
		}
	}
}

func TestNearNameEditLimit(t *testing.T) {
	const src = "fn target() {}\nfn main() {\n    tcrgit()\n}"
	_, ds := analyzeAll(parse(t, src))
	if ds == nil || ds.Code != "E3001" || ds.Help != "" {
		t.Fatalf("two edits in six letters: got %+v, want E3001 without a suggestion", ds)
	}
	frontCase(t, "fn target() {}\nfn main() {\n    ^targit()\n}", "E3001", "Did you mean `target`?")
}
