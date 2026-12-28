package check

import (
	"fmt"
	"strings"
	"testing"
)

// Rules 32.1, 32.2, 32.5, 32.6 and 32.8.
func TestSaves(t *testing.T) {
	const world = `struct World {
    enemies: Pool[i64]
    frame: i64
    shots: Pool[u8]
}

`
	const probe = `fn probe(world: mut World, saves: mut Saves[World], one: ref Saves[Pool[i64]], old: ref Saves[Pool[u8]], storage: mut Arena, i: u8) {
    var n: i64 = 0
    `
	const loop = "for j in 0..world.enemies.rows.len {\n        "
	const end = "\n    }"
	for _, tc := range []struct{ src, code string }{
		{"fn keep(saves: mut Saves[World], world: ref World) {}", ""},
		{"fn back[E](pool: mut Pool[E], saves: ref Saves[Pool[E]]) {\n    restore(mut pool, saves, 0)\n}", ""},
		{"fn f(s: ref Saves[@i64]) {}", "E4020"},
		{"fn f(s: ref Saves[@List[i64]]) {}", "E4020"},
		{"fn f[T](s: ref Saves[@T]) {}", "E4020"},
		{"struct Bad {\n    saves: @Saves[World]\n}", "E4020"},
		{"fn make() -> @Saves[World] {}", "E4020"},
		{"fn f(saves: @Saves[World]) {}", "E4020"},
		{"fn f(s: ref Option[@Saves[World]]) {}", "E4020"},
		{"extern \"keep\" fn keep(s: ref @Saves[World])", "E4020"},
		{"var @s: Saves[World]", "E4022"},
		{"let other = @saves", "E6003"},
		{"@saves = alloc_saves(mut storage, world, 1)", "E5003"},
		{"let x = saves.@len", "E4005"},
		{"let x = saves@[0]", "E4006"},
		{"save(@saves, 0, world)", "E4021"},
		{"restore(@world, saves, 0)", "E4021"},
		{"save(mut @n, 0, world)", "E4001"},
		{"restore(mut @n, saves, 0)", "E4001"},
		{"fn f(m: mut Map[u8, u8], s: ref Saves[World]) {\n    restore(mut @m, s, 0)\n}", "E4001"},
		{"save(mut saves, 0, @world.enemies)", "E4001"},
		{"restore(mut world, @one, 0)", "E4001"},
		{"save(mut saves, @0.5, world)", "E4001"},
		{"save(mut saves, @true, world)", "E4001"},
		{"let x = @save(mut saves, 0, world)", "E4017"},
		{"let x = @restore(mut world, saves, 0)", "E4017"},
		{"@alloc_saves(mut storage, world, 2)", "E4017"},
		{"let s = @alloc_saves(mut storage, world, 2)", "E4009"},
		{"let s: i64 = @alloc_saves(mut storage, world, 2)", "E4001"},
		{"let s: Saves[World] = alloc_saves(mut storage, world, @i)", "E4001"},
		{"let w = World{enemies: alloc_pool(mut storage, 1), frame: 0, shots: alloc_pool(mut storage, 1)}\n    restore(mut @w, saves, 0)", "E5003"},
		{"fn keep(saves: ref Saves[World], world: ref World) {\n    save(mut @saves, 0, world)\n}", "E5003"},
		{"save(mut saves, world.frame % 2, world)", ""},
		{"restore(@mut world, saves, world.frame % 2)", "E5009"},
		{"restore(mut world, saves, i + 1)", ""},
		{loop + "save(mut saves, 0, world)\n        restore(mut world.shots, old, 0)" + end, ""},
		{loop + "restore(@mut world, saves, 0)" + end, "E5011"},
		{loop + "defer restore(@mut world, saves, 0)" + end, "E5011"},
		{loop + "restore(@mut world.enemies, one, 0)" + end, "E5011"},
		{"fn f(s: ref [1]@Saves[World]) {}", "E4020"},
		{"fn f(s: ref Pool[@Saves[World]]) {}", "E4020"},
		{"fn f(s: ref Map[u8, @Saves[World]]) {}", "E4020"},
		{"fn f(s: ref List[@Saves[World]]) {}", "E4020"},
		{"fn f(s: ref Saves[@Arena]) {}", "E4020"},
		{"fn f(s: ref Saves[@Saves[World]]) {}", "E4020"},
		{"fn f(a: mut Arena, p: ref Pool[u8], s: mut Saves[Pool[u8]]) {\n    arena nested(1024) {\n        @s = alloc_saves(mut nested, p, 1)\n    }\n}", "E5003"},
		{"fn f(s: mut Saves[World], w: ref World) {\n    defer save(mut s, w.frame, w)\n}", ""},
		{"restore(mut world.enemies, one, world.frame)", ""},
		{"restore(@mut world.enemies, one, world.enemies.rows.len)", "E5009"},
		{"fn @append_bytes() {}", "E3002"},
		{"fn @read_bytes() {}", "E3002"},
	} {
		t.Run(tc.src, func(t *testing.T) {
			src := tc.src
			if !strings.HasPrefix(src, "fn ") && !strings.HasPrefix(src, "struct ") && !strings.HasPrefix(src, "extern ") {
				src = probe + src + "\n}"
			}
			src = world + src + "\n\nfn main() {}\n"
			if tc.code == "" {
				if d := Check(parse(t, src)); d != nil {
					t.Fatal(d)
				}
				return
			}
			src, at := marked(t, src)
			d := Check(parse(t, src))
			if d == nil || d.Code != tc.code || d.Position != at {
				t.Fatalf("got %+v, want %s at %v", d, tc.code, at)
			}
			if (tc.code == "E5011" || tc.code == "E5009" || tc.code == "E4022" || tc.code == "E6003" || strings.Contains(tc.src, "Saves[@")) && d.Help == "" {
				t.Fatal("missing help")
			}
		})
	}
}

// Rule 32.8 specializes the 8.7 help when the index uses the world.
func TestRestoreOverlapHelp(t *testing.T) {
	const general = "Nothing else in the statement may use what is passed as `mut`. Bind the value with `let` first, or pass the whole and the indices: `f(mut a, i, j)`."
	for _, tc := range []struct{ args, help string }{
		{"s, w.rows.len", "Bind the index with `let` first."},
		{"alloc_saves(mut x, w, 1), 0", general},
	} {
		t.Run(tc.args, func(t *testing.T) {
			src := "fn f(w: mut Pool[u8], s: ref Saves[Pool[u8]], x: mut Arena) {\n    restore(@mut w, " + tc.args + ")\n}\n\nfn main() {}\n"
			src, at := marked(t, src)
			d := Check(parse(t, src))
			if d == nil || d.Code != "E5009" || d.Position != at || d.Help != tc.help {
				t.Fatalf("got %+v, want E5009 at %v with help %q", d, at, tc.help)
			}
		})
	}
}

// Rule 11.3 counts the Saves value twice, as a binding and a call result.
func TestSavesFrameLimit(t *testing.T) {
	const base = 256 + 2*16 + 2*32 + 2*16 + 8
	const part = 16 * 1024 * 1024
	for _, extra := range []int{0, 1} {
		t.Run(fmt.Sprint(extra), func(t *testing.T) {
			src := fmt.Sprintf(`fn f(storage: mut Arena, world: ref Pool[u8]) {
    let a: [%d]u8
    let b: [%d]u8
    let c: [%d]u8
    let d: [%d]u8
    let saved: Saves[Pool[u8]] = alloc_saves(mut storage, world, 1)
}

fn main() {}
`, part, part, part, stackBudget-3*part-base+extra)
			if extra == 0 {
				checkedV003(t, src)
			} else {
				checkDiagnostics(t, src, "E4019@1:4")
			}
		})
	}
}

func TestSavesNoAlloc(t *testing.T) {
	const src = `@noalloc
fn keep(s: mut Saves[Pool[u8]], p: mut Pool[u8], a: mut Arena) {
    save(mut s, 0, p)
    restore(mut p, s, 0)
    let old: Saves[Pool[u8]] = alloc_saves(mut a, p, 0)
}

fn main() {}
`
	d := Check(parse(t, src))
	if d == nil || d.Code != "E5018" || d.Line != 5 || d.Column != 32 {
		t.Fatalf("got %+v, want E5018 at alloc_saves", d)
	}
}
