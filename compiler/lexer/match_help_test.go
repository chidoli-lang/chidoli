package lexer

import (
	"strings"
	"testing"
)

func TestMatchPlaceholderHelp(t *testing.T) {
	const help = "Chidoli has no `_`. Write out each case and give each value a name."
	for _, tc := range []struct{ body, help string }{
		{"match v {\n        @_ {\n        }\n    }", help},
		{"match v {\n        Ok(@_) {}\n    }", help},
		{"match v {\n        Err(e) {}\n        Ok(@_) {}\n    }", help},
		{"match v {\n        Example.@_ {}\n    }", help},
		{"match v {\n        Ok(v) {\n            print(@_)\n        }\n    }", ""},
		{"match v {\n        Ok(@_ignored) {}\n    }", ""},
		{"print(@_)", ""},
		{"let @_ = 1", ""},
		{"match v\n    {\n        @_ {}\n    }", ""},
		{"let x = match v {\n        @_ {}\n    }", ""},
	} {
		t.Run(tc.body, func(t *testing.T) {
			source := "fn main() {\n    " + tc.body + "\n}\n"
			before, after, _ := strings.Cut(source, "@")
			line := strings.Count(before, "\n") + 1
			column := len(before) - strings.LastIndexByte(before, '\n')
			_, d := Scan([]byte(before + after))
			if d == nil || d.Code != "E1001" || int(d.Line) != line || int(d.Column) != column || d.Help != tc.help {
				t.Fatalf("got %+v, want E1001 at %d:%d with help %q", d, line, column, tc.help)
			}
		})
	}
}
