package cgen

import (
	"fmt"
	"strings"
	"testing"
)

// 14.5, 14.15. Count the C returns that remain after routing through defers.
func TestSharedReturnC(t *testing.T) {
	const start = `fn work(i: i64, input: Result[i64, i64]) -> Result[i64, i64] {
`
	const end = `    return Ok(i)
}

fn main() {
    match work(0, Ok(0)) {
        Ok(value) {
            print(value)
        }
        Err(error) {
            print(error)
        }
    }
}
`
	for _, shape := range []struct{ name, block string }{
		{"is", "    if Some(i) is Some(value) {\n        let ignored = input?\n    }\n"},
		{"match", "    match Some(i) {\n        Some(value) {\n            let ignored = input?\n        }\n        None {}\n    }\n"},
		{"arena", "    arena scratch(8) {\n        let ignored = input?\n    }\n"},
	} {
		for _, sites := range []int{minSharedReturnSites - 1, minSharedReturnSites, 2 * minSharedReturnSites} {
			t.Run(fmt.Sprintf("%s/%d", shape.name, sites), func(t *testing.T) {
				c := translateReturnTest(t, start+strings.Repeat(shape.block, sites)+end)
				// The explicit return at the end is never shared.
				returns, jumps := sites+1, 0
				if sites >= minSharedReturnSites {
					returns, jumps = 2, sites
				}
				if got := strings.Count(c, "return chdt_"); got != returns {
					t.Errorf("got %d C returns, want %d", got, returns)
				}
				if got := strings.Count(c, "goto chdt_R;"); got != jumps {
					t.Errorf("got %d jumps to the return label, want %d", got, jumps)
				}
				label := strings.Index(c, "chdt_R: return chdt_")
				if jumps == 0 && strings.Contains(c, "chdt_R:") {
					t.Error("unused shared return label")
				}
				if jumps != 0 && (label < 0 || label > strings.Index(c, "goto chdt_R;")) {
					t.Error("expected the shared return before its first incoming jump")
				}
			})
		}
	}

	// The function-body defer combines every propagation into one C return.
	c := translateReturnTest(t, start+"    defer print(i)\n"+
		strings.Repeat("    if i == 0 {\n        let ignored = input?\n    }\n", minSharedReturnSites)+end)
	if strings.Contains(c, "chdt_R:") || strings.Count(c, "return chdt_") != 1 {
		t.Error("defer already shares the only C return")
	}
}

// An explicit return has its own temporary, which Clang builds in step.
func TestExplicitReturnsNotSharedC(t *testing.T) {
	for _, question := range []struct {
		text  string
		sites int
	}{{"", 0}, {"    let first = Some(mode)?\n", 1}} {
		var src strings.Builder
		src.WriteString("fn work(mode: i64) -> Option[i64] {\n" + question.text)
		for i := range minSharedReturnSites - 1 {
			fmt.Fprintf(&src, "    if mode == %d {\n        return Some(mode)\n    }\n", i)
		}
		src.WriteString(`    return None
}

fn main() {
    let result = work(0)
}
`)
		c := translateReturnTest(t, src.String())
		if got, want := strings.Count(c, "return chdt_"), minSharedReturnSites+question.sites; got != want || strings.Contains(c, "chdt_R:") {
			t.Errorf("with %d ?: got %d C returns, want %d and no shared return", question.sites, got, want)
		}
	}
}

func TestManyVoidReturnsC(t *testing.T) {
	var src strings.Builder
	src.WriteString("fn main() {\n    let mode = clock_ns()\n")
	for i := range minSharedReturnSites {
		fmt.Fprintf(&src, "    if mode == %d {\n        return\n    }\n", i)
	}
	src.WriteString("}\n")
	if strings.Contains(translateReturnTest(t, src.String()), "chdt_R:") {
		t.Error("void function has a shared result return")
	}
}

func translateReturnTest(t *testing.T, source string) string {
	t.Helper()
	var out strings.Builder
	if _, diagnostic, err := Translate(parse(t, source), "return.chi", false, &out); diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	return out.String()
}
