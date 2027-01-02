package tests

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
)

// Random program generator and independent specification model for section 39
// (parallel execution). Each generated program contains multiple parallel
// statements covering pieces and elements (ref and mut) across all allowed
// place kinds and element types, varied parts(n, size) expressions and range
// shapes, calls into helper and generic functions with loops, chained
// statements, statements in loops and functions, and stops (R0511 and part
// stops R0101..R0301, single and multi-part, caught in attempt and uncaught).

type rpCovKind int

const (
	// Modes and argument forms (39.3).
	rpCovPieceRef rpCovKind = iota
	rpCovPieceMut
	rpCovElemRef
	rpCovElemMut

	// Place kinds (39.3).
	rpCovPlaceArray
	rpCovPlaceSlice
	rpCovPlaceList
	rpCovPlaceListField
	rpCovPlacePoolRows
	rpCovPlaceMapValues
	rpCovPlaceMapKeys
	rpCovPlaceSoaCol
	rpCovPlaceBehindIndex
	rpCovPlaceNestedStruct

	// Element types.
	rpCovTypeI64
	rpCovTypeU8
	rpCovTypeI32
	rpCovTypeF32
	rpCovTypeF64
	rpCovTypeBool
	rpCovTypeStruct
	rpCovTypeUnion
	rpCovTypeHandle
	rpCovTypeLanes

	// parts(n, size) expressions and range shapes (39.2, 39.6).
	rpCovPartsLit
	rpCovPartsVar
	rpCovPartsLen
	rpCovPartsSum
	rpCovRangeZero
	rpCovRangeOne
	rpCovRangeDivides
	rpCovRangeNotDivides
	rpCovRangeSizeAboveN
	rpCovPartStart
	rpCovPartLen
	rpCovPartIndex

	// Stops (39.6).
	rpCovStopR0511PieceLen
	rpCovStopR0511ElemLen
	rpCovStopR0511BadSize
	rpCovStopR0511NegN
	rpCovStopR0101
	rpCovStopR0102
	rpCovStopR0103
	rpCovStopR0104
	rpCovStopR0201
	rpCovStopR0301
	rpCovStopNone
	rpCovStopOnePart
	rpCovStopMultiPart
	rpCovStopCaught
	rpCovStopUncaught

	// Calls, loops, chaining, functions.
	rpCovCallHelper
	rpCovCallGeneric
	rpCovPartLoop
	rpCovChain
	rpCovInLoop
	rpCovInFunction

	rpCovCount
)

var rpCovNames = [rpCovCount]string{
	"piece_ref", "piece_mut", "elem_ref", "elem_mut",
	"place_array", "place_slice", "place_list", "place_list_field",
	"place_pool_rows", "place_map_values", "place_map_keys", "place_soa_col",
	"place_behind_index", "place_nested_struct",
	"type_i64", "type_u8", "type_i32", "type_f32", "type_f64",
	"type_bool", "type_struct", "type_union", "type_handle", "type_lanes",
	"parts_lit", "parts_var", "parts_len", "parts_sum",
	"range_zero", "range_one", "range_divides", "range_not_divides", "range_size_above_n",
	"part_start", "part_len", "part_index",
	"stop_r0511_piece_len", "stop_r0511_elem_len", "stop_r0511_bad_size", "stop_r0511_neg_n",
	"stop_r0101", "stop_r0102", "stop_r0103", "stop_r0104", "stop_r0201", "stop_r0301",
	"stop_none", "stop_one_part", "stop_multi_part", "stop_caught", "stop_uncaught",
	"call_helper", "call_generic", "part_loop", "chain", "in_loop", "in_function",
}

// randomParallelResult is the expected outcome of running a generated program.
type randomParallelResult struct {
	ExitCode    int
	Stdout      string
	CaughtStops []string // stop codes caught by attempt, in order (34.6)
	StopCode    string   // uncaught stop code, empty when ExitCode == 0
}

// randomParallelCase pairs a generated program with its expected result for
// interpreter tests and for the future multi-threaded compiler test.
type randomParallelCase struct {
	Seed   uint64
	Index  int
	Source string
	Want   randomParallelResult
}

// randomParallelPrograms returns count deterministic (source, expected result)
// pairs for seed, starting at index 0.
func randomParallelPrograms(seed uint64, count int) []randomParallelCase {
	cases := make([]randomParallelCase, count)
	for i := range count {
		c, _ := genRandomParallelCase(seed, i)
		cases[i] = c
	}
	return cases
}

// --- Model helpers matching the Chidoli helper functions byte-for-byte ---

func rpNumParts(n, size int64) int64 {
	if n == 0 {
		return 0
	}
	return (n-1)/size + 1
}

func rpStepCalc(x, idx, start, plen int64) int64 {
	acc := x + idx*3 + start*5 + plen*7
	for j := int64(0); j < 3; j++ {
		acc = acc*3 + j + 1
	}
	return acc
}

func rpHashI64(xs []int64) int64 {
	var h int64 = 17
	for _, v := range xs {
		h = h*31 + v
	}
	return h
}

func rpHashU8(xs []uint8) int64 {
	var h int64 = 23
	for _, v := range xs {
		h = h*31 + int64(v)
	}
	return h
}

func rpHashI32(xs []int32) int64 {
	var h int64 = 29
	for _, v := range xs {
		h = h*31 + int64(v)
	}
	return h
}

func rpHashBool(xs []bool) int64 {
	var h int64 = 37
	for _, v := range xs {
		b := int64(0)
		if v {
			b = 1
		}
		h = h*31 + b
	}
	return h
}

func rpHashF32(xs []float32) uint64 {
	var h uint64 = 14695981039346656037
	var b [4]byte
	for _, v := range xs {
		bits := math.Float32bits(v)
		if math.IsNaN(float64(v)) {
			bits = 0x7fc00000
		}
		binary.LittleEndian.PutUint32(b[:], bits)
		for _, c := range b {
			h = (h ^ uint64(c)) * 1099511628211
		}
	}
	return h
}

func rpHashF64(xs []float64) uint64 {
	var h uint64 = 14695981039346656037
	var b [8]byte
	for _, v := range xs {
		bits := math.Float64bits(v)
		if math.IsNaN(v) {
			bits = 0x7ff8000000000000
		}
		binary.LittleEndian.PutUint64(b[:], bits)
		for _, c := range b {
			h = (h ^ uint64(c)) * 1099511628211
		}
	}
	return h
}

type rpPair struct {
	a int64
	b int32
}

func rpHashPairs(xs []rpPair) int64 {
	var h int64 = 41
	for _, p := range xs {
		h = h*31 + p.a
		h = h*31 + int64(p.b)
	}
	return h
}

type rpItemKind int

const (
	rpItemEmpty rpItemKind = iota
	rpItemNum
	rpItemSmall
)

type rpItem struct {
	kind  rpItemKind
	num   int64
	small uint8
}

func rpHashItems(xs []rpItem) int64 {
	var h int64 = 43
	for _, it := range xs {
		switch it.kind {
		case rpItemEmpty:
			h = h*31 + 1
		case rpItemNum:
			h = h*31 + 2
			h = h*31 + it.num
		case rpItemSmall:
			h = h*31 + 3
			h = h*31 + int64(it.small)
		}
	}
	return h
}

func rpHashLanes(xs [][4]int32) int64 {
	var h int64 = 53
	for _, v := range xs {
		for l := range 4 {
			h = h*31 + int64(v[l])
		}
	}
	return h
}

// rpStopSpec describes a stop scenario to inject into a parallel statement.
type rpStopSpec struct {
	kind       int // 0=none, 1=R0511 piece len, 2=R0511 elem len, 3=R0511 bad size, 4=R0511 neg n, 5=part stop
	partCode1  int // 101, 102, 103, 104, 201, 301
	partCode2  int // 0 for single-part stop, else second part's code
	stopPart1  int
	stopPart2  int
	badSizeVal int // 0 or negative
}

func rpStopCodeStr(code int) string {
	return fmt.Sprintf("R0%d", code)
}

const rpPrelude = `struct Pair {
    a: i64
    b: i32
}

struct Inner {
    arr: [8]i64
    tag: i32
}

struct Outer {
    inner: Inner
    bias: i64
}

struct ListBox {
    xs: List[i64]
    bias: i64
}

struct Dot {
    x: f64
    y: f32
    tag: i32
}

union Item {
    Empty
    Num(i64)
    Small(u8)
}

fn step_calc(x: i64, idx: i64, start: i64, plen: i64) -> i64 {
    var acc: i64 = wrapping_add(
        wrapping_add(x, wrapping_mul(idx, 3)),
        wrapping_add(wrapping_mul(start, 5), wrapping_mul(plen, 7)),
    )
    for j in 0..3 {
        acc = wrapping_add(wrapping_mul(acc, 3), j + 1)
    }
    return acc
}

fn generic_copy[T](dst: mut []T, src: ref []T) {
    for i in 0..dst.len {
        dst[i] = copy(src[i])
    }
}

fn generic_swap_elem[T](dst: mut T, src: ref T) {
    dst = copy(src)
}

fn par_i64_chain(dst: mut []i64, src: ref []i64, part_sum: mut i64, bias: i64, p_idx: i64, p_start: i64, p_len: i64) {
    var total: i64 = 0
    for i in 0..dst.len {
        let v = step_calc(wrapping_add(src[i], bias), p_idx, p_start + i, p_len)
        dst[i] = v
        total = wrapping_add(total, v)
    }
    part_sum = total
}

fn par_i64_via_generic(dst: mut []i64, src: ref []i64, delta: i64) {
    generic_copy(mut dst, src)
    for i in 0..dst.len {
        dst[i] = wrapping_add(dst[i], delta)
    }
}

fn par_i64_elem_add(dst: mut i64, src: ref i64, k: i64) {
    dst = wrapping_add(wrapping_add(dst, src), k)
}

fn par_u8_bool(dst_u: mut []u8, src_u: ref []u8, dst_b: mut []bool, key: u8, p_start: i64) {
    for i in 0..dst_u.len {
        let v = wrapping_add(src_u[i], wrapping_add(key, u8((p_start + i) & 255)))
        dst_u[i] = v
        dst_b[i] = (v & 1) == 0
    }
}

fn par_u8_elem(dst: mut u8, src: ref u8, p_idx: i64) {
    dst = wrapping_add(src, u8(p_idx & 255))
}

fn par_i32_lanes(dst_v: mut []i32x4, src_v: ref []i32x4, dst_i: mut []i32, lane_elem: i32, p_start: i64) {
    let add_v: i32x4 = filled(lane_elem)
    for i in 0..dst_v.len {
        let w = wrapping_add(src_v[i], add_v)
        dst_v[i] = w
        dst_i[i] = wrapping_add(w[0], i32(p_start + i))
    }
}

fn par_floats(dst64: mut []f64, src64: ref []f64, dst32: mut []f32, src32: ref []f32, p_start: i64) {
    for i in 0..dst64.len {
        let g = p_start + i
        if g == 0 {
            dst64[i] = -0.0
            dst32[i] = -0.0
        } else if g == 1 {
            dst64[i] = 0.0
            dst32[i] = 0.0
        } else if g == 2 {
            dst64[i] = 0.0 / 0.0
            dst32[i] = 0.0 / 0.0
        } else {
            dst64[i] = src64[i] * 1.5 + f64(g)
            dst32[i] = src32[i] * 0.5 - f32(g)
        }
    }
}

fn par_struct_union(dst_p: mut []Pair, src_p: ref []Pair, dst_u: mut []Item, src_u: ref []Item, p_start: i64) {
    for i in 0..dst_p.len {
        let g = p_start + i
        dst_p[i] = Pair{a: wrapping_add(src_p[i].a, g * 2), b: wrapping_add(src_p[i].b, i32(g))}
        match src_u[i] {
            Item.Empty {
                dst_u[i] = Item.Num(g + 10)
            }
            Item.Num(v) {
                dst_u[i] = Item.Small(u8((v + g) & 255))
            }
            Item.Small(u) {
                dst_u[i] = Item.Empty
            }
        }
    }
}

fn par_soa_cols(xs: mut []f64, ys: mut []f32, tags: mut []i32, ref_tags: ref []i32, p_start: i64) {
    for i in 0..xs.len {
        let g = p_start + i
        xs[i] = f64(ref_tags[i]) * 0.25 + f64(g)
        ys[i] = f32(g) - 0.5
        tags[i] = wrapping_add(ref_tags[i], i32(g + 1))
    }
}

fn par_soa_blend(ys: mut []f32, xs: ref []f64, tags: ref []i32) {
    for i in 0..ys.len {
        ys[i] = ys[i] + f32(xs[i]) + f32(tags[i]) * 0.25
    }
}

fn par_pool_handles(out: mut []i64, hs: ref []Handle[i64], pool: ref Pool[i64], p_start: i64) {
    for i in 0..out.len {
        match get(pool, hs[i]) {
            Some(v) {
                out[i] = wrapping_add(v, p_start + i)
            }
            None {
                out[i] = -1
            }
        }
    }
}

fn par_pool_rows_bump(rows: mut []i64, delta: i64, p_idx: i64) {
    for i in 0..rows.len {
        rows[i] = wrapping_add(rows[i], delta + p_idx)
    }
}

fn par_map_kv(vals: mut []i64, keys: ref []i64, mult: i64, p_len: i64) {
    for i in 0..vals.len {
        vals[i] = wrapping_add(wrapping_mul(keys[i], mult), p_len)
    }
}

fn par_map_elem(val: mut i64, key: ref i64, p_idx: i64) {
    val = wrapping_add(val, wrapping_add(key, p_idx))
}

fn par_stop_worker(out: mut []i64, stop_p1: i64, code1: i64, stop_p2: i64, code2: i64, p_idx: i64, p_start: i64) {
    for i in 0..out.len {
        out[i] = wrapping_add(p_start + i, 100)
    }
    var code: i64 = 0
    if p_idx == stop_p1 {
        code = code1
    } else if p_idx == stop_p2 {
        code = code2
    }
    if code == 101 {
        var big: i64 = 9223372036854775807
        big += 1
        out[0] = big
    } else if code == 102 {
        let z: i64 = 0
        out[0] = 100 / z
    } else if code == 103 {
        let sh: i64 = 64
        out[0] = 1 << u32(sh)
    } else if code == 104 {
        let neg: i64 = -5
        out[0] = i64(u8(neg))
    } else if code == 201 {
        let oob: i64 = out.len
        out[0] = out[oob]
    } else if code == 301 {
        assert(false)
    }
}

fn run_in_fn(dst: mut []i64, src: ref []i64, sums: mut []i64, sz: i64, bias: i64) {
    parallel part in parts(dst.len, sz) {
        par_i64_chain(mut dst[part], src[part], mut sums[part.index], bias, part.index, part.start, part.len)
    }
}

fn try_stop_step(out: mut []i64, elems: mut []i64, n: i64, sz: i64, sp1: i64, c1: i64, sp2: i64, c2: i64, use_elem: bool) {
    if use_elem {
        parallel part in parts(n, sz) {
            par_i64_elem_add(mut elems[part.index], out[part.index], part.index)
        }
    } else {
        parallel part in parts(n, sz) {
            par_stop_worker(mut out[part], sp1, c1, sp2, c2, part.index, part.start)
        }
    }
}

fn hash_i64(xs: ref []i64) -> i64 {
    var h: i64 = 17
    for i in 0..xs.len {
        h = wrapping_add(wrapping_mul(h, 31), xs[i])
    }
    return h
}

fn hash_u8(xs: ref []u8) -> i64 {
    var h: i64 = 23
    for i in 0..xs.len {
        h = wrapping_add(wrapping_mul(h, 31), i64(xs[i]))
    }
    return h
}

fn hash_i32(xs: ref []i32) -> i64 {
    var h: i64 = 29
    for i in 0..xs.len {
        h = wrapping_add(wrapping_mul(h, 31), i64(xs[i]))
    }
    return h
}

fn hash_bool(xs: ref []bool) -> i64 {
    var h: i64 = 37
    for i in 0..xs.len {
        let b: i64 = select(xs[i], 1, 0)
        h = wrapping_add(wrapping_mul(h, 31), b)
    }
    return h
}

fn hash_f32(xs: ref []f32, buf: mut List[u8]) -> u64 {
    var h: u64 = 14695981039346656037
    for i in 0..xs.len {
        clear(mut buf)
        append_bytes(mut buf, xs[i])
        for j in 0..buf.len {
            h = wrapping_mul(h ^ u64(buf[j]), 1099511628211)
        }
    }
    return h
}

fn hash_f64(xs: ref []f64, buf: mut List[u8]) -> u64 {
    var h: u64 = 14695981039346656037
    for i in 0..xs.len {
        clear(mut buf)
        append_bytes(mut buf, xs[i])
        for j in 0..buf.len {
            h = wrapping_mul(h ^ u64(buf[j]), 1099511628211)
        }
    }
    return h
}

fn hash_pairs(xs: ref []Pair) -> i64 {
    var h: i64 = 41
    for i in 0..xs.len {
        h = wrapping_add(wrapping_mul(h, 31), xs[i].a)
        h = wrapping_add(wrapping_mul(h, 31), i64(xs[i].b))
    }
    return h
}

fn hash_items(xs: ref []Item) -> i64 {
    var h: i64 = 43
    for i in 0..xs.len {
        match xs[i] {
            Item.Empty {
                h = wrapping_add(wrapping_mul(h, 31), 1)
            }
            Item.Num(v) {
                h = wrapping_add(wrapping_mul(h, 31), 2)
                h = wrapping_add(wrapping_mul(h, 31), v)
            }
            Item.Small(u) {
                h = wrapping_add(wrapping_mul(h, 31), 3)
                h = wrapping_add(wrapping_mul(h, 31), i64(u))
            }
        }
    }
    return h
}

fn hash_lanes(xs: ref []i32x4) -> i64 {
    var h: i64 = 53
    for i in 0..xs.len {
        let v = xs[i]
        for l in 0..4 {
            h = wrapping_add(wrapping_mul(h, 31), i64(v[l]))
        }
    }
    return h
}

`

// pickRangeShape chooses (n, size, nExpr, sizeExpr) for a given range shape and
// parts expression form, recording coverage.
func pickRangeShape(r *splitMix64, shape, exprForm int, varName string, maxN int, cov *[rpCovCount]int) (n, sz int64, nExpr, szExpr string) {
	switch shape {
	case 0: // zero parts
		n = 0
		sz = int64(1 + r.intn(4))
		cov[rpCovRangeZero]++
	case 1: // one part (size == n)
		n = int64(1 + r.intn(min(4, maxN)))
		sz = n
		cov[rpCovRangeOne]++
	case 2: // divides (>= 2 parts)
		sz = int64(2)
		if maxN >= 6 && r.chance(1, 2) {
			sz = 3
		}
		parts := int64(2 + r.intn(max(1, maxN/int(sz)-1)))
		n = sz * parts
		if n > int64(maxN) {
			n = sz * 2
		}
		cov[rpCovRangeDivides]++
	case 3: // does not divide (>= 2 parts)
		sz = int64(3)
		if maxN < 4 {
			sz = 2
			n = 3
		} else {
			n = int64(4 + r.intn(maxN-3))
			if n%sz == 0 {
				if n < int64(maxN) {
					n++
				} else {
					n--
				}
			}
		}
		cov[rpCovRangeNotDivides]++
	default: // size > n (with n > 0)
		n = int64(1 + r.intn(min(5, maxN)))
		sz = n + int64(1+r.intn(4))
		cov[rpCovRangeSizeAboveN]++
	}

	switch exprForm {
	case 0: // literals
		nExpr = fmt.Sprintf("%d", n)
		szExpr = fmt.Sprintf("%d", sz)
		cov[rpCovPartsLit]++
	case 1: // variables (caller binds varName_n and varName_s)
		nExpr = varName + "_n"
		szExpr = varName + "_s"
		cov[rpCovPartsVar]++
	case 2: // .len
		nExpr = varName + ".len"
		szExpr = fmt.Sprintf("%d", sz)
		cov[rpCovPartsLen]++
	default: // sums
		n1 := n / 2
		n2 := n - n1
		s1 := sz / 2
		s2 := sz - s1
		nExpr = fmt.Sprintf("%d + %d", n1, n2)
		szExpr = fmt.Sprintf("%d + %d", s1, s2)
		cov[rpCovPartsSum]++
	}
	return n, sz, nExpr, szExpr
}

func genRandomParallelCase(seed uint64, idx int) (randomParallelCase, [rpCovCount]int) {
	r := newRNG(seed, idx)
	var cov [rpCovCount]int
	var b strings.Builder
	var want strings.Builder
	var caught []string
	var uncaught string

	b.WriteString(rpPrelude)
	b.WriteString("fn main() {\n")
	b.WriteString("    arena work(65536) {\n")
	b.WriteString("        var fbuf: List[u8] = alloc_list(mut work, 16)\n")

	// --- Scenario 1: Chained arrays, slices, lists, list fields, in-loop, in-fn ---
	{
		shape := idx % 5
		exprForm := idx % 4
		n, sz, _, szExpr := pickRangeShape(r, shape, exprForm, "s1", 8, &cov)
		// For .len form, allocate exact length n so s1_arr.len == n.
		arrLen := n
		if arrLen == 0 && exprForm != 2 {
			// Still allocate length 0 slice so piece length matches n == 0.
			arrLen = 0
		}
		np := rpNumParts(n, sz)
		bias1 := int64(1 + r.intn(15))
		bias2 := int64(1 + r.intn(15))

		// Model arrays/slices/lists of length arrLen.
		srcArr := make([]int64, arrLen)
		dstSlice := make([]int64, arrLen)
		midList := make([]int64, arrLen)
		boxList := make([]int64, arrLen)
		sums := make([]int64, np)

		fmt.Fprintf(&b, "        var s1_src: []i64 = alloc_zeroed(mut work, %d)\n", arrLen)
		for i := range int(arrLen) {
			v := int64(r.intn(40) - 10)
			srcArr[i] = v
			fmt.Fprintf(&b, "        s1_src[%d] = %d\n", i, v)
		}
		fmt.Fprintf(&b, "        var s1_dst: []i64 = alloc_zeroed(mut work, %d)\n", arrLen)
		fmt.Fprintf(&b, "        var s1_list: List[i64] = alloc_list(mut work, %d)\n", max(int(arrLen), 1))
		for i := range int(arrLen) {
			v := int64(r.intn(20))
			midList[i] = v
			fmt.Fprintf(&b, "        append(mut s1_list, %d)\n", v)
		}
		fmt.Fprintf(&b, "        var s1_box = ListBox{xs: alloc_list(mut work, %d), bias: %d}\n", max(int(arrLen), 1), bias2)
		for i := range int(arrLen) {
			v := int64(r.intn(20))
			boxList[i] = v
			fmt.Fprintf(&b, "        append(mut s1_box.xs, %d)\n", v)
		}
		fmt.Fprintf(&b, "        var s1_sums: []i64 = alloc_zeroed(mut work, %d)\n", np)
		fmt.Fprintf(&b, "        let s1_n: i64 = %d\n", n)
		fmt.Fprintf(&b, "        let s1_s: i64 = %d\n", sz)

		nExpr := fmt.Sprintf("%d", n)
		switch exprForm {
		case 1:
			nExpr = "s1_n"
		case 2:
			nExpr = "s1_src.len"
		case 3:
			nExpr = fmt.Sprintf("%d + %d", n/2, n-n/2)
		}

		// Statement 1a: slice mut piece, slice ref piece, slice mut element, helper + loop.
		fmt.Fprintf(&b, "        parallel part in parts(%s, %s) {\n", nExpr, szExpr)
		fmt.Fprintf(&b, "            par_i64_chain(mut s1_dst[part], s1_src[part], mut s1_sums[part.index], %d, part.index, part.start, part.len)\n", bias1)
		b.WriteString("        }\n")
		b.WriteString("        print(hash_i64(s1_dst))\n")
		b.WriteString("        print(hash_i64(s1_sums))\n")

		cov[rpCovPieceMut]++
		cov[rpCovPieceRef]++
		cov[rpCovElemMut]++
		cov[rpCovPlaceSlice]++
		cov[rpCovTypeI64]++
		cov[rpCovPartIndex]++
		cov[rpCovPartStart]++
		cov[rpCovPartLen]++
		cov[rpCovCallHelper]++
		cov[rpCovPartLoop]++
		cov[rpCovStopNone]++

		for k := int64(0); k < np; k++ {
			start := k * sz
			plen := min(sz, n-start)
			var tot int64
			for i := int64(0); i < plen; i++ {
				v := rpStepCalc(srcArr[start+i]+bias1, k, start+i, plen)
				dstSlice[start+i] = v
				tot += v
			}
			sums[k] = tot
		}
		fmt.Fprintf(&want, "%d\n%d\n", rpHashI64(dstSlice), rpHashI64(sums))

		// Statement 1b (chained): reads s1_dst, writes s1_list (List[i64]) via generic helper.
		fmt.Fprintf(&b, "        parallel part in parts(s1_list.len, %d) {\n", sz)
		fmt.Fprintf(&b, "            par_i64_via_generic(mut s1_list[part], s1_dst[part], %d)\n", bias2)
		b.WriteString("        }\n")
		b.WriteString("        print(hash_i64(s1_list))\n")

		cov[rpCovPlaceList]++
		cov[rpCovCallGeneric]++
		cov[rpCovChain]++
		for k := int64(0); k < np; k++ {
			start := k * sz
			plen := min(sz, n-start)
			for i := int64(0); i < plen; i++ {
				midList[start+i] = dstSlice[start+i] + bias2
			}
		}
		fmt.Fprintf(&want, "%d\n", rpHashI64(midList))

		// Statement 1c (chained, in loop): reads s1_list, writes s1_box.xs (list field),
		// then reads s1_box.xs as ref piece back into s1_list.
		b.WriteString("        for step in 0..2 {\n")
		fmt.Fprintf(&b, "            parallel part in parts(s1_box.xs.len, %d) {\n", sz)
		b.WriteString("                par_i64_via_generic(mut s1_box.xs[part], s1_list[part], step + 1)\n")
		b.WriteString("            }\n")
		b.WriteString("            print(hash_i64(s1_box.xs))\n")
		fmt.Fprintf(&b, "            parallel part in parts(s1_box.xs.len, %d) {\n", sz)
		b.WriteString("                par_i64_via_generic(mut s1_list[part], s1_box.xs[part], step)\n")
		b.WriteString("            }\n")
		b.WriteString("            print(hash_i64(s1_list))\n")
		b.WriteString("        }\n")

		cov[rpCovPlaceListField]++
		cov[rpCovInLoop]++
		for step := int64(0); step < 2; step++ {
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := min(sz, n-start)
				for i := int64(0); i < plen; i++ {
					boxList[start+i] = midList[start+i] + step + 1
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(boxList))
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := min(sz, n-start)
				for i := int64(0); i < plen; i++ {
					midList[start+i] = boxList[start+i] + step
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(midList))
		}

		// Statement 1d (in function): calls run_in_fn reading s1_box.xs, writing s1_dst.
		fmt.Fprintf(&b, "        run_in_fn(mut s1_dst, s1_box.xs, mut s1_sums, %d, %d)\n", sz, bias1+1)
		b.WriteString("        print(hash_i64(s1_dst))\n")
		b.WriteString("        print(hash_i64(s1_sums))\n")

		cov[rpCovInFunction]++
		for k := int64(0); k < np; k++ {
			start := k * sz
			plen := min(sz, n-start)
			var tot int64
			for i := int64(0); i < plen; i++ {
				v := rpStepCalc(boxList[start+i]+bias1+1, k, start+i, plen)
				dstSlice[start+i] = v
				tot += v
			}
			sums[k] = tot
		}
		fmt.Fprintf(&want, "%d\n%d\n", rpHashI64(dstSlice), rpHashI64(sums))
	}

	// --- Scenario 2: Arrays, nested structs, places behind indices, generic parallel callee ---
	{
		sz := int64(2 + r.intn(3)) // 2..4 (covers divides & not-divides on len 8)
		np := rpNumParts(8, sz)
		row := r.intn(3)
		srcRow := (row + 1) % 3

		var outerArr [8]int64
		var grid [3][8]int64
		var elemDst [8]int64

		b.WriteString("        var s2_outer = Outer{inner: Inner{arr: zeroed(), tag: 1}, bias: 5}\n")
		b.WriteString("        var s2_grid: [3][8]i64 = zeroed()\n")
		b.WriteString("        var s2_elems: [8]i64 = zeroed()\n")
		for i := range 8 {
			v1 := int64(r.intn(50) - 20)
			v2 := int64(r.intn(50) - 20)
			outerArr[i] = v1
			grid[srcRow][i] = v2
			fmt.Fprintf(&b, "        s2_outer.inner.arr[%d] = %d\n", i, v1)
			fmt.Fprintf(&b, "        s2_grid[%d][%d] = %d\n", srcRow, i, v2)
		}

		// Statement 2a: generic callee on nested struct array piece & behind-index piece.
		fmt.Fprintf(&b, "        parallel part in parts(8, %d) {\n", sz)
		fmt.Fprintf(&b, "            generic_copy(mut s2_grid[%d][part], s2_outer.inner.arr[part])\n", row)
		b.WriteString("        }\n")
		fmt.Fprintf(&b, "        print(hash_i64(s2_grid[%d]))\n", row)

		cov[rpCovPlaceArray]++
		cov[rpCovPlaceNestedStruct]++
		cov[rpCovPlaceBehindIndex]++
		cov[rpCovCallGeneric]++
		for i := range 8 {
			grid[row][i] = outerArr[i]
		}
		fmt.Fprintf(&want, "%d\n", rpHashI64(grid[row][:]))

		// Statement 2b: mut element behind index & ref element in nested struct.
		fmt.Fprintf(&b, "        parallel part in parts(8, %d) {\n", sz)
		fmt.Fprintf(&b, "            generic_swap_elem(mut s2_elems[part.index], s2_outer.inner.arr[part.index])\n")
		b.WriteString("        }\n")
		b.WriteString("        print(hash_i64(s2_elems))\n")

		cov[rpCovElemMut]++
		cov[rpCovElemRef]++
		for k := int64(0); k < np; k++ {
			elemDst[k] = outerArr[k]
		}
		fmt.Fprintf(&want, "%d\n", rpHashI64(elemDst[:]))

		// Statement 2c: mut element of nested struct array, ref element behind index.
		fmt.Fprintf(&b, "        parallel part in parts(8, %d) {\n", sz)
		fmt.Fprintf(&b, "            par_i64_elem_add(mut s2_outer.inner.arr[part.index], s2_grid[%d][part.index], part.index + 2)\n", srcRow)
		b.WriteString("        }\n")
		b.WriteString("        print(hash_i64(s2_outer.inner.arr))\n")

		for k := int64(0); k < np; k++ {
			outerArr[k] = outerArr[k] + grid[srcRow][k] + k + 2
		}
		fmt.Fprintf(&want, "%d\n", rpHashI64(outerArr[:]))

		// Statement 2d: mut piece of nested struct array, ref piece behind index.
		fmt.Fprintf(&b, "        parallel part in parts(8, %d) {\n", sz)
		fmt.Fprintf(&b, "            par_i64_via_generic(mut s2_outer.inner.arr[part], s2_grid[%d][part], 3)\n", row)
		b.WriteString("        }\n")
		b.WriteString("        print(hash_i64(s2_outer.inner.arr))\n")

		for i := range 8 {
			outerArr[i] = grid[row][i] + 3
		}
		fmt.Fprintf(&want, "%d\n", rpHashI64(outerArr[:]))
	}

	// --- Scenario 3: Varied element types (rotate two groups per program) ---
	// Group 0: u8 + bool
	// Group 1: i32 + lanes (i32x4)
	// Group 2: f32 + f64 (including -0.0, +0.0, NaN)
	// Group 3: struct (Pair) + union (Item)
	gA := idx % 4
	gB := (idx + 1 + r.intn(3)) % 4
	for _, grp := range []int{gA, gB} {
		switch grp {
		case 0: // u8 + bool
			const n = 7
			sz := int64(2 + r.intn(3))
			np := rpNumParts(n, sz)
			var srcU [n]uint8
			var dstU [n]uint8
			var dstB [n]bool
			var elemU [n]uint8
			key := uint8(1 + r.intn(50))

			b.WriteString("        var s3_su: [7]u8 = zeroed()\n")
			b.WriteString("        var s3_du: [7]u8 = zeroed()\n")
			b.WriteString("        var s3_db: [7]bool = zeroed()\n")
			b.WriteString("        var s3_eu: [7]u8 = zeroed()\n")
			for i := range n {
				srcU[i] = uint8(r.intn(200))
				fmt.Fprintf(&b, "        s3_su[%d] = %d\n", i, srcU[i])
			}
			fmt.Fprintf(&b, "        parallel part in parts(s3_su.len, %d) {\n", sz)
			fmt.Fprintf(&b, "            par_u8_bool(mut s3_du[part], s3_su[part], mut s3_db[part], %d, part.start)\n", key)
			b.WriteString("        }\n")
			b.WriteString("        print(hash_u8(s3_du))\n")
			b.WriteString("        print(hash_bool(s3_db))\n")

			fmt.Fprintf(&b, "        parallel part in parts(s3_su.len, %d) {\n", sz)
			b.WriteString("            par_u8_elem(mut s3_eu[part.index], s3_du[part.index], part.index)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_u8(s3_eu))\n")

			cov[rpCovTypeU8]++
			cov[rpCovTypeBool]++
			for i := range n {
				v := srcU[i] + key + uint8(i)
				dstU[i] = v
				dstB[i] = (v & 1) == 0
			}
			for k := int64(0); k < np; k++ {
				elemU[k] = dstU[k] + uint8(k)
			}
			fmt.Fprintf(&want, "%d\n%d\n%d\n", rpHashU8(dstU[:]), rpHashBool(dstB[:]), rpHashU8(elemU[:]))

		case 1: // i32 + lanes (i32x4), including lane element v[part.index]
			const n = 6
			sz := int64(2) // 3 parts <= 4 lanes so lv[part.index] is in range!
			var srcV [n][4]int32
			var dstV [n][4]int32
			var dstI [n]int32
			var laneArg [4]int32

			b.WriteString("        var s3_sv: [6]i32x4 = zeroed()\n")
			b.WriteString("        var s3_dv: [6]i32x4 = zeroed()\n")
			b.WriteString("        var s3_di: [6]i32 = zeroed()\n")
			b.WriteString("        var s3_la: [4]i32 = zeroed()\n")
			for l := range 4 {
				laneArg[l] = int32(r.intn(20) - 5)
				fmt.Fprintf(&b, "        s3_la[%d] = %d\n", l, laneArg[l])
			}
			b.WriteString("        let s3_lv: i32x4 = load4(s3_la, 0)\n")
			for i := range n {
				v := int32(r.intn(30) - 10)
				for l := range 4 {
					srcV[i][l] = v
				}
				fmt.Fprintf(&b, "        s3_sv[%d] = filled(%d)\n", i, v)
			}
			fmt.Fprintf(&b, "        parallel part in parts(6, %d) {\n", sz)
			b.WriteString("            par_i32_lanes(mut s3_dv[part], s3_sv[part], mut s3_di[part], s3_lv[part.index], part.start)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_lanes(s3_dv))\n")
			b.WriteString("        print(hash_i32(s3_di))\n")

			cov[rpCovTypeI32]++
			cov[rpCovTypeLanes]++
			for k := int64(0); k < 3; k++ {
				start := k * sz
				le := laneArg[k]
				for i := int64(0); i < sz; i++ {
					g := start + i
					for l := range 4 {
						dstV[g][l] = srcV[g][l] + le
					}
					dstI[g] = dstV[g][0] + int32(g)
				}
			}
			fmt.Fprintf(&want, "%d\n%d\n", rpHashLanes(dstV[:]), rpHashI32(dstI[:]))

		case 2: // f32 + f64 (including -0.0, +0.0, NaN)
			const n = 6
			sz := int64(2 + r.intn(2)) // 2 or 3
			var src64 [n]float64
			var dst64 [n]float64
			var src32 [n]float32
			var dst32 [n]float32

			b.WriteString("        var s3_s64: [6]f64 = zeroed()\n")
			b.WriteString("        var s3_d64: [6]f64 = zeroed()\n")
			b.WriteString("        var s3_s32: [6]f32 = zeroed()\n")
			b.WriteString("        var s3_d32: [6]f32 = zeroed()\n")
			for i := range n {
				v64 := float64(r.intn(10)-4) * 0.5
				v32 := float32(r.intn(10)-4) * 0.5
				src64[i] = v64
				src32[i] = v32
				fmt.Fprintf(&b, "        s3_s64[%d] = %.1f\n", i, v64)
				fmt.Fprintf(&b, "        s3_s32[%d] = %.1f\n", i, v32)
			}
			fmt.Fprintf(&b, "        parallel part in parts(6, %d) {\n", sz)
			b.WriteString("            par_floats(mut s3_d64[part], s3_s64[part], mut s3_d32[part], s3_s32[part], part.start)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_f64(s3_d64, mut fbuf))\n")
			b.WriteString("        print(hash_f32(s3_d32, mut fbuf))\n")
			// Explicit comparisons for NaN and zeros.
			b.WriteString("        print(s3_d64[2] == s3_d64[2])\n")
			b.WriteString("        print(s3_d64[0] == s3_d64[1])\n")
			b.WriteString("        print(1.0 / s3_d64[0] < 0.0)\n")
			b.WriteString("        print(1.0 / s3_d64[1] > 0.0)\n")

			cov[rpCovTypeF32]++
			cov[rpCovTypeF64]++
			for i := range n {
				switch i {
				case 0:
					dst64[i] = math.Copysign(0, -1)
					dst32[i] = float32(math.Copysign(0, -1))
				case 1:
					dst64[i] = 0.0
					dst32[i] = 0.0
				case 2:
					dst64[i] = math.NaN()
					dst32[i] = float32(math.NaN())
				default:
					dst64[i] = src64[i]*1.5 + float64(i)
					dst32[i] = src32[i]*0.5 - float32(i)
				}
			}
			fmt.Fprintf(&want, "%d\n%d\nfalse\ntrue\ntrue\ntrue\n", rpHashF64(dst64[:]), rpHashF32(dst32[:]))

		default: // struct (Pair) + union (Item)
			const n = 5
			sz := int64(2)
			var srcP [n]rpPair
			var dstP [n]rpPair
			var srcU [n]rpItem
			var dstU [n]rpItem

			b.WriteString("        var s3_sp: [5]Pair = zeroed()\n")
			b.WriteString("        var s3_dp: [5]Pair = zeroed()\n")
			b.WriteString("        var s3_su2: [5]Item = filled(Item.Empty)\n")
			b.WriteString("        var s3_du2: [5]Item = filled(Item.Empty)\n")
			for i := range n {
				a := int64(r.intn(20) - 5)
				bv := int32(r.intn(20) - 5)
				srcP[i] = rpPair{a: a, b: bv}
				fmt.Fprintf(&b, "        s3_sp[%d] = Pair{a: %d, b: %d}\n", i, a, bv)
				switch i % 3 {
				case 0:
					srcU[i] = rpItem{kind: rpItemEmpty}
					fmt.Fprintf(&b, "        s3_su2[%d] = Item.Empty\n", i)
				case 1:
					v := int64(r.intn(30))
					srcU[i] = rpItem{kind: rpItemNum, num: v}
					fmt.Fprintf(&b, "        s3_su2[%d] = Item.Num(%d)\n", i, v)
				default:
					u := uint8(r.intn(100))
					srcU[i] = rpItem{kind: rpItemSmall, small: u}
					fmt.Fprintf(&b, "        s3_su2[%d] = Item.Small(%d)\n", i, u)
				}
			}
			fmt.Fprintf(&b, "        parallel part in parts(5, %d) {\n", sz)
			b.WriteString("            par_struct_union(mut s3_dp[part], s3_sp[part], mut s3_du2[part], s3_su2[part], part.start)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_pairs(s3_dp))\n")
			b.WriteString("        print(hash_items(s3_du2))\n")

			cov[rpCovTypeStruct]++
			cov[rpCovTypeUnion]++
			for i := range n {
				g := int64(i)
				dstP[i] = rpPair{a: srcP[i].a + g*2, b: srcP[i].b + int32(g)}
				switch srcU[i].kind {
				case rpItemEmpty:
					dstU[i] = rpItem{kind: rpItemNum, num: g + 10}
				case rpItemNum:
					dstU[i] = rpItem{kind: rpItemSmall, small: uint8((srcU[i].num + g) & 255)}
				case rpItemSmall:
					dstU[i] = rpItem{kind: rpItemEmpty}
				}
			}
			fmt.Fprintf(&want, "%d\n%d\n", rpHashPairs(dstP[:]), rpHashItems(dstU[:]))
		}
	}

	// --- Scenario 4: Pool rows + handles, Map keys/values, soa columns ---
	{
		// 4a: Pool[i64] + Handle[i64]
		const pn = 5
		psz := int64(2)
		var poolRows [pn]int64
		var hOut [pn]int64
		delta := int64(1 + r.intn(10))

		b.WriteString("        var s4_pool: Pool[i64] = alloc_pool(mut work, 8)\n")
		b.WriteString("        var s4_hs: []Handle[i64] = alloc_zeroed(mut work, 5)\n")
		b.WriteString("        var s4_hout: [5]i64 = zeroed()\n")
		for i := range pn {
			v := int64(10 + r.intn(50))
			poolRows[i] = v
			fmt.Fprintf(&b, "        s4_hs[%d] = insert(mut s4_pool, %d)\n", i, v)
		}
		// Bump pool rows in parallel, then look up handles in parallel.
		fmt.Fprintf(&b, "        parallel part in parts(s4_pool.rows.len, %d) {\n", psz)
		fmt.Fprintf(&b, "            par_pool_rows_bump(mut s4_pool.rows[part], %d, part.index)\n", delta)
		b.WriteString("        }\n")
		b.WriteString("        print(hash_i64(s4_pool.rows))\n")

		fmt.Fprintf(&b, "        parallel part in parts(s4_hs.len, %d) {\n", psz)
		b.WriteString("            par_pool_handles(mut s4_hout[part], s4_hs[part], s4_pool, part.start)\n")
		b.WriteString("        }\n")
		b.WriteString("        print(hash_i64(s4_hout))\n")

		cov[rpCovPlacePoolRows]++
		cov[rpCovTypeHandle]++
		for k := int64(0); k < rpNumParts(pn, psz); k++ {
			start := k * psz
			plen := min(psz, pn-start)
			for i := int64(0); i < plen; i++ {
				poolRows[start+i] += delta + k
			}
		}
		for i := range pn {
			hOut[i] = poolRows[i] + int64(i)
		}
		fmt.Fprintf(&want, "%d\n%d\n", rpHashI64(poolRows[:]), rpHashI64(hOut[:]))

		// 4b: Map[i64, i64] keys (ref) and values (mut) — both piece and element.
		const mn = 4
		msz := int64(2)
		var mKeys [mn]int64
		var mVals [mn]int64
		mult := int64(2 + r.intn(5))

		b.WriteString("        var s4_map: Map[i64, i64] = alloc_map(mut work, 8)\n")
		for i := range mn {
			k := int64(100 + i*7)
			v := int64(r.intn(30))
			mKeys[i] = k
			mVals[i] = v
			fmt.Fprintf(&b, "        drop put(mut s4_map, %d, %d)\n", k, v)
		}
		fmt.Fprintf(&b, "        parallel part in parts(s4_map.keys.len, %d) {\n", msz)
		fmt.Fprintf(&b, "            par_map_kv(mut s4_map.values[part], s4_map.keys[part], %d, part.len)\n", mult)
		b.WriteString("        }\n")
		b.WriteString("        print(hash_i64(s4_map.values))\n")

		fmt.Fprintf(&b, "        parallel part in parts(s4_map.keys.len, %d) {\n", msz)
		b.WriteString("            par_map_elem(mut s4_map.values[part.index], s4_map.keys[part.index], part.index)\n")
		b.WriteString("        }\n")
		b.WriteString("        print(hash_i64(s4_map.values))\n")

		cov[rpCovPlaceMapKeys]++
		cov[rpCovPlaceMapValues]++
		for k := int64(0); k < rpNumParts(mn, msz); k++ {
			start := k * msz
			plen := min(msz, mn-start)
			for i := int64(0); i < plen; i++ {
				mVals[start+i] = mKeys[start+i]*mult + plen
			}
		}
		fmt.Fprintf(&want, "%d\n", rpHashI64(mVals[:]))
		for k := int64(0); k < rpNumParts(mn, msz); k++ {
			mVals[k] = mVals[k] + mKeys[k] + k
		}
		fmt.Fprintf(&want, "%d\n", rpHashI64(mVals[:]))

		// 4c: soa [6]Dot columns (mut and ref).
		const sn = 6
		ssz := int64(2)
		var dotX [sn]float64
		var dotY [sn]float32
		var dotTag [sn]int32
		var refTag [sn]int32

		b.WriteString("        var s4_dots: soa [6]Dot = zeroed()\n")
		b.WriteString("        var s4_rtag: [6]i32 = zeroed()\n")
		for i := range sn {
			t := int32(r.intn(30) - 10)
			refTag[i] = t
			fmt.Fprintf(&b, "        s4_rtag[%d] = %d\n", i, t)
		}
		fmt.Fprintf(&b, "        parallel part in parts(6, %d) {\n", ssz)
		b.WriteString("            par_soa_cols(mut s4_dots.x[part], mut s4_dots.y[part], mut s4_dots.tag[part], s4_rtag[part], part.start)\n")
		b.WriteString("        }\n")
		b.WriteString("        print(hash_f64(s4_dots.x, mut fbuf))\n")
		b.WriteString("        print(hash_f32(s4_dots.y, mut fbuf))\n")
		b.WriteString("        print(hash_i32(s4_dots.tag))\n")

		// Second statement blends mut y with ref x and ref tag columns of the same soa array.
		fmt.Fprintf(&b, "        parallel part in parts(6, %d) {\n", ssz)
		b.WriteString("            par_soa_blend(mut s4_dots.y[part], s4_dots.x[part], s4_dots.tag[part])\n")
		b.WriteString("        }\n")
		b.WriteString("        print(hash_f32(s4_dots.y, mut fbuf))\n")

		cov[rpCovPlaceSoaCol]++
		for i := range sn {
			dotX[i] = float64(refTag[i])*0.25 + float64(i)
			dotY[i] = float32(i) - 0.5
			dotTag[i] = refTag[i] + int32(i+1)
		}
		fmt.Fprintf(&want, "%d\n%d\n%d\n", rpHashF64(dotX[:]), rpHashF32(dotY[:]), rpHashI32(dotTag[:]))
		for i := range sn {
			dotY[i] = dotY[i] + float32(dotX[i]) + float32(dotTag[i])*0.25
		}
		fmt.Fprintf(&want, "%d\n", rpHashF32(dotY[:]))
	}

	// --- Scenario 5: Stops inside attempt (caught + rollback check) ---
	// Cycle deterministically through all stop kinds so defaultRandomCount=20
	// hits every single one at least once.
	partCodes := []int{101, 102, 103, 104, 201, 301}
	emitStopAttempt := func(tag string, spec rpStopSpec, inAttempt bool) {
		const outLen = 6
		const elemLen = 2
		var initOut [outLen]int64
		var initElem [elemLen]int64
		for i := range outLen {
			initOut[i] = int64(20 + i*3)
		}
		for i := range elemLen {
			initElem[i] = int64(5 + i)
		}

		fmt.Fprintf(&b, "        var %s_out: [6]i64 = [20, 23, 26, 29, 32, 35]\n", tag)
		fmt.Fprintf(&b, "        var %s_el: [2]i64 = [5, 6]\n", tag)

		var n, sz int64
		var sp1, c1, sp2, c2 int
		useElem := false
		var wantCode string

		switch spec.kind {
		case 0: // no stop
			n, sz = 6, 2
			sp1, c1, sp2, c2 = -1, 0, -1, 0
			cov[rpCovStopNone]++
		case 1: // R0511 piece len mismatch (n=5 != 6 or n=7 != 6)
			n, sz = 5, 2
			if r.chance(1, 2) {
				n = 7
			}
			sp1, c1, sp2, c2 = -1, 0, -1, 0
			wantCode = "R0511"
			cov[rpCovStopR0511PieceLen]++
		case 2: // R0511 elem len too short (numParts=3 > elemLen=2)
			n, sz = 6, 2
			useElem = true
			sp1, c1, sp2, c2 = -1, 0, -1, 0
			wantCode = "R0511"
			cov[rpCovStopR0511ElemLen]++
		case 3: // R0511 size <= 0
			n, sz = 6, int64(spec.badSizeVal)
			sp1, c1, sp2, c2 = -1, 0, -1, 0
			wantCode = "R0511"
			cov[rpCovStopR0511BadSize]++
		case 4: // R0511 n < 0
			n, sz = -1, 2
			sp1, c1, sp2, c2 = -1, 0, -1, 0
			wantCode = "R0511"
			cov[rpCovStopR0511NegN]++
		default: // part stop (1 or 2 parts out of 3 parts: 0, 1, 2)
			n, sz = 6, 2
			sp1, c1 = spec.stopPart1, spec.partCode1
			sp2, c2 = spec.stopPart2, spec.partCode2
			if sp2 >= 0 {
				cov[rpCovStopMultiPart]++
				if sp1 < sp2 {
					wantCode = rpStopCodeStr(c1)
				} else {
					wantCode = rpStopCodeStr(c2)
				}
			} else {
				cov[rpCovStopOnePart]++
				wantCode = rpStopCodeStr(c1)
			}
			recordPartStopCov(&cov, c1)
			if sp2 >= 0 {
				recordPartStopCov(&cov, c2)
			}
		}

		if inAttempt {
			fmt.Fprintf(&b, "        arena %s_att(4096) {\n", tag)
			fmt.Fprintf(&b, "            match attempt(mut %s_att, try_stop_step(mut %s_out, mut %s_el, %d, %d, %d, %d, %d, %d, %t)) {\n",
				tag, tag, tag, n, sz, sp1, c1, sp2, c2, useElem)
			b.WriteString("                Ok {\n                    print(0)\n                }\n")
			b.WriteString("                Err(st) {\n                    print(st.code)\n                }\n")
			b.WriteString("            }\n")
			b.WriteString("        }\n")
			fmt.Fprintf(&b, "        print(hash_i64(%s_out))\n", tag)
			fmt.Fprintf(&b, "        print(hash_i64(%s_el))\n", tag)

			if wantCode == "" {
				for i := range outLen {
					initOut[i] = int64(i) + 100
				}
				fmt.Fprintf(&want, "0\n%d\n%d\n", rpHashI64(initOut[:]), rpHashI64(initElem[:]))
			} else {
				cov[rpCovStopCaught]++
				caught = append(caught, wantCode)
				// Print stop code numeric value (e.g. "R0511" -> 511).
				var numCode int
				fmt.Sscanf(wantCode, "R%d", &numCode)
				fmt.Fprintf(&want, "%d\n%d\n%d\n", numCode, rpHashI64(initOut[:]), rpHashI64(initElem[:]))
			}
		} else {
			fmt.Fprintf(&b, "        try_stop_step(mut %s_out, mut %s_el, %d, %d, %d, %d, %d, %d, %t)\n",
				tag, tag, n, sz, sp1, c1, sp2, c2, useElem)
			fmt.Fprintf(&b, "        print(hash_i64(%s_out))\n", tag)
			if wantCode != "" {
				cov[rpCovStopUncaught]++
				uncaught = wantCode
			} else {
				for i := range outLen {
					initOut[i] = int64(i) + 100
				}
				fmt.Fprintf(&want, "%d\n", rpHashI64(initOut[:]))
			}
		}
	}

	// Always run two caught-attempt cases per program:
	// 1) An R0511 or no-stop case (cycling 0..4 by idx%5).
	// 2) A part-stop case (cycling single-part and multi-part across all 6 codes).
	var spec1 rpStopSpec
	switch idx % 5 {
	case 0:
		spec1 = rpStopSpec{kind: 0}
	case 1:
		spec1 = rpStopSpec{kind: 1}
	case 2:
		spec1 = rpStopSpec{kind: 2}
	case 3:
		badSz := 0
		if idx%10 >= 5 {
			badSz = -2
		}
		spec1 = rpStopSpec{kind: 3, badSizeVal: badSz}
	case 4:
		spec1 = rpStopSpec{kind: 4}
	}
	emitStopAttempt("s5a", spec1, true)

	c1 := partCodes[idx%len(partCodes)]
	var spec2 rpStopSpec
	if idx%2 == 0 {
		// Single part stops (0, 1, or 2).
		spec2 = rpStopSpec{kind: 5, stopPart1: r.intn(3), partCode1: c1, stopPart2: -1}
	} else {
		// Two parts stop with different codes; lowest part must win.
		c2 := partCodes[(idx+1)%len(partCodes)]
		p1 := r.intn(2) // 0 or 1
		p2 := p1 + 1    // 1 or 2
		if r.chance(1, 2) {
			p1, p2 = p2, p1 // test reverse specification order too
		}
		spec2 = rpStopSpec{kind: 5, stopPart1: p1, partCode1: c1, stopPart2: p2, partCode2: c2}
	}
	emitStopAttempt("s5b", spec2, true)

	// --- Scenario 6: Optional uncaught stop at end (~1/3 of programs) ---
	if idx%3 == 2 {
		var spec3 rpStopSpec
		switch (idx / 3) % 4 {
		case 0:
			spec3 = rpStopSpec{kind: 1}
		case 1:
			spec3 = rpStopSpec{kind: 3, badSizeVal: 0}
		case 2:
			spec3 = rpStopSpec{kind: 5, stopPart1: 1, partCode1: partCodes[idx%len(partCodes)], stopPart2: -1}
		default:
			spec3 = rpStopSpec{kind: 5, stopPart1: 2, partCode1: 301, stopPart2: 0, partCode2: partCodes[idx%len(partCodes)]}
		}
		emitStopAttempt("s6", spec3, false)
	}

	b.WriteString("    }\n}\n")

	exitCode := 0
	if uncaught != "" {
		exitCode = 101
	}
	return randomParallelCase{
		Seed:   seed,
		Index:  idx,
		Source: b.String(),
		Want: randomParallelResult{
			ExitCode:    exitCode,
			Stdout:      want.String(),
			CaughtStops: caught,
			StopCode:    uncaught,
		},
	}, cov
}

func recordPartStopCov(cov *[rpCovCount]int, code int) {
	switch code {
	case 101:
		cov[rpCovStopR0101]++
	case 102:
		cov[rpCovStopR0102]++
	case 103:
		cov[rpCovStopR0103]++
	case 104:
		cov[rpCovStopR0104]++
	case 201:
		cov[rpCovStopR0201]++
	case 301:
		cov[rpCovStopR0301]++
	}
}
