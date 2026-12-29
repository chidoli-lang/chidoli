package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Rules 32.2–32.4 and 32.8.
const savesExample = `struct Enemy {
    health: i64
}

struct World {
    enemies: Pool[Enemy]
    frame: i64
}

fn show(world: ref World, h: Handle[Enemy]) {
    match get(world.enemies, h) {
        Some(enemy) {
            print(enemy.health)
        }
        None {
            print("gone")
        }
    }
}

fn main() {
    arena storage(576) {
        var world = World{enemies: alloc_pool(mut storage, 8), frame: 0}
        var saves: Saves[World] = alloc_saves(mut storage, world, 2)
        let first = insert(mut world.enemies, Enemy{health: 7})
        save(mut saves, world.frame % 2, world)

        world.frame += 1
        let dead = remove(mut world.enemies, first)
        let second = insert(mut world.enemies, Enemy{health: 9})
        show(world, second)
        show(world, first)

        restore(mut world, saves, 0)
        show(world, first)
        let again = remove(mut world.enemies, first)
        let third = insert(mut world.enemies, Enemy{health: 5})
        show(world, second)
        print(world.frame)
    }
}
`

func TestSavesExample(t *testing.T) {
	runProgram(t, savesExample, "9\ngone\n7\ngone\n0\n", "", "--sanitize")
}

func TestSavesStops(t *testing.T) {
	const other = "var other = World{enemies: alloc_pool(mut storage, 8), frame: 0}\n        "
	for _, tc := range []struct{ arena, count, stmt, code string }{
		{"575", "2", "", "R0503"},
		{"576", "-1", "", "R0501"},
		{"576", "9223372036854775807", "", "R0503"},
		{"576", "2", "restore(mut world, saves, 1)", "R0509"},
		{"576", "2", "restore(mut world, saves, 2)", "R0201"},
		{"576", "2", "save(mut saves, -1, world)", "R0201"},
		{"736", "2", other + "restore(mut other, saves, 0)", "R0510"},
		{"736", "2", other + "restore(mut other, saves, 1)", "R0510"},
		{"736", "2", other + "save(mut saves, 0, other)", "R0510"},
		{"736", "2", other + "restore(mut other, saves, -1)", "R0201"},
		{"160", "0", "restore(mut world, saves, 0)", "R0201"},
		{"160", "0", "save(mut saves, 0, world)", "R0201"},
	} {
		t.Run(tc.code+tc.stmt, func(t *testing.T) {
			t.Parallel()
			src, _, _ := strings.Cut(savesExample, "        let first")
			src = strings.NewReplacer("576", tc.arena, "world, 2)", "world, "+tc.count+")").Replace(src)
			token := "alloc_saves"
			if tc.stmt != "" {
				if tc.count != "0" {
					src += "        save(mut saves, 0, world)\n"
				}
				src += "        " + tc.stmt + "\n"
				token = "save("
				if strings.Contains(tc.stmt, "restore(") {
					token = "restore("
				}
			}
			before := src[:strings.LastIndex(src, token)]
			exe, path := buildProgram(t, src+"    }\n}\n")
			out, err := exec.Command(exe).CombinedOutput()
			want := fmt.Sprintf("stop[%s] %s:%d:%d:", tc.code, path, strings.Count(before, "\n")+1, len(before)-strings.LastIndex(before, "\n"))
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 101 || !strings.HasPrefix(string(out), want) {
				t.Fatalf("got %s (%v), want %s", out, err, want)
			}
		})
	}
}

func TestSavesPools(t *testing.T) {
	const source = `@noalloc
fn back[E](pool: mut Pool[E], saves: ref Saves[Pool[E]]) {
    defer restore(mut pool, saves, 0)
}

fn main() {
    arena a(136) {
        var p: Pool[u8] = alloc_pool(mut a, 3)
        var s: Saves[Pool[u8]] = alloc_saves(mut a, p, 1)
        save(mut s, 0, p)
        for i in 0..4 {
            back(mut p, s)
            let h = insert(mut p, 1)
            print(p.rows.len)
        }
        back(mut p, s)
        let x = insert(mut p, 7)
        let y = insert(mut p, 8)
        let z = insert(mut p, 9)
        let first = remove(mut p, x)
        let second = remove(mut p, y)
        save(mut s, 0, p)
        let u = insert(mut p, 2)
        let v = insert(mut p, 3)
        back(mut p, s)
        assert(handle_at(p, 0) == z)
        let next = insert(mut p, 4)
        assert(next != u)
        assert(next != v)
        assert(p.rows[0] == 9)
    }
    arena a(40) {
        var empty: Pool[u64] = alloc_pool(mut a, 0)
        var s: Saves[Pool[u64]] = alloc_saves(mut a, empty, 1)
        save(mut s, 0, empty)
        back(mut empty, s)
    }
}
`
	runProgram(t, source, "1\n1\n1\n1\n", "", "--sanitize")
	runProgram(t, strings.Replace(source, "136", "135", 1), "", "R0503")
}

// Rules 32.3–32.5. The first pool has a nonzero offset. Each pool's
// generation floor must survive restores through both kinds of saves.
func TestSavesMixed(t *testing.T) {
	runProgram(t, `struct World {
    frame: u8
    a: Pool[u8]
    b: Pool[u16]
    inside: Handle[u8]
    c: Pool[u32]
    d: Pool[u64]
    tail: i64
}

fn main() {
    arena mem(2048) {
        var w = World{
            frame: 1,
            a: alloc_pool(mut mem, 3),
            b: alloc_pool(mut mem, 3),
            inside: zeroed(),
            c: alloc_pool(mut mem, 3),
            d: alloc_pool(mut mem, 3),
            tail: 5,
        }
        var s: Saves[World] = alloc_saves(mut mem, w, 2)
        var one: Saves[Pool[u8]] = alloc_saves(mut mem, w.a, 1)
        w.inside = insert(mut w.a, 11)
        let b = insert(mut w.b, 22)
        let c = insert(mut w.c, 33)
        let d = insert(mut w.d, 44)
        save(mut s, 0, w)
        save(mut one, 0, w.a)
        let first = w.inside
        let dead = remove(mut w.a, first)
        let second = insert(mut w.a, 12)
        w.inside = second
        w.b.rows[0] = 23
        w.c.rows[0] = 34
        w.d.rows[0] = 45
        w.frame = 2
        w.tail = 6
        save(mut s, 1, w)
        restore(mut w.a, one, 0)
        assert(w.inside == second)
        assert(handle_at(w.a, 0) == first)
        let again = remove(mut w.a, first)
        let third = insert(mut w.a, 13)
        assert(third != second)
        restore(mut w, s, 0)
        assert(w.frame == 1 and w.tail == 5)
        assert(w.inside == first and handle_at(w.a, 0) == first)
        assert(w.a.rows[0] == 11 and w.b.rows[0] == 22)
        assert(w.c.rows[0] == 33 and w.d.rows[0] == 44)
        restore(mut w, s, 1)
        assert(w.frame == 2 and w.tail == 6)
        assert(w.inside == second and handle_at(w.a, 0) == second)
        assert(w.a.rows[0] == 12 and w.b.rows[0] == 23)
        assert(w.c.rows[0] == 34 and w.d.rows[0] == 45)
        let gone = remove(mut w.a, second)
        let fourth = insert(mut w.a, 14)
        assert(fourth != third)
    }
}
`, "", "", "--sanitize")
}

// Rule 32.4. Seed used slots directly, then use only real operations.
func TestSavesGenerations(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "saves.c")
	_, path := buildProgram(t, savesExample, "--emit-c", file)
	code, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const harness = `
#undef main
CHD_DEFINE_POOL(test_pool, uint8_t, CHD_POOL_ASSIGN)

int main(int argc, char **argv) {
    if (argc != 2) abort();
    chd_arena a = {malloc(512), 512, 0};
    if (!a.base) abort();
    test_pool p = test_pool_alloc(&a, 3, 1, 1);
    const chd_saved_pool desc = {0, 1};
    const chd_world w = {sizeof p, 1, &desc};
    chd_saves s = chd_alloc_saves(&a, &p, 3, &w, 1, 1);
    if (a.used != 48 + 3 * 88) abort();
    uint8_t x = 7, out;
    chd_save(&s, 0, &p, &w, 1, 1);
    for (uint32_t i = 1; i <= 4; ++i) {
        chd_restore(&p, &s, 0, &w, 1, 1);
        if (test_pool_insert(&p, &x, 1, 1).gen != i) abort();
    }
    chd_handle h = test_pool_handle_at(&p, 0, 1, 1);
    chd_save(&s, 1, &p, &w, 1, 1);
    if (!test_pool_remove(&p, h, &out)) abort();
    chd_save(&s, 2, &p, &w, 1, 1);
    p.slots[0].gen = UINT32_MAX - 2;
    chd_restore(&p, &s, 1, &w, 1, 1);
    chd_restore(&p, &s, 1, &w, 1, 1);
    if (p.low != UINT32_MAX - 2 || !test_pool_remove(&p, h, &out)) abort();
    h = test_pool_insert(&p, &x, 1, 1);
    if (h.gen != UINT32_MAX - 2 || !test_pool_remove(&p, h, &out)) abort();
    h = test_pool_insert(&p, &x, 1, 1);
    if (h.gen != UINT32_MAX - 1) abort();
    if (strcmp(argv[1], "retired") == 0) {
        if (!test_pool_remove(&p, h, &out)) abort();
        if (test_pool_insert(&p, &x, 1, 1).slot != 1) abort();
    }
    chd_restore(&p, &s, 1, &w, 1, 1);
    if (p.low != UINT32_MAX) abort();
    h = test_pool_handle_at(&p, 0, 1, 1);
    if (h.gen != 4 || !test_pool_set(&p, h, &out, &x)) abort();
    chd_save(&s, 1, &p, &w, 1, 1);
    if (!test_pool_remove(&p, h, &out)) abort();
    chd_restore(&p, &s, 1, &w, 1, 1);
    if (!test_pool_get(&p, h, &out) || out != x) abort();
    chd_restore(&p, &s, strcmp(argv[1], "fresh") == 0 ? 0 : 2, &w, 1, 1);
    if (p.low != UINT32_MAX || p.len != 0) abort();
    test_pool_insert(&p, &x, 7, 3);
    abort();
}
`
	testFile(t, file, "#define main chd_test_program\n"+string(code)+harness, 0600)
	exe := filepath.Join(dir, "instrumented")
	var stderr bytes.Buffer
	if _, err := interrupts(nil).compileC(compilerName(), file, exe, true, &stderr); err != nil {
		t.Fatalf("%v: %s", err, &stderr)
	}
	for _, mode := range []string{"fresh", "reuse", "retired"} {
		t.Run(mode, func(t *testing.T) {
			out, err := exec.Command(exe, mode).CombinedOutput()
			checkExit(t, err, 101)
			if !strings.HasPrefix(string(out), "stop[R0506] "+path+":7:3:") {
				t.Fatalf("got %s", out)
			}
		})
	}
}
