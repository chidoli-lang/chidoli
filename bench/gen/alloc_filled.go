package gen

import (
	"bytes"
	"fmt"
)

const allocFilledPreamble = `struct Pair {
    first: i64
    second: f64
}
`

// AllocFilled returns a deterministic, valid v0.4.0 Chidoli program in
// canonical layout with at least lines non-blank, non-comment lines (or the
// smallest possible size if lines is smaller). Every worker function allocates
// slices with `let xs = alloc_filled(...)` without an explicit type (rule 10.2).
func AllocFilled(lines int) []byte {
	const workerLines = 21
	const mainBaseLines = 4
	preLines := Measure([]byte(allocFilledPreamble)).Lines
	minLines := preLines + workerLines + mainBaseLines + 1
	if lines < minLines {
		lines = minLines
	}

	var b bytes.Buffer
	b.WriteString(allocFilledPreamble)
	rem := lines - preLines

	var workers []string
	for idx := 0; rem >= workerLines+mainBaseLines+len(workers)+1; idx++ {
		name := fmt.Sprintf("fill_work_%d", idx)
		workers = append(workers, name)
		b.WriteByte('\n')
		emitAllocFilledWorker(&b, name, idx)
		rem -= workerLines
	}

	b.WriteString("\nfn main() {\n    var total: i64 = 0\n")
	rem -= mainBaseLines
	for i, w := range workers {
		fmt.Fprintf(&b, "    total = wrapping_add(total, %s(%d))\n", w, i+1)
		rem--
	}
	for i := 0; i < rem; i++ {
		fmt.Fprintf(&b, "    total = wrapping_add(total, %d)\n", (i%17)+1)
	}
	b.WriteString("    print(total)\n}\n")
	return b.Bytes()
}

func emitAllocFilledWorker(b *bytes.Buffer, name string, idx int) {
	k := (idx % 13) + 1
	fmt.Fprintf(b, "fn %s(seed: i64) -> i64 {\n", name)
	b.WriteString("    var acc: i64 = seed\n")
	b.WriteString("    arena scratch(4096) {\n")
	fmt.Fprintf(b, "        let xs = alloc_filled(mut scratch, 8, seed + %d)\n", k)
	fmt.Fprintf(b, "        let ys = alloc_filled(mut scratch, 8, f64(seed) + %d.5)\n", k)
	fmt.Fprintf(b, "        let bs = alloc_filled(mut scratch, 8, u8((seed + %d) & 255))\n", k)
	fmt.Fprintf(b, "        var ps = alloc_filled(mut scratch, 4, Pair{first: seed, second: %d.25})\n", k)
	b.WriteString("        let rows = alloc_filled(mut scratch, 4, [0.5, 1.5])\n")
	b.WriteString("        for i in 0..xs.len {\n")
	b.WriteString("            acc = wrapping_add(acc, xs[i])\n")
	b.WriteString("            acc = wrapping_add(acc, i64(ys[i]))\n")
	b.WriteString("            acc = wrapping_add(acc, i64(bs[i]))\n")
	b.WriteString("        }\n")
	b.WriteString("        for i in 0..ps.len {\n")
	fmt.Fprintf(b, "            ps[i].first = wrapping_add(ps[i].first, i + %d)\n", k)
	b.WriteString("            acc = wrapping_add(acc, ps[i].first)\n")
	b.WriteString("            acc = wrapping_add(acc, i64(ps[i].second + rows[i][0] + rows[i][1]))\n")
	b.WriteString("        }\n")
	b.WriteString("    }\n")
	b.WriteString("    return acc\n")
	b.WriteString("}\n")
}
