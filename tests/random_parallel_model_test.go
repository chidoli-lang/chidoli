package tests

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
)

// Random program generator and independent specification model for section 39
// (parallel execution). Each generated program picks 3 to 8 independent units
// in a seed-chosen subset and order, covering the combinations of (place, piece
// or element, ref or mut) that the counters rpCov... list,
// varied parts(n, size) expressions and range shapes (including size 1 with
// up to 12 parts), helper and generic calls with loops, chained statements,
// statements in loops and functions, and stops (R0511 including two wrong
// lengths checked left to right, R0201 while evaluating a part argument, and
// part stops R0101..R0301, single and multi-part, caught in attempt and
// uncaught) with exact stop locations.
//
// Element types by form:
// - Pieces (x[part]): i64 (array, slice, List[i64], list field, pool rows,
//   map values/keys, behind index, nested struct), u8 (array, List[u8]),
//   bool (array), i32 (array, soa column), f32 (array, soa column),
//   f64 (array, soa column), Pair (array), Item (array), Handle[i64] (slice),
//   and i32x4 (array).
// - Elements (x[part.index]): i64 (array, slice, List[i64], list field,
//   pool rows, map values/keys, behind index, nested struct), u8 (array),
//   f32 (array), Pair (array), and [8]i64 (grid row passed to mut []i64),
//   plus i32x4 lane indexing as a value argument.
//
// Note on 39.6 / 39.10: writes made by parts after another part stops are
// observed by C in library tests (39.10); this generator does not test them.

type rpCovKind int

const (
	// Legal combinations of (place, piece|elem, ref|mut) per 39.3.
	// Forbidden combinations are omitted:
	// - map_keys with mut (piece or element): forbidden by 39.3 / 25.2 (E5003).
	// - soa_col as element (ref or mut): columns cannot be indexed (21.10, E4005).
	rpCovArrayPieceRef rpCovKind = iota
	rpCovArrayPieceMut
	rpCovArrayElemRef
	rpCovArrayElemMut

	rpCovSlicePieceRef
	rpCovSlicePieceMut
	rpCovSliceElemRef
	rpCovSliceElemMut

	rpCovListPieceRef
	rpCovListPieceMut
	rpCovListElemRef
	rpCovListElemMut

	rpCovListFieldPieceRef
	rpCovListFieldPieceMut
	rpCovListFieldElemRef
	rpCovListFieldElemMut

	rpCovPoolRowsPieceRef
	rpCovPoolRowsPieceMut
	rpCovPoolRowsElemRef
	rpCovPoolRowsElemMut

	rpCovMapValuesPieceRef
	rpCovMapValuesPieceMut
	rpCovMapValuesElemRef
	rpCovMapValuesElemMut

	rpCovMapKeysPieceRef
	rpCovMapKeysElemRef

	rpCovSoaColPieceRef
	rpCovSoaColPieceMut

	rpCovBehindIndexPieceRef
	rpCovBehindIndexPieceMut
	rpCovBehindIndexElemRef
	rpCovBehindIndexElemMut

	rpCovNestedStructPieceRef
	rpCovNestedStructPieceMut
	rpCovNestedStructElemRef
	rpCovNestedStructElemMut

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
	rpCovElemPair
	rpCovElemF32
	rpCovElemRow
	rpCovListU8Piece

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
	rpCovRangeSizeOneMany
	rpCovRangeOver8Parts
	rpCovPartStart
	rpCovPartLen
	rpCovPartIndex

	// Stops (39.6).
	rpCovStopR0511PieceLen
	rpCovStopR0511ElemLen
	rpCovStopR0511BadSize
	rpCovStopR0511NegN
	rpCovStopR0511TwoLens
	rpCovStopCaughtArg
	rpCovStopNone
	rpCovStopOnePart
	rpCovStopMultiPart
	rpCovStopCaught
	rpCovStopUncaught

	// Single-part caught stops by code.
	rpCovStopCaughtOneR0101
	rpCovStopCaughtOneR0102
	rpCovStopCaughtOneR0103
	rpCovStopCaughtOneR0104
	rpCovStopCaughtOneR0201
	rpCovStopCaughtOneR0301

	// Winning part stop by code (lowest stopping part index).
	rpCovStopWinnerR0101
	rpCovStopWinnerR0102
	rpCovStopWinnerR0103
	rpCovStopWinnerR0104
	rpCovStopWinnerR0201
	rpCovStopWinnerR0301

	// Losing part stop by code (higher stopping part index in multi-part stop).
	rpCovStopLoserR0101
	rpCovStopLoserR0102
	rpCovStopLoserR0103
	rpCovStopLoserR0104
	rpCovStopLoserR0201
	rpCovStopLoserR0301

	// Winner part position (first=0, middle=0<p<np-1, last=np-1).
	rpCovStopWinnerFirst
	rpCovStopWinnerMiddle
	rpCovStopWinnerLast

	// Uncaught stop winners by code.
	rpCovStopUncaughtR0511
	rpCovStopUncaughtR0101
	rpCovStopUncaughtR0102
	rpCovStopUncaughtR0103
	rpCovStopUncaughtR0104
	rpCovStopUncaughtR0201
	rpCovStopUncaughtR0301

	// Single-part uncaught stops by code.
	rpCovStopUncaughtOneR0101
	rpCovStopUncaughtOneR0102
	rpCovStopUncaughtOneR0103
	rpCovStopUncaughtOneR0104
	rpCovStopUncaughtOneR0201
	rpCovStopUncaughtOneR0301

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
	"array_piece_ref", "array_piece_mut", "array_elem_ref", "array_elem_mut",
	"slice_piece_ref", "slice_piece_mut", "slice_elem_ref", "slice_elem_mut",
	"list_piece_ref", "list_piece_mut", "list_elem_ref", "list_elem_mut",
	"list_field_piece_ref", "list_field_piece_mut", "list_field_elem_ref", "list_field_elem_mut",
	"pool_rows_piece_ref", "pool_rows_piece_mut", "pool_rows_elem_ref", "pool_rows_elem_mut",
	"map_values_piece_ref", "map_values_piece_mut", "map_values_elem_ref", "map_values_elem_mut",
	"map_keys_piece_ref", "map_keys_elem_ref",
	"soa_col_piece_ref", "soa_col_piece_mut",
	"behind_index_piece_ref", "behind_index_piece_mut", "behind_index_elem_ref", "behind_index_elem_mut",
	"nested_struct_piece_ref", "nested_struct_piece_mut", "nested_struct_elem_ref", "nested_struct_elem_mut",

	"type_i64", "type_u8", "type_i32", "type_f32", "type_f64",
	"type_bool", "type_struct", "type_union", "type_handle", "type_lanes",
	"elem_pair", "elem_f32", "elem_row", "list_u8_piece",

	"parts_lit", "parts_var", "parts_len", "parts_sum",
	"range_zero", "range_one", "range_divides", "range_not_divides", "range_size_above_n",
	"range_size_one_many", "range_over_8_parts",
	"part_start", "part_len", "part_index",

	"stop_r0511_piece_len", "stop_r0511_elem_len", "stop_r0511_bad_size", "stop_r0511_neg_n",
	"stop_r0511_two_lens", "stop_caught_arg",
	"stop_none", "stop_one_part", "stop_multi_part", "stop_caught", "stop_uncaught",

	"stop_caught_one_r0101", "stop_caught_one_r0102", "stop_caught_one_r0103",
	"stop_caught_one_r0104", "stop_caught_one_r0201", "stop_caught_one_r0301",

	"stop_winner_r0101", "stop_winner_r0102", "stop_winner_r0103",
	"stop_winner_r0104", "stop_winner_r0201", "stop_winner_r0301",

	"stop_loser_r0101", "stop_loser_r0102", "stop_loser_r0103",
	"stop_loser_r0104", "stop_loser_r0201", "stop_loser_r0301",

	"stop_winner_first", "stop_winner_middle", "stop_winner_last",

	"stop_uncaught_r0511",
	"stop_uncaught_r0101", "stop_uncaught_r0102", "stop_uncaught_r0103",
	"stop_uncaught_r0104", "stop_uncaught_r0201", "stop_uncaught_r0301",

	"stop_uncaught_one_r0101", "stop_uncaught_one_r0102", "stop_uncaught_one_r0103",
	"stop_uncaught_one_r0104", "stop_uncaught_one_r0201", "stop_uncaught_one_r0301",

	"call_helper", "call_generic", "part_loop", "chain", "in_loop", "in_function",
}

// rpStopLoc identifies a stop by code, 1-based line, and 1-based column.
type rpStopLoc struct {
	Code string
	Line int
	Col  int
}

// randomParallelResult is the expected outcome of running a generated program.
type randomParallelResult struct {
	ExitCode    int
	Stdout      string
	CaughtStops []rpStopLoc // stops caught by attempt, in order (34.6)
	Uncaught    *rpStopLoc  // uncaught stop; nil when ExitCode == 0
}

// rpStmtInfo describes one executed non-stopping parallel statement in a
// generated program for per-statement overlap and double-run sensitivity checks.
type rpStmtInfo struct {
	ID          int
	Name        string
	HasMutPiece bool
	NumParts    int64
}

// randomParallelCase pairs a generated program with its expected result for
// the tests of the interpreter and of the compiled program with threads.
type randomParallelCase struct {
	Seed      uint64
	Index     int
	Source    string
	Want      randomParallelResult
	Stmts     []rpStmtInfo
	UnitCount int // total number of top-level units (3..8)
	UnitOrder string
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

// randomParallelOverlapStmtModel runs the specification model for (seed, idx)
// with a faulty partition where each non-final part is extended by one element
// in statement stmtID only (39.12).
func randomParallelOverlapStmtModel(seed uint64, idx, stmtID int) randomParallelResult {
	c, _ := genRandomParallelCaseOpts(seed, idx, rpGenOpts{overlapStmt: stmtID})
	return c.Want
}

// randomParallelRepeatStmtModel runs the specification model for (seed, idx)
// with part 0 executed twice in statement stmtID only (39.12).
func randomParallelRepeatStmtModel(seed uint64, idx, stmtID int) randomParallelResult {
	c, _ := genRandomParallelCaseOpts(seed, idx, rpGenOpts{repeatStmt: stmtID})
	return c.Want
}

// --- Source location lookup ---

// findSourcePos finds the unique line in src containing lineSubstr, then
// returns the 1-based (line, col) of token within that line. It panics if the
// line or token is missing or ambiguous.
func findSourcePos(src, lineSubstr, token string) (int, int) {
	lines := strings.Split(src, "\n")
	foundLine := -1
	for i, ln := range lines {
		if strings.Contains(ln, lineSubstr) {
			if foundLine != -1 {
				panic(fmt.Sprintf("findSourcePos: ambiguous lineSubstr %q (lines %d and %d)", lineSubstr, foundLine+1, i+1))
			}
			foundLine = i
		}
	}
	if foundLine == -1 {
		panic(fmt.Sprintf("findSourcePos: lineSubstr %q not found", lineSubstr))
	}
	col := strings.Index(lines[foundLine], token)
	if col < 0 {
		panic(fmt.Sprintf("findSourcePos: token %q not found in line %d: %q", token, foundLine+1, lines[foundLine]))
	}
	return foundLine + 1, col + 1
}

// findSourcePosAfter finds the unique line containing lineSubstr, then finds
// token starting at or after the first occurrence of afterSubstr on that line.
func findSourcePosAfter(src, lineSubstr, afterSubstr, token string) (int, int) {
	lines := strings.Split(src, "\n")
	foundLine := -1
	for i, ln := range lines {
		if strings.Contains(ln, lineSubstr) {
			if foundLine != -1 {
				panic(fmt.Sprintf("findSourcePosAfter: ambiguous lineSubstr %q", lineSubstr))
			}
			foundLine = i
		}
	}
	if foundLine == -1 {
		panic(fmt.Sprintf("findSourcePosAfter: lineSubstr %q not found", lineSubstr))
	}
	ln := lines[foundLine]
	base := strings.Index(ln, afterSubstr)
	if base < 0 {
		panic(fmt.Sprintf("findSourcePosAfter: afterSubstr %q not found in line %d", afterSubstr, foundLine+1))
	}
	rel := strings.Index(ln[base:], token)
	if rel < 0 {
		panic(fmt.Sprintf("findSourcePosAfter: token %q not found after %q in line %d", token, afterSubstr, foundLine+1))
	}
	return foundLine + 1, base + rel + 1
}

// --- Deterministic O(1) permutations ---

// seedPerm returns a deterministic permutation of 0..n-1 derived from (seed, salt).
func seedPerm(seed, salt uint64, n int) []int {
	r := newRNG(seed^salt*0x9e3779b97f4a7c15, int(salt&0x7fffffff))
	p := make([]int, n)
	for i := range n {
		p[i] = i
	}
	for i := n - 1; i > 0; i-- {
		j := r.intn(i + 1)
		p[i], p[j] = p[j], p[i]
	}
	return p
}

// seedDerangement returns a permutation of 0..len(base)-1 where out[i] != base[i]
// for every i (len(base) >= 2).
func seedDerangement(seed, salt uint64, base []int) []int {
	n := len(base)
	r := newRNG(seed^salt*0xbf58476d1ce4e5b9, int(salt&0x7fffffff))
	shift := 1 + r.intn(n-1)
	out := make([]int, n)
	for i := range n {
		out[i] = base[(i+shift)%n]
	}
	return out
}

// --- Model helpers matching the Chidoli helper functions byte-for-byte ---

func rpNumParts(n, size int64) int64 {
	if n == 0 {
		return 0
	}
	return (n-1)/size + 1
}

func rpPartLen(start, sz, n int64, overlapByOne bool) int64 {
	plen := min(sz, n-start)
	if overlapByOne && start+plen < n {
		plen++
	}
	return plen
}

func rpStepCalc(x, idx, start, plen int64) int64 {
	acc := x + idx*3 + start*5 + plen*7
	for j := int64(0); j < 3; j++ {
		acc = acc*3 + j + 1
	}
	return acc
}

// The factor of the hashes is larger than every change that an overlap or a
// second run of a part makes to an element, so two changes cannot cancel out.

func rpHashI64(xs []int64) int64 {
	var h int64 = 17
	for _, v := range xs {
		h = h*1000003 + v
	}
	return h
}

func rpHashU8(xs []uint8) int64 {
	var h int64 = 23
	for _, v := range xs {
		h = h*1000003 + int64(v)
	}
	return h
}

func rpHashI32(xs []int32) int64 {
	var h int64 = 29
	for _, v := range xs {
		h = h*1000003 + int64(v)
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
		h = h*1000003 + b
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
		h = h*1000003 + p.a
		h = h*1000003 + int64(p.b)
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
			h = h*1000003 + 1
		case rpItemNum:
			h = h*1000003 + 2
			h = h*1000003 + it.num
		case rpItemSmall:
			h = h*1000003 + 3
			h = h*1000003 + int64(it.small)
		}
	}
	return h
}

func rpHashLanes(xs [][4]int32) int64 {
	var h int64 = 53
	for _, v := range xs {
		for l := range 4 {
			h = h*1000003 + int64(v[l])
		}
	}
	return h
}

// rpStopSpec describes a stop scenario to inject into a parallel statement.
type rpStopSpec struct {
	kind       int // 0=none, 1=R0511 piece len, 2=R0511 elem len, 3=R0511 bad size, 4=R0511 neg n, 5=part stop, 6=R0201 in an argument, 7=two wrong lengths
	partCode1  int // 101, 102, 103, 104, 201, 301
	partCode2  int // 0 for single-part stop, else second part's code (must differ from partCode1)
	stopPart1  int
	stopPart2  int // -1 for single-part stop
	badSizeVal int // 0 or negative
}

var rpPartCodes = [6]int{101, 102, 103, 104, 201, 301}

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

fn generic_swap[T](a: mut []T, b: mut []T) {
    for i in 0..a.len {
        let tmp = copy(a[i])
        a[i] = copy(b[i])
        b[i] = copy(tmp)
    }
}

fn par_i64_chain(dst: mut []i64, src: ref []i64, part_sum: mut i64, bias: i64, p_idx: i64, p_start: i64, p_len: i64) {
    var total: i64 = 0
    for i in 0..dst.len {
        let v = step_calc(wrapping_add(src[i], bias), p_idx, p_start + i, p_len) | 1
        dst[i] = wrapping_add(dst[i], v)
        total = wrapping_add(total, v)
    }
    part_sum = wrapping_add(part_sum, total | 1)
}

fn par_i64_via_generic(dst: mut []i64, src: ref []i64, delta: i64) {
    var tmp: [12]i64 = zeroed()
    for i in 0..dst.len {
        tmp[i] = dst[i]
    }
    generic_copy(mut dst, src)
    for i in 0..dst.len {
        dst[i] = wrapping_add(tmp[i], wrapping_add(dst[i], delta) | 1)
    }
}

fn par_i64_add_from(dst: mut []i64, src: ref []i64, delta: i64) {
    for i in 0..dst.len {
        dst[i] = wrapping_add(dst[i], wrapping_add(src[i], delta) | 1)
    }
}

fn par_i64_elem_add(dst: mut i64, src: ref i64, k: i64) {
    dst = wrapping_add(dst, wrapping_add(src, k) | 1)
}

fn par_row_bump(row: mut []i64, delta: i64, p_idx: i64) {
    for i in 0..row.len {
        row[i] = wrapping_add(row[i], wrapping_add(delta, p_idx + i) | 1)
    }
}

fn par_u8_bool(dst_u: mut []u8, src_u: ref []u8, dst_b: mut []bool, key: u8, p_start: i64) {
    for i in 0..dst_u.len {
        let add = wrapping_add(src_u[i], wrapping_add(key, u8((p_start + i) & 255))) | 1
        let v = wrapping_add(dst_u[i], add)
        dst_u[i] = v
        dst_b[i] = (v & 1) == 0
    }
}

fn par_u8_elem(dst: mut u8, src: ref u8, p_idx: i64) {
    dst = wrapping_add(dst, wrapping_add(src, u8(p_idx & 255)) | 1)
}

fn par_i32_lanes(dst_v: mut []i32x4, src_v: ref []i32x4, dst_i: mut []i32, lane_elem: i32, p_start: i64) {
    let add_v: i32x4 = filled(lane_elem)
    for i in 0..dst_v.len {
        let w = wrapping_add(src_v[i], add_v)
        dst_v[i] = wrapping_add(dst_v[i], w)
        dst_i[i] = wrapping_add(dst_i[i], wrapping_add(w[0], i32(p_start + i)) | 1)
    }
}

fn par_floats(dst64: mut []f64, src64: ref []f64, dst32: mut []f32, src32: ref []f32, p_start: i64) {
    for i in 0..dst64.len {
        let g = p_start + i
        if g == 1 {
            dst64[i] = -0.0
            dst32[i] = -0.0
        } else if g == 2 {
            dst64[i] = 0.0
            dst32[i] = 0.0
        } else if g == 5 {
            dst64[i] = 0.0 / 0.0
            dst32[i] = 0.0 / 0.0
        } else {
            dst64[i] = dst64[i] + src64[i] * 1.5 + f64(g) + 1.0
            dst32[i] = dst32[i] + src32[i] * 0.5 + f32(g) + 1.0
        }
    }
}

fn par_f32_elem(dst: mut f32, src: ref f32, p_idx: i64) {
    dst = dst + src + f32(p_idx) + 1.0
}

fn par_struct_union(dst_p: mut []Pair, src_p: ref []Pair, dst_u: mut []Item, src_u: ref []Item, p_start: i64) {
    for i in 0..dst_p.len {
        let g = p_start + i
        dst_p[i] = Pair{
            a: wrapping_add(dst_p[i].a, wrapping_add(src_p[i].a, g * 2) | 1),
            b: wrapping_add(dst_p[i].b, wrapping_add(src_p[i].b, i32(g)) | 1),
        }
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

fn par_pair_elem(dst: mut Pair, src: ref Pair, p_idx: i64) {
    dst = Pair{
        a: wrapping_add(dst.a, wrapping_add(src.a, p_idx) | 1),
        b: wrapping_add(dst.b, wrapping_add(src.b, i32(p_idx)) | 1),
    }
}

fn par_soa_cols(xs: mut []f64, ys: mut []f32, tags: mut []i32, ref_tags: ref []i32, p_start: i64) {
    for i in 0..xs.len {
        let g = p_start + i
        xs[i] = f64(ref_tags[i]) * 0.25 + f64(g)
        ys[i] = f32(g) - 0.5
        tags[i] = wrapping_add(tags[i], wrapping_add(ref_tags[i], i32(g + 1)) | 1)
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
                out[i] = wrapping_add(out[i], wrapping_add(v, p_start + i) | 1)
            }
            None {
                out[i] = -1
            }
        }
    }
}

fn par_pool_rows_bump(rows: mut []i64, delta: i64, p_idx: i64) {
    for i in 0..rows.len {
        rows[i] = wrapping_add(rows[i], wrapping_add(delta, p_idx) | 1)
    }
}

fn par_map_kv(vals: mut []i64, keys: ref []i64, mult: i64, p_len: i64) {
    for i in 0..vals.len {
        vals[i] = wrapping_add(vals[i], wrapping_add(wrapping_mul(keys[i], mult), p_len) | 1)
    }
}

fn par_map_elem(val: mut i64, key: ref i64, p_idx: i64) {
    val = wrapping_add(val, wrapping_add(key, p_idx) | 1)
}

fn par_stop_worker(out: mut []i64, stop_p1: i64, code1: i64, stop_p2: i64, code2: i64, p_idx: i64, p_start: i64) {
    for i in 0..out.len {
        out[i] = wrapping_add(out[i], wrapping_add(p_start + i, 100) | 1)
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

fn try_stop_elem(out: mut []i64, elems: mut []i64, n: i64, sz: i64) {
    parallel part in parts(n, sz) {
        par_i64_elem_add(mut elems[part.index], out[part.index], part.index)
    }
}

fn try_stop_piece(out: mut []i64, n: i64, sz: i64, sp1: i64, c1: i64, sp2: i64, c2: i64) {
    parallel part in parts(n, sz) {
        par_stop_worker(mut out[part], sp1, c1, sp2, c2, part.index, part.start)
    }
}

fn try_stop_arg(out: mut []i64, src: ref []i64, limits: ref []i64, n: i64, sz: i64) {
    parallel part in parts(n, sz) {
        par_i64_add_from(mut out[part], src[part], limits[part.index + 1])
    }
}

fn try_stop_two_lens(a: mut []i64, b: ref []i64, n: i64, sz: i64) {
    parallel part in parts(n, sz) {
        par_i64_add_from(mut a[part], b[part], 1)
    }
}

fn hash_i64(xs: ref []i64) -> i64 {
    var h: i64 = 17
    for i in 0..xs.len {
        h = wrapping_add(wrapping_mul(h, 1000003), xs[i])
    }
    return h
}

fn hash_u8(xs: ref []u8) -> i64 {
    var h: i64 = 23
    for i in 0..xs.len {
        h = wrapping_add(wrapping_mul(h, 1000003), i64(xs[i]))
    }
    return h
}

fn hash_i32(xs: ref []i32) -> i64 {
    var h: i64 = 29
    for i in 0..xs.len {
        h = wrapping_add(wrapping_mul(h, 1000003), i64(xs[i]))
    }
    return h
}

fn hash_bool(xs: ref []bool) -> i64 {
    var h: i64 = 37
    for i in 0..xs.len {
        let b: i64 = select(xs[i], 1, 0)
        h = wrapping_add(wrapping_mul(h, 1000003), b)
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
        h = wrapping_add(wrapping_mul(h, 1000003), xs[i].a)
        h = wrapping_add(wrapping_mul(h, 1000003), i64(xs[i].b))
    }
    return h
}

fn hash_items(xs: ref []Item) -> i64 {
    var h: i64 = 43
    for i in 0..xs.len {
        match xs[i] {
            Item.Empty {
                h = wrapping_add(wrapping_mul(h, 1000003), 1)
            }
            Item.Num(v) {
                h = wrapping_add(wrapping_mul(h, 1000003), 2)
                h = wrapping_add(wrapping_mul(h, 1000003), v)
            }
            Item.Small(u) {
                h = wrapping_add(wrapping_mul(h, 1000003), 3)
                h = wrapping_add(wrapping_mul(h, 1000003), i64(u))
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
            h = wrapping_add(wrapping_mul(h, 1000003), i64(v[l]))
        }
    }
    return h
}

`

// rpStopLocFor computes the exact (code, line, col) in src for a stop emitted
// by try_stop_piece, try_stop_elem, try_stop_arg, try_stop_two_lens, or
// par_stop_worker.
func rpStopLocFor(src string, kind int, partCode int) rpStopLoc {
	switch kind {
	case 1: // R0511 piece len mismatch -> `[` of out[part] in try_stop_piece
		line, col := findSourcePos(src, "par_stop_worker(mut out[part]", "[")
		return rpStopLoc{Code: "R0511", Line: line, Col: col}
	case 2: // R0511 elem len too short -> `[` of elems[part.index] in try_stop_elem
		line, col := findSourcePos(src, "par_i64_elem_add(mut elems[part.index]", "[")
		return rpStopLoc{Code: "R0511", Line: line, Col: col}
	case 3, 4: // R0511 size <= 0 or n < 0 -> `parts` in try_stop_piece
		fnLine, _ := findSourcePos(src, "fn try_stop_piece(", "fn")
		lines := strings.Split(src, "\n")
		partsLine := fnLine + 1 // next line is `    parallel part in parts(n, sz) {`
		col := strings.Index(lines[partsLine-1], "parts")
		if col < 0 {
			panic("rpStopLocFor: parts not found in try_stop_piece")
		}
		return rpStopLoc{Code: "R0511", Line: partsLine, Col: col + 1}
	case 6: // R0201 while evaluating part arguments -> `[` of limits[part.index + 1]
		line, col := findSourcePosAfter(src, "par_i64_add_from(mut out[part], src[part], limits[part.index + 1])", "limits", "[")
		return rpStopLoc{Code: "R0201", Line: line, Col: col}
	case 7: // R0511 two wrong lengths -> `[` of first place a[part] from left to right
		line, col := findSourcePosAfter(src, "par_i64_add_from(mut a[part], b[part], 1)", "mut a", "[")
		return rpStopLoc{Code: "R0511", Line: line, Col: col}
	default: // part stop in par_stop_worker
		switch partCode {
		case 101:
			line, col := findSourcePos(src, "big += 1", "+=")
			return rpStopLoc{Code: "R0101", Line: line, Col: col}
		case 102:
			line, col := findSourcePos(src, "out[0] = 100 / z", "/")
			return rpStopLoc{Code: "R0102", Line: line, Col: col}
		case 103:
			line, col := findSourcePos(src, "out[0] = 1 << u32(sh)", "<<")
			return rpStopLoc{Code: "R0103", Line: line, Col: col}
		case 104:
			line, col := findSourcePos(src, "out[0] = i64(u8(neg))", "u8")
			return rpStopLoc{Code: "R0104", Line: line, Col: col}
		case 201:
			line, col := findSourcePosAfter(src, "out[0] = out[oob]", "= out", "[")
			return rpStopLoc{Code: "R0201", Line: line, Col: col}
		case 301:
			line, col := findSourcePos(src, "assert(false)", "assert")
			return rpStopLoc{Code: "R0301", Line: line, Col: col}
		default:
			panic(fmt.Sprintf("rpStopLocFor: unknown partCode %d", partCode))
		}
	}
}

type rpUnit int

const (
	rpUnitSliceListChain rpUnit = iota
	rpUnitArrayGridNested
	rpUnitU8Bool
	rpUnitI32Lanes
	rpUnitFloats
	rpUnitStructUnion
	rpUnitPool
	rpUnitMap
	rpUnitSoa
	rpUnitCaughtR0511
	rpUnitCaughtOnePart
	rpUnitCaughtMultiPart
	rpUnitCount
)

var rpUnitShortNames = [rpUnitCount]string{
	"s1", "s2", "u8", "i32", "flt", "su", "pool", "map", "soa", "c511", "c1", "c2",
}

type rpGenOpts struct {
	overlapStmt  int  // if > 0, overlap parts by 1 in statement ID == overlapStmt only
	repeatStmt   int  // if > 0, run part 0 twice in statement ID == repeatStmt only
	allDataUnits bool // used by fault generator so every anchor is present
}

// pickRangeShape chooses (n, size, nExpr, sizeExpr) for a given range shape and
// parts expression form, recording coverage. maxN must be at least 9.
func pickRangeShape(r *splitMix64, shape, exprForm int, varName, lenName string, maxN int, cov *[rpCovCount]int) (n, sz int64, nExpr, szExpr string) {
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
		n = int64(4 + r.intn(maxN-3))
		if n%sz == 0 {
			if n < int64(maxN) {
				n++
			} else {
				n--
			}
		}
		cov[rpCovRangeNotDivides]++
	case 4: // size > n (with n > 0)
		n = int64(1 + r.intn(min(5, maxN)))
		sz = n + int64(1+r.intn(4))
		cov[rpCovRangeSizeAboveN]++
	default: // size 1, several parts (9..maxN parts, up to 12)
		sz = 1
		n = int64(9 + r.intn(maxN-8))
	}

	np := rpNumParts(n, sz)
	if sz == 1 && np >= 2 {
		cov[rpCovRangeSizeOneMany]++
	}
	if np > 8 {
		cov[rpCovRangeOver8Parts]++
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
		nExpr = lenName + ".len"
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
	return genRandomParallelCaseOpts(seed, idx, rpGenOpts{})
}

func genRandomParallelCaseOpts(seed uint64, idx int, opts rpGenOpts) (randomParallelCase, [rpCovCount]int) {
	r := newRNG(seed, idx)
	var cov [rpCovCount]int
	var b strings.Builder
	var want strings.Builder
	var caught []rpStopLoc
	var uncaught *rpStopLoc
	var stmts []rpStmtInfo
	stmtID := 0
	nextStmt := func(name string, hasMutPiece bool, np int64) (ov, rep bool) {
		stmtID++
		stmts = append(stmts, rpStmtInfo{
			ID:          stmtID,
			Name:        name,
			HasMutPiece: hasMutPiece,
			NumParts:    np,
		})
		return opts.overlapStmt == stmtID, opts.repeatStmt == stmtID
	}
	partRuns := func(rep bool, k int64) int {
		if rep && k == 0 {
			return 2
		}
		return 1
	}

	// Stratified O(1) schedule per 20-program block (no overflow for any idx >= 0).
	block := uint64(idx / 20)
	pos := idx % 20
	blockSalt := seed ^ block*0x9e3779b97f4a7c15
	slot := seedPerm(blockSalt, 101, 20)[pos]

	// Independent code permutations for each stop kind.
	cOneCodePerm := seedPerm(blockSalt, 201, 6)
	cOnePosPerm := seedPerm(blockSalt, 202, 3)
	cMultiWinPerm := seedPerm(blockSalt, 203, 6)
	cMultiLosePerm := seedDerangement(blockSalt, 204, cMultiWinPerm)
	uOneCodePerm := seedPerm(blockSalt, 205, 6)
	uOnePosPerm := seedPerm(blockSalt, 206, 3)
	uMultiWinPerm := seedPerm(blockSalt, 207, 6)
	uMultiLosePerm := seedDerangement(blockSalt, 208, uMultiWinPerm)

	// Decide uncaught stop (last unit when present).
	hasUncaught := !opts.allDataUnits && slot >= 6
	var uncaughtSpec rpStopSpec
	if hasUncaught {
		switch {
		case slot < 12: // 6..11: single-part uncaught stop covering all 6 codes
			k := slot - 6
			uncaughtSpec = rpStopSpec{
				kind:      5,
				stopPart1: uOnePosPerm[k%3],
				partCode1: rpPartCodes[uOneCodePerm[k]],
				stopPart2: -1,
			}
		case slot < 18: // 12..17: multi-part uncaught stop with distinct codes & places
			k := slot - 12
			winP := k % 2 // 0 (first) or 1 (middle) of 3 parts
			loseP := winP + 1
			if winP == 0 && r.chance(1, 2) {
				loseP = 2
			}
			cWin := rpPartCodes[uMultiWinPerm[k]]
			cLose := rpPartCodes[uMultiLosePerm[k]]
			p1, c1, p2, c2 := winP, cWin, loseP, cLose
			if r.chance(1, 2) {
				p1, c1, p2, c2 = p2, c2, p1, c1
			}
			uncaughtSpec = rpStopSpec{
				kind:      5,
				stopPart1: p1,
				partCode1: c1,
				stopPart2: p2,
				partCode2: c2,
			}
		default: // 18..19: R0511 uncaught stop (one length error, one range error)
			var r511Kind int
			if slot == 18 {
				r511Kind = 1 + r.intn(2) // 1=piece len, 2=elem len
			} else {
				r511Kind = 3 + r.intn(2) // 3=bad size, 4=neg n
			}
			badSz := 0
			if r.chance(1, 2) {
				badSz = -2
			}
			uncaughtSpec = rpStopSpec{kind: r511Kind, badSizeVal: badSz}
		}
	}

	// Choose 3 to 8 total units and their order from the RNG.
	var chosenUnits []rpUnit
	if opts.allDataUnits {
		chosenUnits = []rpUnit{
			rpUnitSliceListChain,
			rpUnitArrayGridNested,
			rpUnitU8Bool,
			rpUnitI32Lanes,
			rpUnitFloats,
			rpUnitStructUnion,
			rpUnitPool,
			rpUnitMap,
			rpUnitSoa,
		}
	} else {
		totalUnits := 3 + r.intn(6) // 3..8
		numBody := totalUnits
		if hasUncaught {
			numBody-- // 2..7 body units + 1 uncaught unit = 3..8 total
		}
		var guaranteed []rpUnit
		addGuaranteed := func(u rpUnit) {
			for _, x := range guaranteed {
				if x == u {
					return
				}
			}
			guaranteed = append(guaranteed, u)
		}
		// Guarantee stop-unit coverage in every 20-program block.
		switch {
		case slot < 6:
			addGuaranteed(rpUnitCaughtOnePart)
		case slot < 12:
			addGuaranteed(rpUnitCaughtMultiPart)
		case slot < 19:
			addGuaranteed(rpUnitCaughtR0511)
		}
		// Guarantee data-unit coverage in every 20-program block.
		switch {
		case slot < 6:
			addGuaranteed(rpUnitSliceListChain)
		case slot == 6:
			addGuaranteed(rpUnitArrayGridNested)
		case slot == 7:
			addGuaranteed(rpUnitU8Bool)
		case slot == 8:
			addGuaranteed(rpUnitI32Lanes)
		case slot == 9:
			addGuaranteed(rpUnitFloats)
		case slot == 10:
			addGuaranteed(rpUnitStructUnion)
		case slot == 11:
			addGuaranteed(rpUnitPool)
		case slot == 12:
			addGuaranteed(rpUnitMap)
		case slot == 13:
			addGuaranteed(rpUnitSoa)
		}
		// Fill remaining body units randomly from the remaining pool.
		var rest []rpUnit
		for u := rpUnit(0); u < rpUnitCount; u++ {
			found := false
			for _, g := range guaranteed {
				if g == u {
					found = true
					break
				}
			}
			if !found {
				rest = append(rest, u)
			}
		}
		for i := len(rest) - 1; i > 0; i-- {
			j := r.intn(i + 1)
			rest[i], rest[j] = rest[j], rest[i]
		}
		chosenUnits = append(chosenUnits, guaranteed...)
		for len(chosenUnits) < numBody && len(rest) > 0 {
			chosenUnits = append(chosenUnits, rest[0])
			rest = rest[1:]
		}
		// Shuffle the order of all body units.
		for i := len(chosenUnits) - 1; i > 0; i-- {
			j := r.intn(i + 1)
			chosenUnits[i], chosenUnits[j] = chosenUnits[j], chosenUnits[i]
		}
	}

	b.WriteString(rpPrelude)
	b.WriteString("fn main() {\n")
	b.WriteString("    arena work(65536) {\n")
	b.WriteString("        var fbuf: List[u8] = alloc_list(mut work, 16)\n")

	emitStopCase := func(tag string, spec rpStopSpec, inAttempt bool) {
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
		callKind := 0 // 0=try_stop_piece, 1=try_stop_elem, 2=try_stop_arg, 3=try_stop_two_lens
		var wantLoc *rpStopLoc

		switch spec.kind {
		case 0: // no stop (3 parts of size 2)
			n, sz = 6, 2
			sp1, c1, sp2, c2 = -1, 0, -1, 0
			cov[rpCovStopNone]++
		case 1: // R0511 piece len mismatch (n=5 != 6 or n=7 != 6)
			n, sz = 5, 2
			if r.chance(1, 2) {
				n = 7
			}
			sp1, c1, sp2, c2 = -1, 0, -1, 0
			loc := rpStopLocFor(rpPrelude, 1, 0)
			wantLoc = &loc
			cov[rpCovStopR0511PieceLen]++
		case 2: // R0511 elem len too short (numParts=3 > elemLen=2)
			n, sz = 6, 2
			callKind = 1
			sp1, c1, sp2, c2 = -1, 0, -1, 0
			loc := rpStopLocFor(rpPrelude, 2, 0)
			wantLoc = &loc
			cov[rpCovStopR0511ElemLen]++
		case 3: // R0511 size <= 0
			n, sz = 6, int64(spec.badSizeVal)
			sp1, c1, sp2, c2 = -1, 0, -1, 0
			loc := rpStopLocFor(rpPrelude, 3, 0)
			wantLoc = &loc
			cov[rpCovStopR0511BadSize]++
		case 4: // R0511 n < 0
			n, sz = -1, 2
			sp1, c1, sp2, c2 = -1, 0, -1, 0
			loc := rpStopLocFor(rpPrelude, 4, 0)
			wantLoc = &loc
			cov[rpCovStopR0511NegN]++
		case 6: // R0201 while evaluating part arguments (limits[part.index + 1] in last part)
			n, sz = 6, 2
			callKind = 2
			fmt.Fprintf(&b, "        var %s_src: [6]i64 = [1, 2, 3, 4, 5, 6]\n", tag)
			fmt.Fprintf(&b, "        var %s_lim: [3]i64 = [10, 20, 30]\n", tag)
			loc := rpStopLocFor(rpPrelude, 6, 0)
			wantLoc = &loc
			cov[rpCovStopCaughtArg]++
		case 7: // R0511 two places with wrong lengths: first from left to right counts
			n, sz = 6, 2
			callKind = 3
			fmt.Fprintf(&b, "        var %s_bad1: [5]i64 = [1, 2, 3, 4, 5]\n", tag)
			fmt.Fprintf(&b, "        var %s_bad2: [4]i64 = [6, 7, 8, 9]\n", tag)
			loc := rpStopLocFor(rpPrelude, 7, 0)
			wantLoc = &loc
			cov[rpCovStopR0511TwoLens]++
		default: // part stop (1 or 2 parts out of 3 parts: 0, 1, 2)
			n, sz = 6, 2
			sp1, c1 = spec.stopPart1, spec.partCode1
			sp2, c2 = spec.stopPart2, spec.partCode2
			winPart, winCode, loseCode := sp1, c1, 0
			if sp2 >= 0 {
				cov[rpCovStopMultiPart]++
				if sp2 < sp1 {
					winPart, winCode, loseCode = sp2, c2, c1
				} else {
					loseCode = c2
				}
				recordLoserCov(&cov, loseCode)
			} else {
				cov[rpCovStopOnePart]++
				if inAttempt {
					recordCaughtOneCov(&cov, winCode)
				} else {
					recordUncaughtOneCov(&cov, winCode)
				}
			}
			recordWinnerCov(&cov, winCode)
			switch winPart {
			case 0:
				cov[rpCovStopWinnerFirst]++
			case 2:
				cov[rpCovStopWinnerLast]++
			default:
				cov[rpCovStopWinnerMiddle]++
			}
			loc := rpStopLocFor(rpPrelude, 5, winCode)
			wantLoc = &loc
		}

		var callExpr string
		switch callKind {
		case 1:
			callExpr = fmt.Sprintf("try_stop_elem(mut %s_out, mut %s_el, %d, %d)", tag, tag, n, sz)
		case 2:
			callExpr = fmt.Sprintf("try_stop_arg(mut %s_out, %s_src, %s_lim, %d, %d)", tag, tag, tag, n, sz)
		case 3:
			callExpr = fmt.Sprintf("try_stop_two_lens(mut %s_bad1, %s_bad2, %d, %d)", tag, tag, n, sz)
		default:
			callExpr = fmt.Sprintf("try_stop_piece(mut %s_out, %d, %d, %d, %d, %d, %d)", tag, n, sz, sp1, c1, sp2, c2)
		}

		if inAttempt {
			fmt.Fprintf(&b, "        arena %s_att(4096) {\n", tag)
			fmt.Fprintf(&b, "            match attempt(mut %s_att, %s) {\n", tag, callExpr)
			b.WriteString("                Ok {\n                    print(0)\n                }\n")
			b.WriteString("                Err(st) {\n                    print(st.code)\n                }\n")
			b.WriteString("            }\n")
			b.WriteString("        }\n")
			fmt.Fprintf(&b, "        print(hash_i64(%s_out))\n", tag)
			fmt.Fprintf(&b, "        print(hash_i64(%s_el))\n", tag)

			if wantLoc == nil {
				np := rpNumParts(n, sz)
				ov, rep := nextStmt(tag+"_none", true, np)
				for k := int64(0); k < np; k++ {
					start := k * sz
					plen := rpPartLen(start, sz, n, ov)
					for range partRuns(rep, k) {
						for i := int64(0); i < plen; i++ {
							initOut[start+i] += (start + i + 100) | 1
						}
					}
				}
				fmt.Fprintf(&want, "0\n%d\n%d\n", rpHashI64(initOut[:]), rpHashI64(initElem[:]))
			} else {
				cov[rpCovStopCaught]++
				caught = append(caught, *wantLoc)
				var numCode int
				fmt.Sscanf(wantLoc.Code, "R%d", &numCode)
				fmt.Fprintf(&want, "%d\n%d\n%d\n", numCode, rpHashI64(initOut[:]), rpHashI64(initElem[:]))
			}
		} else {
			if wantLoc == nil {
				panic("emitStopCase: uncaught case must have a stop")
			}
			fmt.Fprintf(&b, "        %s\n", callExpr)
			fmt.Fprintf(&b, "        print(hash_i64(%s_out))\n", tag)
			cov[rpCovStopUncaught]++
			recordUncaughtWinnerCov(&cov, wantLoc.Code)
			locCopy := *wantLoc
			uncaught = &locCopy
		}
	}

	var orderNames []string
	for _, u := range chosenUnits {
		orderNames = append(orderNames, rpUnitShortNames[u])
		switch u {
		case rpUnitSliceListChain:
			shape := r.intn(6)
			exprForm := r.intn(4)
			if opts.allDataUnits {
				shape = 2 // divides, >= 2 parts
				exprForm = 2
			} else if slot < 6 {
				shape = slot
				exprForm = slot % 4
			}
			n, sz, nExpr, szExpr := pickRangeShape(r, shape, exprForm, "s1", "s1_src", 12, &cov)
			arrLen := n
			np := rpNumParts(n, sz)
			bias1 := int64(1 + r.intn(15))
			bias2 := int64(1 + r.intn(15))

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

			// 1a: slice piece mut, slice piece ref, slice elem mut (additive).
			fmt.Fprintf(&b, "        parallel part in parts(%s, %s) {\n", nExpr, szExpr)
			fmt.Fprintf(&b, "            par_i64_chain(mut s1_dst[part], s1_src[part], mut s1_sums[part.index], %d, part.index, part.start, part.len)\n", bias1)
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s1_dst))\n")
			b.WriteString("        print(hash_i64(s1_sums))\n")

			cov[rpCovSlicePieceMut]++
			cov[rpCovSlicePieceRef]++
			cov[rpCovSliceElemMut]++
			cov[rpCovTypeI64]++
			cov[rpCovPartIndex]++
			cov[rpCovPartStart]++
			cov[rpCovPartLen]++
			cov[rpCovCallHelper]++
			cov[rpCovPartLoop]++
			cov[rpCovStopNone]++

			ov, rep := nextStmt("s1_chain", true, np)
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := rpPartLen(start, sz, n, ov)
				for range partRuns(rep, k) {
					var tot int64
					for i := int64(0); i < plen; i++ {
						v := rpStepCalc(srcArr[start+i]+bias1, k, start+i, plen) | 1
						dstSlice[start+i] += v
						tot += v
					}
					sums[k] += tot | 1
				}
			}
			fmt.Fprintf(&want, "%d\n%d\n", rpHashI64(dstSlice), rpHashI64(sums))

			// 1b (chained): list piece mut, slice piece ref via generic helper (additive).
			fmt.Fprintf(&b, "        parallel part in parts(s1_list.len, %d) {\n", sz)
			fmt.Fprintf(&b, "            par_i64_via_generic(mut s1_list[part], s1_dst[part], %d)\n", bias2)
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s1_list))\n")

			cov[rpCovListPieceMut]++
			cov[rpCovSlicePieceRef]++
			cov[rpCovCallGeneric]++
			cov[rpCovChain]++
			ov, rep = nextStmt("s1_via_generic", true, np)
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := rpPartLen(start, sz, n, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						midList[start+i] += (dstSlice[start+i] + bias2) | 1
					}
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(midList))

			// 1c (chained, in loop): list field piece mut + list piece ref, then list piece mut + list field piece ref.
			b.WriteString("        for step in 0..2 {\n")
			fmt.Fprintf(&b, "            parallel part in parts(s1_box.xs.len, %d) {\n", sz)
			b.WriteString("                par_i64_add_from(mut s1_box.xs[part], s1_list[part], step + 1)\n")
			b.WriteString("            }\n")
			b.WriteString("            print(hash_i64(s1_box.xs))\n")
			fmt.Fprintf(&b, "            parallel part in parts(s1_box.xs.len, %d) {\n", sz)
			b.WriteString("                par_i64_add_from(mut s1_list[part], s1_box.xs[part], step + 1)\n")
			b.WriteString("            }\n")
			b.WriteString("            print(hash_i64(s1_list))\n")
			b.WriteString("        }\n")

			cov[rpCovListFieldPieceMut]++
			cov[rpCovListPieceRef]++
			cov[rpCovListPieceMut]++
			cov[rpCovListFieldPieceRef]++
			cov[rpCovInLoop]++
			for step := int64(0); step < 2; step++ {
				ov, rep = nextStmt(fmt.Sprintf("s1_loop_box_%d", step), true, np)
				for k := int64(0); k < np; k++ {
					start := k * sz
					plen := rpPartLen(start, sz, n, ov)
					for range partRuns(rep, k) {
						for i := int64(0); i < plen; i++ {
							boxList[start+i] += (midList[start+i] + step + 1) | 1
						}
					}
				}
				fmt.Fprintf(&want, "%d\n", rpHashI64(boxList))
				ov, rep = nextStmt(fmt.Sprintf("s1_loop_list_%d", step), true, np)
				for k := int64(0); k < np; k++ {
					start := k * sz
					plen := rpPartLen(start, sz, n, ov)
					for range partRuns(rep, k) {
						for i := int64(0); i < plen; i++ {
							midList[start+i] += (boxList[start+i] + step + 1) | 1
						}
					}
				}
				fmt.Fprintf(&want, "%d\n", rpHashI64(midList))
			}

			// 1d (in function): calls run_in_fn reading s1_box.xs, writing s1_dst and s1_sums.
			fmt.Fprintf(&b, "        run_in_fn(mut s1_dst, s1_box.xs, mut s1_sums, %d, %d)\n", sz, bias1+1)
			b.WriteString("        print(hash_i64(s1_dst))\n")
			b.WriteString("        print(hash_i64(s1_sums))\n")

			cov[rpCovInFunction]++
			ov, rep = nextStmt("s1_in_fn", true, np)
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := rpPartLen(start, sz, n, ov)
				for range partRuns(rep, k) {
					var tot int64
					for i := int64(0); i < plen; i++ {
						v := rpStepCalc(boxList[start+i]+bias1+1, k, start+i, plen) | 1
						dstSlice[start+i] += v
						tot += v
					}
					sums[k] += tot | 1
				}
			}
			fmt.Fprintf(&want, "%d\n%d\n", rpHashI64(dstSlice), rpHashI64(sums))

			// 1e: elements of slice (ref/mut), list (ref/mut), list field (ref/mut).
			fmt.Fprintf(&b, "        parallel part in parts(s1_list.len, %d) {\n", sz)
			b.WriteString("            par_i64_elem_add(mut s1_list[part.index], s1_src[part.index], part.index + 1)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s1_list))\n")
			fmt.Fprintf(&b, "        parallel part in parts(s1_box.xs.len, %d) {\n", sz)
			b.WriteString("            par_i64_elem_add(mut s1_box.xs[part.index], s1_list[part.index], part.index + 2)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s1_box.xs))\n")
			fmt.Fprintf(&b, "        parallel part in parts(s1_box.xs.len, %d) {\n", sz)
			b.WriteString("            par_i64_elem_add(mut s1_sums[part.index], s1_box.xs[part.index], part.index + 3)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s1_sums))\n")

			cov[rpCovListElemMut]++
			cov[rpCovSliceElemRef]++
			cov[rpCovListFieldElemMut]++
			cov[rpCovListElemRef]++
			cov[rpCovSliceElemMut]++
			cov[rpCovListFieldElemRef]++
			_, rep = nextStmt("s1_elem_list", false, np)
			for k := int64(0); k < np; k++ {
				for range partRuns(rep, k) {
					midList[k] += (srcArr[k] + k + 1) | 1
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(midList))
			_, rep = nextStmt("s1_elem_box", false, np)
			for k := int64(0); k < np; k++ {
				for range partRuns(rep, k) {
					boxList[k] += (midList[k] + k + 2) | 1
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(boxList))
			_, rep = nextStmt("s1_elem_sums", false, np)
			for k := int64(0); k < np; k++ {
				for range partRuns(rep, k) {
					sums[k] += (boxList[k] + k + 3) | 1
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(sums))

		case rpUnitArrayGridNested:
			sz := int64(2 + r.intn(3)) // 2..4 (covers divides & not-divides on len 8; np is 2..4)
			np := rpNumParts(8, sz)
			row := r.intn(4)
			srcRow := (row + 1) % 4

			var outerArr [8]int64
			var grid [4][8]int64
			var arr1 [8]int64
			var arr2 [8]int64

			b.WriteString("        var s2_outer = Outer{inner: Inner{arr: zeroed(), tag: 1}, bias: 5}\n")
			b.WriteString("        var s2_grid: [4][8]i64 = zeroed()\n")
			b.WriteString("        var s2_arr1: [8]i64 = zeroed()\n")
			b.WriteString("        var s2_arr2: [8]i64 = zeroed()\n")
			for i := range 8 {
				v1 := int64(r.intn(50) - 20)
				v2 := int64(r.intn(50) - 20)
				v3 := int64(r.intn(50)-20) | 1 // nonzero so arr1[i] != arr2[i] for generic_swap
				outerArr[i] = v1
				grid[srcRow][i] = v2
				arr2[i] = v3
				fmt.Fprintf(&b, "        s2_outer.inner.arr[%d] = %d\n", i, v1)
				fmt.Fprintf(&b, "        s2_grid[%d][%d] = %d\n", srcRow, i, v2)
				fmt.Fprintf(&b, "        s2_arr2[%d] = %d\n", i, v3)
			}

			// 2a: behind-index piece mut, nested-struct piece ref (additive).
			fmt.Fprintf(&b, "        parallel part in parts(8, %d) {\n", sz)
			fmt.Fprintf(&b, "            par_i64_add_from(mut s2_grid[%d][part], s2_outer.inner.arr[part], 1)\n", row)
			b.WriteString("        }\n")
			fmt.Fprintf(&b, "        print(hash_i64(s2_grid[%d]))\n", row)

			cov[rpCovBehindIndexPieceMut]++
			cov[rpCovNestedStructPieceRef]++
			cov[rpCovCallHelper]++
			cov[rpCovTypeI64]++
			ov, rep := nextStmt("s2_behind_piece", true, np)
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := rpPartLen(start, sz, 8, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						grid[row][start+i] += (outerArr[start+i] + 1) | 1
					}
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(grid[row][:]))

			// 2b: behind-index elem mut, nested-struct elem ref.
			fmt.Fprintf(&b, "        parallel part in parts(8, %d) {\n", sz)
			fmt.Fprintf(&b, "            par_i64_elem_add(mut s2_grid[%d][part.index], s2_outer.inner.arr[part.index], part.index + 1)\n", row)
			b.WriteString("        }\n")
			fmt.Fprintf(&b, "        print(hash_i64(s2_grid[%d]))\n", row)

			cov[rpCovBehindIndexElemMut]++
			cov[rpCovNestedStructElemRef]++
			_, rep = nextStmt("s2_behind_elem", false, np)
			for k := int64(0); k < np; k++ {
				for range partRuns(rep, k) {
					grid[row][k] += (outerArr[k] + k + 1) | 1
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(grid[row][:]))

			// 2c: nested-struct elem mut, behind-index elem ref.
			fmt.Fprintf(&b, "        parallel part in parts(8, %d) {\n", sz)
			fmt.Fprintf(&b, "            par_i64_elem_add(mut s2_outer.inner.arr[part.index], s2_grid[%d][part.index], part.index + 2)\n", srcRow)
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s2_outer.inner.arr))\n")

			cov[rpCovNestedStructElemMut]++
			cov[rpCovBehindIndexElemRef]++
			_, rep = nextStmt("s2_nested_elem", false, np)
			for k := int64(0); k < np; k++ {
				for range partRuns(rep, k) {
					outerArr[k] += (grid[srcRow][k] + k + 2) | 1
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(outerArr[:]))

			// 2d: nested-struct piece mut, behind-index piece ref (additive).
			fmt.Fprintf(&b, "        parallel part in parts(8, %d) {\n", sz)
			fmt.Fprintf(&b, "            par_i64_add_from(mut s2_outer.inner.arr[part], s2_grid[%d][part], 3)\n", row)
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s2_outer.inner.arr))\n")

			cov[rpCovNestedStructPieceMut]++
			cov[rpCovBehindIndexPieceRef]++
			ov, rep = nextStmt("s2_nested_piece", true, np)
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := rpPartLen(start, sz, 8, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						outerArr[start+i] += (grid[row][start+i] + 3) | 1
					}
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(outerArr[:]))

			// 2e: array piece mut + array piece mut via generic_swap (second run undoes swap), then additive.
			fmt.Fprintf(&b, "        parallel part in parts(8, %d) {\n", sz)
			b.WriteString("            generic_swap(mut s2_arr1[part], mut s2_arr2[part])\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s2_arr1))\n")
			b.WriteString("        print(hash_i64(s2_arr2))\n")
			fmt.Fprintf(&b, "        parallel part in parts(8, %d) {\n", sz)
			b.WriteString("            par_i64_add_from(mut s2_arr1[part], s2_arr2[part], 5)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s2_arr1))\n")

			cov[rpCovArrayPieceMut]++
			cov[rpCovArrayPieceRef]++
			cov[rpCovCallGeneric]++
			ov, rep = nextStmt("s2_generic_swap", true, np)
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := rpPartLen(start, sz, 8, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						arr1[start+i], arr2[start+i] = arr2[start+i], arr1[start+i]
					}
				}
			}
			fmt.Fprintf(&want, "%d\n%d\n", rpHashI64(arr1[:]), rpHashI64(arr2[:]))
			ov, rep = nextStmt("s2_arr_add", true, np)
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := rpPartLen(start, sz, 8, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						arr1[start+i] += (arr2[start+i] + 5) | 1
					}
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(arr1[:]))

			// 2f: array elem mut + array elem ref.
			fmt.Fprintf(&b, "        parallel part in parts(8, %d) {\n", sz)
			b.WriteString("            par_i64_elem_add(mut s2_arr1[part.index], s2_arr2[part.index], part.index + 4)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s2_arr1))\n")

			cov[rpCovArrayElemMut]++
			cov[rpCovArrayElemRef]++
			_, rep = nextStmt("s2_arr_elem", false, np)
			for k := int64(0); k < np; k++ {
				for range partRuns(rep, k) {
					arr1[k] += (arr2[k] + k + 4) | 1
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(arr1[:]))

			// 2g: grid row [8]i64 element passed to mut []i64 parameter (39.3).
			fmt.Fprintf(&b, "        parallel part in parts(8, %d) {\n", sz)
			b.WriteString("            par_row_bump(mut s2_grid[part.index], 7, part.index)\n")
			b.WriteString("        }\n")
			for k := range grid {
				fmt.Fprintf(&b, "        print(hash_i64(s2_grid[%d]))\n", k)
			}

			cov[rpCovElemRow]++
			_, rep = nextStmt("s2_grid_row_elem", false, np)
			for k := int64(0); k < np; k++ {
				for range partRuns(rep, k) {
					for i := int64(0); i < 8; i++ {
						grid[k][i] += (7 + k + i) | 1
					}
				}
			}
			for k := range grid {
				fmt.Fprintf(&want, "%d\n", rpHashI64(grid[k][:]))
			}

		case rpUnitU8Bool:
			const n = 7
			sz := int64(2 + r.intn(3))
			np := rpNumParts(n, sz)
			var srcU [n]uint8
			var listU [n]uint8
			var dstU [n]uint8
			var dstB [n]bool
			var elemU [n]uint8
			key := uint8(1 + r.intn(50))

			b.WriteString("        var s3_su: [7]u8 = zeroed()\n")
			b.WriteString("        var s3_lu: List[u8] = alloc_list(mut work, 7)\n")
			b.WriteString("        var s3_du: [7]u8 = zeroed()\n")
			b.WriteString("        var s3_db: [7]bool = zeroed()\n")
			b.WriteString("        var s3_eu: [7]u8 = zeroed()\n")
			for i := range n {
				srcU[i] = uint8(r.intn(200))
				listU[i] = uint8(r.intn(200))
				fmt.Fprintf(&b, "        s3_su[%d] = %d\n", i, srcU[i])
				fmt.Fprintf(&b, "        append(mut s3_lu, %d)\n", listU[i])
			}
			// List[u8] piece mut + array[u8] piece ref + array[bool] piece mut.
			fmt.Fprintf(&b, "        parallel part in parts(s3_lu.len, %d) {\n", sz)
			fmt.Fprintf(&b, "            par_u8_bool(mut s3_lu[part], s3_su[part], mut s3_db[part], %d, part.start)\n", key)
			b.WriteString("        }\n")
			b.WriteString("        print(hash_u8(s3_lu))\n")
			b.WriteString("        print(hash_bool(s3_db))\n")

			// array[u8] piece mut + List[u8] piece ref + array[bool] piece mut.
			fmt.Fprintf(&b, "        parallel part in parts(s3_su.len, %d) {\n", sz)
			fmt.Fprintf(&b, "            par_u8_bool(mut s3_du[part], s3_lu[part], mut s3_db[part], %d, part.start)\n", key)
			b.WriteString("        }\n")
			b.WriteString("        print(hash_u8(s3_du))\n")
			b.WriteString("        print(hash_bool(s3_db))\n")

			fmt.Fprintf(&b, "        parallel part in parts(s3_su.len, %d) {\n", sz)
			b.WriteString("            par_u8_elem(mut s3_eu[part.index], s3_du[part.index], part.index)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_u8(s3_eu))\n")

			cov[rpCovTypeU8]++
			cov[rpCovTypeBool]++
			cov[rpCovListU8Piece]++
			cov[rpCovListPieceMut]++
			cov[rpCovListPieceRef]++
			cov[rpCovArrayPieceMut]++
			cov[rpCovArrayPieceRef]++
			cov[rpCovArrayElemMut]++
			cov[rpCovArrayElemRef]++
			ov, rep := nextStmt("s3_u8_list", true, np)
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := rpPartLen(start, sz, n, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						g := start + i
						add := (srcU[g] + key + uint8(g&255)) | 1
						v := listU[g] + add
						listU[g] = v
						dstB[g] = (v & 1) == 0
					}
				}
			}
			fmt.Fprintf(&want, "%d\n%d\n", rpHashU8(listU[:]), rpHashBool(dstB[:]))
			ov, rep = nextStmt("s3_u8_arr", true, np)
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := rpPartLen(start, sz, n, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						g := start + i
						add := (listU[g] + key + uint8(g&255)) | 1
						v := dstU[g] + add
						dstU[g] = v
						dstB[g] = (v & 1) == 0
					}
				}
			}
			fmt.Fprintf(&want, "%d\n%d\n", rpHashU8(dstU[:]), rpHashBool(dstB[:]))
			_, rep = nextStmt("s3_u8_elem", false, np)
			for k := int64(0); k < np; k++ {
				for range partRuns(rep, k) {
					elemU[k] += (dstU[k] + uint8(k&255)) | 1
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashU8(elemU[:]))

		case rpUnitI32Lanes:
			const n = 6
			sz := int64(2) // 3 parts <= 4 lanes so s3_lv[part.index] is in range
			np := rpNumParts(n, sz)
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
			cov[rpCovArrayPieceMut]++
			cov[rpCovArrayPieceRef]++
			ov, rep := nextStmt("s3_i32_lanes", true, np)
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := rpPartLen(start, sz, n, ov)
				le := laneArg[k]
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						g := start + i
						var w [4]int32
						for l := range 4 {
							w[l] = srcV[g][l] + le
							dstV[g][l] += w[l]
						}
						dstI[g] += (w[0] + int32(g)) | 1
					}
				}
			}
			fmt.Fprintf(&want, "%d\n%d\n", rpHashLanes(dstV[:]), rpHashI32(dstI[:]))

		case rpUnitFloats:
			const n = 6
			sz := int64(2 + r.intn(2)) // 2 or 3 (part 0 has additive g=0; boundaries hit additive g=4 or g=3)
			np := rpNumParts(n, sz)
			var src64 [n]float64
			var dst64 [n]float64
			var src32 [n]float32
			var dst32 [n]float32
			var elem32 [n]float32

			b.WriteString("        var s3_s64: [6]f64 = zeroed()\n")
			b.WriteString("        var s3_d64: [6]f64 = zeroed()\n")
			b.WriteString("        var s3_s32: [6]f32 = zeroed()\n")
			b.WriteString("        var s3_d32: [6]f32 = zeroed()\n")
			b.WriteString("        var s3_e32: [6]f32 = zeroed()\n")
			for i := range n {
				// Positive values so additive updates are strictly positive.
				v64 := float64(1+r.intn(8)) * 0.5
				v32 := float32(1+r.intn(8)) * 0.5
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
			b.WriteString("        print(s3_d64[5] == s3_d64[5])\n")
			b.WriteString("        print(s3_d64[1] == s3_d64[2])\n")
			b.WriteString("        print(1.0 / s3_d64[1] < 0.0)\n")
			b.WriteString("        print(1.0 / s3_d64[2] > 0.0)\n")

			fmt.Fprintf(&b, "        parallel part in parts(6, %d) {\n", sz)
			b.WriteString("            par_f32_elem(mut s3_e32[part.index], s3_s32[part.index], part.index)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_f32(s3_e32, mut fbuf))\n")

			cov[rpCovTypeF32]++
			cov[rpCovTypeF64]++
			cov[rpCovElemF32]++
			cov[rpCovArrayPieceMut]++
			cov[rpCovArrayPieceRef]++
			cov[rpCovArrayElemMut]++
			cov[rpCovArrayElemRef]++
			ov, rep := nextStmt("s3_floats", true, np)
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := rpPartLen(start, sz, n, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						g := start + i
						switch g {
						case 1:
							dst64[g] = math.Copysign(0, -1)
							dst32[g] = float32(math.Copysign(0, -1))
						case 2:
							dst64[g] = 0.0
							dst32[g] = 0.0
						case 5:
							dst64[g] = math.NaN()
							dst32[g] = float32(math.NaN())
						default:
							dst64[g] = dst64[g] + src64[g]*1.5 + float64(g) + 1.0
							dst32[g] = dst32[g] + src32[g]*0.5 + float32(g) + 1.0
						}
					}
				}
			}
			fmt.Fprintf(&want, "%d\n%d\nfalse\ntrue\ntrue\ntrue\n", rpHashF64(dst64[:]), rpHashF32(dst32[:]))
			_, rep = nextStmt("s3_f32_elem", false, np)
			for k := int64(0); k < np; k++ {
				for range partRuns(rep, k) {
					elem32[k] = elem32[k] + src32[k] + float32(k) + 1.0
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashF32(elem32[:]))

		case rpUnitStructUnion:
			const n = 5
			sz := int64(2)
			np := rpNumParts(n, sz)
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

			fmt.Fprintf(&b, "        parallel part in parts(5, %d) {\n", sz)
			b.WriteString("            par_pair_elem(mut s3_dp[part.index], s3_sp[part.index], part.index)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_pairs(s3_dp))\n")

			cov[rpCovTypeStruct]++
			cov[rpCovTypeUnion]++
			cov[rpCovElemPair]++
			cov[rpCovArrayPieceMut]++
			cov[rpCovArrayPieceRef]++
			cov[rpCovArrayElemMut]++
			cov[rpCovArrayElemRef]++
			ov, rep := nextStmt("s3_struct_union", true, np)
			for k := int64(0); k < np; k++ {
				start := k * sz
				plen := rpPartLen(start, sz, n, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						g := start + i
						dstP[g] = rpPair{
							a: dstP[g].a + ((srcP[g].a + g*2) | 1),
							b: dstP[g].b + ((srcP[g].b + int32(g)) | 1),
						}
						switch srcU[g].kind {
						case rpItemEmpty:
							dstU[g] = rpItem{kind: rpItemNum, num: g + 10}
						case rpItemNum:
							dstU[g] = rpItem{kind: rpItemSmall, small: uint8((srcU[g].num + g) & 255)}
						case rpItemSmall:
							dstU[g] = rpItem{kind: rpItemEmpty}
						}
					}
				}
			}
			fmt.Fprintf(&want, "%d\n%d\n", rpHashPairs(dstP[:]), rpHashItems(dstU[:]))
			_, rep = nextStmt("s3_pair_elem", false, np)
			for k := int64(0); k < np; k++ {
				for range partRuns(rep, k) {
					dstP[k] = rpPair{
						a: dstP[k].a + ((srcP[k].a + k) | 1),
						b: dstP[k].b + ((srcP[k].b + int32(k)) | 1),
					}
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashPairs(dstP[:]))

		case rpUnitPool:
			const pn = 5
			psz := int64(2)
			pnp := rpNumParts(pn, psz)
			var poolRows [pn]int64
			var pOut [pn]int64
			var hOut [pn]int64
			delta := int64(1 + r.intn(10))

			b.WriteString("        var s4_pool: Pool[i64] = alloc_pool(mut work, 8)\n")
			b.WriteString("        var s4_hs: []Handle[i64] = alloc_zeroed(mut work, 5)\n")
			b.WriteString("        var s4_pout: [5]i64 = zeroed()\n")
			b.WriteString("        var s4_hout: [5]i64 = zeroed()\n")
			for i := range pn {
				v := int64(10 + r.intn(50))
				poolRows[i] = v
				fmt.Fprintf(&b, "        s4_hs[%d] = insert(mut s4_pool, %d)\n", i, v)
			}
			// pool_rows piece mut.
			fmt.Fprintf(&b, "        parallel part in parts(s4_pool.rows.len, %d) {\n", psz)
			fmt.Fprintf(&b, "            par_pool_rows_bump(mut s4_pool.rows[part], %d, part.index)\n", delta)
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s4_pool.rows))\n")

			// pool_rows piece ref.
			fmt.Fprintf(&b, "        parallel part in parts(s4_pool.rows.len, %d) {\n", psz)
			b.WriteString("            par_i64_add_from(mut s4_pout[part], s4_pool.rows[part], 2)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s4_pout))\n")

			// pool_rows elem mut.
			fmt.Fprintf(&b, "        parallel part in parts(s4_pool.rows.len, %d) {\n", psz)
			b.WriteString("            par_i64_elem_add(mut s4_pool.rows[part.index], s4_pout[part.index], part.index + 1)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s4_pool.rows))\n")

			// pool_rows elem ref.
			fmt.Fprintf(&b, "        parallel part in parts(s4_pool.rows.len, %d) {\n", psz)
			b.WriteString("            par_i64_elem_add(mut s4_pout[part.index], s4_pool.rows[part.index], part.index + 2)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s4_pout))\n")

			// Handle lookup in parallel.
			fmt.Fprintf(&b, "        parallel part in parts(s4_hs.len, %d) {\n", psz)
			b.WriteString("            par_pool_handles(mut s4_hout[part], s4_hs[part], s4_pool, part.start)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s4_hout))\n")

			cov[rpCovPoolRowsPieceMut]++
			cov[rpCovPoolRowsPieceRef]++
			cov[rpCovPoolRowsElemMut]++
			cov[rpCovPoolRowsElemRef]++
			cov[rpCovTypeHandle]++
			ov, rep := nextStmt("s4_pool_bump", true, pnp)
			for k := int64(0); k < pnp; k++ {
				start := k * psz
				plen := rpPartLen(start, psz, pn, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						poolRows[start+i] += (delta + k) | 1
					}
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(poolRows[:]))
			ov, rep = nextStmt("s4_pool_ref", true, pnp)
			for k := int64(0); k < pnp; k++ {
				start := k * psz
				plen := rpPartLen(start, psz, pn, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						pOut[start+i] += (poolRows[start+i] + 2) | 1
					}
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(pOut[:]))
			_, rep = nextStmt("s4_pool_elem_mut", false, pnp)
			for k := int64(0); k < pnp; k++ {
				for range partRuns(rep, k) {
					poolRows[k] += (pOut[k] + k + 1) | 1
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(poolRows[:]))
			_, rep = nextStmt("s4_pool_elem_ref", false, pnp)
			for k := int64(0); k < pnp; k++ {
				for range partRuns(rep, k) {
					pOut[k] += (poolRows[k] + k + 2) | 1
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(pOut[:]))
			ov, rep = nextStmt("s4_pool_handles", true, pnp)
			for k := int64(0); k < pnp; k++ {
				start := k * psz
				plen := rpPartLen(start, psz, pn, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						hOut[start+i] += (poolRows[start+i] + start + i) | 1
					}
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(hOut[:]))

		case rpUnitMap:
			const mn = 4
			msz := int64(2)
			mnp := rpNumParts(mn, msz)
			var mKeys [mn]int64
			var mVals [mn]int64
			var mvOut [mn]int64
			mult := int64(2 + r.intn(5))

			b.WriteString("        var s4_map: Map[i64, i64] = alloc_map(mut work, 8)\n")
			b.WriteString("        var s4_mvout: [4]i64 = zeroed()\n")
			for i := range mn {
				k := int64(100 + i*7)
				v := int64(r.intn(30))
				mKeys[i] = k
				mVals[i] = v
				fmt.Fprintf(&b, "        drop put(mut s4_map, %d, %d)\n", k, v)
			}
			// map_values piece mut + map_keys piece ref (mut keys forbidden by E5003).
			fmt.Fprintf(&b, "        parallel part in parts(s4_map.keys.len, %d) {\n", msz)
			fmt.Fprintf(&b, "            par_map_kv(mut s4_map.values[part], s4_map.keys[part], %d, part.len)\n", mult)
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s4_map.values))\n")

			// map_values piece ref.
			fmt.Fprintf(&b, "        parallel part in parts(s4_map.values.len, %d) {\n", msz)
			b.WriteString("            par_i64_add_from(mut s4_mvout[part], s4_map.values[part], 3)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s4_mvout))\n")

			// map_values elem mut + map_keys elem ref.
			fmt.Fprintf(&b, "        parallel part in parts(s4_map.keys.len, %d) {\n", msz)
			b.WriteString("            par_map_elem(mut s4_map.values[part.index], s4_map.keys[part.index], part.index)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s4_map.values))\n")

			// map_values elem ref.
			fmt.Fprintf(&b, "        parallel part in parts(s4_map.values.len, %d) {\n", msz)
			b.WriteString("            par_i64_elem_add(mut s4_mvout[part.index], s4_map.values[part.index], 4)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_i64(s4_mvout))\n")

			cov[rpCovMapValuesPieceMut]++
			cov[rpCovMapKeysPieceRef]++
			cov[rpCovMapValuesPieceRef]++
			cov[rpCovMapValuesElemMut]++
			cov[rpCovMapKeysElemRef]++
			cov[rpCovMapValuesElemRef]++
			ov, rep := nextStmt("s4_map_kv", true, mnp)
			for k := int64(0); k < mnp; k++ {
				start := k * msz
				plen := rpPartLen(start, msz, mn, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						mVals[start+i] += (mKeys[start+i]*mult + plen) | 1
					}
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(mVals[:]))
			ov, rep = nextStmt("s4_map_ref", true, mnp)
			for k := int64(0); k < mnp; k++ {
				start := k * msz
				plen := rpPartLen(start, msz, mn, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						mvOut[start+i] += (mVals[start+i] + 3) | 1
					}
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(mvOut[:]))
			_, rep = nextStmt("s4_map_elem_mut", false, mnp)
			for k := int64(0); k < mnp; k++ {
				for range partRuns(rep, k) {
					mVals[k] += (mKeys[k] + k) | 1
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(mVals[:]))
			_, rep = nextStmt("s4_map_elem_ref", false, mnp)
			for k := int64(0); k < mnp; k++ {
				for range partRuns(rep, k) {
					mvOut[k] += (mVals[k] + 4) | 1
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashI64(mvOut[:]))

		case rpUnitSoa:
			const sn = 6
			ssz := int64(2)
			snp := rpNumParts(sn, ssz)
			var dotX [sn]float64
			var dotY [sn]float32
			var dotTag [sn]int32
			var refTag [sn]int32

			b.WriteString("        var s4_dots: soa [6]Dot = zeroed()\n")
			b.WriteString("        var s4_rtag: [6]i32 = zeroed()\n")
			for i := range sn {
				// Positive so par_soa_blend always adds a strictly positive value.
				tv := int32(1 + r.intn(30))
				refTag[i] = tv
				fmt.Fprintf(&b, "        s4_rtag[%d] = %d\n", i, tv)
			}
			// soa_col piece mut (columns cannot be indexed as elements: 21.10, E4005).
			fmt.Fprintf(&b, "        parallel part in parts(6, %d) {\n", ssz)
			b.WriteString("            par_soa_cols(mut s4_dots.x[part], mut s4_dots.y[part], mut s4_dots.tag[part], s4_rtag[part], part.start)\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_f64(s4_dots.x, mut fbuf))\n")
			b.WriteString("        print(hash_f32(s4_dots.y, mut fbuf))\n")
			b.WriteString("        print(hash_i32(s4_dots.tag))\n")

			// soa_col piece mut + soa_col piece ref.
			fmt.Fprintf(&b, "        parallel part in parts(6, %d) {\n", ssz)
			b.WriteString("            par_soa_blend(mut s4_dots.y[part], s4_dots.x[part], s4_dots.tag[part])\n")
			b.WriteString("        }\n")
			b.WriteString("        print(hash_f32(s4_dots.y, mut fbuf))\n")

			cov[rpCovSoaColPieceMut]++
			cov[rpCovSoaColPieceRef]++
			ov, rep := nextStmt("s4_soa_cols", true, snp)
			for k := int64(0); k < snp; k++ {
				start := k * ssz
				plen := rpPartLen(start, ssz, sn, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						g := start + i
						dotX[g] = float64(refTag[g])*0.25 + float64(g)
						dotY[g] = float32(g) - 0.5
						dotTag[g] += (refTag[g] + int32(g+1)) | 1
					}
				}
			}
			fmt.Fprintf(&want, "%d\n%d\n%d\n", rpHashF64(dotX[:]), rpHashF32(dotY[:]), rpHashI32(dotTag[:]))
			ov, rep = nextStmt("s4_soa_blend", true, snp)
			for k := int64(0); k < snp; k++ {
				start := k * ssz
				plen := rpPartLen(start, ssz, sn, ov)
				for range partRuns(rep, k) {
					for i := int64(0); i < plen; i++ {
						g := start + i
						dotY[g] = dotY[g] + float32(dotX[g]) + float32(dotTag[g])*0.25
					}
				}
			}
			fmt.Fprintf(&want, "%d\n", rpHashF32(dotY[:]))

		case rpUnitCaughtR0511:
			r511Kinds := [7]int{0, 1, 2, 3, 4, 6, 7}
			kind := r511Kinds[r.intn(len(r511Kinds))]
			if slot >= 12 && slot < 19 {
				kind = r511Kinds[slot-12]
			}
			badSz := 0
			if r.chance(1, 2) {
				badSz = -2
			}
			emitStopCase("s5a", rpStopSpec{kind: kind, badSizeVal: badSz}, true)
			if kind == 3 { // Both 0 and a negative size in one program.
				emitStopCase("s5z", rpStopSpec{kind: kind, badSizeVal: -2 - badSz}, true)
			}

		case rpUnitCaughtOnePart:
			codeIdx := r.intn(6)
			winP := r.intn(3)
			if slot < 6 {
				codeIdx = cOneCodePerm[slot]
				winP = cOnePosPerm[slot%3]
			}
			emitStopCase("s5b", rpStopSpec{
				kind:      5,
				stopPart1: winP,
				partCode1: rpPartCodes[codeIdx],
				stopPart2: -1,
			}, true)

		case rpUnitCaughtMultiPart:
			var cWin, cLose, winP int
			if slot >= 6 && slot < 12 {
				k := slot - 6
				cWin = rpPartCodes[cMultiWinPerm[k]]
				cLose = rpPartCodes[cMultiLosePerm[k]]
				winP = k % 2 // 0 (first) or 1 (middle)
			} else {
				wi := r.intn(6)
				li := (wi + 1 + r.intn(5)) % 6
				cWin = rpPartCodes[wi]
				cLose = rpPartCodes[li]
				winP = r.intn(2)
			}
			loseP := winP + 1
			if winP == 0 && r.chance(1, 2) {
				loseP = 2
			}
			p1, c1, p2, c2 := winP, cWin, loseP, cLose
			if r.chance(1, 2) {
				p1, c1, p2, c2 = p2, c2, p1, c1
			}
			emitStopCase("s5c", rpStopSpec{
				kind:      5,
				stopPart1: p1,
				partCode1: c1,
				stopPart2: p2,
				partCode2: c2,
			}, true)
		}
	}

	if hasUncaught {
		orderNames = append(orderNames, "uncaught")
		emitStopCase("s6", uncaughtSpec, false)
	}

	b.WriteString("    }\n}\n")

	exitCode := 0
	if uncaught != nil {
		exitCode = 101
	}
	return randomParallelCase{
		Seed:      seed,
		Index:     idx,
		Source:    b.String(),
		Stmts:     stmts,
		UnitCount: len(orderNames),
		UnitOrder: strings.Join(orderNames, ","),
		Want: randomParallelResult{
			ExitCode:    exitCode,
			Stdout:      want.String(),
			CaughtStops: caught,
			Uncaught:    uncaught,
		},
	}, cov
}

func recordCaughtOneCov(cov *[rpCovCount]int, code int) {
	switch code {
	case 101:
		cov[rpCovStopCaughtOneR0101]++
	case 102:
		cov[rpCovStopCaughtOneR0102]++
	case 103:
		cov[rpCovStopCaughtOneR0103]++
	case 104:
		cov[rpCovStopCaughtOneR0104]++
	case 201:
		cov[rpCovStopCaughtOneR0201]++
	case 301:
		cov[rpCovStopCaughtOneR0301]++
	}
}

func recordUncaughtOneCov(cov *[rpCovCount]int, code int) {
	switch code {
	case 101:
		cov[rpCovStopUncaughtOneR0101]++
	case 102:
		cov[rpCovStopUncaughtOneR0102]++
	case 103:
		cov[rpCovStopUncaughtOneR0103]++
	case 104:
		cov[rpCovStopUncaughtOneR0104]++
	case 201:
		cov[rpCovStopUncaughtOneR0201]++
	case 301:
		cov[rpCovStopUncaughtOneR0301]++
	}
}

func recordWinnerCov(cov *[rpCovCount]int, code int) {
	switch code {
	case 101:
		cov[rpCovStopWinnerR0101]++
	case 102:
		cov[rpCovStopWinnerR0102]++
	case 103:
		cov[rpCovStopWinnerR0103]++
	case 104:
		cov[rpCovStopWinnerR0104]++
	case 201:
		cov[rpCovStopWinnerR0201]++
	case 301:
		cov[rpCovStopWinnerR0301]++
	}
}

func recordLoserCov(cov *[rpCovCount]int, code int) {
	switch code {
	case 101:
		cov[rpCovStopLoserR0101]++
	case 102:
		cov[rpCovStopLoserR0102]++
	case 103:
		cov[rpCovStopLoserR0103]++
	case 104:
		cov[rpCovStopLoserR0104]++
	case 201:
		cov[rpCovStopLoserR0201]++
	case 301:
		cov[rpCovStopLoserR0301]++
	}
}

func recordUncaughtWinnerCov(cov *[rpCovCount]int, code string) {
	switch code {
	case "R0511":
		cov[rpCovStopUncaughtR0511]++
	case "R0101":
		cov[rpCovStopUncaughtR0101]++
	case "R0102":
		cov[rpCovStopUncaughtR0102]++
	case "R0103":
		cov[rpCovStopUncaughtR0103]++
	case "R0104":
		cov[rpCovStopUncaughtR0104]++
	case "R0201":
		cov[rpCovStopUncaughtR0201]++
	case "R0301":
		cov[rpCovStopUncaughtR0301]++
	}
}
