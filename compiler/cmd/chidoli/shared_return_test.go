package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 14.5, 14.13, 14.15 and 26.7. Exercise the shared return after each
// cleanup path, including a deferred move of a resource.
func TestSharedReturnEffects(t *testing.T) {
	linkDir(t)
	testFile(t, "shared.c", `#include <stdbool.h>
#include <stddef.h>

struct Item { bool live; };
static struct Item item;

struct Item *take_shared(void) {
    if (item.live) return NULL;
    item.live = true;
    return &item;
}
void release_shared(struct Item *p) { p->live = false; }
bool shared_live(void) { return item.live; }
`, 0600)
	var src strings.Builder
	src.WriteString(`resource Item

extern "take_shared" fn take_shared() -> Option[Item]

extern "release_shared" fn release_shared(item: move Item)

extern "shared_live" fn shared_live() -> bool

fn report_resource() {
    print(shared_live())
}

fn check(n: i64) -> Result[i64, i64] {
    if n < 0 {
        return Err(0 - n)
    }
    return Ok(n)
}

fn read(xs: ref []i64) {
    arena scratch(8) {
        let ys: []i64 = alloc_filled(mut scratch, 1, 99)
        print(xs[0])
    }
}

fn full() {
    arena all(1073741824) {}
}

fn replace(n: mut i64) {
    n = 99
    print(n)
}

fn work(mode: i64) -> Result[i64, i64] {
`)
	for i := range 300 {
		fmt.Fprintf(&src, "    if mode == %d {\n        drop check(mode)?\n    }\n", 1000+i)
	}
	src.WriteString(`    if Some(mode) is Some(value) {
        if value == 0 {
            drop check(-11)?
        }
    }
    match Some(mode) {
        Some(value) {
            if value == 1 {
                drop check(-12)?
            }
        }
        None {}
    }
    if mode == 2 {
        arena direct(8) {
            drop check(-13)?
        }
    }
    if mode == 3 {
        defer full()
        defer print(30)
        arena a(8) {
            let xs: []i64 = alloc_filled(mut a, 1, 31)
            defer read(xs)
            let item = ok_or(take_shared(), 90)?
            defer report_resource()
            defer release_shared(move item)
            match Some(mode) {
                Some(value) {
                    defer print(value)
                    drop check(-14)?
                }
                None {}
            }
        }
    }

    for i in 0..3 {
        defer print(20 + i)
        if i == 0 {
            continue
        }
        if i == 1 {
            break
        }
        print(90)
    }
    var value = 15
    defer replace(mut value)
    return Ok(value)
}

fn void_work(mode: i64) {
    defer print(60)
    if mode == 0 {
        return
    }
    print(61)
}

fn main() {
    for mode in 0..5 {
        match work(mode) {
            Ok(value) {
                print(value)
            }
            Err(error) {
                print(error)
            }
        }
        full()
    }
    void_work(0)
    void_work(1)
}
`)
	generated := filepath.Join(t.TempDir(), "shared.c")
	runProgram(t, src.String(), "11\n12\n13\n3\nfalse\n31\n30\n14\n20\n21\n99\n15\n60\n61\n60\n",
		"", "--no-cache", "--sanitize", "--link", "shared.c", "--emit-c", generated)
	code, err := os.ReadFile(generated)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), "chdt_R: return ") {
		t.Error("program did not exercise a shared return")
	}
}

// 14.5. Explicit returns beside a shared one keep the value of their own.
func TestExplicitBesideSharedReturnValues(t *testing.T) {
	var src strings.Builder
	src.WriteString("fn odd(n: i64) -> Option[i64] {\n    if n % 2 == 1 {\n        return Some(n)\n    }\n    return None\n}\n\n" +
		"fn work(mode: i64) -> Option[i64] {\n")
	for i := range 300 {
		fmt.Fprintf(&src, "    if mode == %d {\n        arena a(8) {\n            let n = odd(mode)?\n            return Some(n + 1000)\n        }\n    }\n", i)
	}
	src.WriteString(`    return None
}

fn main() {
    for mode in 298..301 {
        match work(mode) {
            Some(value) {
                print(value)
            }
            None {
                print(-1)
            }
        }
    }
}
`)
	generated := filepath.Join(t.TempDir(), "explicit.c")
	runProgram(t, src.String(), "-1\n1299\n-1\n", "", "--no-cache", "--sanitize", "--emit-c", generated)
	code, err := os.ReadFile(generated)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), "chdt_R: return ") {
		t.Error("program did not exercise a shared return")
	}
}
