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
		{"attempt arena", f + inMain("var n = 1\nlet x = attempt(mut @n, f(1))"), "E4001", "expected Arena, found i64", ""},
		{"arity", f + inMain("let x = @f(1, 2)"), "E4007", "expected 1 argument, got 2 arguments", ""},
		{"field", "struct Player {\n    health: i64\n}\n" + inMain("let p: Player = zeroed()\nprint(p.@heath)"), "E4005", "unknown field heath", "Did you mean `health`?"},
		{"value swap", inMain("let count = 1\nprint(@cuont)"), "E3001", "undefined name cuont", "Did you mean `count`?"},
		{"filled", arena + "        var xs = @alloc_filled(mut mem, 10, 0)" + end, "E4009", "cannot determine allocation type", "Write the type: `var xs: []i64 = alloc_filled(...)`."},
		{"filled typed", arena + "        let value: i32 = 0\n        let xs = @alloc_filled(mut mem, 1, value)" + end, "E4009", "cannot determine allocation type", "Write the type: `let xs: []i32 = alloc_filled(...)`."},
		{"map", arena + "        var m = @alloc_map(mut mem, 8)" + end, "E4009", "cannot determine allocation type", "Write the type: `var m: Map[K, V] = alloc_map(...)`."},
		{"discard", arena + "        var p: Pool[i64] = alloc_pool(mut mem, 1)\n        let h = insert(mut p, 0)\n        @remove(mut p, h)" + end, "E4017", "call result cannot be discarded", "Bind the result: `let old = remove(...)`."},
		{"required help", inMain("let x: f32 = @1"), "E4001", "expected f32, found an integer literal", "Write `1.0` for a float."},
		{"required attempt help", "fn f() {}\n" + arena + "        let x = attempt(mut mem, @f())" + end, "E4017", "call does not return a value", "Give the function a result, such as the number of rows that it changed."},
		{"tied", inMain("let cart = 1\nlet cast = 2\nprint(@calt)"), "E3001", "undefined name calt", ""},
		{"later local", inMain("print(@cuont)\nlet count = 1"), "E3001", "undefined name cuont", ""},
		{"later declaration", inMain("@twcie()") + "\nfn twice() {}\n", "E3001", "undefined name twcie", ""},
		{"outside scope", inMain("if true {\n    let count = 1\n}\nprint(@cuont)"), "E3001", "undefined name cuont", ""},
		{"wrong callable role", inMain("let count = 1\n@cuont()"), "E3001", "undefined name cuont", ""},
		{"wrong type role", "fn player() {}\n" + inMain("let p: @plyer"), "E3001", "undefined name plyer", ""},
		{"type swap", "struct Player {\n    x: i64\n}\n" + inMain("let p: @Playre"), "E3001", "undefined name Playre", "Did you mean `Player`?"},
		{"function swap", "fn count() {}\n" + inMain("@cuont()"), "E3001", "undefined name cuont", "Did you mean `count`?"},
		{"short name", inMain("let ax = 1\nprint(@az)"), "E3001", "undefined name az", ""},
		{"short swap", inMain("let ax = 1\nprint(@xa)"), "E3001", "undefined name xa", "Did you mean `ax`?"},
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
	name := "Long" + strings.Repeat("Name", 38)
	s := "struct " + name + " {\n    a: i64\n}\n"
	source, at := marked(t, s+inMain("let v: "+name+" = zeroed()\nlet x: i64 = @v"))
	want := "expected i64, found " + name[:diagnosticTypeLimit-3] + "..."
	if d := Check(parse(t, source)); d == nil || d.Code != "E4001" || d.Position != at || d.Message != want {
		t.Fatalf("got %+v, want E4001 at %v with message %q", d, at, want)
	}
}
