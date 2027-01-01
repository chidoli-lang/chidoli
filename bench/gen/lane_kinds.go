package gen

import (
	"bytes"
	"fmt"
)

const laneKindsPreamble = `struct Sample {
    si: i32
    ti: i32
    su: u32
    tu: u32
    fx: f64
    fy: f64
}

struct Limits {
    imax: i32
    umax: u32
    fmax: f64
}

let sample_count: i64 = 32

@noalloc
fn sum_i32_8(xs: ref []i32) -> i64 {
    var acc: i32x8 = zeroed()
    let mask: i32x8 = filled(1023)
    var i: i64 = 0
    for i <= xs.len - 8 {
        acc = wrapping_add(acc, load8(xs, i) & mask)
        i += 8
    }
    var sum: i64 = 0
    for k in 0..8 {
        sum = wrapping_add(sum, i64(acc[k]))
    }
    return sum
}

@noalloc
fn sum_u32_4(xs: ref []u32) -> i64 {
    var acc: u32x4 = zeroed()
    var i: i64 = 0
    for i <= xs.len - 4 {
        acc = wrapping_add(acc, load4(xs, i))
        i += 4
    }
    var sum: i64 = 0
    for k in 0..4 {
        sum = wrapping_add(sum, i64(acc[k]))
    }
    return sum
}

@noalloc
fn sum_f64_8(xs: ref []f64) -> f64 {
    var acc: f64x8 = zeroed()
    var i: i64 = 0
    for i <= xs.len - 8 {
        acc += load8(xs, i)
        i += 8
    }
    var sum: f64 = 0.0
    for k in 0..8 {
        sum += acc[k]
    }
    return sum
}
`

// LaneKinds returns a deterministic, valid v0.5.0 Chidoli program in canonical
// layout with exactly lines non-blank, non-comment lines (or the smallest
// possible number, 95, if lines is less). It mixes lanes of i32, u32 and
// f64 with 4 and 8 lanes, their masks, comparisons, loads, stores, checked and
// wrapping operations, bitwise operations, f64 arithmetic and sqrt, select,
// mask queries and compound assignments.
func LaneKinds(lines int) []byte {
	preLines := Measure([]byte(laneKindsPreamble)).Lines
	const mainFixedLines = 14
	const minMainLines = mainFixedLines + 1
	const minWorkerLines = 23
	minLines := preLines + minWorkerLines + minMainLines
	if lines < minLines {
		lines = minLines
	}

	r := newRNG(uint64(lines)*0x9e3779b97f4a7c15 ^ 0xbb67ae8584caa73b)
	var b bytes.Buffer
	b.WriteString(laneKindsPreamble)
	rem := lines - preLines

	var roots, leafPool []string
	fnIdx := 0
	for rem > 50 || (fnIdx == 0 && rem >= minWorkerLines+minMainLines) {
		if len(roots) >= 16 && rem-24 >= 20 {
			take := min(len(roots), 20)
			cLines := max(take+7, 20)
			minAfterCombine := max(20, mainFixedLines+len(roots)-take+1)
			if rem-cLines >= minAfterCombine {
				name := fmt.Sprintf("lane_kind_combine_%d", fnIdx)
				fnIdx++
				b.WriteByte('\n')
				emitLaneKindsCombiner(&b, name, roots[:take], cLines, r)
				roots = append(roots[take:], name)
				rem -= cLines
				continue
			}
		}
		minReserve := mainFixedLines + len(roots) + 1
		reserve := max(24, minReserve)
		if rem-reserve < minWorkerLines {
			reserve = minReserve
		}
		avail := rem - reserve
		if avail < minWorkerLines {
			break
		}
		fnLines := pickFuncLines(avail, r)
		if fnLines < minWorkerLines {
			fnLines = minWorkerLines
		}
		name := fmt.Sprintf("lane_kind_work_%d", fnIdx)
		fnIdx++
		b.WriteByte('\n')
		emitLaneKindsWorker(&b, name, fnLines, leafPool, r)
		roots = append(roots, name)
		if len(leafPool) < 12 {
			leafPool = append(leafPool, name)
		}
		rem -= fnLines
	}

	b.WriteByte('\n')
	emitLaneKindsMain(&b, roots, rem)
	return b.Bytes()
}

func emitLaneKindsCombiner(b *bytes.Buffer, name string, callees []string, target int, r *rng) {
	b.WriteString("@noalloc\n")
	fmt.Fprintf(b, "fn %s(ps: mut soa []Sample, lim: ref Limits, seed: i64) -> i64 {\n", name)
	b.WriteString("    var acc: i64 = seed & 1023\n")
	rem := target - 5
	for i, fn := range callees {
		if rem <= 0 {
			break
		}
		fmt.Fprintf(b, "    acc = wrapping_add(acc, %s(mut ps, lim, ((seed & 255) + %d) & 63))\n", fn, 1+r.intn(31)+i)
		rem--
	}
	for i := 0; i < rem; i++ {
		fmt.Fprintf(b, "    acc = wrapping_add(acc, %d)\n", 1+r.intn(19))
	}
	b.WriteString("    return acc\n}\n")
}

func emitLaneKindsWorker(b *bytes.Buffer, name string, target int, leafPool []string, r *rng) {
	b.WriteString("@noalloc\n")
	fmt.Fprintf(b, "fn %s(ps: mut soa []Sample, lim: ref Limits, seed: i64) -> i64 {\n", name)
	b.WriteString("    var score: i64 = seed & 255\n")
	rem := target - 5
	for id := 1; rem > 0; id++ {
		rem -= emitLaneKindsChunk(b, rem, id, leafPool, r)
	}
	b.WriteString("    return score\n}\n")
}

func emitLaneKindsChunk(b *bytes.Buffer, rem, id int, leafPool []string, r *rng) int {
	k := 1 + r.intn(23)
	switch r.intn(9) {
	case 0:
		if rem >= 18 {
			fmt.Fprintf(b, "    let im%d: i32x8 = filled(1023)\n", id)
			fmt.Fprintf(b, "    let il%d: i32x8 = filled(lim.imax)\n", id)
			fmt.Fprintf(b, "    var j%d: i64 = 0\n", id)
			fmt.Fprintf(b, "    for j%d <= ps.len - 8 {\n", id)
			fmt.Fprintf(b, "        let a%d = load8(ps.si, j%d) & im%d\n", id, id, id)
			fmt.Fprintf(b, "        let b%d = load8(ps.ti, j%d) & im%d\n", id, id, id)
			fmt.Fprintf(b, "        var v%d: i32x8 = (a%d + b%d) - (a%d >> 1)\n", id, id, id, id)
			fmt.Fprintf(b, "        v%d += filled(3)\n", id)
			fmt.Fprintf(b, "        v%d = wrapping_add(v%d, wrapping_mul(a%d, filled(3)))\n", id, id, id)
			fmt.Fprintf(b, "        v%d ^= b%d\n", id, id)
			fmt.Fprintf(b, "        var m%d: boolx8 = v%d > il%d\n", id, id, id)
			fmt.Fprintf(b, "        m%d |= a%d == b%d\n", id, id, id)
			fmt.Fprintf(b, "        if any_of(m%d) {\n", id)
			fmt.Fprintf(b, "            score = wrapping_add(score, count_of(m%d))\n", id)
			b.WriteString("        }\n")
			fmt.Fprintf(b, "        store8(mut ps.si, j%d, select(m%d, ~v%d & im%d, (v%d | b%d) & im%d))\n", id, id, id, id, id, id, id)
			fmt.Fprintf(b, "        j%d += 8\n", id)
			b.WriteString("    }\n")
			return 18
		}
	case 1:
		if rem >= 18 {
			fmt.Fprintf(b, "    let im%d: i32x4 = filled(1023)\n", id)
			fmt.Fprintf(b, "    let il%d: i32x4 = filled(lim.imax)\n", id)
			fmt.Fprintf(b, "    var k%d: i64 = 0\n", id)
			fmt.Fprintf(b, "    for k%d <= ps.len - 4 {\n", id)
			fmt.Fprintf(b, "        let a%d = load4(ps.si, k%d) & im%d\n", id, id, id)
			fmt.Fprintf(b, "        let b%d = load4(ps.ti, k%d) & im%d\n", id, id, id)
			fmt.Fprintf(b, "        var v%d: i32x4 = wrapping_sub(wrapping_shl(a%d, 2), b%d)\n", id, id, id)
			fmt.Fprintf(b, "        v%d &= im%d\n", id, id)
			fmt.Fprintf(b, "        v%d >>= 1\n", id)
			fmt.Fprintf(b, "        v%d -= filled(2)\n", id)
			fmt.Fprintf(b, "        var m%d: boolx4 = v%d <= il%d\n", id, id, id)
			fmt.Fprintf(b, "        m%d &= ~(a%d != b%d)\n", id, id, id)
			fmt.Fprintf(b, "        if all_of(m%d) {\n", id)
			b.WriteString("            score = wrapping_add(score, 4)\n")
			b.WriteString("        }\n")
			fmt.Fprintf(b, "        store4(mut ps.ti, k%d, select(m%d, -v%d, v%d))\n", id, id, id, id)
			fmt.Fprintf(b, "        k%d += 4\n", id)
			b.WriteString("    }\n")
			return 18
		}
	case 2:
		if rem >= 18 {
			fmt.Fprintf(b, "    let um%d: u32x8 = filled(1023)\n", id)
			fmt.Fprintf(b, "    let bias%d: u32x8 = filled(2048)\n", id)
			fmt.Fprintf(b, "    let ul%d: u32x8 = filled(lim.umax)\n", id)
			fmt.Fprintf(b, "    var j%d: i64 = 0\n", id)
			fmt.Fprintf(b, "    for j%d <= ps.len - 8 {\n", id)
			fmt.Fprintf(b, "        let a%d = (load8(ps.su, j%d) & um%d) + bias%d\n", id, id, id, id)
			fmt.Fprintf(b, "        let b%d = load8(ps.tu, j%d) & um%d\n", id, id, id)
			fmt.Fprintf(b, "        var v%d: u32x8 = (a%d - b%d) + (b%d >> 2)\n", id, id, id, id)
			fmt.Fprintf(b, "        v%d |= filled(7)\n", id)
			fmt.Fprintf(b, "        v%d >>= 1\n", id)
			fmt.Fprintf(b, "        let w%d: u32x8 = wrapping_add(wrapping_mul(b%d, filled(5)), wrapping_shl(b%d, 1)) & um%d\n", id, id, id, id)
			fmt.Fprintf(b, "        let m%d = (v%d >= ul%d) & ~(w%d < b%d)\n", id, id, id, id, id)
			fmt.Fprintf(b, "        if any_of(m%d) {\n", id)
			fmt.Fprintf(b, "            score = wrapping_add(score, count_of(m%d))\n", id)
			b.WriteString("        }\n")
			fmt.Fprintf(b, "        store8(mut ps.su, j%d, select(m%d, (w%d | b%d) ^ b%d, v%d & um%d))\n", id, id, id, id, id, id, id)
			fmt.Fprintf(b, "        j%d += 8\n", id)
			b.WriteString("    }\n")
			return 18
		}
	case 3:
		if rem >= 18 {
			fmt.Fprintf(b, "    let um%d: u32x4 = filled(1023)\n", id)
			fmt.Fprintf(b, "    let bias%d: u32x4 = filled(2048)\n", id)
			fmt.Fprintf(b, "    let ul%d: u32x4 = filled(lim.umax)\n", id)
			fmt.Fprintf(b, "    var k%d: i64 = 0\n", id)
			fmt.Fprintf(b, "    for k%d <= ps.len - 4 {\n", id)
			fmt.Fprintf(b, "        let a%d = (load4(ps.su, k%d) & um%d) + bias%d\n", id, id, id, id)
			fmt.Fprintf(b, "        let b%d = load4(ps.tu, k%d) & um%d\n", id, id, id)
			fmt.Fprintf(b, "        var v%d: u32x4 = a%d\n", id, id)
			fmt.Fprintf(b, "        v%d -= b%d\n", id, id)
			fmt.Fprintf(b, "        v%d += filled(9)\n", id)
			fmt.Fprintf(b, "        v%d &= um%d\n", id, id)
			fmt.Fprintf(b, "        let w%d: u32x4 = wrapping_sub(~b%d & um%d, a%d & um%d)\n", id, id, id, id, id)
			fmt.Fprintf(b, "        var m%d: boolx4 = v%d > ul%d\n", id, id, id)
			fmt.Fprintf(b, "        m%d |= w%d != b%d\n", id, id, id)
			fmt.Fprintf(b, "        score = wrapping_add(score, count_of(m%d))\n", id)
			fmt.Fprintf(b, "        store4(mut ps.tu, k%d, select(m%d, w%d & um%d, v%d))\n", id, id, id, id, id)
			fmt.Fprintf(b, "        k%d += 4\n", id)
			b.WriteString("    }\n")
			return 18
		}
	case 4:
		if rem >= 17 {
			fmt.Fprintf(b, "    let fl%d: f64x8 = filled(lim.fmax)\n", id)
			fmt.Fprintf(b, "    let one%d: f64x8 = filled(1.0)\n", id)
			fmt.Fprintf(b, "    let half%d: f64x8 = filled(0.5)\n", id)
			fmt.Fprintf(b, "    var j%d: i64 = 0\n", id)
			fmt.Fprintf(b, "    for j%d <= ps.len - 8 {\n", id)
			fmt.Fprintf(b, "        let x%d = load8(ps.fx, j%d)\n", id, id)
			fmt.Fprintf(b, "        let y%d = load8(ps.fy, j%d)\n", id, id)
			fmt.Fprintf(b, "        var r%d: f64x8 = sqrt(x%d * x%d + one%d)\n", id, id, id, id)
			fmt.Fprintf(b, "        r%d /= y%d + one%d\n", id, id, id)
			fmt.Fprintf(b, "        r%d *= half%d\n", id, id)
			fmt.Fprintf(b, "        let m%d = (r%d > fl%d) | (x%d == y%d) | (x%d >= y%d)\n", id, id, id, id, id, id, id)
			fmt.Fprintf(b, "        if any_of(m%d) {\n", id)
			fmt.Fprintf(b, "            score = wrapping_add(score, count_of(m%d))\n", id)
			b.WriteString("        }\n")
			fmt.Fprintf(b, "        store8(mut ps.fx, j%d, select(m%d, r%d + one%d, x%d * half%d + one%d))\n", id, id, id, id, id, id, id)
			fmt.Fprintf(b, "        j%d += 8\n", id)
			b.WriteString("    }\n")
			return 17
		}
	case 5:
		if rem >= 18 {
			fmt.Fprintf(b, "    let fl%d: f64x4 = filled(lim.fmax)\n", id)
			fmt.Fprintf(b, "    let two%d: f64x4 = filled(2.0)\n", id)
			fmt.Fprintf(b, "    let q%d: f64x4 = filled(0.25)\n", id)
			fmt.Fprintf(b, "    var k%d: i64 = 0\n", id)
			fmt.Fprintf(b, "    for k%d <= ps.len - 4 {\n", id)
			fmt.Fprintf(b, "        let x%d = load4(ps.fx, k%d)\n", id, id)
			fmt.Fprintf(b, "        let y%d = load4(ps.fy, k%d)\n", id, id)
			fmt.Fprintf(b, "        var d%d: f64x4 = (x%d + y%d) / two%d\n", id, id, id, id)
			fmt.Fprintf(b, "        d%d += sqrt(y%d) * q%d\n", id, id, id)
			fmt.Fprintf(b, "        d%d -= q%d\n", id, id)
			fmt.Fprintf(b, "        let neg%d = -d%d\n", id, id)
			fmt.Fprintf(b, "        let m%d = (d%d <= fl%d) & (neg%d < d%d) & (neg%d != d%d)\n", id, id, id, id, id, id, id)
			fmt.Fprintf(b, "        if all_of(m%d) {\n", id)
			b.WriteString("            score = wrapping_add(score, 4)\n")
			b.WriteString("        }\n")
			fmt.Fprintf(b, "        store4(mut ps.fy, k%d, select(m%d, d%d, two%d))\n", id, id, id, id)
			fmt.Fprintf(b, "        k%d += 4\n", id)
			b.WriteString("    }\n")
			return 18
		}
	case 6:
		if rem >= 5 {
			b.WriteString("    score = wrapping_add(score, sum_i32_8(ps.si))\n")
			b.WriteString("    score = wrapping_add(score, sum_u32_4(ps.su))\n")
			b.WriteString("    if sum_f64_8(ps.fx) > 0.0 {\n")
			b.WriteString("        score = wrapping_add(score, 1)\n")
			b.WriteString("    }\n")
			return 5
		}
	case 7:
		if rem >= 2 && len(leafPool) > 0 {
			callee := leafPool[r.intn(len(leafPool))]
			fmt.Fprintf(b, "    let c%d = %s(mut ps, lim, ((score & 255) + %d) & 63)\n", id, callee, k)
			fmt.Fprintf(b, "    score = wrapping_add(score, c%d & 255)\n", id)
			return 2
		}
	}
	// Case 8, or a chunk that does not fit into the lines that are left.
	fmt.Fprintf(b, "    score = wrapping_add(score, %d)\n", k)
	return 1
}

func emitLaneKindsMain(b *bytes.Buffer, roots []string, target int) {
	b.WriteString("fn main() {\n")
	b.WriteString("    let lim = Limits{imax: 400, umax: 500, fmax: 4.0}\n")
	b.WriteString("    arena storage(8192) {\n")
	b.WriteString("        var samples: soa []Sample = alloc_zeroed(mut storage, sample_count)\n")
	b.WriteString("        for i in 0..samples.len {\n")
	b.WriteString("            samples[i] = Sample{si: i32((i * 7) % 256), ti: i32((i * 5 + 3) % 256), su: u32((i * 11) % 256), tu: u32((i * 13 + 7) % 256), fx: 1.0 + f64(i % 8) * 0.5, fy: 1.5 + f64(i / 8) * 0.25}\n")
	b.WriteString("        }\n")
	b.WriteString("        var total: i64 = 0\n")
	rem := target - 14
	maxCalls := max(min(len(roots), rem), 0)
	for i := 0; i < maxCalls; i++ {
		fmt.Fprintf(b, "        total = wrapping_add(total, %s(mut samples, lim, %d))\n", roots[i], i+3)
		rem--
	}
	for i := 0; i < rem; i++ {
		fmt.Fprintf(b, "        total = wrapping_add(total, %d)\n", (i%17)+1)
	}
	b.WriteString("        print(total)\n")
	b.WriteString("        print(sum_i32_8(samples.si))\n")
	b.WriteString("        print(sum_u32_4(samples.su))\n")
	b.WriteString("        print(sum_f64_8(samples.fx))\n")
	b.WriteString("    }\n")
	b.WriteString("}\n")
}
