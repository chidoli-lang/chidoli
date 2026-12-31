package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestSection37Examples(t *testing.T) {
	t.Run("37.4", func(t *testing.T) {
		runAttempts(t, `fn check(n: i64) -> Result[bool] {
    if n < 0 {
        return Err(true)
    }
    return Ok
}

fn half(n: i64) -> Result[i64, bool] {
    check(n)?
    return Ok(n / 2)
}

fn halves(n: i64) -> Result[bool] {
    drop half(n)?
    print(n / 2)
    return Ok
}

fn show(r: Result[bool]) {
    match r {
        Ok {}
        Err(e) {
            print(e)
        }
    }
}

fn main() {
    show(halves(3))
    show(halves(-3))
    print(7)
}
`, "1\ntrue\n7\n", 0)
	})
	t.Run("37.5", func(t *testing.T) {
		runAttempts(t, `struct Enemy {
    health: i64
}

fn check(enemy: Enemy) -> Result[i64] {
    if enemy.health > 100 {
        return Err(enemy.health)
    }
    return Ok
}

fn enter(enemies: mut Pool[Enemy], enemy: Enemy) -> Result[i64] {
    check(enemy)?
    drop insert(mut enemies, enemy)
    return Ok
}

fn hit(enemies: mut Pool[Enemy], h: Handle[Enemy]) {
    if get(enemies, h) is Some(enemy) {
        if enemy.health <= 1 {
            drop remove(mut enemies, h)
        } else {
            drop set(mut enemies, h, Enemy{health: enemy.health - 1})
        }
    }
}

fn main() {
    arena world(4096) {
        var enemies: Pool[Enemy] = alloc_pool(mut world, 4)
        match enter(mut enemies, Enemy{health: 2}) {
            Ok {}
            Err(health) {
                print(health)
            }
        }
        let h = handle_at(enemies, 0)
        hit(mut enemies, h)
        hit(mut enemies, h)
        if get(enemies, h) is None {
            print("gone")
        }
        match enter(mut enemies, Enemy{health: 900}) {
            Ok {}
            Err(health) {
                print(health)
            }
        }
    }
}
`, "gone\n900\n", 0)
	})
	t.Run("37.6", func(t *testing.T) {
		runAttempts(t, `fn add(total: mut i64, amount: i64) {
    total += amount
}

fn try_add(a: mut Arena, total: mut i64, amount: i64) -> Result[i64, Stop] {
    attempt(mut a, add(mut total, amount))?
    return Ok(total)
}

fn show(r: Result[i64, Stop]) {
    match r {
        Ok(total) {
            print(total)
        }
        Err(stop) {
            print(stop.code)
        }
    }
}

fn main() {
    arena room(8) {
        var total: i64 = 1
        show(try_add(mut room, mut total, 2))
        show(try_add(mut room, mut total, 9223372036854775807))
        print(total)
    }
}
`, "3\n101\n3\n", 0, "R0101:2:11")
	})
}

func TestSection37Modules(t *testing.T) {
	const helper = `pub fn check() -> Result[bool] {
    return Ok
}

pub fn keep[T](v: T) -> T {
    return copy(v)
}

pub fn waste[T](v: ref T) {
    drop keep(copy(v))
}

pub union Other {
    Yes
}
`
	path := writeModules(t, map[string]string{"helper": helper})
	for _, tc := range []struct{ stmt, where, help string }{
		{"drop helper.check()", "E4039", "4:17:"},
		{"let r = helper.check()\n    helper.waste(r)", "E4039", "helper.waste` on line 10"},
		{"if helper.check() is Ok {}", "E4040", "4:8:"},
		{"if Some(1) is helper.Other.Yes {}", "E4024", "4:19:"},
		{"if Some(1) is helper.Missing {}", "E3001", "4:26:"},
		{"let r = helper.check()\n    drop helper.keep(1)", "", ""},
	} {
		var out, err bytes.Buffer
		src := "import helper\n\nfn main() {\n    " + tc.stmt + "\n}\n"
		status := checkSource(options{source: path, layout: true}, []byte(src), &out, &err)
		if (tc.where == "") != (status == 0) || !strings.Contains(err.String(), tc.where) || !strings.Contains(err.String(), tc.help) {
			t.Errorf("%s: %d %s", tc.stmt, status, &err)
		}
	}
}

func TestSection37SingleEvaluation(t *testing.T) {
	runAttempts(t, `fn next(at: mut i64) -> Option[i64] {
    at += 1
    return Some(at)
}

fn number() -> i64 {
    print(2)
    return 4
}

fn empty() {}

fn try_it(a: mut Arena) -> Result[Stop] {
    attempt(mut a, empty())?
    drop attempt(mut a, number())?
    return Ok
}

fn main() {
    var at = 0
    if false {} else if next(mut at) is Some(x) {
        print(x)
    }
    print(at)
    var o = Some(7)
    if o is Some(value) {
        o = None
        print(value)
    }
    if o is None {
        print(0)
    }
    arena room(8) {
        match try_it(mut room) {
            Ok {}
            Err(stop) {
                print(stop.code)
            }
        }
    }
}
`, "1\n1\n7\n0\n2\n", 0)
}

func TestSection37Resource(t *testing.T) {
	linkDir(t)
	testFile(t, "file.c", `#include <stdint.h>
#include <stdlib.h>
struct File { int live; };
static struct File f;
struct File *open_file(const uint8_t *path, int64_t n) {
    if (f.live) abort();
    if (!n) return 0;
    f.live = 1;
    return &f;
}
void close_file(struct File *file) {
    if (file != &f || !f.live) abort();
    f.live = 0;
}
`, 0600)
	const source = `resource File

extern "open_file" fn open_file(path: ref str) -> Option[File]

extern "close_file" fn close_file(file: move File)

fn touch(path: ref str) {
    if open_file(path) is Some(file) {
        close_file(move file)
    }
}

fn main() {
    touch("a")
    for i in 0..2 {
        let found = open_file("b")
        if move found is Some(file) {
            defer close_file(move file)
            continue
        }
    }
    touch("")
}
`
	runProgram(t, source, "", "", "--link", "file.c")
	runProgram(t, source, "", "", "--link", "file.c", "--sanitize")
}

func TestSection37Bytes(t *testing.T) {
	const source = `let good: Result[i64] = Ok

let bad: Result[i64] = Err(9)

fn check[T](r: ref Result[T]) -> Result[T] {
    return copy(r)
}

fn main() {
    arena room(1024) {
        var data: List[u8] = alloc_list(mut room, 64)
        append_bytes(mut data, good)
        append_bytes(mut data, bad)
        var at = 0
        for i in 0..2 {
            let next: Option[Result[i64]] = read_bytes(data, mut at)
            if next is Some(r) {
                match check(r) {
                    Ok {
                        print(0)
                    }
                    Err(e) {
                        print(e)
                    }
                }
            }
        }
    }
}
`
	runAttempts(t, source, "0\n9\n", 0)
}

func TestSection37GenericPropagation(t *testing.T) {
	runAttempts(t, `fn f[T](x: ref Option[T]) -> Result[bool] {
    if copy(x) is None {
        return Err(false)
    }
    return Ok
}

fn pass[T](x: ref Option[T]) -> Result[bool] {
    f(x)?
    return Ok
}

fn show(r: Result[bool]) {
    match r {
        Ok {
            print(true)
        }
        Err(e) {
            print(e)
        }
    }
}

fn g[T](v: ref T) {
    print(7)
}

fn run[T](a: mut Arena, v: ref T) -> Result[Stop] {
    attempt(mut a, g(v))?
    return Ok
}

fn main() {
    let n: Option[i64] = Some(1)
    let b: Option[bool] = Some(false)
    let no_n: Option[i64] = None
    let no_b: Option[bool] = None
    show(pass(n))
    show(pass(no_n))
    show(pass(no_b))
    show(pass(b))
    arena room(4096) {
        match run(mut room, n) {
            Ok {
                print(8)
            }
            Err(s) {
                print(s.code)
            }
        }
    }
}
`, "true\nfalse\nfalse\ntrue\n7\n8\n", 0)
}
