package parser_test

import (
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/lexer"
	"github.com/chidoli-lang/chidoli/compiler/parser"
)

func TestParallelSyntaxPriority(t *testing.T) {
	const head = "fn main() {\n    parallel p in parts(2, 1) {\n"
	const tail = "\n    }\n}\n"
	const badBlock = "Write a function that does the work of one part, and call only that."
	const badArgument = "Do it before the statement, with `let`, or in the function."
	for _, test := range []struct{ body, code, help string }{
		{"        take((@f()))", "E2013", badArgument},
		{"        take(Choice.Some(@f()))", "E2013", badArgument},
		{"        take(f(), mut @(xs)[p])", "E5008", ""},
		{"        take(mut xs[f() + @])", "E2001", ""},
		{"        take(f(), 0 < 1 @< 2)", "E2005", ""},
		{"        take(@f())\n        take(0 < 1 < 2)", "E2013", badArgument},
		{"        @let x = f()\n        take(0 < 1 < 2)", "E2013", badBlock},
		{"        parallel q in parts(1, 1) {\n            take(0 < 1 @< 2)\n        }", "E2005", ""},
	} {
		t.Run(test.body, func(t *testing.T) {
			rejected(t, head+test.body+tail, test.code, test.help)
		})
	}
}

// A case_value of 3.6 is no call.
func TestParallelTakesCaseValue(t *testing.T) {
	accepted(t, "fn main() {\n    parallel p in parts(2, 1) {\n        take(Choice.Some(p.start), Choice.None)\n    }\n}\n")
}

func TestParallelLimits(t *testing.T) {
	const head = "fn main() {\n    parallel p in parts(2, 1) {\n"
	const tail = "\n    }\n}\n"
	rejected(t, head+"        take(f(), "+strings.Repeat("- ", 256)+"@- 0)"+tail, "E9001", "")
	atLimit := head + "        take(" + strings.Repeat("(", 253)
	_, limit := lexer.Scan([]byte(atLimit + "(0" + strings.Repeat(")", 255) + tail))
	want := lexer.Position{Line: 3, Column: 267}
	if limit == nil || limit.Code != "E9001" || limit.Position != want {
		t.Fatalf("expected bracket limit at %v, got %v", want, limit)
	}

	accepted(t, "fn main() {\n"+strings.Repeat("if true {\n", 253)+
		"parallel p in parts(2, 1) {\n    take()\n}\n"+strings.Repeat("}\n", 254))
	// The function and the surrounding blocks are still open in the header.
	source := "fn main() {\n" + strings.Repeat("if true {\n", 254) +
		"parallel p in parts(2, 1) {\n    take\n}\n" + strings.Repeat("}\n", 255)
	tokens, diag := lexer.Scan([]byte(source))
	if diag != nil {
		t.Fatal(diag)
	}
	if _, diag := parser.Parse(tokens); diag == nil || diag.Code != "E2008" {
		t.Fatalf("expected expression-statement error at the bracket limit, got %v", diag)
	}
}
