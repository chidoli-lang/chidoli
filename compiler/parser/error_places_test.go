package parser_test

import "testing"

func TestErrorPlacesDropCallShape(t *testing.T) {
	const help = "`drop` stands before one call, as in `drop f(x)` or `drop f(x)?`."
	for _, tc := range []struct{ stmt, code, help string }{
		{"drop @a[0](1)", "E2011", help},
		{"drop @(a)(1)", "E2011", help},
		{"drop f()@(1)", "E2001", ""},
		{"drop @f()[0](1)", "E2011", help},
		{"drop @a + b[0](1)", "E2011", help},
		{"drop f(a[0]@(1))", "E2001", "A call has no types in brackets; they follow from the arguments."},
		{"drop a[1 + @](1)", "E2001", ""},
	} {
		t.Run(tc.stmt, func(t *testing.T) {
			rejected(t, "fn main() {\n    "+tc.stmt+"\n}\n", tc.code, tc.help)
		})
	}
}

func TestErrorPlacesDeferReceiver(t *testing.T) {
	for _, tc := range []struct{ stmt, code, help string }{
		{"defer p@[defer].f()", "E2001", ""},
		{"defer g@[1 + ].f()", "E2001", ""},
		{"defer p@[0]", "E2001", ""},
		{"defer p[0]@.f()", "E2002", "There is no method syntax. Write `f(x, ...)`."},
		{"defer @(g[1 + ]).f()", "E2001", ""},
	} {
		t.Run(tc.stmt, func(t *testing.T) {
			rejected(t, "fn main() {\n    "+tc.stmt+"\n}\n", tc.code, tc.help)
		})
	}
}
