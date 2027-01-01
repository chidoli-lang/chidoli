package check

import (
	"strings"
	"testing"
)

func TestClearErrorText(t *testing.T) {
	const f = "fn f(x: i64) -> i64 {\n    return x\n}\n"
	const arena = "fn main() {\n    arena mem(64) {\n"
	const end = "\n    }\n}\n"
	cases := []struct{ name, source, code, message, help string }{
		{"operator", inMain("let a: i32 = 1\nlet b: i64 = 2\nlet x = a + @b"), "E4001", "expected i32, found i64", ""},
		{"argument", f + inMain("let a: i32 = 1\nlet x = f(@a)"), "E4001", "expected i64, found i32", ""},
		{"return", "fn f(a: i32) -> i64 {\n    return @a\n}\nfn main() {}\n", "E4001", "expected i64, found i32", ""},
		{"attempt arena", f + inMain("var n = 1\nlet x = attempt(mut @n, f(1))"), "E4001", "expected Arena, found i64", wantAttemptArenaHelp},
		{"arity", f + inMain("let x = @f(1, 2)"), "E4007", "expected 1 argument, got 2 arguments", ""},
		{"field", "struct Player {\n    health: i64\n}\n" + inMain("let p: Player = zeroed()\nprint(p.@heath)"), "E4005", "unknown field heath", "Did you mean `health`?"},
		{"value swap", inMain("let count = 1\nprint(@cuont)"), "E3001", "undefined name cuont", "Did you mean `count`?"},
		{"map", arena + "        var m = @alloc_map(mut mem, 8)" + end, "E4009", "cannot determine allocation type", "Write the type: `var m: Map[K, V] = alloc_map(...)`."},
		{"slice", arena + "        var xs = @alloc_zeroed(mut mem, 3)" + end, "E4009", "cannot determine allocation type", "Write the type: `var xs: []T = alloc_zeroed(...)`."},
		{"generic struct field", "struct Log[T] {\n    items: List[T]\n}\n\n" + arena + "        var t = Log{items: (@alloc_list(mut mem, 8))}" + end, "E4009", "cannot determine allocation type", "Write the type: `var t: Log[...] = Log{...}`."},
		{"generic struct field binding", "struct Log[T] {\n    items: List[T]\n}\n\n" + arena + "        var log = Log{items: @alloc_list(mut mem, 4)}" + end, "E4009", "cannot determine allocation type", "Write the type: `var log: Log[...] = Log{...}`."},
		{"generic slice field binding", "struct Log[T] {\n    items: []T\n}\n\n" + arena + "        let log = (Log{items: @alloc_zeroed(mut mem, 4)})" + end, "E4009", "cannot determine allocation type", "Write the type: `let log: Log[...] = Log{...}`."},
		{"generic pool field binding", "struct World[T] {\n    items: Pool[T]\n}\n\n" + arena + "        var world = World{items: @alloc_pool(mut mem, 8)}" + end, "E4009", "cannot determine allocation type", "Write the type: `var world: World[...] = World{...}`."},
		{"generic struct field type parameter", "struct Log[T] {\n    items: T\n}\n\n" + arena + "        var log = Log{items: @alloc_list(mut mem, 4)}" + end, "E4009", "cannot determine allocation type", ""},
		{"discard", arena + "        var p: Pool[i64] = alloc_pool(mut mem, 1)\n        let h = insert(mut p, 0)\n        let result = 0\n        @remove(mut p, h)" + end, "E4017", "call result cannot be discarded", "Write `drop f(x)` if the value is not needed, or give it a name with `let`."},
		{"discard deferred", f + inMain("defer @f(1)"), "E4017", "call result cannot be discarded", "Write a function without a result that makes the call, and put `defer` before a call of that one."},
		{"discard filled", inMain("@filled(1)"), "E4017", "call result cannot be discarded", "Give the value a name and a type: `let x: T = zeroed()`."},
		{"discard allocation", arena + "        @alloc_zeroed(mut mem, 1)" + end, "E4017", "call result cannot be discarded", "Give the value a name and a type: `let x: T = zeroed()`."},
		{"discard Ok", inMain("@Ok(1)"), "E4017", "call result cannot be discarded", "Give the value a name and a type: `let x: T = zeroed()`."},
		{"discard Err", inMain("@Err(1)"), "E4017", "call result cannot be discarded", "Give the value a name and a type: `let x: T = zeroed()`."},
		{"required help", inMain("let x: f32 = @1"), "E4001", "expected f32, found an integer literal", "Write `1.0` for a float."},
		{"tied", inMain("let cart = 1\nlet cast = 2\nprint(@calt)"), "E3001", "undefined name calt", ""},
		{"later local", inMain("print(@cuont)\nlet count = 1"), "E3001", "undefined name cuont", ""},
		{"later declaration", inMain("@twcie()") + "\nfn twice() {}\n", "E3001", "undefined name twcie", "Did you mean `twice`?"},
		{"later global", inMain("print(@cuont)") + "\nlet count = 1\n", "E3001", "undefined name cuont", "Did you mean `count`?"},
		{"global itself", "let count: i64 = @cuont\nfn main() {}\n", "E3001", "undefined name cuont", ""},
		{"global dependency", "let total: i64 = @cuont\nlet count: i64 = total\nfn main() {}\n", "E3001", "undefined name cuont", ""},
		{"outside scope", inMain("if true {\n    let count = 1\n}\nprint(@cuont)"), "E3001", "undefined name cuont", ""},
		{"wrong callable role", inMain("let count = 1\n@cuont()"), "E3001", "undefined name cuont", ""},
		{"wrong type role", "fn player() {}\n" + inMain("let p: @plyer"), "E3001", "undefined name plyer", ""},
		{"type swap", "struct Player {\n    x: i64\n}\n" + inMain("let p: @Playre"), "E3001", "undefined name Playre", "Did you mean `Player`?"},
		{"function swap", "fn count() {}\n" + inMain("@cuont()"), "E3001", "undefined name cuont", "Did you mean `count`?"},
		{"short name", inMain("let ax = 1\nprint(@az)"), "E3001", "undefined name az", ""},
		{"short swap", inMain("let ax = 1\nprint(@xa)"), "E3001", "undefined name xa", "Did you mean `ax`?"},
		{"column field index", "struct P {\n    health: i64\n}\n" + inMain("let ps: soa [2]P = zeroed()\nprint(ps.@heatlh[0])"), "E4005", "unknown field heatlh", "Did you mean `health`?"},
		{"Some context", inMain("let x: i64 = @Some(1)"), "E4001", "expected i64, found an Option from Some", ""},
		{"array context", inMain("let x: i64 = @[1]"), "E4001", "expected i64, found an array literal", ""},
		{"checked context", inMain("let x: i64 = @checked_add(1, 2)"), "E4001", "expected i64, found an Option from checked_add", ""},
		{"filled context", inMain("let x: i64 = @filled(1)"), "E4001", "expected i64, found an array, lane or mask from filled", ""},
		{"generic literal context", "struct Box[T] {\n    value: T\n}\n" + inMain("let x: i64 = @Box{value: 1}"), "E4001", "expected i64, found Box with type arguments", ""},
		{"allocation context", arena + "        let x: i64 = @alloc_zeroed(mut mem, 10)" + end, "E4001", "expected i64, found []T from alloc_zeroed", ""},
		{"read context", inMain("let data: [1]u8 = zeroed()\nvar at = 0\nlet x: i64 = @read_bytes(data, mut at)"), "E4001", "expected i64, found an Option from read_bytes", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source, at := marked(t, tc.source)
			tree := parse(t, source)
			var previous string
			for run := 0; run < 8; run++ {
				_, d := analyzeAll(tree)
				if d == nil || d.Code != tc.code || d.Position != at || d.Message != tc.message ||
					d.Help != tc.help || len(d.Rest) != 0 || d.More != 0 {
					t.Fatalf("got %+v, want %s at %v with message %q and help %q", d, tc.code, at, tc.message, tc.help)
				}
				if formatted := d.Format("a.chi"); run != 0 && formatted != previous {
					t.Fatalf("diagnostic changed on run %d: %q versus %q", run, formatted, previous)
				} else {
					previous = formatted
				}
			}
		})
	}
}

func TestDiagnosticCutsLongType(t *testing.T) {
	exact := "Long" + strings.Repeat("n", diagnosticTypeLimit-4)
	for _, tc := range []struct{ name, shown string }{
		{exact, exact},
		{exact + "n", exact[:diagnosticTypeLimit-3] + "..."},
	} {
		s := "struct " + tc.name + " {\n    a: i64\n}\n"
		source, at := marked(t, s+inMain("let v: "+tc.name+" = zeroed()\nlet x: i64 = @v"))
		want := "expected i64, found " + tc.shown
		if d := Check(parse(t, source)); d == nil || d.Code != "E4001" || d.Position != at || d.Message != want {
			t.Fatalf("got %+v, want E4001 at %v with message %q", d, at, want)
		}
	}
}

func TestDiagnosticInferenceBindings(t *testing.T) {
	const src = `struct Pair[T, U] {
    first: T
    second: U
}

fn use[T, U](a: T, p: ref Pair[T, U]) {}

fn g[T, U](b: i64, p: ref Pair[T, U]) {
    use(b, @p)
}

fn main() {}
`
	source, at := marked(t, src)
	want := "expected Pair[i64, ?U], found Pair[T, U]"
	if d := Check(parse(t, source)); d == nil || d.Code != "E4001" || d.Position != at || d.Message != want {
		t.Fatalf("got %+v, want E4001 at %v with message %q", d, at, want)
	}
}

func TestFilledWithDoubtfulLength(t *testing.T) {
	const src = `let n: i64 = missing

fn main() {
    arena mem(64) {
        let v: [n]i64 = zeroed()
        var xs = alloc_filled(mut mem, 3, copy(v))
    }
}
`
	checkDiagnostics(t, src, "E3001@1:14")
}
