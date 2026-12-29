package check

import "testing"

func TestFilledInference(t *testing.T) {
	const head = `fn total(xs: ref []f64) -> f64 {
    return xs[0]
}

fn main() {
    arena a(256) {
        let flag: u8 = 1
        let b: i32 = 2
        `
	for _, tc := range []struct{ stmt, code string }{
		{"var xs = alloc_filled(mut a, 4, 0)\n        let x: i64 = xs[0]", ""},
		{"var ys = alloc_filled(mut a, 4, 0.0)\n        let y: f64 = ys[0]", ""},
		{"var zs = alloc_filled(mut a, 4, flag)\n        let z: u8 = zs[0]", ""},
		{"var rows = alloc_filled(mut a, 4, [0.0, 1.0])\n        let row: [2]f64 = copy(rows[0])", ""},
		{"var xs = alloc_filled(mut a, 4, ^None)", "E4009"},
		{"var xs = ^alloc_filled(mut a, 4, \"x\")", "E4020"},
		{"var xs = ^alloc_filled(mut a, 4, a)", "E4020"},
		{"let s = \"x\"\n        var xs = ^alloc_filled(mut a, 4, s)", "E4020"},
		{"let x = [1, 2]\n        var xs = alloc_filled(mut a, 4, ^x)", "E6001"},
		{"var xs = alloc_filled(mut a, 4, ^missing)\n        print(xs.no_field)", "E3001"},
		{"var xs: ^Missing = alloc_filled(mut a, 4, None)", "E3001"},
		{"var xs = alloc_filled(mut a, 4, 0)\n        print(total(^xs))", "E4001"},
		{"print(total(alloc_filled(mut a, 4, 0.0)))", ""},
		{"print(total(alloc_filled(mut a, 4, ^0)))", "E4001"},
		{"let x = wrapping_add(flag, 1)", ""},
		{"let z: [4]i32 = filled(0)", ""},
		{"^print(1, 2)", "E4007"},
		{"let x = wrapping_add(flag, ^b)", "E4001"},
		{"let x = ^wrapping_shl(flag, b)", "E4015"},
		{"let z = ^zeroed()", "E4009"},
		{"let z: i32 = ^filled(0)", "E4001"},
		{"let z = ^alloc_list(mut a, 4)", "E4009"},
		{"let z: List[i32] = ^alloc_zeroed(mut a, 4)", "E4001"},
	} {
		t.Run(tc.stmt, func(t *testing.T) { frontCase(t, head+tc.stmt+"\n    }\n}\n", tc.code, "") })
	}
}
