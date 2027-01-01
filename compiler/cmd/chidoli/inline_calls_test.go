package main

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/cgen"
)

// Rule 11.8. Which functions the first compilation always inlines.
func TestInlinedFunctions(t *testing.T) {
	functionOfSize := func(name string, tokens int) string {
		// Six declaration tokens and four for print(0). Each addition adds two.
		body := "    print(0" + strings.Repeat(" + 0", (tokens-10)/2) + ")\n"
		if tokens%2 != 0 {
			body += "    return\n"
		}
		return "fn " + name + "() {\n" + body + "}\n\n"
	}
	const twice = "fn main() {\n    var space: [512]i32 = zeroed()\n    leaf()\n    leaf()\n}\n"
	three := strings.Replace(twice, "    leaf()\n", "    leaf()\n    leaf()\n", 1)
	// Six tokens of leaf twice and 87 of mid before its final return or addition.
	expandedTo100 := "fn leaf() {}\n\nfn mid() {\n    var room: [128]i32 = zeroed()\n    leaf()\n    leaf()\n    print(0" + strings.Repeat(" + 0", 30) + ")\n"
	const expandedCalls = "}\n\nfn main() {\n    var space: [900]i32 = zeroed()\n    mid()\n    mid()\n}\n"
	const chain = `fn leaf() {}

fn mid() {
    leaf()
}

fn top() {
    var room: [64]i32 = zeroed()
    mid()
}

fn main() {
    var room: [256]i32 = zeroed()
    top()
}
`
	const columns = `struct P {
    x: i64
}

fn leaf(x: i64) -> i64 {
    return x + 1
}

`
	const columnLoop = `fn f(ps: mut soa []P, n: i64) {
    for i in 0..n {
        ps[i].x = leaf(i)
    }
}

`
	mainWithRoom := func(body string) string {
		return "fn main() {\n    var room: [8192]u8\n" + body + "}\n"
	}
	callerTokens := func(bTokens int, otherCaller string) string {
		// The first two leaves add 50 + bTokens, then leaf adds 39 * 100.
		return functionOfSize("a", 50) + functionOfSize("b", bTokens) +
			functionOfSize("leaf", 100) + otherCaller +
			mainWithRoom("    a()\n    b()\n"+strings.Repeat("    leaf()\n", 39))
	}
	withFrameRoom := func(bytes int, large bool, places int) string {
		body := fmt.Sprintf("    var room: [%d]u8\n", bytes)
		callerBytes := 1
		if large {
			// Each empty array adds seven tokens and one byte.
			for i := range 14 {
				body += fmt.Sprintf("    var padding%d: [0]u8\n", i)
			}
			callerBytes += 14
		}
		return "fn leaf() {\n" + body + fmt.Sprintf("}\n\nfn main() {\n    var room: [%d]u8\n", callerBytes) +
			strings.Repeat("    leaf()\n", places) + "}\n"
	}
	onceBeforeTwice := func(bytes int) string {
		return fmt.Sprintf("fn a() {\n    var room: [%d]u8\n}\n\n", bytes) +
			"fn leaf() {\n    var room: [1]u8\n}\n\nfn main() {\n    a()\n    leaf()\n    leaf()\n}\n"
	}
	equalCostChain := func(length int) string {
		source := "fn a() {}\n\n"
		for name := byte('b'); name < 'a'+byte(length); name++ {
			source += fmt.Sprintf("fn %c() {\n    %c()\n}\n\n", name, name-1)
		}
		return source + fmt.Sprintf("fn main() {\n    %c()\n}\n", 'a'+byte(length)-1)
	}
	const chainMarks = "chdu_a chdu_b chdu_c chdu_d chdu_e chdu_f chdu_g chdu_h chdu_i chdu_j chdu_k chdu_l chdu_m chdu_n"
	doubledLoop := func(bytes int) string {
		return strings.Replace(columns, "    return", fmt.Sprintf("    var room: [%d]u8\n    return", bytes), 1) +
			columnLoop + "fn main() {}\n"
	}
	for _, tc := range []struct{ name, source, want string }{
		{"one-call", "fn leaf() {}\n\nfn main() {\n    leaf()\n}\n", "chdu_leaf"},
		{"no-call", "fn leaf() {}\n\nfn main() {}\n", ""},
		{"two-places", "fn leaf() {}\n\nfn main() {\n    leaf()\n    leaf()\n}\n", "chdu_leaf"},
		{"three-places", "fn leaf() {}\n\nfn main() {\n    leaf()\n    leaf()\n    leaf()\n}\n", "chdu_leaf"},
		{"many-places", functionOfSize("leaf", 100) + mainWithRoom(strings.Repeat("    leaf()\n", 40)), "chdu_leaf"},
		{"100-tokens-three-places", functionOfSize("leaf", 100) + three, "chdu_leaf"},
		{"101-tokens-three-places", functionOfSize("leaf", 101) + three, ""},
		{"4000-caller-tokens", callerTokens(50, ""), "chdu_a chdu_b chdu_leaf"},
		{"4001-caller-tokens", callerTokens(51, ""), "chdu_a chdu_b"},
		{"4001-tokens-in-one-caller", callerTokens(51, "fn roomy() {\n    var room: [8192]u8\n    leaf()\n}\n\n"), "chdu_a chdu_b"},
		{"4000-caller-tokens-with-two-places", functionOfSize("a", 88) + functionOfSize("leaf", 100) + "fn z() {}\n\n" +
			mainWithRoom("    a()\n"+strings.Repeat("    leaf()\n", 39)+"    z()\n    z()\n"), "chdu_a chdu_leaf chdu_z"},
		{"4001-caller-tokens-with-two-places", functionOfSize("a", 89) + functionOfSize("leaf", 100) + "fn z() {}\n\n" +
			mainWithRoom("    a()\n"+strings.Repeat("    leaf()\n", 39)+"    z()\n    z()\n"), "chdu_a chdu_leaf"},
		{"caller-limit-applies-with-three-places-total", functionOfSize("leaf", 100) + "fn z() {}\n\n" +
			"fn other() {\n    z()\n    z()\n}\n\n" + mainWithRoom(strings.Repeat("    leaf()\n", 40)+"    z()\n"), "chdu_leaf"},
		{"caller-limit-excludes-large-callee", functionOfSize("a", 101) + functionOfSize("leaf", 100) +
			mainWithRoom("    a()\n"+strings.Repeat("    leaf()\n", 40)), "chdu_a chdu_leaf"},
		{"N-tokens", functionOfSize("leaf", 100) + twice, "chdu_leaf"},
		{"N-plus-one-tokens", functionOfSize("leaf", 101) + twice, ""},
		{"one-call-over-N", functionOfSize("leaf", 101) + strings.Replace(twice, "    leaf()\n", "", 1), "chdu_leaf"},
		{"expanded-tokens", functionOfSize("leaf", 46) + "fn mid() {\n    var room: [128]i32 = zeroed()\n    leaf()\n    leaf()\n}\n\n" +
			strings.ReplaceAll(twice, "leaf()", "mid()"), "chdu_leaf"},
		{"pub-N-tokens", "pub " + functionOfSize("leaf", 99) + twice, "chdu_leaf"},
		{"pub-N-plus-one-tokens", "pub " + functionOfSize("leaf", 100) + twice, ""},
		{"noalloc-N-tokens", "@noalloc\n" + functionOfSize("leaf", 99) + twice, "chdu_leaf"},
		{"noalloc-N-plus-one-tokens", "@noalloc\n" + functionOfSize("leaf", 100) + twice, ""},
		{"noalloc-pub-N-tokens", "@noalloc\npub " + functionOfSize("leaf", 98) + twice, "chdu_leaf"},
		{"noalloc-pub-N-plus-one-tokens", "@noalloc\npub " + functionOfSize("leaf", 99) + twice, ""},
		{"expanded-N-tokens", expandedTo100 + "    return\n" + expandedCalls, "chdu_leaf chdu_mid"},
		{"expanded-N-plus-one-tokens", strings.Replace(expandedTo100, "print(0", "print(0 + 0", 1) + expandedCalls, "chdu_leaf"},
		{"two-calls-on-one-line", "fn leaf(x: i64) -> i64 {\n    return x\n}\n\nfn main() {\n    var room: [64]i32 = zeroed()\n    print(leaf(leaf(1)))\n}\n", "chdu_leaf"},
		{"two-callers", "fn leaf() {}\n\nfn other() {\n    leaf()\n}\n\nfn main() {\n    leaf()\n    other()\n}\n", "chdu_leaf chdu_other"},
		{"competing-leaves", "fn z() {\n    var room: [385]u8\n}\n\nfn a() {\n    var room: [384]u8\n}\n\nfn main() {\n    z()\n    a()\n}\n", "chdu_a"},
		{"competing-leaves-by-bytes", "fn b() {\n    var room: [385]u8\n}\n\nfn aa() {\n    var room: [384]u8\n}\n\nfn main() {\n    b()\n    aa()\n}\n", "chdu_aa"},
		{"ready-callers-join-queue-tail", `fn a() {}

fn b() {}

fn left() {
    a()
}

fn right() {
    var room: [1025]u8
    b()
}

fn top() {
    var room: [128]u8
    left()
}

fn main() {
    var room: [128]u8
    top()
    right()
}
`, "chdu_a chdu_b chdu_left chdu_right"},
		{"ready-callers-use-definition-order", `fn leaf() {}

fn z() {
    var room: [384]u8
    leaf()
}

fn a() {
    var room: [385]u8
    leaf()
}

fn main() {
    a()
    z()
}
`, "chdu_leaf chdu_z"},
		{"frame-need-once-per-callee", `fn a() {
    var room: [129]u8
}

fn b() {
    var room: [639]u8
}

fn main() {
    a()
    a()
    b()
}
`, "chdu_a chdu_b"},
		{"second-caller-lacks-room", `fn leaf() {
    var room: [257]u8
}

fn roomy() {
    var room: [1]u8
    leaf()
}

fn main() {
    leaf()
}
`, ""},
		{"first-caller-lacks-room", `fn leaf() {
    var room: [257]u8
}

fn tight() {
    leaf()
}

fn main() {
    var room: [1]u8
    leaf()
}
`, ""},
		// The caller costs 257 for a small leaf and 271 for a large leaf.
		{"small-frame-at-limit", withFrameRoom(771, false, 1), "chdu_leaf"},
		{"small-frame-over-limit", withFrameRoom(772, false, 1), ""},
		{"small-frame-twice-at-limit", withFrameRoom(257, false, 2), "chdu_leaf"},
		{"small-frame-twice-over-limit", withFrameRoom(258, false, 2), ""},
		{"large-frame-at-limit", withFrameRoom(543, true, 1), "chdu_leaf"},
		{"large-frame-over-limit", withFrameRoom(544, true, 1), ""},
		{"once-before-twice-at-limit", onceBeforeTwice(255), "chdu_a chdu_leaf"},
		{"once-before-twice-over-limit", onceBeforeTwice(256), "chdu_a"},
		{"one-caller-already-full", `fn a() {
    var room: [256]u8
}

fn leaf() {
    var room: [1]u8
}

fn roomy() {
    leaf()
}

fn main() {
    a()
    leaf()
}
`, "chdu_a"},
		{"called-by-unused", "fn leaf() {}\n\nfn other() {\n    leaf()\n}\n\nfn main() {}\n", "chdu_leaf"},
		{"defined-after-call", "fn main() {\n    leaf()\n}\n\nfn leaf() {}\n", "chdu_leaf"},
		{"chain", chain, "chdu_leaf chdu_mid chdu_top"},
		{"chain-frame-at-limit", "fn leaf() {\n    var room: [640]u8\n}\n\nfn mid() {\n    var room: [128]u8\n    leaf()\n}\n\nfn main() {\n    mid()\n}\n", "chdu_leaf chdu_mid"},
		{"chain-frame-over-limit", "fn leaf() {\n    var room: [641]u8\n}\n\nfn mid() {\n    var room: [128]u8\n    leaf()\n}\n\nfn main() {\n    mid()\n}\n", "chdu_leaf"},
		// The 12th callee exceeds 100 expanded tokens. The 14th adds
		// the third full frame to its caller, using the last of its room.
		{"equal-cost-chain-at-limit", equalCostChain(14), chainMarks},
		{"equal-cost-chain-over-limit", equalCostChain(15), chainMarks},
		{"equal-cost-chain-longer", equalCostChain(26), chainMarks},
		{"unmarked-callee", functionOfSize("leaf", 101) + "fn mid() {\n    var room: [8192]u8\n    leaf()\n    leaf()\n    leaf()\n}\n\n" +
			mainWithRoom("    mid()\n"), ""},
		{"recursion", "fn f(n: i64) {\n    f(n)\n}\n\nfn main() {}\n", ""},
		{"mutual-recursion", "fn f() {\n    g()\n}\n\nfn g() {\n    f()\n}\n\nfn main() {\n    f()\n}\n", ""},
		{"main-called", "fn main() {}\n\nfn other() {\n    main()\n}\n", ""},
		{"main-only", "fn main() {}\n", ""},
		{"argument", "fn leaf(x: i64) -> i64 {\n    return x\n}\n\nfn f(x: i64) {\n    print(x)\n}\n\nfn main() {\n    var room: [64]i32 = zeroed()\n    f(leaf(1))\n}\n", "chdu_f chdu_leaf"},
		{"name-in-text", "fn leaf() {}\n\nfn main() {\n    print(\"chdu_leaf(\")\n    leaf()\n}\n", "chdu_leaf"},
		{"external", "extern \"external\" fn ext()\n\nfn leaf() {\n    ext()\n}\n\nfn main() {\n    leaf()\n}\n", "chdu_leaf"},
		{"defer-at-one-exit", "fn leaf() {}\n\nfn main() {\n    defer leaf()\n    print(1)\n}\n", "chdu_leaf"},
		{"defer-at-shared-exits", "fn leaf() {}\n\nfn f(x: Option[i64]) -> i64 {\n    defer leaf()\n    match x {\n        Some(v) {\n            return v\n        }\n        None {\n            return 0\n        }\n    }\n}\n\nfn main() {}\n", "chdu_leaf"},
		{"loop-once", columns + "fn main() {\n    var s = 0\n    for i in 0..3 {\n        s = leaf(s)\n    }\n    print(s)\n}\n", "chdu_leaf"},
		{"loop-twice", columns + columnLoop + "fn main() {}\n", ""},
		// f costs 328. The leaf adds 40 plus its array, but even a fit
		// cannot make the two copies of the source call distinct.
		{"loop-twice-frame-at-limit", doubledLoop(288), ""},
		{"loop-twice-frame-over-limit", doubledLoop(289), ""},
		{"loop-twice-before-another-call", columns + strings.Replace(columnLoop, "\n}\n", "\n    print(leaf(0))\n}\n", 1) + "fn main() {}\n", ""},
		{"loop-twice-after-another-call", columns + strings.Replace(columnLoop, "    for", "    print(leaf(0))\n    for", 1) + "fn main() {}\n", ""},
		{"loop-twice-two-interleaved-calls", columns + strings.Replace(columnLoop, "        ps[i].x", "        print(leaf(0))\n        ps[i].x", 1) + "fn main() {}\n", ""},
		{"generic-uses", "fn one[T](x: T) {}\n\nfn two[T](x: T) {}\n\nfn main() {\n    var room: [256]i32 = zeroed()\n    one(true)\n    one(1)\n    two(1)\n    two(2)\n}\n", "chdg_1_chdu_one chdg_2_chdu_one chdg_3_chdu_two"},
		{"generic-uses-with-a-doubled-call", `struct P {
    x: bool
}

fn leaf[T](x: T) -> T {
    return copy(x)
}

fn f(ps: mut soa []P, n: i64) {
    for i in 0..n {
        ps[i].x = leaf(true)
    }
}

fn main() {
    var room: [256]i32 = zeroed()
    print(leaf(1))
    print(leaf(2))
}
`, "chdg_2_chdu_leaf"},
		{"generic-caller", "fn leaf() {}\n\nfn f[T](x: T) {\n    leaf()\n}\n\nfn main() {\n    f(true)\n}\n", "chdg_1_chdu_f chdu_leaf"},
		{"generic-caller-with-two-uses", "fn leaf() {}\n\nfn f[T](x: T) {\n    leaf()\n}\n\nfn main() {\n    f(true)\n    f(1)\n}\n", ""},
		{"generic-caller-with-interleaved-use", `fn leaf() {}

fn f[T](x: T) {
    leaf()
}

fn g[T](x: T) {
    leaf()
}

fn main() {
    f(true)
    g(true)
    f(1)
}
`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, frames := translateStackSource(t, tc.source)
			if strings.HasPrefix(tc.name, "loop-twice-frame-") {
				if calls := strings.Count(code, "chdu_leaf(") - 2; calls != 2 {
					t.Errorf("leaf calls in C = %d, want 2", calls)
				}
				added := frames.Symbols["chdu_leaf"].Limit/4 - 256
				cost := frames.Symbols["chdu_f"].Limit / 4
				over := int64(0)
				if tc.name == "loop-twice-frame-over-limit" {
					over = 1
				}
				if added != cost+over {
					t.Errorf("leaf adds %d, want %d with caller cost %d", added, cost+over, cost)
				}
			}
			if got := strings.Join(slices.Sorted(maps.Keys(frames.Inline)), " "); got != tc.want {
				t.Errorf("inlines %q, want %q", got, tc.want)
			}
			if strings.Contains(code, "always_inline)) inline void chdu_") {
				t.Error("the translation has a mark for inlining")
			}
			var marked bytes.Buffer
			if err := cgen.WriteInline(strings.NewReader(code), &marked, frames.Inline); err != nil {
				t.Fatal(err)
			}
			originalLines := strings.Split(code, "\n")
			markedLines := strings.Split(marked.String(), "\n")
			if len(markedLines) != len(originalLines) {
				t.Fatalf("inlining changed the line count from %d to %d", len(originalLines), len(markedLines))
			}
			headers := 0
			for i, line := range markedLines {
				want := originalLines[i]
				match := usedFunctionHeader.FindStringSubmatch(want)
				if match != nil && frames.Inline[match[1]] {
					headers++
					want = strings.Replace(want, "__attribute__((used)) ", "", 1)
					if strings.HasSuffix(want, " {") {
						want = strings.Replace(want, "static ", "static __attribute__((always_inline)) inline ", 1)
					}
				}
				if line != want {
					t.Errorf("first C line %d = %q, want %q", i+1, line, want)
				}
			}
			if headers != 2*len(frames.Inline) {
				t.Errorf("found %d headers, want a declaration and definition for each of %d functions", headers, len(frames.Inline))
			}
		})
	}
}

// inlineCC runs the real compiler and keeps the C of each compilation. After a
// marked compilation it does what INLINE says.
const inlineCC = `#!/bin/sh
set -eu
if [ "$1" = --version ]; then exec "$REAL_CC" "$@"; fi
source= output= flags= last= warnings=yes link_input=no
for arg do
    if [ "$arg" = -w ]; then warnings=no; fi
    case "$last/$arg" in
        -o/*) output=$arg ;;
        */program.c) source=$arg ;;
        */./twice.c) link_input=yes ;;
        *) flags="$flags $arg" ;;
    esac
    last=$arg
done
if [ "$link_input/$INLINE/$warnings" = yes/link-warning/yes ]; then
    echo "link input warning" >&2
fi
if [ -z "$source" ]; then exec "$REAL_CC" "$@"; fi
case "$TMPDIR" in
    */inline) name=inline ;;
    */retry/retry) name=retry2 ;;
    */retry) name=retry ;;
    *) name=plain ;;
esac
echo "$name" >> "$KEEP/calls"
if [ "$name" = plain ] && [ -e "$TMPDIR/inline" ]; then
    echo "the marked compilation still takes space" >&2
    exit 1
fi
echo "$flags" > "$KEEP/$name.flags"
cp "$source" "$KEEP/$name.c"
case "$INLINE/$name" in
    third/retry2) fault=good ;;
    never/*|third/*) fault=large ;;
    missing-retry/inline) fault=piece-over ;;
    missing-retry/*) fault=missing-leaf ;;
    plain-warning/inline|plain-error/inline) fault=error ;;
    plain-warning/plain) fault=plain-warning ;;
    plain-error/plain) fault=plain-error ;;
    */inline) fault=$INLINE ;;
    *) fault=good ;;
esac
case "$fault" in
    error) echo "inline diagnostic" >&2; exit 1 ;;
    crash) kill -KILL $$ ;;
    signal) kill -TERM "$PPID"; while :; do :; done ;;
    warning) if [ "$warnings" = yes ]; then echo "inline warning" >&2; fi ;;
    printed) echo "inline warning" ;;
    plain-warning) if [ "$warnings" = yes ]; then echo "plain warning" >&2; fi ;;
    plain-error) echo "plain diagnostic" >&2; exit 1 ;;
esac
"$REAL_CC" "$@"
case "$fault" in warning|printed) echo rejected > "$output"; exit 0 ;; esac
report="${output%.o}.su"
if [ ! -e "$report" ]; then report="$output-program.su"; fi
case "$fault" in
    large) printf 'p.chi:1:chdu_mid\t99999999\tstatic\n' >> "$report" ;;
    unbounded) printf 'p.chi:1:chdu_leaf.cold\t16\tdynamic\n' >> "$report" ;;
    unknown) printf 'p.chi:1:chd_fake\t16\tstatic\n' >> "$report" ;;
    external) printf 'p.chi:1:chdu_twice\t99999999\tstatic\n' >> "$report" ;;
    missing) grep -v 'chdu_main' "$report" > "$KEEP/report"; cp "$KEEP/report" "$report" ;;
    missing-leaf|piece-at-limit|piece-over|piece-dynamic)
        grep -v 'chdu_leaf' "$report" > "$KEEP/report"
        cp "$KEEP/report" "$report"
        case "$fault" in
            missing-leaf) exit 0 ;;
            piece-at-limit) printf 'p.chi:1:chdu_leaf.part.0\t1040\tstatic\n' >> "$report"; exit 0 ;;
            piece-over) printf 'p.chi:1:chdu_leaf.part.0\t1041\tstatic\n' >> "$report" ;;
            piece-dynamic) printf 'p.chi:1:chdu_leaf.part.0\t16\tdynamic\n' >> "$report" ;;
        esac ;;
    unreadable) rm "$report"; mkdir "$report" ;;
    lost) rm "$report" ;;
    *) exit 0 ;;
esac
# A rejected result must not be used.
echo rejected > "$output"
`

const inlineTwiceDecl = "extern \"twice\" fn twice(x: i32) -> i32\n\n"
const inlineTwiceC = "#include <stdint.h>\nint32_t twice(int32_t x);\nint32_t twice(int32_t x) { return 2 * x; }\n"

const inlineLeaf = inlineTwiceDecl + `fn leaf(x: i32) -> i32 {
    return twice(x) + 1
}
`

const inlineSource = inlineLeaf + `
fn mid(x: i32) -> i32 {
    var s = x
    for i in 0..4 {
        s = leaf(s)
    }
    return s
}

fn main() {
    print(mid(3))
}
`

// Rule 11.8. A callee whose frame does not fit leaves room for another callee.
func TestInlineLargeCallee(t *testing.T) {
	const source = `fn big(n: i64) {
    var a: [4096]i32 = zeroed()
    for i in 0..4096 {
        a[i] = i32(i)
    }
    let index = n & 4095
    assert(a[index] == i32(index))
}

fn small() {
    print(7)
}

fn main() {
    big(clock_ns())
    small()
}
`
	dir := t.TempDir()
	t.Setenv("REAL_CC", compilerName())
	t.Setenv("KEEP", dir)
	t.Setenv("INLINE", "good")
	t.Setenv("CC", testFile(t, filepath.Join(dir, "cc"), inlineCC, 0700))
	runProgram(t, source, "7\n", "", "--no-cache")
	requireFileContents(t, filepath.Join(dir, "calls"), "inline\n")
	data, err := os.ReadFile(filepath.Join(dir, "inline.c"))
	if err != nil {
		t.Fatal(err)
	}
	marks := inlineMark.FindAllStringSubmatch(string(data), -1)
	if len(marks) != 1 || marks[0][1] != "chdu_small" {
		t.Fatalf("marked definitions: %v", marks)
	}
}

// Rule 11.8. The sprite loop's two helpers have no calls left after compilation.
func TestInlineSprites(t *testing.T) {
	dir := t.TempDir()
	workloads, err := filepath.Abs("../../../bench/runtime/workloads")
	if err != nil {
		t.Fatal(err)
	}
	cc := compilerName()
	t.Setenv("REAL_CC", cc)
	t.Setenv("KEEP", dir)
	t.Setenv("INLINE", "good")
	t.Setenv("CC", testFile(t, filepath.Join(dir, "cc"), inlineCC, 0700))
	var stderr bytes.Buffer
	args := []string{"build", filepath.Join(workloads, "sprites.chi"),
		"--link", filepath.Join(workloads, "sprites_draw.c"), "--no-cache", "-o", filepath.Join(dir, "sprites")}
	if code := run(args, &stderr); code != 0 {
		t.Fatalf("build exited %d: %s", code, &stderr)
	}
	requireFileContents(t, filepath.Join(dir, "calls"), "inline\n")
	family, _, err := interrupts(nil).cCompilerFamily(cc, dir, &stderr)
	if err != nil {
		t.Fatalf("C compiler family: %v: %s", err, &stderr)
	}
	flags := generatedCFlags(cCompilerFlags(false, family, runtime.GOARCH), family)
	asmPath := filepath.Join(dir, "sprites.s")
	if out, err := exec.Command(cc, append(flags, "-S", filepath.Join(dir, "inline.c"), "-o", asmPath)...).CombinedOutput(); err != nil {
		t.Fatalf("assembly: %v: %s", err, out)
	}
	assembly, err := os.ReadFile(asmPath)
	if err != nil {
		t.Fatal(err)
	}
	call := regexp.MustCompile(`(?m)^\s*(?:bl|callq?)\s+_?chdu_(?:is_wall|update_sprites)(?:[.@\s]|$)`)
	if match := call.Find(assembly); match != nil {
		t.Fatalf("call in the first compilation: %s", match)
	}
}

type inlineBuildFixture struct {
	dir, keep, tmp string
	env, args      []string
}

// Prepare a build with the external function in C if link is set and
// otherwise with one in Chidoli.
func prepareInlineBuild(t *testing.T, source, inline string, link bool, flags ...string) inlineBuildFixture {
	t.Helper()
	dir, keep, tmp := t.TempDir(), t.TempDir(), t.TempDir()
	args := append([]string{"build", "p.chi", "-o", "out", "--emit-c", "out.c"}, flags...)
	if link {
		args = append(args, "--link", "twice.c")
	} else {
		source = strings.TrimPrefix(source, inlineTwiceDecl)
		source = strings.Replace(source, "twice(x) + 1", "x * 2 + 1", 1)
	}
	testFile(t, filepath.Join(dir, "p.chi"), source, 0600)
	testFile(t, filepath.Join(dir, "ld"), "linker", 0600)
	testFile(t, filepath.Join(dir, "twice.c"), inlineTwiceC, 0600)
	testFile(t, filepath.Join(dir, "cc"), inlineCC, 0700)
	env := []string{"REAL_CC=" + compilerName(), "KEEP=" + keep, "INLINE=" + inline, "TMPDIR=" + tmp, "CC=./cc"}
	return inlineBuildFixture{dir, keep, tmp, env, args}
}

func (f inlineBuildFixture) calls(t *testing.T, code int, stderr string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.keep, "calls"))
	if err != nil {
		t.Fatalf("no compilation: %v; exit %d, %s", err, code, stderr)
	}
	entries, err := os.ReadDir(f.tmp)
	if err != nil || len(entries) != 0 {
		t.Errorf("temporary files after the build: %v, %v", entries, err)
	}
	return strings.Join(strings.Fields(string(data)), " ")
}

func buildInline(t *testing.T, source, inline string, link bool, flags ...string) (code int, stderr, calls string) {
	t.Helper()
	fixture := prepareInlineBuild(t, source, inline, link, flags...)
	t.Chdir(fixture.dir)
	for _, entry := range fixture.env {
		name, value, _ := strings.Cut(entry, "=")
		t.Setenv(name, value)
	}
	var output bytes.Buffer
	code = run(fixture.args, &output)
	return code, output.String(), fixture.calls(t, code, output.String())
}

var usedFunctionHeader = regexp.MustCompile(`(?m)^(?:CHD_STACK_UNOPTIMIZED )?static __attribute__\(\(used\)\) (?:__attribute__\(\(noinline\)\) )?[^()\n]+ (\w+)\([^\n]*\)(?:;| \{)$`)
var inlineMark = regexp.MustCompile(`(?m)^static __attribute__\(\(always_inline\)\) inline \w+ (\w+)\(.*\) \{$`)

// Rules 11.8 and 33.6. Fixed byte helpers alone trigger the marked attempt.
// Force oversized frame reports to deterministically exercise all later passes.
func TestInlineFixedBytes(t *testing.T) {
	const source = `fn main() {
    arena mem(1) {
        var data: List[u8] = alloc_list(mut mem, 1)
        append_bytes(mut data, true)
        var at = 0
        let decoded: Option[bool] = read_bytes(data, mut at)
        assert(at == 1)
    }
}
`
	for _, tc := range []struct {
		fault string
		calls []string
	}{
		{"good", []string{"inline"}},
		{"large", []string{"inline", "plain"}},
		{"third", []string{"inline", "plain", "retry", "retry2"}},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			t.Setenv("REAL_CC", compilerName())
			t.Chdir(t.TempDir())
			keep := t.TempDir()
			t.Setenv("KEEP", keep)
			t.Setenv("INLINE", tc.fault)
			t.Setenv("TMPDIR", t.TempDir())
			t.Setenv("CC", testFile(t, "./cc", strings.ReplaceAll(inlineCC, "chdu_mid", "chdu_main"), 0700))
			testFile(t, "p.chi", source, 0600)
			var output bytes.Buffer
			if status := run([]string{"build", "p.chi", "-o", "out", "--emit-c", "out.c", "--no-cache"}, &output); status != 0 || output.Len() != 0 {
				t.Fatalf("build = %d, %s", status, &output)
			}
			requireFileContents(t, filepath.Join(keep, "calls"), strings.Join(tc.calls, "\n")+"\n")
			for _, name := range append(slices.Clone(tc.calls), "out") {
				path := name + ".c"
				if name != "out" {
					path = filepath.Join(keep, path)
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				for _, symbol := range []string{"chd_bytes_0_read", "chd_bytes_0_write"} {
					mark := "__attribute__((noinline))"
					if name == "inline" {
						mark = "__attribute__((always_inline)) inline"
					}
					definition := regexp.MustCompile(regexp.QuoteMeta("static __attribute__((used)) "+mark) + ` \w+ ` + symbol + `\(`)
					if !definition.Match(data) {
						t.Errorf("%s lacks %s on %s", path, mark, symbol)
					}
				}
			}
			if out, err := testCommand(t, "./out").CombinedOutput(); err != nil || len(out) != 0 {
				t.Fatalf("run = %v, %s", err, out)
			}
		})
	}
}

// Rule 11.8. A good marked compilation is the only one and its result is used.
// After any failure or diagnostic of it the build is that of the C without the marks, and
// nothing of the failure is reported.
func TestInlinedBuilds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ inline, calls string }{
		{"good", "inline"},
		{"warning", "inline plain"},
		{"printed", "inline plain"},
		{"error", "inline plain"},
		{"crash", "inline plain"},
		{"large", "inline plain"},
		{"unbounded", "inline plain"},
		{"unknown", "inline plain"},
		{"external", "inline plain"},
		{"missing", "inline plain"},
		{"unreadable", "inline plain"},
		{"lost", "inline plain"},
		{"third", "inline plain retry retry2"},
	} {
		for _, mode := range []struct {
			name  string
			link  bool
			flags []string
		}{{"link", true, nil}, {"alone", false, nil}, {"sanitize", false, []string{"--sanitize"}}} {
			if tc.inline == "external" && !mode.link {
				continue
			}
			t.Run(tc.inline+"/"+mode.name, func(t *testing.T) {
				t.Parallel()
				fixture := prepareInlineBuild(t, inlineSource, tc.inline, mode.link, mode.flags...)
				code, stderr := runIsolatedBuild(t, fixture.dir, fixture.env, fixture.args)
				calls := fixture.calls(t, code, stderr)
				if code != 0 || stderr != "" || calls != tc.calls {
					t.Fatalf("exit %d, stderr %q, compilations %q, want 0, nothing and %q", code, stderr, calls, tc.calls)
				}
				cmd := exec.Command("./out")
				cmd.Dir = fixture.dir
				if out, err := cmd.CombinedOutput(); err != nil || string(out) != "63\n" {
					t.Errorf("run: %v, %q, want 63", err, out)
				}
				marked, err := os.ReadFile(filepath.Join(fixture.keep, "inline.c"))
				if err != nil {
					t.Fatal(err)
				}
				var names []string
				for _, m := range inlineMark.FindAllStringSubmatch(string(marked), -1) {
					names = append(names, m[1])
				}
				// Both functions are small and each adds only its variable frame cost.
				if !slices.Equal(names, []string{"chdu_leaf", "chdu_mid"}) {
					t.Errorf("marked %q, want chdu_leaf and chdu_mid", names)
				}
				unmarked, err := os.ReadFile(filepath.Join(fixture.dir, "out.c"))
				if err != nil {
					t.Fatal(err)
				}
				requireUsedHeaders(t, unmarked, "chdu_leaf", "chdu_mid", "chdu_main")
				if tc.calls != "inline" {
					requireFileContents(t, filepath.Join(fixture.keep, "plain.c"), string(unmarked))
				}
				flags, err := os.ReadFile(filepath.Join(fixture.keep, "inline.flags"))
				if err != nil {
					t.Fatal(err)
				}
				for _, name := range strings.Fields(tc.calls) {
					requireFileContents(t, filepath.Join(fixture.keep, name+".flags"), string(flags))
				}
			})
		}
	}
}

func requireUsedHeaders(t *testing.T, code []byte, symbols ...string) {
	t.Helper()
	counts := make(map[string]int)
	for _, match := range usedFunctionHeader.FindAllSubmatch(code, -1) {
		counts[string(match[1])]++
	}
	for _, symbol := range symbols {
		if counts[symbol] != 2 {
			t.Errorf("%s has %d headers marked used, want 2", symbol, counts[symbol])
		}
	}
}

const inlineReportSource = `fn leaf() {
    print(7)
}

fn main() {
    leaf()
}
`

// Rule 11.8. A leaf report in the marked compilation is optional, but
// every reported piece counts. The leaf costs 256 + 8, so its limit is 1056.
func TestInlinedBuildReports(t *testing.T) {
	for _, tc := range []struct {
		mode, calls string
	}{
		{"missing-leaf", "inline"},
		{"missing", "inline plain"},
		{"piece-at-limit", "inline"},
		{"piece-over", "inline plain"},
		{"piece-dynamic", "inline plain"},
		{"missing-retry", "inline plain retry retry2"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			code, stderr, calls := buildInline(t, inlineReportSource, tc.mode, false, "--no-cache")
			if calls != tc.calls {
				t.Fatalf("compilations %q, want %q (exit %d, %s)", calls, tc.calls, code, stderr)
			}
			if tc.mode == "missing-retry" {
				if code != 3 || !strings.Contains(stderr, "missing C stack usage report for chdu_leaf") {
					t.Fatalf("exit %d, stderr %q, want a missing leaf report error", code, stderr)
				}
				for _, name := range []string{"plain", "retry", "retry2"} {
					data, err := os.ReadFile(filepath.Join(os.Getenv("KEEP"), name+".c"))
					if err != nil {
						t.Fatal(err)
					}
					requireUsedHeaders(t, data, "chdu_leaf", "chdu_main")
				}
				checkAbsent(t, "out")
			} else if code != 0 || stderr != "" {
				t.Fatalf("exit %d, stderr %q, want a successful build", code, stderr)
			}
		})
	}
}

// Rule 11.8. The real C compiler leaves no copy of the inlined function.
func TestInlinedBuildNoSymbol(t *testing.T) {
	t.Chdir(t.TempDir())
	testFile(t, "p.chi", inlineReportSource, 0600)
	var stderr bytes.Buffer
	if code := run([]string{"build", "p.chi", "-o", "out", "--no-cache"}, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("build = %d, %s", code, &stderr)
	}
	out, err := testCommand(t, "nm", "-P", "out").CombinedOutput()
	if err != nil {
		t.Fatalf("nm: %v, %s", err, out)
	}
	if !regexp.MustCompile(`(?m)^_?chdu_main[ \t]`).Match(out) {
		t.Fatalf("missing chdu_main in symbol table:\n%s", out)
	}
	if regexp.MustCompile(`(?m)^_?chdu_leaf(?:[. \t])`).Match(out) {
		t.Fatalf("found chdu_leaf in symbol table:\n%s", out)
	}
}

// Rule 11.8. The first compilation passes with a callee inlined at 30 places.
func TestInlinedBuildManyPlaces(t *testing.T) {
	const places = 30
	source := inlineLeaf + "\nfn main() {\n" + strings.Repeat("    print(leaf(3))\n", places) + "}\n"
	for _, mode := range []struct {
		name  string
		link  bool
		flags []string
	}{{"link", true, nil}, {"alone", false, nil}, {"sanitize", false, []string{"--sanitize"}}} {
		t.Run(mode.name, func(t *testing.T) {
			code, stderr, calls := buildInline(t, source, "good", mode.link, append([]string{"--no-cache"}, mode.flags...)...)
			if code != 0 || stderr != "" || calls != "inline" {
				t.Fatalf("exit %d, stderr %q, compilations %q, want 0, nothing and inline", code, stderr, calls)
			}
			marked, err := os.ReadFile(filepath.Join(os.Getenv("KEEP"), "inline.c"))
			if err != nil {
				t.Fatal(err)
			}
			marks := inlineMark.FindAllStringSubmatch(string(marked), -1)
			if len(marks) != 1 || marks[0][1] != "chdu_leaf" {
				t.Fatalf("marked definitions: %v, want chdu_leaf", marks)
			}
			if out, err := exec.Command("./out").CombinedOutput(); err != nil || string(out) != strings.Repeat("7\n", places) {
				t.Errorf("run: %v, %q, want 7 on %d lines", err, out, places)
			}
		})
	}
}

// Rule 11.8. A marked compilation that cannot even be prepared is one that failed.
func TestInlinedBuildUnprepared(t *testing.T) {
	for name, prepare := range map[string]func(source string){
		"directory": func(source string) {
			testFile(t, source, "", 0600)
			testFile(t, filepath.Join(filepath.Dir(source), "inline"), "in the way", 0600)
		},
		// The C of the translation cannot be read; the C compiler here does not.
		"file": func(source string) {
			if err := os.Mkdir(source, 0700); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			setupResults(t)
			source := filepath.Join(t.TempDir(), "program.c")
			prepare(source)
			frames := cgen.StackFrames{Inline: map[string]bool{"chdu_leaf": true}}
			written := &compilerDiagnostics{Writer: io.Discard}
			exe := filepath.Join(filepath.Dir(source), "program")
			t.Setenv("CC", testFile(t, "./cc", "#!/bin/sh\nwhile [ \"$1\" != -o ]; do shift; done\n: > \"$2.su\"\necho plain > \"$2\"\n", 0700))
			if code, err, stackErr := interrupts(nil).compileCheckedC("./cc", source, exe, nil, nil, written, frames, nil); code != 0 || err != nil || stackErr != nil {
				t.Fatalf("build: %d, %v, %v", code, err, stackErr)
			}
			requireFileContents(t, exe, "plain\n")
			if !written.written {
				t.Error("the result can be stored")
			}
		})
	}
}

// Rules 11.8 and 14.9. Diagnostics from the marked attempt are discarded.
// A later compiler failure reports its output, and link input warnings are visible.
func TestBuildCompilerDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		mode, calls, stderr string
		link                bool
		code                int
	}{
		{"warning", "inline plain", "", false, 0},
		{"plain-warning", "inline plain", "", false, 0},
		{"plain-error", "inline plain", "plain diagnostic\nusage error: C compiler \"./cc\": exit status 1\n", true, 2},
		{"link-warning", "inline", "link input warning\n", true, 0},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			code, stderr, calls := buildInline(t, inlineSource, tc.mode, tc.link, "--no-cache")
			if code != tc.code || calls != tc.calls || stderr != tc.stderr {
				t.Errorf("exit %d, stderr %q, compilations %q, want %d, %q and %q", code, stderr, calls, tc.code, tc.stderr, tc.calls)
			}
		})
	}
}

// Rule 11.8. After the marked compilation there are three, and no more.
func TestInlinedBuildFails(t *testing.T) {
	code, stderr, calls := buildInline(t, inlineSource, "never", false)
	if want := "inline plain retry retry2"; code != 3 || calls != want || strings.Count(stderr, "internal error: C stack frames for chdu_mid exceed") != 1 {
		t.Errorf("exit %d, stderr %q, compilations %q, want 3 after %q", code, stderr, calls, want)
	}
	checkAbsent(t, "out")
}

// Rule 11.8. A signal during the marked compilation ends the build.
func TestInlinedBuildSignal(t *testing.T) {
	if code, stderr, calls := buildInline(t, inlineSource, "signal", false); code != 143 || calls != "inline" {
		t.Errorf("exit %d, stderr %q, compilations %q, want 143 after one", code, stderr, calls)
	}
	checkAbsent(t, "out")
}

// Rules 11.8 and 12.9. A failure of the C compiler that the next build may not
// have leaves no stored result; frames that do not fit are the same every time.
func TestInlinedBuildStoredResult(t *testing.T) {
	for _, tc := range []struct {
		inline  string
		entries int
	}{{"good", 1}, {"large", 1}, {"missing", 0}, {"warning", 0}, {"printed", 0}, {"error", 0}, {"crash", 0}, {"unreadable", 0}, {"lost", 0}} {
		t.Run(tc.inline, func(t *testing.T) {
			cc := compilerName()
			cache := setupResults(t)
			t.Setenv("CC", cc)
			if code, stderr, _ := buildInline(t, inlineSource, tc.inline, false); code != 0 {
				t.Fatalf("exit %d, %s", code, stderr)
			}
			resultEntries(t, cache, tc.entries)
		})
	}
}

// Rules 11.4 and 11.8. The recursive function inlines an array-bearing leaf
// at three places in one statement and stops when the stack budget runs out.
func TestInlinedStackStop(t *testing.T) {
	const array = `    var a: [500]i32 = zeroed()
    for i in 0..500 {
        a[i] = x + i32(i % 7)
    }
`
	source := "fn leaf(x: i32) -> i32 {\n" + array + `    return a[i64(x % 500)]
}

fn deep(x: i32) -> i32 {
` + array + `    return leaf(x) + leaf(x + 1) + leaf(x + 2) + a[3] - deep((x + 1) % 1000)
}

fn main() {
    print(deep(1))
}
`
	for _, mode := range []string{"alone", "link", "sanitize"} {
		t.Run(mode, func(t *testing.T) {
			source := source
			flags := []string{"--no-cache"}
			switch mode {
			case "link":
				source = inlineTwiceDecl + strings.Replace(source, "deep(1)", "deep(twice(1))", 1)
				path := testFile(t, filepath.Join(t.TempDir(), "twice.c"), inlineTwiceC, 0600)
				flags = append(flags, "--link", path)
			case "sanitize":
				flags = append(flags, "--sanitize")
			}
			if _, frames := translateStackSource(t, source); !frames.Inline["chdu_leaf"] || len(frames.Inline) != 1 {
				t.Fatalf("inlines %v, want chdu_leaf", frames.Inline)
			}
			t.Setenv("REAL_CC", compilerName())
			t.Setenv("CC", testFile(t, filepath.Join(t.TempDir(), "cc"), `#!/bin/sh
for arg do
    case "$arg" in
        */program.c)
            case "$TMPDIR" in
                */inline) grep -q 'always_inline)) inline .* chdu_leaf(' "$arg" || exit 1 ;;
                *) echo "unexpected compilation" >&2; exit 1 ;;
            esac ;;
    esac
done
exec "$REAL_CC" "$@"
`, 0700))
			runProgram(t, source, "", "R0401", flags...)
		})
	}
}

// Rules 11.8 and 33.6. Give each caller ample stack so only parts limit
// the choice. Each append of v costs 16 parts, each append of true one.
func TestInlineByteParts(t *testing.T) {
	appendV := "    append_bytes(mut data, v)\n"
	call := "    leaf(mut data, v)\n"
	fn := func(name, body string) string {
		return "fn " + name + "(data: mut List[u8], v: ref [16]bool) {\n" + body + "}\n\n"
	}
	leaf := fn("leaf", appendV)
	mid := fn("mid", "    var room: [1024]i32 = zeroed()\n"+appendV+call)
	six := strings.Repeat(appendV, 6)
	seven := six + appendV
	one := "    append_bytes(mut data, true)\n"
	for _, tc := range []struct{ name, functions, body, want string }{
		{"128", leaf, seven + call, "chdu_leaf"},
		{"129", leaf, seven + one + call, ""},
		{"chain-fit", leaf + mid, six + "    mid(mut data, v)\n", "chdu_leaf chdu_mid"},
		{"chain-over", leaf + mid, seven + "    mid(mut data, v)\n", "chdu_leaf"},
		{"twice-fit", leaf, six + call + call, "chdu_leaf"},
		{"twice-over", leaf, seven + call + call, ""},
		{"twice-then-other", leaf + fn("other", appendV), six + call + call + "    other(mut data, v)\n", "chdu_leaf"},
		{"two-callers-fit", leaf + mid, seven + call, "chdu_leaf"},
		{"two-callers", leaf + mid, seven + one + call, ""},
		{"competing", leaf + fn("other", appendV), seven + call + "    other(mut data, v)\n", "chdu_leaf"},
		{"zero", fn("leaf", ""), seven + appendV + call, "chdu_leaf"},
		{"helper-excluded", fn("leaf", seven+one+appendV), one + call, "chdu_leaf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.ReplaceAll(strings.TrimSuffix(tc.body, "\n"), "\n", "\n    ")
			source := tc.functions + `fn main() {
    var room: [16384]i32 = zeroed()
    arena a(1024) {
        var data: List[u8] = alloc_list(mut a, 512)
        let v: [16]bool = zeroed()
    ` + body + `
    }
}
`
			_, frames := translateStackSource(t, source)
			var names []string
			for name := range frames.Inline {
				if strings.HasPrefix(name, "chdu_") {
					names = append(names, name)
				}
			}
			slices.Sort(names)
			if got := strings.Join(names, " "); got != tc.want {
				t.Errorf("inlines %q, want %q", got, tc.want)
			}
		})
	}
}
