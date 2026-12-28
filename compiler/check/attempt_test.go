package check

import (
	"strings"
	"testing"
)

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
		{"let x = attempt(mut @total, " + pay + ")", "E4001", ""},
		{"let x = attempt(mut storage, @mut missing)", "E4021", ""},
		{"let x = attempt(mut storage, @move missing)", "E4021", ""},
		{"let x = attempt(mut storage, @show(Err(Stop{code: 1})))", "E4017", "Give the function a result"},
		{"let x = attempt(mut storage, pay(@mut total, mut amounts, total))", "E5009", "Nothing else"},
		{"let x = attempt(@mut storage, fill(mut storage))", "E5009", "Use another arena"},
		{"@attempt(mut storage, missing(1))", "E4017", ""},
		{"defer @attempt(mut storage, 1)", "E4017", ""},
		{"let x = attempt(mut storage, @open_it(path))", "E4020", ""},
		{"let x = @attempt(mut storage, large())", "E4012", ""},
		{"let x = attempt(mut storage, @load(path))", "E5019", "Open it outside"},
		{"let x = attempt(mut storage, @relay(path))", "E5019", "`load`"},
		{"fn unused[T](a: mut Arena, x: ref T) {\n    let r = attempt(mut a, @load(\"\"))\n}", "E5019", "runs no `defer`"},
		{"let x = attempt(mut storage, measure(file))\n    print(stop.code)", "", ""},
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
			if d == nil || d.Code != tc.code || d.Position != at || !strings.Contains(d.Help, tc.help) {
				t.Fatalf("got %+v, want %s at %v with %q", d, tc.code, at, tc.help)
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
