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
		{"drop @h? x", "E2011", help},
		{"drop @not h? x", "E2011", help},
		{"drop @(h)? x", "E2011", help},
		{"drop @h?[0]", "E2011", help},
		{"drop @a + b? x", "E2011", help},
		{"drop f()? @x", "E2001", "There is no ternary operator. Use `select(c, a, b)` or `if`."},
		{"drop (h? @x)", "E2001", "There is no ternary operator. Use `select(c, a, b)` or `if`."},
		{"drop f(a[0]@(1))", "E2001", "A call has no types in brackets; they follow from the arguments."},
		{"drop a[1 + @](1)", "E2001", ""},
	} {
		t.Run(tc.stmt, func(t *testing.T) {
			rejected(t, "fn main() {\n    "+tc.stmt+"\n}\n", tc.code, tc.help)
		})
	}
}

func TestErrorPlacesModeOperandShape(t *testing.T) {
	for _, stmt := range []string{
		"f(mut @a? b)",
		"f(mut @(a)[0](1))",
		"f(mut @g()[0](1))",
		"return move @a? b",
		"f(move @a?[0])",
		"return move @a[0](1)",
		"return move @-a[0](1)",
		"f(move @a[0](1))",
		"let x = move @a[0](1)",
		"match move @a[0](1) {}",
		"if move @a? b {}",
		"if move @a[0](1) is None {}",
	} {
		t.Run(stmt, func(t *testing.T) {
			rejected(t, "fn main() {\n    "+stmt+"\n}\n", "E5008", "")
		})
	}
	for _, stmt := range []string{
		"f(move a @b)",
		"f(mut (a?@[0]))",
		"return move (a?@[0])",
	} {
		t.Run(stmt, func(t *testing.T) {
			rejected(t, "fn main() {\n    "+stmt+"\n}\n", "E2001", "")
		})
	}
}

func TestErrorPlacesHeaderOperands(t *testing.T) {
	// The first brace opens the body. Its first item must begin a new line.
	for _, tc := range []struct{ stmt, help string }{
		{"if not Key{@id: 1} {}", "Put each statement on its own line."},
		{"match move Key{@id: 1} {}", ""},
	} {
		t.Run(tc.stmt, func(t *testing.T) {
			rejected(t, "fn main() {\n    "+tc.stmt+"\n}\n", "E2006", tc.help)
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
