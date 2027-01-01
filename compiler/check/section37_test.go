package check

import (
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

const declarations37 = `fn check(n: i64) -> Result[bool] {
    if n < 0 {
        return Err(true)
    }
    return Ok
}

fn half(n: i64) -> Result[i64, bool] {
    check(n)?
    return Ok(n / 2)
}

fn add(total: mut i64, amount: i64) {
    total += amount
}

fn number() -> i64 {
    return 1
}

fn main() {}

`

func TestSection37Types(t *testing.T) {
	const header = "fn probe(n: i64, o: Option[i64], ok: bool, r: Result[bool], q: Option[Result[i64]]) -> Result[bool] {\n    "
	for _, tc := range []struct{ body, code, help string }{
		{"drop @print(1)", "E4017", "nothing to drop"},
		{"drop @half(n)", "E4039", "after the call"},
		{"drop @check(n)", "E4039", "without `drop`"},
		{"drop @zeroed()", "E4009", ""},
		{"let x = @Ok", "E4009", ""},
		{"let x: i64 = @Ok", "E4001", ""},
		{"let x: Result[bool] = @Ok(1)", "E4007", "no value on success"},
		{"let x: Result[i64, bool] = @Ok", "E4007", "has a value"},
		{"let x: Result[bool] = @ok_or(o, true)", "E4001", ""},
		{"let x: Result[bool] = @Ok()", "E4007", "no value on success"},
		{"let x: Result[bool] = @Ok(1, 2)", "E4007", "no value on success"},
		{"let x = @Ok()", "E4007", ""},
		{"let x = @Ok(1, 2)", "E4007", ""},
		{"match check(1) {\n        @Ok(x) {}\n        Err(e) {}\n    }", "E4007", "no value on success"},
		{"match half(1) {\n        @Ok {}\n        Err(e) {}\n    }", "E4007", "has a value"},
		{"@half(n)?", "E4017", "drop f(x)?"},
		{"let x = check(n)@?", "E4017", "statement of its own"},
		{"let x = r@?", "E4017", "Write `match`"},
		{"drop check(n)@?", "E4017", "nothing to drop"},
		{"@check(1)", "E4017", "Write `f(x)?`"},
		{"@half(1)", "E4017", "drop f(x)?"},
		{"if @ok is None {}", "E4040", "Only an `Option`"},
		{"if @r is Ok {}", "E4040", "Write `match`"},
		{"if (@ok and ok) is None {}", "E4040", "Only an `Option`"},
		{"if o is @Ok {}", "E4024", ""},
		{"if o is @Some {}", "E4007", ""},
		{"if o is @None(x) {}", "E4007", ""},
		{"if o is Some(x) {\n        @x = 1\n    }", "E5003", ""},
		{"if q is @None {}", "E4039", "other case"},
		{"let x: i64\n    if o is Some(v) {\n        x = v\n    }\n    print(@x)", "E5001", ""},
		{"defer print(check(1)@?)", "E5010", ""},
	} {
		t.Run(tc.body, func(t *testing.T) {
			src, at := marked(t, declarations37+header+tc.body+"\n    return Ok\n}\n")
			_, d := analyzeAll(parse(t, src))
			if d == nil || d.Code != tc.code || d.Position != at || !strings.Contains(d.Help, tc.help) || len(d.Rest) != 0 {
				t.Fatalf("got %+v, want %s at %v with %s", d, tc.code, at, tc.help)
			}
		})
	}
	for _, s := range []string{"fn run() {\n    check(1)@?\n}", "fn run() -> Result[i64] {\n    check(1)@?\n    return Ok\n}"} {
		genericError(t, declarations37+s, "E4028")
	}
}

func TestSection37NestedTry(t *testing.T) {
	genericError(t, "fn a(n: i64) -> Result[bool] {\n    a(a(1)@?)?\n    return Ok\n}\n\nfn main() {}\n", "E4017")
}

func TestSection37ResultFields(t *testing.T) {
	genericError(t, "struct H {\n    n: i64\n}\n\nfn f(l: mut List[u8], h: Result[Handle[H]]) {\n    @append_bytes(mut l, h)\n}\n\nfn main() {}\n", "E4020")
	genericError(t, "fn t[T](h: ref Result[[2]T]) {\n    let x = @h\n}\n\nfn main() {}\n", "E6001")
}

func TestSection37ResultSubstitution(t *testing.T) {
	checkedV003(t, `struct S[T] {
    r: Result[T]
}

fn main() {
    let a: S[u8] = S{r: Err(1)}
    let b: S[bool] = S{r: Err(true)}
}
`)
}

func TestSection37ResultSize(t *testing.T) {
	genericError(t, "struct S[T] {\n    r: Result[[16777213]T]\n}\n\nfn f(s: ref @S[u8]) {}\n\nfn main() {}\n", "E4012")
}

func TestSection37NoAlloc(t *testing.T) {
	for _, tc := range []struct{ result, value, stmt string }{
		{" -> Result[Stop]", " Ok", "^f(x)?"},
		{"", "", "^attempt(mut a, f(x))?"},
		{" -> i64", " x", "drop ^f(x)"},
		{" -> Option[i64]", " None", "if ^f(x) is None {}"},
	} {
		t.Run(tc.stmt, func(t *testing.T) {
			frontCase(t, "fn f(x: i64)"+tc.result+" {\n    arena mem(8) {}\n    return"+tc.value+"\n}\n\n"+
				"@noalloc\nfn g(a: mut Arena, x: i64) -> Result[Stop] {\n    "+tc.stmt+"\n    return Ok\n}\n\nfn main() {}\n", "E5018", "")
		})
	}
}

func TestSection37Attempts(t *testing.T) {
	for _, tc := range []struct{ stmt, code string }{
		{"drop @attempt(mut a, add(mut total, 1))", "E4039"},
		{"drop attempt(mut a, add(mut total, 1))@?", "E4017"},
		{"drop @attempt(mut a, check(total))?", "E4039"},
		{"drop attempt(mut a, @add())", "E4007"},
		{"drop attempt(mut a, add(mut total, @true))", "E4001"},
		{"@attempt(mut a, number())", "E4017"},
	} {
		genericError(t, declarations37+"fn try_add(a: mut Arena, total: mut i64) -> Result[Stop] {\n    "+tc.stmt+"\n    return Ok\n}\n", tc.code)
	}
}

func TestSection37Owners(t *testing.T) {
	for _, tc := range []struct{ body, code string }{
		{"drop @open_file()", "E4039"},
		{"if open_file() is @None {}", "E4039"},
		{"let found = open_file()\n    if @found is Some(file) {}", "E6004"},
		{"let found = open_file()\n    if move found is Some(file) {@}", "E5014"},
		{"let found = open_file()\n    if move found is Some(file) {\n        defer close_file(move file)\n    }\n    if move @found is Some(other) {}", "E5013"},
		{"let file = open_file()?\n    @if probe() is Some(n) {\n        close_file(move file)\n    }", "E5015"},
		{"let found = open_file()\n    @for true {\n        if move found is Some(file) {\n            close_file(move file)\n        }\n    }", "E5015"},
		{"let x: Result[@File] = Ok", "E4020"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			genericError(t, resourceDecls+"fn work() -> Option[i64] {\n    "+tc.body+"\n    return None\n}\n", tc.code)
		})
	}
	for _, stmt := range []string{"close_file(move file)", "defer close_file(move file)\n            continue", "defer close_file(move file)\n            break", "defer close_file(move file)\n            return"} {
		src := resourceDecls + "fn work() {\n    for i in 0..2 {\n        let found = open_file()\n        if move found is Some(file) {\n            " + stmt + "\n        }\n    }\n}\n"
		if d := Check(parse(t, src)); d != nil {
			t.Fatal(d)
		}
	}
}

const waste37 = `fn keep[T](v: T) -> T {
    return copy(v)
}

fn waste[T](v: ref T) {
    drop keep(copy(v))
}

`

func TestSection37Origins(t *testing.T) {
	for _, tc := range []struct{ extra, typ, code string }{
		{"", "Result[i64]", "E4039"},
		{"", "Option[Option[Result[i64, bool]]]", "E4039"},
		{"    let huge: [2]T\n", "Result[[9000000]u8]", "E4012"},
		{"    let a: T\n    let b: T\n    let c: T\n    let d: T\n    let e: T\n", "Result[[15000000]u8]", "E4039"},
	} {
		src := strings.Replace(waste37, "    drop", tc.extra+"    drop", 1) + "fn caller(r: ref " + tc.typ + ") {\n    @waste(r)\n}\n\nfn main() {}\n"
		genericError(t, src, tc.code)
	}
	if d := Check(parse(t, waste37+"fn main() {\n    let n = 1\n    waste(n)\n    let a: [2]Result[i64] = zeroed()\n    waste(a)\n}\n")); d != nil {
		t.Fatal(d)
	}
}

func TestSection37Order(t *testing.T) {
	checkDiagnostics(t, `fn check() -> Result[bool] {
    return Ok
}

fn bad() {
    drop check()
}

fn unknown() {
    if missing is Ok(x) {
        print(x)
    }
}

fn later() {
    check()?
}

fn main() {
    var x: i64
    print(x)
}
`, "E4039@6:10 E3001@10:8 E4028@16:12")
	checkDiagnostics(t, waste37+`fn main() {
    let r: Result[i64] = Ok
    waste(r)
    let x: i64
    print(x)
}
`, "E5001@13:11")
	checkDiagnostics(t, `fn main() {
    let x: Result[bool] = Ok(zeroed())
}
fn bad() {
    let x: Missing = Ok
}
fn other() {
    let x: Missing = Ok(1)
}
`, "E4007@2:27 E3001@5:12 E3001@8:12")
}

func TestSection37GenericNone(t *testing.T) {
	const src = `fn inspect[T](v: ref Option[T]) {
    if copy(v) is None {}
}

fn relay[T](v: ref Option[T]) {
    inspect(v)
    if copy(v) is None {}
}

fn main() {
    let o: Option[Result[i64]] = None
    relay(o)
}
`
	d := Check(parse(t, src))
	if d == nil || d.Code != "E4039" || d.Line != 12 || !strings.Contains(d.Help, "`inspect` on line 2") {
		t.Fatalf("origin: %+v", d)
	}
}

func TestSection37HelpOrder(t *testing.T) {
	const decls = `fn nested() -> Result[Result[bool], bool] {
    return Ok(Ok)
}

fn maybe() -> Option[Result[bool]] {
    return Some(Ok)
}

fn take[T](v: ref T) -> Result[T, bool] {
    return Ok(copy(v))
}

`
	for _, tc := range []struct{ stmt, code, part string }{
		{"@nested()", "E4017", "nothing is lost"},
		{"@maybe()", "E4017", "nothing is lost"},
		{"@ok_or(missing, true)", "E4017", "nothing is lost"},
		{"@attempt()", "E4017", "nothing is lost"},
		{"@keep(1)", "E4017", "If no `Result`"},
		{"@take(1)", "E4017", "nothing is lost"},
		{"defer @check(1)", "E4017", "function without a result"},
		{"defer @attempt()", "E4017", "function without a result"},
		{"defer @ok_or(missing, true)", "E4017", "function without a result"},
		{"defer @zeroed()", "E4017", "function without a result"},
		{"@nested()?", "E4017", "look at it with `match`"},
		{"drop @nested()?", "E4039", "look at the result"},
		{"drop @nested()", "E4039", "look at the result"},
		{"drop @maybe()", "E4039", "look at the result"},
		{"@take(v)?", "E4017", "If no `Result`"},
	} {
		t.Run(tc.stmt, func(t *testing.T) {
			src, at := marked(t, declarations37+waste37+decls+"fn use[T](v: ref T) -> Result[bool] {\n    "+tc.stmt+"\n    return Ok\n}\n")
			d := Check(parse(t, src))
			if d == nil || d.Code != tc.code || d.Position != at || !strings.Contains(d.Help, tc.part) {
				t.Fatalf("got %+v, want %s at %v with %s", d, tc.code, at, tc.part)
			}
		})
	}
	for _, stmt := range []string{"@open_file()", "drop @open_file()?"} {
		src, at := marked(t, resourceDecls+"fn use() -> Option[i64] {\n    "+stmt+"\n    return None\n}\n")
		d := Check(parse(t, src))
		if d == nil || d.Position != at || !strings.Contains(d.Help, "end it") && !strings.Contains(d.Help, "nothing is lost") {
			t.Errorf("%s: %+v", stmt, d)
		}
	}
}

func TestSection37ResultPlacement(t *testing.T) {
	frontCase(t, gameStart+"export \"f\" fn f() -> ^Result[bool] {}", "E4020", "")
	frontCase(t, "extern \"f\" fn f(p: ref ^Result[i64])\nfn main() {}", "E4020", "")
	frontCase(t, "fn f() -> Result[i64] {\n    ^return\n}\nfn main() {}", "E4016", "")
	frontCase(t, "fn f() -> Result[i64] {^}\nfn main() {}", "E5005", "")
	frontCase(t, "fn f() -> Result[i64] {\n    let x: Result[i64, bool] = Ok(1)\n    return ^x\n}\nfn main() {}", "E4001", "")
	frontCase(t, "let r: Result[bool] = Ok\nlet x = r^?\nfn main() {}", "E7002", "")
}

func TestSection37Layout(t *testing.T) {
	const src = `struct Box[T] {
    value: T
}

fn main() {
    let a: Box[Result[i64]] = zeroed()
    let b: Result[[2]u8] = Ok
    let c = copy(b)
}
`
	tokens, d := lexer.Scan([]byte(src))
	if d != nil {
		t.Fatal(d)
	}
	notes, ds := Notices(parse(t, src), tokens, false, true)
	if ds != nil || len(notes) != 3 || notes[0].Text != "struct Box[Result[i64]]: size 16, alignment 8, padding 0" || notes[2].Text != "copy of 8 bytes" {
		t.Fatalf("layout: %+v, %+v", notes, ds)
	}
}

// Rule 37.3 puts bare Ok in the first inference pass (24.4).
func TestSection37OkInference(t *testing.T) {
	const prefix = "fn pair[T](a: ref T, b: ref T) {}\n\nfn main() {\n    let r: Result[i64] = Ok\n    "
	genericError(t, prefix+"pair(@Ok, r)\n}\n", "E4009")
	if d := Check(parse(t, prefix+"pair(r, Ok)\n}\n")); d != nil {
		t.Fatal(d)
	}
}
