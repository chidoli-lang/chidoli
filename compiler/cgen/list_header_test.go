package cgen

import (
	"regexp"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
)

// 21.9. An element borrow leaves the header stable, as does a ref slice.
func TestSharedListHeaders(t *testing.T) {
	src := `fn bump(x: mut i64) {
    x += 1
}

fn view(xs: ref []i64) {}

fn total[T](xs: ref []T) {}

fn step(ps: ref soa []Vec2, xs: mut List[i64], ys: ref List[i64], ws: ref List[i64], n: i64) {
    arena a(256) {
        var zs: List[i64] = alloc_list(mut a, 2)
        for i in 0..n {
            print(ps[i].x)
            print((xs)[i])
            bump(mut xs[i])
            view(ys)
            total(ws)
            print(zs.len)
            let inner: List[i64] = alloc_list(mut a, 1)
            print(inner.len)
        }
    }
}

fn main() {}
`
	body := generatedFunction(t, translateConstantData(t, src), "step")
	before, after, ok := strings.Cut(body, " >= 0 &&")
	if !ok || strings.Count(after, "for (") != 2 || strings.Count(after, "chdu_inner.len") != 2 {
		t.Fatal(body)
	}
	for _, base := range []string{"(*chdu_xs)", "(*chdu_ys)", "(*chdu_ws)", "chdu_zs"} {
		for _, field := range []string{".len", ".p"} {
			if strings.Count(before, base+field) != 1 || strings.Contains(after, base+field) {
				t.Fatal(body)
			}
		}
	}
	h := regexp.MustCompile(`const int64_t (\w+) = \(\*chdu_xs\).len; int64_t \*const (\w+) = \(\*chdu_xs\).p;`).FindStringSubmatch(before)
	if h == nil || strings.Count(after, "CHD_INDEX(chdu_i, "+h[1]+",") != 4 || strings.Count(after, h[2]+"[chdu_i]") != 4 {
		t.Fatal(body)
	}
}

// 21.9, 8.7. A whole-list borrow excludes reads even if it comes first.
// The parser rejects mut (xs) with E5008, so exercise that tree directly.
func TestBorrowedListHeaders(t *testing.T) {
	for _, stmt := range []string{"append(mut xs, 1)", "clear(mut xs)", "append_bytes(mut xs, 1)", "let size = grow(mut xs)", "slice(mut xs)", "outside(mut xs)", "let r = attempt(mut a, grow(mut xs))"} {
		t.Run(stmt, func(t *testing.T) {
			for _, group := range []bool{false, true} {
				tree := parse(t, `extern "outside" fn outside(xs: mut []u8)

fn grow(xs: mut List[u8]) -> i64 {
    append(mut xs, 9)
    return 1
}

fn slice(xs: mut []u8) {}

fn step(ps: ref soa []Vec2, xs: mut List[u8], n: i64, a: mut Arena) {
    for i in 0..n {
        `+stmt+`
        print(ps[i].x)
        print(xs.len)
        print(xs[i])
    }
}

fn main() {}
`)
				if group {
					first := tree.Decls[3].(*ast.Function).Body.Stmts[0].(*ast.For).Body.Stmts[0]
					var call *ast.Call
					if b, ok := first.(*ast.Binding); ok {
						call = b.Value.(*ast.Call)
						if len(call.Args) == 2 {
							call = call.Args[1].Value.(*ast.Call)
						}
					} else {
						call = first.(*ast.CallStmt).Call
					}
					arg := &call.Args[0]
					arg.Value = &ast.Group{Value: arg.Value}
				}
				var out strings.Builder
				_, d, err := Translate(tree, "borrow.chi", false, &out)
				if d != nil || err != nil {
					t.Fatalf("group=%t: %v %v", group, d, err)
				}
				body := generatedFunction(t, out.String(), "step")
				if strings.Count(body, "CHD_INDEX(chdu_i, (*chdu_xs).len,") != 2 || strings.Count(body, "(*chdu_xs).p[chdu_i]") != 2 {
					t.Fatal(body)
				}
			}
		})
	}
}

// 21.9 and 7.12. Return from either copy of the column loop runs the
// surrounding defers, where the list header must be read again.
func TestDeferredListHeaderAfterColumnLoop(t *testing.T) {
	const source = `fn step(ps: ref soa []Vec2, xs: mut List[i64], n: i64) {
    defer print(xs.len)
    defer clear(mut xs)
    for i in 0..n {
        print(ps[i].x)
        print(xs[i])
        return
    }
}

fn main() {}
`
	body := generatedFunction(t, translateConstantData(t, source), "step")
	if strings.Count(body, "for (") != 2 {
		t.Fatal(body)
	}
	_, after, ok := strings.Cut(body, "->len = 0;")
	if !ok || strings.Count(after, "(*chdu_xs).len") != 1 {
		t.Fatal(body)
	}
}
