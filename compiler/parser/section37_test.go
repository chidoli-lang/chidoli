package parser_test

import "testing"

func TestSection37Syntax(t *testing.T) {
	const helpValue = "A value cannot stand alone. To return it, write `return x`."
	const helpElse = "Write `} else {` or `} else if c {` on one line."
	const helpIs = "`is` stands only in an `if`: `if e is Some(x) {`."
	const helpLogic = "`e is Some(x)` is a whole condition. Write a second `if` around it or inside."
	rejected(t, "fn f(ok: bool) { @drop g()\n}\n", "E2006", "Put each statement on its own line.")
	const drop = "`drop` stands before one call, as in `drop f(x)` or `drop f(x)?`."
	for _, tc := range []struct{ stmt, code, help string }{
		{"if ok @drop g()", "E2004", ""},
		{"for @drop g() {}", "E2004", ""},
		{"drop @h", "E2011", drop},
		{"drop @h is None", "E2011", drop},
		{"drop @(remove(mut p, h))", "E2011", drop},
		{"drop @next(mut at)? + 1", "E2011", drop},
		{"drop remove(mut p, h) @is None", "E2012", helpIs},
		{"drop f(@]", "E2001", ""},
		{"let n = @drop next(mut at)", "E2001", ""},
		{"defer @drop f()", "E2001", "Write a function without a result that makes the call, and put `defer` before a call of that one."},
		{"let r: Result[@]", "E2001", ""},
		{"@Ok", "E2008", helpValue},
		{"@r?", "E2008", helpValue},
		{"@(f(x))?", "E2008", helpValue},
		{"let gone = o @is None", "E2012", helpIs},
		{"for o @is Some(n) {}", "E2012", "Write `for {` with a `match` in it, and `break` in one arm."},
		{"for not (o @is None) {}", "E2012", "Write `for {` with a `match` in it, and `break` in one arm."},
		{"for o\n    @is None {}", "E2012", "Write `for {` with a `match` in it, and `break` in one arm."},
		{"if ok and ok {}\n    let x = o @is None", "E2012", helpIs},
		{"if (o @is None) and ok {}", "E2012", helpLogic},
		{"if (o @is None) or (ok) {}", "E2012", helpLogic},
		{"if o == o @is None and ok {}", "E2012", helpLogic},
		{"if ((o @is None) == (not ok)) {}", "E2012", helpLogic},
		{"if f(o @is None,\n        ok or ok,\n    ) {}", "E2012", helpLogic},
		{"if f(o @is None, S{ok: true}) and ok {}", "E2012", helpLogic},
		{"if f(o @is None, S{}) and ok {}", "E2012", helpLogic},
		{"if (o @is None {\n        let x = ok and ok\n    }", "E2012", helpIs},
		{"if xs[o @is None and ok] {}", "E2012", helpLogic},
		{"if xs[o @is None] and ok {}", "E2012", helpLogic},
		{"if (o @is None) {\n        let x = ok and ok\n    }", "E2012", helpIs},
		{"if (o @is None) {}\n    let x = ok and ok", "E2012", helpIs},
		{"if (o @is None)\n    let x = ok and ok", "E2012", helpIs},
		{"if (o @is None\n    let x = ok and ok", "E2012", helpIs},
		{"if o is None @or ok {}", "E2012", helpLogic},
		{"if not (o @is None) {}", "E2012", helpLogic},
		{"if ok and o @is None {}", "E2012", helpLogic},
		{"if ok and o\n        @is None {}", "E2012", helpLogic},
		{"if not o @is None {}", "E2012", helpLogic},
		{"if o == o @is None {}", "E2012", helpIs},
		{"if o is Some(n) @and n > 0 {}", "E2012", helpLogic},
		{"if ok is None @is None and ok {}", "E2012", helpLogic},
		{"if (not ok) is None @is None {}", "E2012", helpLogic},
		{"if o is @is None and ok {}", "E2012", helpLogic},
		{"if o is Some(x @is None) and ok {}", "E2012", helpLogic},
		{"if o\n    @is None and ok {}", "E2012", helpLogic},
		{"if o is None @is None {}", "E2012", helpIs},
		{"if O is None @is None {\n        let x = ok and ok\n    }", "E2012", helpIs},
		{"if o is None @is None {}\n    let x = ok or ok", "E2012", helpIs},
		{"if o is Some(x @is None {\n        let x = not ok\n    }", "E2012", helpIs},
		{"if o is Some(x @is None\n    let x = not ok", "E2012", helpIs},
		{"if o is None @is None\n    is None and ok {}", "E2012", helpIs},
		{"if ok and ok {\n        let x = o @is None\n    }", "E2012", helpIs},
		{"if o is None {} @else {}", "E2012", "Write `match`, with one arm for each case."},
		{"if o is None {}\n    @else {}", "E2003", helpElse},
		{"if move @a and b is None {}", "E5008", ""},
		{"if move @a + b {}", "E5008", ""},
		{"if move a @{}", "E2001", ""},
		{"let x = move @Ok", "E5008", ""},
		{"if o\n    @is None {}", "E2012", helpIs},
	} {
		t.Run(tc.stmt, func(t *testing.T) { rejected(t, "fn main() {\n    "+tc.stmt+"\n}\n", tc.code, tc.help) })
	}
	accepted(t, "fn f() -> Result[i32] {\n    if true {} else if move o is\n        Some(x) {}\n    return Ok\n}\n")
}
