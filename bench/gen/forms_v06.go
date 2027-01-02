package gen

import (
	"bytes"
	"fmt"
)

// TryChain returns a deterministic, valid v0.6.1 Chidoli program in canonical
// layout whose worker function contains n lines of the form `s = step(s)?`.
func TryChain(n int) []byte {
	if n < 0 {
		n = 0
	}
	var b bytes.Buffer
	b.WriteString("fn step(v: i64) -> Result[i64, i64] {\n")
	b.WriteString("    if v < 0 {\n")
	b.WriteString("        return Err(v)\n")
	b.WriteString("    }\n")
	b.WriteString("    return Ok(wrapping_add(v, 1))\n")
	b.WriteString("}\n\n")
	b.WriteString("fn run_steps(seed: i64) -> Result[i64, i64] {\n")
	b.WriteString("    var s: i64 = seed\n")
	for i := 0; i < n; i++ {
		b.WriteString("    s = step(s)?\n")
	}
	b.WriteString("    return Ok(s)\n")
	b.WriteString("}\n\n")
	b.WriteString("fn main() {\n")
	b.WriteString("    match run_steps(1) {\n")
	b.WriteString("        Ok(v) {\n")
	b.WriteString("            print(v)\n")
	b.WriteString("        }\n")
	b.WriteString("        Err(e) {\n")
	b.WriteString("            print(e)\n")
	b.WriteString("        }\n")
	b.WriteString("    }\n")
	b.WriteString("}\n")
	return b.Bytes()
}

// ArrayLiteral returns a deterministic, valid v0.6.1 Chidoli program in
// canonical layout containing an array literal with n written elements.
func ArrayLiteral(n int) []byte {
	if n < 0 {
		n = 0
	}
	var b bytes.Buffer
	b.WriteString("fn main() {\n")
	if n == 0 {
		b.WriteString("    let values: [0]i64 = []\n")
	} else {
		fmt.Fprintf(&b, "    let values: [%d]i64 = [\n", n)
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "        %d,\n", (i*7+3)%1000)
		}
		b.WriteString("    ]\n")
	}
	b.WriteString("    var sum: i64 = 0\n")
	b.WriteString("    for i in 0..values.len {\n")
	b.WriteString("        sum = wrapping_add(sum, values[i])\n")
	b.WriteString("    }\n")
	b.WriteString("    print(sum)\n")
	b.WriteString("}\n")
	return b.Bytes()
}

const managedStructsHelpers = `fn find_slot(xs: ref []i64, idx: i64) -> Option[i64] {
    if idx < 0 or idx >= xs.len {
        return None
    }
    if xs[idx] == 0 {
        return None
    }
    return Some(xs[idx])
}

fn record_value(xs: mut []i64, idx: i64, value: i64) -> i64 {
    let prev = xs[idx]
    xs[idx] = value
    return prev
}
`

// ManagedStructs returns a deterministic, valid v0.6.1 Chidoli program in
// canonical layout with n structs that each have a list field and a slice
// field, and a function for each using drop, is Some / is None, and Result[E]
// with Ok.
func ManagedStructs(n int) []byte {
	if n < 0 {
		n = 0
	}
	var b bytes.Buffer
	if n == 0 {
		b.WriteString("fn main() {\n")
		b.WriteString("    print(0)\n")
		b.WriteString("}\n")
		return b.Bytes()
	}
	b.WriteString(managedStructsHelpers)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "\nstruct Store%d {\n", i)
		b.WriteString("    items: List[i64]\n")
		b.WriteString("    marks: []i64\n")
		b.WriteString("    total: i64\n")
		b.WriteString("}\n\n")
		fmt.Fprintf(&b, "fn update_%d(st: mut Store%d, seed: i64) -> Result[i64] {\n", i, i)
		b.WriteString("    if seed < 0 {\n")
		b.WriteString("        return Err(seed)\n")
		b.WriteString("    }\n")
		b.WriteString("    let slot = seed % st.marks.len\n")
		b.WriteString("    if find_slot(st.marks, slot) is None {\n")
		b.WriteString("        drop record_value(mut st.marks, slot, seed + 1)\n")
		b.WriteString("    }\n")
		b.WriteString("    if find_slot(st.marks, slot) is Some(v) {\n")
		b.WriteString("        append(mut st.items, v)\n")
		b.WriteString("        st.total = wrapping_add(st.total, v)\n")
		b.WriteString("    }\n")
		b.WriteString("    return Ok\n")
		b.WriteString("}\n")
	}
	b.WriteString("\nfn main() {\n")
	b.WriteString("    var sum: i64 = 0\n")
	fmt.Fprintf(&b, "    arena work(%d) {\n", n*128)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "        var s%d = Store%d{items: alloc_list(mut work, 4), marks: alloc_zeroed(mut work, 4), total: 0}\n", i, i)
		fmt.Fprintf(&b, "        match update_%d(mut s%d, %d) {\n", i, i, i+1)
		b.WriteString("            Ok {\n")
		fmt.Fprintf(&b, "                sum = wrapping_add(sum, s%d.total)\n", i)
		b.WriteString("            }\n")
		b.WriteString("            Err(code) {\n")
		b.WriteString("                sum = wrapping_add(sum, code)\n")
		b.WriteString("            }\n")
		b.WriteString("        }\n")
	}
	b.WriteString("    }\n")
	b.WriteString("    print(sum)\n")
	b.WriteString("}\n")
	return b.Bytes()
}
