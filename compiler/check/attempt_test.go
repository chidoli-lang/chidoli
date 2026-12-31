package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

const resourceHelp = "A stop runs no `defer`, so a resource opened here would stay open. Open it outside and lend it with `ref`."
const wantAttemptArenaHelp = "The first argument is the arena that keeps the copy: `attempt(mut mem, f(...))`."

// 12.6, 29.6, 34.10. Count the function sites read when formatting a route.
func TestCallRouteSteps(t *testing.T) {
	const head, tail = "`f9` calls `f8`, which calls `f7`, which calls `f6`", ", which calls `f4`, which calls `f3`, which calls `f2`, which calls `f1`"
	for _, tc := range []struct {
		functions int
		source    string // Empty for a route to a resource.
		help      string
	}{
		{8, "", "`f8` calls `f7`, which calls `f6`, which calls `f5`" + tail + "."},
		{9, "", head + ", which calls …" + tail + "."},
		{8, "arena", "`f8` calls `f7`, which calls `f6`, which calls `f5`" + tail + ", which calls `arena`."},
		{9, "arena", head + ", which calls …" + tail + ", which calls `arena`."},
		{7, "take", "`f7` calls `f6`, which calls `f5`" + tail + ", which calls `take`."},
		{8, "take", "`f8` calls `f7`, which calls `f6`, which calls `f5`, which calls …, which calls `f3`, which calls `f2`, which calls `f1`, which calls `take`."},
		{1000, "take", "`f1000` calls `f999`, which calls `f998`, which calls `f997`, which calls …, which calls `f3`, which calls `f2`, which calls `f1`, which calls `take`."},
	} {
		rule := noAllocRule
		if tc.source == "" {
			rule = resourceRule
		}
		graph := make(callGraph)
		var first *callNode
		for i := 1; i <= tc.functions; i++ {
			node := graph.function(&ast.Function{Name: lexer.Token{Text: fmt.Sprintf("f%d", i)}})
			if first == nil {
				node.direct(callSite{name: lexer.Token{Text: tc.source}})
			} else {
				graph.addCaller(first.fn, node.fn, lexer.Position{Line: 1}, rule)
			}
			first = node
		}
		graph.reachSources(rule)
		steps := 0
		if got := (callSite{callee: first}).route(&ast.Program{}, 0, rule, &steps); got != tc.help {
			t.Errorf("%d functions, %q: got %q, want %q", tc.functions, tc.source, got, tc.help)
		}
		if steps > 8 {
			t.Errorf("read %d function sites, want at most 8", steps)
		}
	}
}

func TestCheckCallRejectsDuplicate(t *testing.T) {
	tree := parse(t, "fn main() {\n    let now = clock_ns()\n}\n")
	fn := tree.Decls[0].(*ast.Function)
	call := fn.Body.Stmts[0].(*ast.Binding).Value.(*ast.Call)
	c := newChecker(tree, func(d lexer.Diagnostic) { t.Fatal(d) })
	c.function = functionContext{body: newBody(fn), locals: make(map[string]*local)}
	c.bodyCall(call, nil, false)
	defer func() {
		if got := recover(); got != "each call must be checked once per body" {
			t.Errorf("checking a call twice panicked with %v", got)
		}
	}()
	c.bodyCall(call, nil, false)
}

// 34.1, 34.2, 34.7, 34.8, 34.10.
func TestAttemptDiagnostics(t *testing.T) {
	const head = `resource File

extern "open_file" fn open_file(path: ref str) -> Option[File]

extern "close_file" fn close_file(file: move File)

extern "file_size" fn file_size(file: ref File) -> i64

fn open_it(path: ref str) -> Option[File] {
    return open_file(path)
}

fn load(path: ref str) -> i64 {
    match open_file(path) {
        Some(file) {
            close_file(move file)
            return 1
        }
        None {
            return 0
        }
    }
}

fn relay(path: ref str) -> i64 {
    return load(path)
}

fn measure(file: ref File) -> i64 {
    return file_size((file)) + 1
}

fn fill(a: mut Arena) -> i64 {
    return 0
}

fn identity(n: i64) -> i64 {
    return n
}

fn first(a: Option[i32], b: i32) -> i32 {
    return b
}

fn add(a: i32, b: i64) -> i64 {
    return b
}

fn pay(total: mut i32, amounts: mut List[i32], amount: i32) -> Result[i32, i32] {
    return Ok(amount)
}

fn show(paid: Result[Result[i32, i32], Stop]) {}

fn large() -> [16777216]u8 {
    return zeroed()
}

`
	const probe = `fn probe(storage: mut Arena, total: mut i32, amounts: mut List[i32], path: ref str, file: ref File) {
    let stop = Stop{code: 7}
    `
	const phase = "Write a function that does the whole phase"
	const pay = "pay(mut total, mut amounts, 1)"
	for _, tc := range []struct{ src, code, help string }{
		{"struct @Stop {\n    n: i64\n}", "E3002", ""},
		{"let @attempt = 1", "E3002", ""},
		{"print(@stop)", "E4001", ""},
		{"print(stop.@line)", "E4005", ""},
		{"extern \"log\" fn log(stop: ref @Stop)", "E4020", ""},
		{"let x = attempt(mut storage, @1)", "E4036", ""},
		{"let x = attempt(mut storage, @missing)", "E4036", ""},
		{"let x = attempt(mut storage, @print(missing))", "E4036", phase},
		{"let x = attempt(mut storage, @i64(missing))", "E4036", phase},
		{"let x = attempt(mut storage, @file_size(missing))", "E4036", phase},
		{"let x = attempt(mut storage, @missing(1))", "E3001", ""},
		{"let x = @attempt(mut storage, print(1), 0)", "E4007", ""},
		{"let x = attempt(mut storage, @(" + pay + "))", "E4036", "Leave out the parentheses."},
		{"let x = attempt(mut storage, @(" + pay + ") + 1)", "E4036", phase},
		{"let x = attempt(mut storage, @" + pay + "?)", "E4036", phase},
		{"let x = attempt(@storage, " + pay + ")", "E4021", ""},
		{"let x = attempt(mut storage, @mut missing)", "E4021", "The function does not change this argument. Write it without `mut`."},
		{"let x = attempt(mut storage, @move missing)", "E4021", "The function does not take this over. Write `x`, or `mut x` for a `mut` parameter."},
		{"let x = attempt(mut storage, pay(@mut total, mut amounts, total))", "E5009", "Nothing else"},
		{"let x = attempt(@mut storage, fill(mut storage))", "E5009", "Use another arena"},
		{"let x = attempt(@mut storage, identity(fill(mut storage)))", "E5009", "Nothing else"},
		{"let x = attempt(@mut storage, add(total, fill(mut storage)))", "E5009", "Nothing else"},
		{"@attempt(mut storage, missing(1))", "E4017", ""},
		{"defer @attempt(mut storage, 1)", "E4017", ""},
		{"let x = attempt(mut storage, @open_it(path))", "E4020", ""},
		{"let x = @attempt(mut storage, large())", "E4012", ""},
		{"let x = attempt(mut storage, @load(path))", "E5019", resourceHelp},
		{"let x = attempt(mut storage, @relay(path))", "E5019", resourceHelp + " `relay` calls `load`."},
		{"fn unused[T](a: mut Arena, x: ref T) {\n    let r = attempt(mut a, @load(\"\"))\n}", "E5019", resourceHelp},
		{"fn touch(file: mut File) -> i64 {\n    return 1\n}\n\nfn hold(a: mut Arena, file: mut File) {\n    let r = attempt(mut a, @touch(mut file))\n}", "E5019", resourceHelp},
		{"fn take(file: move File) -> i64 {\n    close_file(move file)\n    return 1\n}\n\nfn hold(a: mut Arena, file: move File) {\n    let r = attempt(mut a, @take(move file))\n}", "E5019", resourceHelp},
		{"fn local() -> i64 {\n    let none: Option[File] = None\n    match move none {\n        Some(file) {\n            close_file(move file)\n        }\n        None {}\n    }\n    return 1\n}\n\nfn hold(a: mut Arena) {\n    let r = attempt(mut a, @local())\n}", "E5019", resourceHelp},
		{"let x = attempt(mut storage, measure(file))\n    print(stop.code)", "", ""},
		{"let x = attempt(mut storage, first(None, total))", "", ""},
	} {
		t.Run(tc.src, func(t *testing.T) {
			src := tc.src
			if !strings.HasPrefix(src, "fn ") && !strings.HasPrefix(src, "struct ") && !strings.HasPrefix(src, "extern ") {
				src = probe + src + "\n}"
			}
			src = head + src + "\n\nfn main() {}\n"
			if tc.code == "" {
				if d := Check(parse(t, src)); d != nil {
					t.Fatal(d)
				}
				return
			}
			src, at := marked(t, src)
			d := Check(parse(t, src))
			if d != nil && tc.code == "E5019" && d.Help != tc.help {
				t.Fatalf("got %q, want %q", d.Help, tc.help)
			}
			if d == nil || d.Code != tc.code || d.Position != at || !strings.Contains(d.Help, tc.help) {
				t.Fatalf("got %+v, want %s at %v with %q", d, tc.code, at, tc.help)
			}
		})
	}
}

// 34.2 and 34.10. Only a mismatched place gets the arena help.
func TestAttemptArenaHelp(t *testing.T) {
	const head = `fn nothing() {}

fn step() -> i64 {
    return 0
}

fn probe(total: mut i32) {
    `
	const tail = `
}

fn main() {}
`
	for _, tc := range []struct{ stmt, code, message, help string }{
		{"let result = attempt(mut @total, step())", "E4001", "expected Arena, found i32", wantAttemptArenaHelp},
		// 13.3, 37.6: the bad arena leaves the attempt unknown, so no E4039.
		{"drop attempt(mut @total, nothing())", "E4001", "expected Arena, found i32", wantAttemptArenaHelp},
		{"let result = attempt(@total, step())", "E4021", "missing mut", "The function changes this argument. Write `mut x`."},
		{"let result = attempt(mut @missing, step())", "E3001", "undefined name missing", ""},
		{"let result = attempt(mut @None, step())", "E4009", "cannot determine constructor type", ""},
		{"var list: List[i32] = alloc_list(mut @total, 1)", "E4001", "expected Arena, found i32", ""},
	} {
		t.Run(tc.stmt, func(t *testing.T) {
			source, at := marked(t, head+tc.stmt+tail)
			c, d := analyzeAll(parse(t, source))
			if d == nil || d.Code != tc.code || d.Position != at || d.Message != tc.message || d.Help != tc.help {
				t.Fatalf("got %+v, want %s at %v with message %q and help %q", d, tc.code, at, tc.message, tc.help)
			}
			if c.diagnostic.errorCount != 1 {
				t.Fatalf("got %d errors, want 1", c.diagnostic.errorCount)
			}
		})
	}
}

// 17.2 and 34.2. Suppressing the doubtful name still checks its arguments.
func TestAttemptDoubtful(t *testing.T) {
	_, d := analyzeAll(parse(t, `extern "bad" fn bad(x: Missing)

fn main() {
    arena a(0) {
        let r = attempt(mut a, bad(unknown))
    }
}
`))
	if d == nil || len(d.Rest) != 1 || d.Rest[0].Code != "E3001" || d.Rest[0].Column != 36 {
		t.Fatalf("%+v", d)
	}
}

func TestAttemptNoAlloc(t *testing.T) {
	d := Check(parse(t, `@noalloc
fn step() -> i64 {
    return 0
}

@noalloc
fn test(a: mut Arena) {
    let r = attempt(mut a, step())
}

fn main() {}
`))
	if d == nil || d.Code != "E5018" || d.Line != 8 || d.Column != 13 {
		t.Fatal(d)
	}
}

// 24.6, 34.2. Only the outer Result exceeds the limit.
func TestAttemptGenericLayout(t *testing.T) {
	genericError(t, `fn value[T](x: ref T) -> T {
    return copy(x)
}

fn run[T](a: mut Arena, x: ref T) {
    let r = attempt(mut a, value(x))
}

fn caller(a: mut Arena, x: ref [16777216]u8) {
    @run(mut a, x)
}

fn main() {}
`, "E4012")
}

// 34.7. Even an unreachable call on a cycle propagates through @noalloc.
func TestAttemptResourceCycle(t *testing.T) {
	d := Check(parse(t, `resource File

@noalloc
extern "open_file" fn open_file() -> Option[File]

@noalloc
extern "close_file" fn close_file(file: move File)

@noalloc
fn first() -> i64 {
    return second()
}

fn second() -> i64 {
    if false {
        return first()
    }
    match open_file() {
        Some(file) {
            close_file(move file)
        }
        None {}
    }
    return 1
}

fn main() {
    arena a(0) {
        let x = attempt(mut a, first())
    }
}
`))
	if d == nil || d.Code != "E5019" || d.Line != 29 || d.Column != 32 || !strings.Contains(d.Help, "`first` calls `second`") {
		t.Fatalf("%+v", d)
	}
}

// 10.2, 13.3, 34.2. Check both errors before selection by declaration.
func TestWrongArityNestedCall(t *testing.T) {
	for _, call := range []string{"attempt(mut storage, print(1), 0)", "sqrt(print(1), 0)"} {
		src := "fn main() {\n    arena storage(0) {\n        let x = " + call + "\n    }\n}\n"
		var got []lexer.Diagnostic
		checkDeclarations(parse(t, src), func(d lexer.Diagnostic) { got = append(got, d) })
		if len(got) != 2 || got[0].Code != "E4007" || got[0].Line != 3 || got[0].Column != 17 ||
			got[1].Code != "E4017" || got[1].Line != 3 || int(got[1].Column) != 17+strings.Index(call, "print") {
			t.Errorf("%s: %+v", call, got)
		}
	}
}

// 34.7, 34.10. Both open_f() and None are resource expressions.
func TestAttemptModuleHelp(t *testing.T) {
	const lib = `resource File

extern "open_f" fn open_f() -> Option[File]

extern "close_f" fn close_f(f: move File)

fn keep(x: move Option[File]) -> i64 {
    match move x {
        Some(f) {
            close_f(move f)
            return 1
        }
        None {
            return 0
        }
    }
}

pub fn load() -> i64 {
    return keep(open_f())
}

pub fn empty() -> i64 {
    return keep(None)
}

pub fn relay() -> i64 {
    return load()
}
`
	for _, tc := range []struct{ call, help string }{
		{"lib.load()", resourceHelp},
		{"lib.empty()", resourceHelp},
		{"lib.relay()", resourceHelp + " `lib.relay` calls `lib.load`."},
	} {
		p := parse(t, "import lib\n\nfn main() {\n    arena a(0) {\n        let r = attempt(mut a, "+tc.call+")\n    }\n}\n")
		addTestModule(t, p, "lib", lib)
		if d := Check(p); d == nil || d.Code != "E5019" || d.Help != tc.help {
			t.Errorf("%s: got %+v, want E5019 with %q", tc.call, d, tc.help)
		}
	}
}

// 27.7, 34.1. Suggest ref only for structs that C can take by pointer.
func TestExternalStructRefHelp(t *testing.T) {
	for _, tc := range []struct{ field, param string }{
		{"i64", "Stop"}, {"Stop", "Box"}, {"Option[i64]", "Box"}, {"bool", "Box"},
	} {
		src := "struct Box {\n    value: " + tc.field + "\n}\n\nextern \"l\" fn l(s: " + tc.param + ")\n\nfn main() {}\n"
		d := Check(parse(t, src))
		if d == nil || d.Code != "E4020" || strings.Contains(d.Help, "Pass it with `ref`") != (tc.field == "bool") {
			t.Errorf("%s: %+v", src, d)
		}
	}
}
