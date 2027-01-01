package main

import (
	"fmt"
	"strings"
	"testing"
)

// 21.9, 14.5. Both bounds can change a list before the header is read.
func TestColumnListBounds(t *testing.T) {
	runProgram(t, `fn grow(xs: mut List[i64]) -> i64 {
    append(mut xs, 17)
    return 1
}

fn reset(xs: mut List[i64]) -> i64 {
    clear(mut xs)
    return 0
}

fn step(ps: ref soa []Vec2, xs: mut List[i64]) {
    for i in 0..grow(mut xs) {
        print(ps[i].x)
        print(xs[0])
    }
    for i in reset(mut xs)..1 {
        print(ps[i].x)
        print(xs.len)
    }
    arena a(0) {
        let empty: List[i64] = alloc_list(mut a, 0)
        for i in 0..empty.len {
            print(ps[i].x)
            print(empty[i])
        }
    }
}

fn main() {
    arena mem(64) {
        var xs: List[i64] = alloc_list(mut mem, 4)
        let ps: soa [1]Vec2 = zeroed()
        step(ps, mut xs)
    }
}
`, "0\n17\n0\n0\n", "", "--sanitize")
}

// 21.9. A list declared inside the loop has no header before it.
func TestColumnListLocal(t *testing.T) {
	runProgram(t, `fn step(ps: ref soa []Vec2, a: mut Arena, n: i64) {
    for i in 0..n {
        let xs: List[u8] = alloc_list(mut a, 1)
        print(ps[i].x)
        print(xs.len)
    }
}

fn main() {
    arena a(32) {
        let ps: soa [2]Vec2 = zeroed()
        step(ps, mut a, 2)
    }
}
`, "0\n0\n0\n0\n", "", "--sanitize")
}

// 21.9, 30.2. Each mutation must be visible in the next iteration.
func TestColumnListMutations(t *testing.T) {
	var source, calls, want strings.Builder
	source.WriteString(`fn grow(xs: mut List[i64]) -> i64 {
    append(mut xs, 9)
    return 1
}

`)
	for k, operation := range []string{"append(mut xs, 9)", "clear(mut xs)", "let added = grow(mut xs)", "let r = attempt(mut a, grow(mut xs))"} {
		for j, arg := range []string{"xs", "((xs))"} {
			name := fmt.Sprintf("step%d%d", k, j)
			fmt.Fprintf(&source, `fn %s(ps: ref soa []Vec2, n: i64) {
    arena a(1024) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 3)
        for i in 0..n {
            print(ps[i].x)
            print(%s.len)
            %s
        }
    }
}

`, name, arg, operation)
			fmt.Fprintf(&calls, "    %s(ps, 2)\n", name)
			if k == 1 {
				want.WriteString("0\n1\n0\n0\n")
			} else {
				want.WriteString("0\n1\n0\n2\n")
			}
		}
	}
	fmt.Fprintf(&source, "fn main() {\n    let ps: soa [2]Vec2 = zeroed()\n%s}\n", &calls)
	runProgram(t, source.String(), want.String(), "", "--sanitize")
}

// 21.9. After the loop, the list is read again: it can grow there.
func TestColumnListAfterLoop(t *testing.T) {
	runProgram(t, `fn step(ps: ref soa []Vec2, xs: mut List[i64]) {
    for i in 0..1 {
        print(ps[i].x)
        print(xs[i])
        print(xs.len)
    }
    append(mut xs, 8)
    print(xs.len)
    print(xs[1])
}

fn main() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 7)
        let ps: soa [2]Vec2 = zeroed()
        step(ps, mut xs)
    }
}
`, "0\n7\n1\n2\n8\n", "", "--sanitize")
}

// 21.9, 14.5. The failing list index precedes any failing column index.
func TestColumnListStop(t *testing.T) {
	for _, n := range []string{"2", "3"} {
		runAttempts(t, `fn step(ps: ref soa []Vec2, xs: ref List[i64], n: i64) {
    for i in 0..n {
        print(ps[i].x)
        print(xs[i])
    }
}

fn main() {
    arena a(32) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 7)
        let ps: soa [2]Vec2 = zeroed()
        step(ps, xs, `+n+`)
    }
}
`, "0\n7\n0\n", 101, "R0201:4:17")
	}
}

// 21.9, 34.5. Only the header is stable. The second call sees the rollback.
func TestColumnListRetry(t *testing.T) {
	runAttempts(t, `fn bump(x: mut i64) {
    x += 1
}

fn step(ps: ref soa []Vec2, xs: mut List[i64], n: i64) -> i64 {
    for i in 0..n {
        print(ps[i].x)
        print(xs[0])
        bump(mut xs[0])
    }
    return xs[0]
}

fn main() {
    arena a(1024) {
        var xs: List[i64] = alloc_list(mut a, 4)
        append(mut xs, 7)
        let ps: soa [2]Vec2 = zeroed()
        let failed = attempt(mut a, step(ps, mut xs, 3))
        let kept = attempt(mut a, step(ps, mut xs, 2))
        print(xs[0])
    }
}
`, "0\n7\n0\n8\n0\n7\n0\n8\n9\n", 0, "R0201:7")
}

// 21.9 and 7.12. Try each copy of the loop and read the list after
// the first defer clears it during return.
func TestColumnListDeferredReturn(t *testing.T) {
	runProgram(t, `fn step(ps: ref soa []Vec2, xs: mut List[i64], n: i64) {
    defer print(xs.len)
    defer clear(mut xs)
    for i in 0..n {
        print(ps[i].x)
        print(xs[i])
        return
    }
}

fn main() {
    arena a(32) {
        var xs: List[i64] = alloc_list(mut a, 2)
        let ps: soa [1]Vec2 = zeroed()
        append(mut xs, 7)
        step(ps, mut xs, 1)
        append(mut xs, 8)
        step(ps, mut xs, 2)
    }
}
`, "0\n7\n0\n0\n8\n0\n", "", "--sanitize")
}
