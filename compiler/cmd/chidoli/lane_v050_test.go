package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Rules 28.2 and 28.6. The shift amount and the other right operands
// read the old target, including when the first group is written in place.
func TestLaneCompoundReadsOldTarget(t *testing.T) {
	for _, width := range []int{4, 8} {
		for _, scalar := range []string{"i32", "u32"} {
			typ := fmt.Sprintf("%sx%d", scalar, width)
			t.Run(typ, func(t *testing.T) {
				var src strings.Builder
				last := width - 1
				value := 4 * (last + 2)
				if scalar == "i32" {
					value = -value
				}
				update := func(indent, target string) {
					amount := target + "[0]"
					if scalar == "i32" {
						amount = "u32(" + amount + ")"
					}
					fmt.Fprintf(&src, "%s%s >>= %s\n", indent, target, amount)
					fmt.Fprintf(&src, "%sassert(%s[0] == 0 and %s[%d] == %d)\n", indent, target, target, last, value/4)
					fmt.Fprintf(&src, "%s%s += %s\n", indent, target, target)
					fmt.Fprintf(&src, "%sassert(%s[%d] == %d)\n", indent, target, last, value/2)
					fmt.Fprintf(&src, "%s%s -= %s\n", indent, target, target)
					fmt.Fprintf(&src, "%sassert(%s[%d] == 0)\n", indent, target, last)
					fmt.Fprintf(&src, "%s%s = initial\n", indent, target)
					fmt.Fprintf(&src, "%s%s ^= filled(%s[0])\n", indent, target, target)
					fmt.Fprintf(&src, "%sassert(%s[0] == 0 and %s[%d] == %d)\n", indent, target, target, last, value^2)
				}
				fmt.Fprintf(&src, "struct Row {\n    tag: u8\n    lanes: %s\n}\n\n", typ)
				fmt.Fprintf(&src, "fn update(v: mut %s, initial: %s) {\n", typ, typ)
				update("    ", "v")
				src.WriteString("}\n\nfn main() {\n")
				fmt.Fprintf(&src, "    let data: [%d]%s = [2", width, scalar)
				for i := 1; i < last; i++ {
					fmt.Fprintf(&src, ", %d", 4*(i+2))
				}
				fmt.Fprintf(&src, ", %d]\n    let initial = load%d(data, 0)\n", value, width)
				src.WriteString("    var local = initial\n")
				update("    ", "local")
				src.WriteString("    local = initial\n    update(mut local, initial)\n")
				fmt.Fprintf(&src, "    assert(local[%d] == %d)\n", last, value^2)
				src.WriteString("    var row = Row{tag: 0, lanes: initial}\n")
				update("    ", "row.lanes")
				fmt.Fprintf(&src, "    var array: [2]%s = zeroed()\n", typ)
				src.WriteString("    let i = 1\n    array[i] = initial\n")
				update("    ", "array[i]")
				src.WriteString("    var columns: soa [2]Row = zeroed()\n    columns[i].lanes = initial\n")
				update("    ", "columns[i].lanes")
				src.WriteString("    arena a(4096) {\n")
				fmt.Fprintf(&src, "        var slice: []%s = alloc_zeroed(mut a, 2)\n        slice[i] = initial\n", typ)
				update("        ", "slice[i]")
				src.WriteString("        var view: soa []Row = alloc_zeroed(mut a, 2)\n        view[i].lanes = initial\n")
				update("        ", "view[i].lanes")
				fmt.Fprintf(&src, "        var pool: Pool[%s] = alloc_pool(mut a, 2)\n        let h = insert(mut pool, initial)\n", typ)
				update("        ", "pool.rows[0]")
				fmt.Fprintf(&src, "        var map: Map[u8, %s] = alloc_map(mut a, 2)\n        let old = put(mut map, 1, initial)\n", typ)
				update("        ", "map.values[0]")
				src.WriteString("    }\n}\n")
				runProgram(t, src.String(), "", "", "--sanitize")
			})
		}
	}
}

// 28.2–28.5. Run each complete accepted example with its specified output.
func TestLaneV050Examples(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "spec", "v0.5.0", "28-lanes.md"))
	if err != nil {
		t.Fatal(err)
	}
	examples := strings.Split(string(data), "\n```text\n")[1:]
	want := []string{"5\n-1.5\ninf\n", "-4\n15\n2\n", "10\n", "2\n6\n0.5\n", "true\nfalse\n2\n3\n-4\n"}
	if len(examples) != len(want) {
		t.Fatalf("found %d examples, want %d", len(examples), len(want))
	}
	for i, example := range examples {
		source, _, closed := strings.Cut(example, "\n```")
		if !closed {
			t.Fatalf("example %d has no closing fence", i)
		}
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			runProgram(t, source+"\n", want[i], "", "--sanitize")
		})
	}
}

// 28.2–28.6. Compare every lane with the corresponding scalar calculation.
func TestLaneV050Operators(t *testing.T) {
	for _, width := range []int{4, 8} {
		for _, elem := range []string{"i32", "u32", "f32", "f64"} {
			name := fmt.Sprintf("%sx%d", elem, width)
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				var src strings.Builder
				float := elem[0] == 'f'
				integer := !float
				fmt.Fprintf(&src, "fn main() {\n    var xs: [%d]%s = zeroed()\n    var ys: [%d]%s = zeroed()\n", width+1, elem, width+1, elem)
				fmt.Fprintf(&src, "    for i in 0..%d {\n", width)
				if elem == "u32" {
					// Lanes 0 and 1 have the high bit on one side, lane 2 is equal.
					src.WriteString("        xs[i + 1] = 100 + u32(i)\n        ys[i + 1] = 96 + 3 * u32(i)\n")
					src.WriteString("        if i == 0 {\n            xs[i + 1] = 0x80000001\n        }\n")
					src.WriteString("        if i == 1 {\n            ys[i + 1] = 0x80000010\n        }\n")
				} else {
					// Smaller, equal in lane 2, then larger, at both widths.
					fmt.Fprintf(&src, "        xs[i + 1] = %s(2 * i - 9)\n        ys[i + 1] = %s(-3 - i)\n", elem, elem)
				}
				fmt.Fprintf(&src, "    }\n    let a = load%d(xs, 1)\n    let b = load%d(ys, 1)\n    let amount: u64 = 2\n", width, width)
				fmt.Fprintf(&src, "    let zeros: %s = zeroed()\n    let ones: %s = filled(%s(1))\n", name, name, elem)
				fmt.Fprintf(&src, "    let m = a < b\n    let n = b < a\n    store%d(mut ys, 1, b)\n    for i in 0..%d {\n", width, width)
				fmt.Fprintf(&src, `        assert(zeros[i] == %[1]s(0))
        assert(ones[i] == %[1]s(1))
        assert(m[i] == (a[i] < b[i]))
        assert(n[i] == (a[i] > b[i]))
        assert(a[i] == xs[i + 1])
        assert(b[i] == ys[i + 1])
    }
`, elem)
				type opCase struct{ lanes, number, update string }
				cases := []opCase{
					{"a + b", "x + y", "+= b"}, {"a - b", "x - y", "-= b"},
					{"a == b", "x == y", ""}, {"a != b", "x != y", ""},
					{"a < b", "x < y", ""}, {"a <= b", "x <= y", ""},
					{"a > b", "x > y", ""}, {"a >= b", "x >= y", ""},
					{"select(m, a, b)", "select(x < y, x, y)", ""},
					{"select(false, a, b)", "y", ""},
					{"select(m, ~m, ~n)", "select(x < y, not (x < y), not (x > y))", ""},
					{"m & n", "(x < y) and (x > y)", "&= n"},
					{"m | n", "(x < y) or (x > y)", "|= n"},
					{"~m", "not (x < y)", ""},
				}
				if elem == "u32" {
					cases[1] = opCase{"a - (b & ones)", "x - (y & 1)", "-= b & ones"}
				}
				if elem != "u32" {
					cases = append(cases, opCase{"-a", "-x", ""})
				}
				if integer {
					top := "2147483647"
					if elem == "u32" {
						top = "4294967295"
					}
					fmt.Fprintf(&src, "    let high: %s = filled(%s)\n    let top: %s = %s\n", name, top, elem, top)
					cases = append(cases,
						opCase{"a & b", "x & y", "&= b"}, opCase{"a | b", "x | y", "|= b"},
						opCase{"a ^ b", "x ^ y", "^= b"}, opCase{"~a", "~x", ""},
						opCase{"a >> amount", "x >> amount", ">>= amount"},
						opCase{"wrapping_add(high, b)", "wrapping_add(top, y)", ""},
						opCase{"wrapping_sub(a, b)", "wrapping_sub(x, y)", ""},
						opCase{"wrapping_mul(high, b)", "wrapping_mul(top, y)", ""},
						opCase{"wrapping_shl(a, 31)", "wrapping_shl(x, 31)", ""},
					)
				} else {
					cases = append(cases, opCase{"a * b", "x * y", "*= b"},
						opCase{"a / (b * b + ones)", "x / (y * y + 1.0)", "/= b * b + ones"},
						opCase{"sqrt(a * a)", "sqrt(x * x)", ""},
						opCase{"ones / -zeros", "1.0 / -(x - x)", ""},
						opCase{"zeros / zeros == zeros / zeros", "false", ""},
						opCase{"zeros / zeros != zeros / zeros", "true", ""},
						opCase{"select(zeros / zeros >= a, a, b)", "y", ""})
				}
				for i, op := range cases {
					fmt.Fprintf(&src, "    let r%d = %s\n", i, op.lanes)
					update := ""
					if op.update != "" {
						base := "a"
						if op.lanes[0] == 'm' {
							base = "m"
						}
						fmt.Fprintf(&src, "    var c%d = %s\n    c%d %s\n", i, base, i, op.update)
						update = fmt.Sprintf("        assert(c%d[k] == r%d[k])\n", i, i)
					}
					fmt.Fprintf(&src, "    for k in 0..%d {\n        let x = xs[k + 1]\n        let y = ys[k + 1]\n        assert(r%d[k] == (%s))\n%s    }\n", width, i, op.number, update)
				}
				fmt.Fprintf(&src, `    var count = 0
    for i in 0..%d {
        if xs[i + 1] < ys[i + 1] {
            count += 1
        }
    }
    assert(count_of(m) == count)
    assert(count_of(a < b) == count)
    assert(any_of(m) == (count != 0))
    assert(all_of(m) == (count == %d))
    print(true)
}
`, width, width)
				runProgram(t, src.String(), "true\n", "", "--sanitize")
			})
		}
	}
}

// 28.5 and 28.6. Count each single true lane, then count all lanes together.
func TestLaneV050CountOf(t *testing.T) {
	const source = `fn counts(a: %[1]sx%[2]d, b: %[1]sx%[2]d) {
    print(count_of(a < b))
    let mask = a < b
    print(count_of(mask))
}

fn main() {
    let zeros: %[1]sx%[2]d = zeroed()
    var xs: [%[2]d]%[1]s = zeroed()
    for k in 0..%[2]d {
        xs[k] = %[1]s(1)
        counts(zeros, load%[2]d(xs, 0))
        xs[k] = %[1]s(0)
    }
    let ones: %[1]sx%[2]d = filled(%[1]s(1))
    counts(zeros, ones)
}
`
	for _, width := range []int{4, 8} {
		for _, elem := range []string{"i32", "u32", "f32", "f64"} {
			t.Run(fmt.Sprintf("%sx%d", elem, width), func(t *testing.T) {
				t.Parallel()
				want := strings.Repeat("1\n1\n", width) + fmt.Sprintf("%d\n%d\n", width, width)
				runProgram(t, fmt.Sprintf(source, elem, width), want, "", "--sanitize")
			})
		}
	}
}

// 28.2, 34 and 36.1. Every lane can trigger overflow, and a caught
// compound assignment leaves all lanes intact. The adjacent input succeeds.
func TestLaneV050Overflow(t *testing.T) {
	for _, width := range []int{4, 8} {
		for _, elem := range []string{"i32", "u32"} {
			name := fmt.Sprintf("%sx%d", elem, width)
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				var src, output strings.Builder
				var stops []string
				type boundary struct{ op, step, limit, inside string }
				cases := []boundary{{"+=", "1", "4294967295", "4294967294"}, {"-=", "1", "0", "1"}}
				if elem == "i32" {
					cases = []boundary{
						{"+=", "1", "2147483647", "2147483646"},
						{"+=", "-1", "-2147483648", "-2147483647"},
						{"-=", "-1", "2147483647", "2147483646"},
						{"-=", "1", "-2147483648", "-2147483647"},
						{"= -", "", "-2147483648", "-2147483647"},
					}
				}
				for i, edge := range cases {
					fmt.Fprintf(&src, "fn step%d(v: mut %s) -> %s {\n", i, name, elem)
					if edge.step == "" {
						fmt.Fprintln(&src, "    v = -v")
					} else {
						fmt.Fprintf(&src, "    v %s filled(%s)\n", edge.op, edge.step)
					}
					fmt.Fprintln(&src, "    return v[0]\n}")
					fmt.Fprintln(&src)
				}
				fmt.Fprintln(&src, "fn main() {\n    arena journal(4096) {")
				for i, edge := range cases {
					fmt.Fprintf(&src, `        for k in 0..%[1]d {
            var xs: [%[1]d]%[2]s = zeroed()
            for j in 0..%[1]d {
                xs[j] = %[2]s(j + 2)
            }
            xs[k] = %[3]s
            let original = load%[1]d(xs, 0)
            var v = original
            match attempt(mut journal, step%[4]d(mut v)) {
                Ok(n) {
                    assert(false)
                }
                Err(stop) {
                    print(stop.code)
                }
            }
            for j in 0..%[1]d {
                assert(v[j] == xs[j])
            }
            xs[k] = %[5]s
            v = load%[1]d(xs, 0)
            match attempt(mut journal, step%[4]d(mut v)) {
                Ok(n) {
                    assert(n == v[0])
                }
                Err(stop) {
                    assert(false)
                }
            }
`, width, elem, edge.limit, i, edge.inside)
					scalar := "-xs[j]"
					if edge.step != "" {
						scalar = "xs[j] " + edge.op[:1] + " " + edge.step
					}
					fmt.Fprintf(&src, "            for j in 0..%d {\n                assert(v[j] == (%s))\n            }\n        }\n", width, scalar)
					col := 7
					if edge.step == "" {
						col = 9
					}
					for range width {
						stops = append(stops, fmt.Sprintf("R0101:%d:%d", 5*i+2, col))
					}
					output.WriteString(strings.Repeat("101\n", width))
				}
				fmt.Fprintln(&src, "    }\n}")
				runAttempts(t, src.String(), output.String(), 0, stops...)
			})
		}
	}
}

// 36.1. The scalar loop, the lane operation and the horizontal sum can
// each stop independently, even when the mathematical total fits.
func TestLaneV050Order(t *testing.T) {
	const source = `fn single(xs: ref []i32) -> i32 {
    var sum: i32 = 0
    for i in 0..xs.len {
        sum += xs[i]
    }
    return sum
}

fn in_lanes(xs: ref []i32) -> i32 {
    var sums: i32x4 = zeroed()
    for b in 0..xs.len / 4 {
        sums += load4(xs, b * 4)
    }
    var sum: i32 = 0
    for k in 0..4 {
        sum += sums[k]
    }
    return sum
}

fn show(result: Result[i32, Stop]) {
    match result {
        Ok(n) {
            print(n)
        }
        Err(stop) {
            print(stop.code)
        }
    }
}

fn main() {
    let a: [8]i32 = [2147483647, 1, 0, 0, -1, 0, 0, 0]
    let b: [8]i32 = [2147483647, -1, 0, 0, 1, 0, 0, 0]
    let c: [8]i32 = [2147483647, 0, 0, 0, 0, 1, 0, 0]
    arena journal(4096) {
        show(attempt(mut journal, single(a)))
        show(attempt(mut journal, in_lanes(a)))
        show(attempt(mut journal, single(b)))
        show(attempt(mut journal, in_lanes(b)))
        show(attempt(mut journal, single(c)))
        show(attempt(mut journal, in_lanes(c)))
    }
}
`
	runAttempts(t, source, "101\n2147483647\n2147483647\n101\n101\n101\n", 0,
		"R0101:4:13", "R0101:12:14", "R0101:4:13", "R0101:16:13")
}

// 6.9, 28.1 and 28.2. Zero and nonzero constants must lower with their
// signedness and precision, including the mask returned by a comparison.
func TestLaneV050Constants(t *testing.T) {
	runProgram(t, `let signed: i32x8 = -((filled(-7) + zeroed()) >> 1) - filled(2)
let bits: i32x8 = (~signed | filled(8)) ^ filled(1)
let unsigned: u32x4 = ~zeroed() & filled(0x80000000)
let high: u32x4 = unsigned >> 31
let rounded: f64x4 = -(filled(16777216.0) + filled(1.0)) * filled(2.0) / filled(2.0)
let limit: f64x4 = filled(-16777216.0)
let mask = (rounded < limit) & ~(rounded == limit)

fn main() {
    for k in 0..8 {
        assert(signed[k] == 2)
        assert(bits[k] == -4)
    }
    for k in 0..4 {
        assert(unsigned[k] == 0x80000000)
        assert(high[k] == 1)
        assert(rounded[k] == -16777217.0)
        assert(mask[k])
    }
}
`, "", "", "--sanitize")
}

// 28.2, 28.4, 28.5 and 30.1. Width applies to the lane, and only the
// amount can be proved safe. A transfer still keeps its span check.
func TestLaneV050Checks(t *testing.T) {
	checkAnchors(t, `fn probe(v: mut i32x8, n: u64, xs: ref []i32) {
    let w = |load8(xs, 0) // bounds check
    let sum = v |+ w // overflow check
    v |-= sum // overflow check
    let opposite = |-v // overflow check
    let a = opposite |>> n // shift check
    v |>>= n // shift check
    let b = |wrapping_shl(a, n) // shift check
    let c = b >> 31
    v >>= 31
    let d = wrapping_shl(c, 31)
    let e = d |>> 32 // shift check
    for i in 0..32 {
        let f = e >> u32(i)
    }
}

fn main() {}
`)
	for _, tc := range []struct{ expr, code, at string }{
		{"print((v >> n)[0])", "R0103", "7:14"},
		{"v >>= n", "R0103", "7:7"},
		{"let out = wrapping_shl(v, n)", "R0103", "7:15"},
		{"let out = load4(xs, -1)", "R0201", "7:15"},
		{"let out = load4(xs, 3)", "R0201", "7:15"},
		{"let out = load8(xs, 0)", "R0201", "7:15"},
		{"store4(mut xs, 9223372036854775807, v)", "R0201", "7:5"},
		{"print(v[4])", "R0201", "7:12"},
		{"let out = select(m, v + v, v)", "R0101", "7:27"},
		{"let out = v + load4(xs, 3)", "R0201", "7:19"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			t.Parallel()
			src := `fn main() {
    var xs: [6]i32 = zeroed()
    var v: i32x4 = filled(2147483647)
    let n: u64 = 4294967296
    let m: boolx4 = zeroed()

    ` + tc.expr + "\n}\n"
			runAttempts(t, src, "", 101, tc.code+":"+tc.at)
		})
	}
}

// 28.1, 28.3–28.5. Keep the expected call type independent of the
// slice and cover each slice adapter, including mutable columns.
func TestLaneV050SliceForms(t *testing.T) {
	runProgram(t, `struct Entry {
    x: f64
}

struct Box {
    speed: f32x8
}

let half: f32x8 = filled(0.5)

fn blend(a: f32x4, b: f32x4) -> f32x4 {
    return a + b
}

fn take(x: ref f32) -> f32 {
    return x
}

fn transfers(ns: ref []i32, ps: mut []u32, ds: ref []f64, a: mut Arena) {
    let v: i32x8 = load8(ns, 0)
    store4(mut ps, 0, filled(7))
    let d: f64x4 = load4(ds, 0)
    let z: f32x4 = load4(alloc_zeroed(mut a, 4), 0)
    assert(v[7] == 9)
    assert(ps[3] == 7)
    assert(d[3] == 2.0)
    assert(z[3] == 0.0)
}

fn main() {
    let xs: [8]i32 = [2, 3, 4, 5, 6, 7, 8, 9]
    var ps: [4]u32 = zeroed()
    let ds: [4]f64 = [-1.0, 4.0, -3.0, 2.0]
    var column: soa [5]Entry = zeroed()
    let d = load4(ds, 0)
    store4(mut column.x, 1, d)
    let c = load4(column.x, 1)
    let limit: f64x4 = zeroed()
    let m = c < limit
    let a: u32x4 = filled(7)
    let b: u32x4 = filled(11)
    let selected = select(m, a, b)
    assert(selected[0] == 7)
    assert(selected[1] == 11)
    assert(selected[2] == 7)
    assert(selected[3] == 11)
    assert(select(a < b, c, limit)[1] == 4.0)
    assert(select(zeroed(), 1, 2) == 2)
    let ls: [4]f32 = [1.0, 2.0, 3.0, 4.0]
    var sum: f32 = 0.0
    var s: f32x4 = zeroed()
    s = load4(ls, 0)
    for k in 0..4 {
        sum += take(s[k])
    }
    assert(sum == 10.0)
    let step: f32x8 = half
    let fields: [4]f32x8 = filled(step)
    let packed = Box{speed: fields[3]}
    assert(packed.speed[6] == 0.5)
    let mopt: Option[boolx4] = Some(m)
    let none: boolx8 = zeroed()
    assert(not any_of(none))
    arena storage(4096) {
        transfers(xs, mut ps, ds, mut storage)
        var list: List[f32x4] = alloc_list(mut storage, 1)
        let floats = load4([1.0, 2.0, 3.0, 4.0], 0)
        append(mut list, blend(s, floats))
        assert(list[0][3] == 8.0)
        var p: Pool[i32] = alloc_pool(mut storage, 4)
        for i in 0..4 {
            let h = insert(mut p, i32(i))
        }
        assert(load4(p.rows, 0)[2] == 2)
        store4(mut p.rows, 0, filled(12))
        assert(p.rows[3] == 12)
    }
}
`, "", "", "--sanitize")
}

// 36.2. Generate and compile C assertions for the layouts in the table.
func TestLaneV050Layouts(t *testing.T) {
	runProgram(t, `struct Cell {
    hit: boolx4
    at: f64x4
    n: i32x4
}

struct Mark {
    on: bool
    at: f64x4
}

struct Both {
    n: i32
    at: f64x8
    hit: boolx8
}

fn main() {
    let c: Cell = Cell{hit: filled(true), at: filled(1.5), n: filled(-2)}
    let d = Mark{on: false, at: c.at}
    let e: Both = Both{n: c.n[1], at: filled(5.0), hit: zeroed()}
    let xs: [3]f64x8 = filled(e.at)
    let value: Option[f64x4] = Some(d.at)
    let flags: Option[boolx4] = Some(c.hit)
    assert(xs[2][7] == 5.0)
    match value {
        Some(v) {
            assert(v[2] == 1.5)
        }
        None {
            assert(false)
        }
    }
    match flags {
        Some(v) {
            assert(all_of(v))
        }
        None {
            assert(false)
        }
    }
}
`, "", "", "--sanitize")
}
