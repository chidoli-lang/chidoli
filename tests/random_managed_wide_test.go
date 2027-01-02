package tests

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Wide random differential generator for section 38 (managed structs).
// Programs run in both the compiler and the interpreter and must agree on
// stdout, exit code, and every stop's code and line. Exact-size and
// one-byte-short arenas for saves (38.5, 32.3) and attempts (38.6, 34.3)
// also record the expected outcome so a wrong size formula fails even if
// both implementations share it.

type rmwCovKind int

const (
	rmwCovElemI64 rmwCovKind = iota
	rmwCovElemU8
	rmwCovElemI16
	rmwCovElemBool
	rmwCovElemF32
	rmwCovElemF64
	rmwCovElemPad
	rmwCovElemArr
	rmwCovElemOpt
	rmwCovElemLane
	rmwCovElemUnion
	rmwCovElemVec
	rmwCovElemHandle
	rmwCovElemI32x4
	rmwCovFieldOrderVaried
	rmwCovPools0
	rmwCovPools1
	rmwCovPools2
	rmwCovGenericBox
	rmwCovAllocFilled
	rmwCovAllocZeroed
	rmwCovListCap0
	rmwCovSliceLen0
	rmwCovTwoArenas
	rmwCovLoopOps
	rmwCovDeferMut
	rmwCovMutTwoLevels
	rmwCovSaveShorter
	rmwCovSaveLonger
	rmwCovSaveEqual
	rmwCovRestoreInAttemptKeep
	rmwCovRestoreInAttemptDiscard
	rmwCovAttemptSavesExact
	rmwCovNestedAttempt
	rmwCovNestedKeepKeep
	rmwCovNestedKeepErr
	rmwCovNestedKeepStop
	rmwCovNestedDiscardKeep
	rmwCovNestedDiscardErr
	rmwCovNestedDiscardStop
	rmwCovAttemptKeep
	rmwCovAttemptErr
	rmwCovAttemptStopOOB
	rmwCovAttemptStopFull
	rmwCovAttemptStopOvf
	rmwCovAttemptStopDiv0
	rmwCovSavesExact
	rmwCovSavesShort
	rmwCovAttemptExact
	rmwCovAttemptShort
	rmwCovUncaughtR0509
	rmwCovUncaughtR0201
	rmwCovCount
)

var rmwCovNames = [rmwCovCount]string{
	"elem_i64", "elem_u8", "elem_i16", "elem_bool", "elem_f32", "elem_f64",
	"elem_pad", "elem_arr", "elem_opt", "elem_lane",
	"elem_union", "elem_vec", "elem_handle", "elem_i32x4", "field_order_varied",
	"pools_0", "pools_1", "pools_2", "generic_box",
	"alloc_filled", "alloc_zeroed", "list_cap0", "slice_len0", "two_arenas",
	"loop_ops", "defer_mut", "mut_two_levels",
	"save_shorter", "save_longer", "save_equal",
	"restore_in_attempt_keep", "restore_in_attempt_discard",
	"attempt_saves_exact", "nested_attempt",
	"nested_keep_keep", "nested_keep_err", "nested_keep_stop",
	"nested_discard_keep", "nested_discard_err", "nested_discard_stop",
	"attempt_keep", "attempt_err",
	"attempt_stop_oob", "attempt_stop_full", "attempt_stop_ovf", "attempt_stop_div0",
	"saves_exact", "saves_short", "attempt_exact", "attempt_short",
	"uncaught_r0509", "uncaught_r0201",
}

type rmwElemSpec struct {
	name         string
	size         int
	align        int
	explicitCopy bool
	cov          rmwCovKind
	initLit      func(k int) string
	boxSeedLit   string
	boxTryLit1   string
	boxTryLit2   string
	exprFromV    func(vExpr string) string
	mutateExpr   func(place, vExpr string) string
	printElem    func(indent, expr string) string
}

// Element types for list and slice fields (5.5, 5.9, 5.10, 5.13, 5.17, 22.2,
// 28.1, 38.1), covering alignments 1, 2, 4 and 8, padding, arrays, Option,
// f64x4, i32x4, unions, vectors and handles.
var rmwElems = []rmwElemSpec{
	{
		name: "i64", size: 8, align: 8, cov: rmwCovElemI64,
		initLit:    func(k int) string { return fmt.Sprintf("%d", k) },
		boxSeedLit: "1", boxTryLit1: "113", boxTryLit2: "123",
		exprFromV:  func(v string) string { return fmt.Sprintf("%s * 10 + 3", v) },
		mutateExpr: func(_, v string) string { return fmt.Sprintf("%s * 10 + 3", v) },
		printElem:  func(ind, e string) string { return fmt.Sprintf("%sprint(%s)\n", ind, e) },
	},
	{
		name: "u8", size: 1, align: 1, cov: rmwCovElemU8,
		initLit:    func(k int) string { return fmt.Sprintf("%d", k) },
		boxSeedLit: "1", boxTryLit1: "46", boxTryLit2: "50",
		exprFromV:  func(v string) string { return fmt.Sprintf("u8(%s * 4 + 2)", v) },
		mutateExpr: func(_, v string) string { return fmt.Sprintf("u8(%s * 4 + 2)", v) },
		printElem:  func(ind, e string) string { return fmt.Sprintf("%sprint(%s)\n", ind, e) },
	},
	{
		name: "i16", size: 2, align: 2, cov: rmwCovElemI16,
		initLit:    func(k int) string { return fmt.Sprintf("%d", k) },
		boxSeedLit: "1", boxTryLit1: "113", boxTryLit2: "123",
		exprFromV:  func(v string) string { return fmt.Sprintf("i16(%s * 10 + 3)", v) },
		mutateExpr: func(_, v string) string { return fmt.Sprintf("i16(%s * 10 + 3)", v) },
		printElem:  func(ind, e string) string { return fmt.Sprintf("%sprint(%s)\n", ind, e) },
	},
	{
		name: "bool", size: 1, align: 1, cov: rmwCovElemBool,
		initLit:    func(k int) string { return fmt.Sprintf("%t", k%2 == 1) },
		boxSeedLit: "false", boxTryLit1: "true", boxTryLit2: "true",
		exprFromV:  func(v string) string { return fmt.Sprintf("%s %% 2 == 1", v) },
		mutateExpr: func(p, _ string) string { return fmt.Sprintf("not %s", p) },
		printElem:  func(ind, e string) string { return fmt.Sprintf("%sprint(%s)\n", ind, e) },
	},
	{
		name: "f32", size: 4, align: 4, cov: rmwCovElemF32,
		initLit:    func(k int) string { return fmt.Sprintf("%d.5", k) },
		boxSeedLit: "1.5", boxTryLit1: "11.25", boxTryLit2: "12.25",
		exprFromV:  func(v string) string { return fmt.Sprintf("f32(%s) + 0.25", v) },
		mutateExpr: func(_, v string) string { return fmt.Sprintf("f32(%s) + 0.25", v) },
		printElem:  func(ind, e string) string { return fmt.Sprintf("%sprint(%s)\n", ind, e) },
	},
	{
		name: "f64", size: 8, align: 8, cov: rmwCovElemF64,
		initLit:    func(k int) string { return fmt.Sprintf("%d.5", k) },
		boxSeedLit: "1.5", boxTryLit1: "11.5", boxTryLit2: "12.5",
		exprFromV:  func(v string) string { return fmt.Sprintf("f64(%s) + 0.5", v) },
		mutateExpr: func(_, v string) string { return fmt.Sprintf("f64(%s) + 0.5", v) },
		printElem:  func(ind, e string) string { return fmt.Sprintf("%sprint(%s)\n", ind, e) },
	},
	{
		// struct Pad { tag: u8, val: i64 } has 7 bytes of padding -> size 16, align 8 (5.5).
		name: "Pad", size: 16, align: 8, cov: rmwCovElemPad,
		initLit:    func(k int) string { return fmt.Sprintf("Pad{tag: %d, val: %d}", k, k) },
		boxSeedLit: "Pad{tag: 1, val: 1}", boxTryLit1: "Pad{tag: 46, val: 113}", boxTryLit2: "Pad{tag: 50, val: 123}",
		exprFromV:  func(v string) string { return fmt.Sprintf("Pad{tag: u8(%s * 4 + 2), val: %s * 10 + 3}", v, v) },
		mutateExpr: func(_, v string) string { return fmt.Sprintf("Pad{tag: u8(%s * 4 + 2), val: %s * 10 + 3}", v, v) },
		printElem: func(ind, e string) string {
			return fmt.Sprintf("%sprint(%s.tag)\n%sprint(%s.val)\n", ind, e, ind, e)
		},
	},
	{
		// [3]u8 has size 3, align 1 (5.5), exercising 8-byte rounding (38.5, 38.6).
		name: "[3]u8", size: 3, align: 1, explicitCopy: true, cov: rmwCovElemArr,
		initLit:    func(k int) string { return fmt.Sprintf("[%d, %d, %d]", k*3-2, k*3-1, k*3) },
		boxSeedLit: "[1, 2, 3]", boxTryLit1: "[45, 46, 47]", boxTryLit2: "[49, 50, 51]",
		exprFromV: func(v string) string { return fmt.Sprintf("[u8(%s * 4 + 1), u8(%s * 4 + 2), u8(%s * 4 + 3)]", v, v, v) },
		mutateExpr: func(_, v string) string {
			return fmt.Sprintf("[u8(%s * 4 + 1), u8(%s * 4 + 2), u8(%s * 4 + 3)]", v, v, v)
		},
		printElem: func(ind, e string) string {
			return fmt.Sprintf("%sprint(%s[0])\n%sprint(%s[1])\n%sprint(%s[2])\n", ind, e, ind, e, ind, e)
		},
	},
	{
		// Option[i64] has tag (4) + pad (4) + payload (8) = size 16, align 8 (5.5).
		name: "Option[i64]", size: 16, align: 8, cov: rmwCovElemOpt,
		initLit:    func(k int) string { return fmt.Sprintf("Some(%d)", k) },
		boxSeedLit: "None", boxTryLit1: "Some(113)", boxTryLit2: "Some(123)",
		exprFromV:  func(v string) string { return fmt.Sprintf("Some(%s * 10 + 3)", v) },
		mutateExpr: func(_, v string) string { return fmt.Sprintf("Some(%s * 10 + 3)", v) },
		printElem: func(ind, e string) string {
			return fmt.Sprintf("%smatch %s {\n%s    Some(v) {\n%s        print(v)\n%s    }\n%s    None {\n%s        print(-1)\n%s    }\n%s}\n",
				ind, e, ind, ind, ind, ind, ind, ind, ind)
		},
	},
	{
		// f64x4 lane type from section 28: size 32, align 8 (28.1).
		name: "f64x4", size: 32, align: 8, cov: rmwCovElemLane,
		initLit:    func(k int) string { return fmt.Sprintf("filled(%d.5)", k) },
		boxSeedLit: "filled(1.5)", boxTryLit1: "filled(11.5)", boxTryLit2: "filled(12.5)",
		exprFromV:  func(v string) string { return fmt.Sprintf("filled(f64(%s) + 0.5)", v) },
		mutateExpr: func(_, v string) string { return fmt.Sprintf("filled(f64(%s) + 0.5)", v) },
		printElem: func(ind, e string) string {
			return fmt.Sprintf("%sprint(%s[0])\n%sprint(%s[1])\n%sprint(%s[2])\n%sprint(%s[3])\n", ind, e, ind, e, ind, e, ind, e)
		},
	},
	{
		// union Item { Empty, Num(i64), Byte(u8) }: tag(4) + pad(4) + payload(8) = size 16, align 8 (5.5, 5.13).
		name: "Item", size: 16, align: 8, cov: rmwCovElemUnion,
		initLit:    func(k int) string { return fmt.Sprintf("Item.Num(%d)", k) },
		boxSeedLit: "Item.Empty", boxTryLit1: "Item.Num(113)", boxTryLit2: "Item.Byte(50)",
		exprFromV:  func(v string) string { return fmt.Sprintf("Item.Num(%s * 10 + 3)", v) },
		mutateExpr: func(p, v string) string { return fmt.Sprintf("next_item(%s, %s)", p, v) },
		printElem: func(ind, e string) string {
			return fmt.Sprintf("%smatch %s {\n%s    Item.Empty {\n%s        print(0)\n%s    }\n%s    Item.Num(un) {\n%s        print(un)\n%s    }\n%s    Item.Byte(ub) {\n%s        print(ub)\n%s    }\n%s}\n",
				ind, e, ind, ind, ind, ind, ind, ind, ind, ind, ind, ind)
		},
	},
	{
		// Vec3 vector type from section 22: 3 * f32 = size 12, align 4 (5.5, 22.2).
		name: "Vec3", size: 12, align: 4, cov: rmwCovElemVec,
		initLit:    func(k int) string { return fmt.Sprintf("Vec3{x: %d.5, y: %d.25, z: %d.75}", k, k, k) },
		boxSeedLit: "Vec3{x: 1.5, y: 2.25, z: 3.75}",
		boxTryLit1: "Vec3{x: 11.5, y: 12.25, z: 13.75}",
		boxTryLit2: "Vec3{x: 12.5, y: 13.25, z: 14.75}",
		exprFromV: func(v string) string {
			return fmt.Sprintf("Vec3{x: f32(%s) + 0.5, y: f32(%s) + 0.25, z: f32(%s) + 0.75}", v, v, v)
		},
		mutateExpr: func(_, v string) string {
			return fmt.Sprintf("Vec3{x: f32(%s) + 0.5, y: f32(%s) + 0.25, z: f32(%s) + 0.75}", v, v, v)
		},
		printElem: func(ind, e string) string {
			return fmt.Sprintf("%sprint(%s.x)\n%sprint(%s.y)\n%sprint(%s.z)\n", ind, e, ind, e, ind, e)
		},
	},
	{
		// Handle[i64] from sections 5.17 and 10.10: 3 * u32 = size 12, align 4 (5.5, 5.17).
		name: "Handle[i64]", size: 12, align: 4, cov: rmwCovElemHandle,
		initLit: func(k int) string {
			if k == 1 {
				return "hh0"
			}
			return "hh1"
		},
		boxSeedLit: "hh0", boxTryLit1: "hh1", boxTryLit2: "hh2",
		exprFromV: func(v string) string { return fmt.Sprintf("handle_at(hp, %s %% 4)", v) },
		mutateExpr: func(p, v string) string {
			return fmt.Sprintf("select(%s == handle_at(hp, %s %% 4), handle_at(hp, (%s + 1) %% 4), handle_at(hp, %s %% 4))", p, v, v, v)
		},
		printElem: func(ind, e string) string {
			return fmt.Sprintf("%smatch get(hp, %s) {\n%s    Some(hv) {\n%s        print(hv)\n%s    }\n%s    None {\n%s        print(-1)\n%s    }\n%s}\n",
				ind, e, ind, ind, ind, ind, ind, ind, ind)
		},
	},
	{
		// i32x4 integer lane type from section 28: size 16, align 4 (28.1).
		name: "i32x4", size: 16, align: 4, cov: rmwCovElemI32x4,
		initLit:    func(k int) string { return fmt.Sprintf("filled(%d)", k) },
		boxSeedLit: "filled(1)", boxTryLit1: "filled(113)", boxTryLit2: "filled(123)",
		exprFromV:  func(v string) string { return fmt.Sprintf("filled(i32(%s * 10 + 3))", v) },
		mutateExpr: func(_, v string) string { return fmt.Sprintf("filled(i32(%s * 10 + 3))", v) },
		printElem: func(ind, e string) string {
			return fmt.Sprintf("%sprint(%s[0])\n%sprint(%s[1])\n%sprint(%s[2])\n%sprint(%s[3])\n", ind, e, ind, e, ind, e, ind, e)
		},
	},
}

type rmwElemOpCov struct {
	listSaveRestore     int
	listDiscardAttempt  int
	listShortArena      int
	sliceSaveRestore    int
	sliceDiscardAttempt int
	sliceShortArena     int
}

type rmwStopExpect struct {
	code string
	line int
}

type rmwAttemptExpect struct {
	tag      string
	outcome  string // "ok", "err", "stop"
	val      string // printed ok/err value; empty when not checked against generator
	stopCode int    // non-zero when outcome == "stop"
}

var (
	rmwStopCodes = [4]string{"R0201", "R0504", "R0101", "R0102"}
	rmwStopNums  = [4]int{201, 504, 101, 102}
)

type rmwWorldField int

const (
	rmwFieldP0 rmwWorldField = iota
	rmwFieldP1
	rmwFieldLA
	rmwFieldLB
	rmwFieldSB
	rmwFieldSC
	rmwFieldTag
	rmwFieldFlag
	rmwFieldNum
)

func rmwWorldFieldLayout(f rmwWorldField) (size, align int) {
	switch f {
	case rmwFieldP0, rmwFieldP1:
		return 40, 8 // 5.11
	case rmwFieldLA, rmwFieldLB:
		return 24, 8 // 38.1
	case rmwFieldSB, rmwFieldSC:
		return 16, 8 // 38.1
	case rmwFieldTag:
		return 8, 8 // 5.5
	case rmwFieldFlag:
		return 1, 1 // 5.5
	case rmwFieldNum:
		return 4, 4 // 5.5
	default:
		panic(fmt.Sprintf("unknown rmwWorldField %d", f))
	}
}

func rmwWorldOrderKey(order []rmwWorldField) string {
	parts := make([]string, len(order))
	for i, f := range order {
		switch f {
		case rmwFieldP0:
			parts[i] = "p0"
		case rmwFieldP1:
			parts[i] = "p1"
		case rmwFieldLA:
			parts[i] = "la"
		case rmwFieldLB:
			parts[i] = "lb"
		case rmwFieldSB:
			parts[i] = "sb"
		case rmwFieldSC:
			parts[i] = "sc"
		case rmwFieldTag:
			parts[i] = "tag"
		case rmwFieldFlag:
			parts[i] = "flag"
		case rmwFieldNum:
			parts[i] = "num"
		default:
			panic(fmt.Sprintf("unknown rmwWorldField %d", f))
		}
	}
	return strings.Join(parts, ",")
}

type rmwProgram struct {
	src          string
	wantStopCode string // "" means exit 0; otherwise expected uncaught stop code
	wantStopLine int    // 1-based line of expected uncaught stop when wantStopCode != ""
	wantCaught   []rmwStopExpect
	wantAttempts []rmwAttemptExpect
	cov          [rmwCovCount]int
	elemOps      []rmwElemOpCov // indexed by rmwElems position
	numPools     int
	worldSize    int
	elemAIdx     int
	elemBIdx     int
	capB         int
	lenB         int
	reachedSave  bool
	reachedAtt   bool
	fieldOrder   string
	p0Pos        int
	p1Pos        int
}

// rmwSanitizeIndex chooses 14 indices per defaultRandomCount to run under both
// UBSan and ASan when CHIDOLI_SANITIZE is unset or 0. For the default seed
// (CHIDOLI_RANDOM_SEED=1), this sample covers all 14 element kinds (with Item,
// Vec3, Handle[i64] and i32x4 each reached as both a list and a slice field)
// and every sanitizer coverage target. Index 6 takes a list of capacity 0
// through attempts, and 7 keeps an attempt inside a discarded one.
func rmwSanitizeIndex(idx int) bool {
	switch idx % defaultRandomCount {
	case 1, 2, 4, 5, 6, 7, 8, 10, 11, 12, 16, 17, 18, 19:
		return true
	}
	return false
}

func rmwRoundUp8(n int) int { return (n + 7) &^ 7 }

type rmwConfig struct {
	rng              rmRNG
	numPools         int
	elemAIdx         int
	elemBIdx         int
	elemA, elemB     rmwElemSpec
	capA, capB       int
	lenB, lenC       int
	capP0, capP1     int
	sbFilled         bool
	useGeneric       bool
	saveCmp          int // 0=shorter, 1=longer, 2=equal
	stopKind         int // 0=OOB, 1=full, 2=overflow, 3=div0
	shortSaves       bool
	shortAttempt     bool
	uncaughtEnd      bool
	uncaughtR0509    bool
	fieldOrder       []rmwWorldField
	fieldOrderVaried bool
	worldSize        int
	placeBytes       int
	savesPlaces      int
	stopLines        [4]int
}

func (c *rmwConfig) hasHandle() bool {
	return c.elemA.name == "Handle[i64]" || c.elemB.name == "Handle[i64]"
}

func (c *rmwConfig) hpParam() string {
	if c.hasHandle() {
		return ", hp: ref Pool[i64]"
	}
	return ""
}

func (c *rmwConfig) hpArg() string {
	if c.hasHandle() {
		return ", hp"
	}
	return ""
}

// computeWorldSize computes the byte size of struct World from its field order
// and each field's size and alignment (5.5, 5.6, 5.11, 38.1).
func (c *rmwConfig) computeWorldSize() int {
	offset := 0
	maxAlign := 1
	for _, f := range c.fieldOrder {
		sz, al := rmwWorldFieldLayout(f)
		if al > maxAlign {
			maxAlign = al
		}
		offset = (offset + al - 1) &^ (al - 1)
		offset += sz
	}
	return (offset + maxAlign - 1) &^ (maxAlign - 1)
}

// computePlaceBytes computes one Saves[World] place (38.5, 32.3) and attempt
// room for mut World (38.6, 34.3) from field order, sizes, capacities and 8-byte rounding.
func (c *rmwConfig) computePlaceBytes() int {
	place := rmwRoundUp8(c.worldSize)
	if c.numPools >= 1 {
		place += rmwRoundUp8(c.capP0*12) + rmwRoundUp8(c.capP0*8) // Pool[i64] (20.4, 32.3)
	}
	if c.numPools >= 2 {
		place += rmwRoundUp8(c.capP1*12) + rmwRoundUp8(c.capP1*1) // Pool[u8] (20.4, 32.3)
	}
	place += rmwRoundUp8(c.capA * 8)            // la: List[i64] by capacity (38.5)
	place += rmwRoundUp8(c.capB * c.elemA.size) // lb: List[elemA] by capacity (38.5)
	place += rmwRoundUp8(c.lenB * c.elemB.size) // sb: []elemB by length (38.5)
	place += rmwRoundUp8(c.lenC * 8)            // sc: []i64 by length (38.5)
	return place
}

// computeBoxAttemptBytes computes exact attempt room for mut Box[elemA] (38.5, 38.6)
// with items capacity 2 and buf length 3.
func (c *rmwConfig) computeBoxAttemptBytes() int {
	// struct Box[T] { head: T, items: List[T], buf: []T }
	// items and buf have align 8, so struct size is roundUp8(size(T)) + 24 + 16.
	boxSize := rmwRoundUp8(c.elemA.size) + 24 + 16
	return rmwRoundUp8(boxSize) + rmwRoundUp8(2*c.elemA.size) + rmwRoundUp8(3*c.elemA.size)
}

func makeRMWConfig(seed uint64, idx int) rmwConfig {
	u := uint64(idx)
	rng := rmRNG(seed*0x9e3779b97f4a7c15 ^ (u+1)*0xbf58476d1ce4e5b9 | 1)
	nElems := uint64(len(rmwElems))
	// These factors and offsets were found by trying. Since 4*1 - 13*7 = -87 is
	// coprime to 14, all 196 pairs occur in the first 196 indices, and within
	// the default 20 programs of seed 1 every kind reaches a save with restore
	// and a discarded attempt; Item, Vec3, Handle[i64] and i32x4 reach both as
	// a list and as a slice field. TestRandomManagedWideGenerator checks it.
	v := u + 10
	q, r := (v/nElems)%nElems, v%nElems
	elemAIdx := int((q*4 + r*13 + 5) % nElems)
	elemBIdx := int((q*7 + r + 13) % nElems)
	c := rmwConfig{
		rng:           rng,
		numPools:      int(u % 3),
		elemAIdx:      elemAIdx,
		elemBIdx:      elemBIdx,
		elemA:         rmwElems[elemAIdx],
		elemB:         rmwElems[elemBIdx],
		capA:          4 + rng.intn(3), // 4..6 so save_longer always lengthens la from 3 to 4
		capB:          2 + rng.intn(2), // 2..3
		lenB:          1 + rng.intn(3), // 1..3
		lenC:          3 + rng.intn(2), // 3..4 so sc always has more than two elements
		capP0:         2,
		capP1:         2,
		sbFilled:      rng.intn(2) == 0,
		useGeneric:    rng.intn(2) == 0,
		saveCmp:       rng.intn(3),
		stopKind:      rng.intn(4),
		uncaughtR0509: rng.intn(2) == 0,
		savesPlaces:   3, // places 0 and 1 saved and restored; place 2 stays empty for R0509
	}
	if rng.intn(7) == 0 {
		c.capB = 0 // alloc_list with capacity 0 (38.2)
	}
	if rng.intn(7) == 0 {
		c.lenB = 0 // slice field of length 0 (38.5)
	}
	switch rng.intn(8) {
	case 0:
		if c.numPools >= 1 {
			c.shortSaves = true
		} else {
			c.shortAttempt = true
		}
	case 1:
		c.shortAttempt = true
	case 2:
		c.uncaughtEnd = true
	}
	if c.numPools >= 1 {
		c.fieldOrder = append(c.fieldOrder, rmwFieldP0)
	}
	if c.numPools >= 2 {
		c.fieldOrder = append(c.fieldOrder, rmwFieldP1)
	}
	c.fieldOrder = append(c.fieldOrder, rmwFieldLA, rmwFieldLB, rmwFieldSB, rmwFieldSC, rmwFieldTag, rmwFieldFlag, rmwFieldNum)
	defaultOrder := append([]rmwWorldField(nil), c.fieldOrder...)
	fieldRNG := rmRNG(seed*0x517cc1b727220a95 ^ (u+1)*0x94d049bb133111eb | 1)
	for i := len(c.fieldOrder) - 1; i > 0; i-- {
		j := fieldRNG.intn(i + 1)
		c.fieldOrder[i], c.fieldOrder[j] = c.fieldOrder[j], c.fieldOrder[i]
	}
	for i := range c.fieldOrder {
		if c.fieldOrder[i] != defaultOrder[i] {
			c.fieldOrderVaried = true
			break
		}
	}
	c.worldSize = c.computeWorldSize()
	c.placeBytes = c.computePlaceBytes()
	return c
}

func (c *rmwConfig) emitTypesAndHelpers(b *strings.Builder, line *int) {
	if c.elemA.name == "Pad" || c.elemB.name == "Pad" {
		emitLine(b, line, "struct Pad {\n    tag: u8\n    val: i64\n}\n\n")
	}
	if c.elemA.name == "Item" || c.elemB.name == "Item" {
		emitLine(b, line, "union Item {\n    Empty\n    Num(i64)\n    Byte(u8)\n}\n\n")
		emitLine(b, line, "fn next_item(cur: Item, v: i64) -> Item {\n")
		emitLine(b, line, "    match cur {\n")
		emitLine(b, line, "        Item.Empty {\n            return Item.Num(v * 10 + 3)\n        }\n")
		emitLine(b, line, "        Item.Num(un) {\n            return Item.Byte(u8(v * 4 + 2))\n        }\n")
		emitLine(b, line, "        Item.Byte(ub) {\n            if v % 2 == 1 {\n                return Item.Empty\n            }\n            return Item.Num(v * 10 + 3)\n        }\n")
		emitLine(b, line, "    }\n}\n\n")
	}
	if c.useGeneric {
		// Generic managed struct (38.1, 38.2, 24).
		emitLine(b, line, "struct Box[T] {\n    head: T\n    items: List[T]\n    buf: []T\n}\n\n")
		emitLine(b, line, "fn box_try[T](b: mut Box[T], v: T, keep: bool) -> Result[i64, i64] {\n")
		emitLine(b, line, "    b.head = copy(v)\n    append(mut b.items, copy(v))\n    b.buf[0] = copy(v)\n    b.buf[b.buf.len - 1] = copy(v)\n")
		emitLine(b, line, "    if keep {\n        return Ok(b.items.len)\n    }\n    return Err(b.items.len)\n}\n\n")
	}
	emitLine(b, line, "struct World {\n")
	for _, f := range c.fieldOrder {
		switch f {
		case rmwFieldP0:
			emitLine(b, line, "    p0: Pool[i64]\n")
		case rmwFieldP1:
			emitLine(b, line, "    p1: Pool[u8]\n")
		case rmwFieldLA:
			emitLine(b, line, "    la: List[i64]\n")
		case rmwFieldLB:
			emitLine(b, line, fmt.Sprintf("    lb: List[%s]\n", c.elemA.name))
		case rmwFieldSB:
			emitLine(b, line, fmt.Sprintf("    sb: []%s\n", c.elemB.name))
		case rmwFieldSC:
			emitLine(b, line, "    sc: []i64\n")
		case rmwFieldTag:
			emitLine(b, line, "    tag: i64\n")
		case rmwFieldFlag:
			emitLine(b, line, "    flag: u8\n")
		case rmwFieldNum:
			emitLine(b, line, "    num: i32\n")
		}
	}
	emitLine(b, line, "}\n\n")

	// show_attempt prints each attempt outcome (including stop.code, 34.1) so the
	// test can check that the program actually returned what the generator expected.
	emitLine(b, line, "fn show_attempt(tag: ref str, r: Result[Result[i64, i64], Stop]) {\n")
	emitLine(b, line, "    match r {\n")
	emitLine(b, line, "        Ok(inner) {\n")
	emitLine(b, line, "            match inner {\n")
	emitLine(b, line, "                Ok(v) {\n")
	emitLine(b, line, "                    print(tag)\n")
	emitLine(b, line, "                    print(\"ok\")\n")
	emitLine(b, line, "                    print(v)\n")
	emitLine(b, line, "                }\n")
	emitLine(b, line, "                Err(e) {\n")
	emitLine(b, line, "                    print(tag)\n")
	emitLine(b, line, "                    print(\"err\")\n")
	emitLine(b, line, "                    print(e)\n")
	emitLine(b, line, "                }\n")
	emitLine(b, line, "            }\n")
	emitLine(b, line, "        }\n")
	emitLine(b, line, "        Err(stop) {\n")
	emitLine(b, line, "            print(tag)\n")
	emitLine(b, line, "            print(\"stop\")\n")
	emitLine(b, line, "            print(stop.code)\n")
	emitLine(b, line, "        }\n")
	emitLine(b, line, "    }\n")
	emitLine(b, line, "}\n\n")

	// dump prints lengths and every element of all fields.
	emitLine(b, line, fmt.Sprintf("fn dump(w: ref World%s) {\n", c.hpParam()))
	if c.numPools >= 1 {
		emitLine(b, line, "    print(w.p0.rows.len)\n    for i in 0..w.p0.rows.len {\n        print(w.p0.rows[i])\n    }\n")
	}
	if c.numPools >= 2 {
		emitLine(b, line, "    print(w.p1.rows.len)\n    for i in 0..w.p1.rows.len {\n        print(w.p1.rows[i])\n    }\n")
	}
	emitLine(b, line, "    print(w.la.len)\n    for i in 0..w.la.len {\n        print(w.la[i])\n    }\n")
	emitLine(b, line, "    print(w.lb.len)\n    for i in 0..w.lb.len {\n")
	emitLine(b, line, c.elemA.printElem("        ", "w.lb[i]"))
	emitLine(b, line, "    }\n    print(w.sb.len)\n    for i in 0..w.sb.len {\n")
	emitLine(b, line, c.elemB.printElem("        ", "w.sb[i]"))
	emitLine(b, line, "    }\n    print(w.sc.len)\n    for i in 0..w.sc.len {\n        print(w.sc[i])\n    }\n    print(w.tag)\n    print(w.flag)\n    print(w.num)\n}\n\n")

	// mutate_all changes every non-empty field (list/pool lengths, and the first
	// and last elements of slice fields) using parameter v in 15..32 so every
	// discard, save and restore is visible in every non-empty field.
	emitLine(b, line, fmt.Sprintf("fn mutate_all(w: mut World%s, v: i64) {\n", c.hpParam()))
	emitLine(b, line, fmt.Sprintf("    if w.la.len < %d {\n        if w.la.len > 0 {\n            w.la[0] = v + 100\n        }\n        append(mut w.la, v)\n    } else {\n        clear(mut w.la)\n        append(mut w.la, v)\n    }\n", c.capA))
	if c.capB > 0 {
		emitLine(b, line, fmt.Sprintf("    if w.lb.len < %d {\n        if w.lb.len > 0 {\n            w.lb[0] = %s\n        }\n        append(mut w.lb, %s)\n    } else {\n        clear(mut w.lb)\n        append(mut w.lb, %s)\n    }\n",
			c.capB, c.elemA.mutateExpr("w.lb[0]", "v"), c.elemA.exprFromV("v"), c.elemA.exprFromV("v")))
	}
	if c.lenB > 0 {
		emitLine(b, line, fmt.Sprintf("    w.sb[0] = %s\n", c.elemB.mutateExpr("w.sb[0]", "v")))
	}
	if c.lenB > 1 {
		lastB := fmt.Sprintf("w.sb[%d]", c.lenB-1)
		emitLine(b, line, fmt.Sprintf("    %s = %s\n", lastB, c.elemB.mutateExpr(lastB, "v")))
	}
	emitLine(b, line, fmt.Sprintf("    w.sc[0] = v + 200\n    w.sc[1] = v + 300\n    w.sc[%d] = v + 350\n    w.tag += v + 3\n    w.flag = wrapping_add(w.flag, u8(v))\n    w.num += i32(v * 7 + 1)\n", c.lenC-1))
	if c.numPools >= 1 {
		emitLine(b, line, fmt.Sprintf("    if w.p0.rows.len < %d {\n        if w.p0.rows.len > 0 {\n            let h0 = handle_at(w.p0, 0)\n            drop set(mut w.p0, h0, v + 401)\n        }\n        let h0i = insert(mut w.p0, v + 400)\n    } else {\n        let h0 = handle_at(w.p0, 0)\n        drop remove(mut w.p0, h0)\n        let h0b = handle_at(w.p0, 0)\n        drop set(mut w.p0, h0b, v + 402)\n    }\n", c.capP0))
	}
	if c.numPools >= 2 {
		emitLine(b, line, fmt.Sprintf("    if w.p1.rows.len < %d {\n        if w.p1.rows.len > 0 {\n            let h1 = handle_at(w.p1, 0)\n            drop set(mut w.p1, h1, u8(v * 4 + 1))\n        }\n        let h1i = insert(mut w.p1, u8(v * 4))\n    } else {\n        let h1 = handle_at(w.p1, 0)\n        drop remove(mut w.p1, h1)\n        let h1b = handle_at(w.p1, 0)\n        drop set(mut w.p1, h1b, u8(v * 4 + 2))\n    }\n", c.capP1))
	}
	emitLine(b, line, "}\n\n")

	// Two-level mut calls and defer mutating a field (38.3, 9).
	emitLine(b, line, fmt.Sprintf("fn on_defer(w: mut World) {\n    w.tag += 3\n    w.sc[0] += 1\n    if w.la.len < %d {\n        append(mut w.la, w.tag)\n    }\n}\n\n", c.capA))
	emitLine(b, line, fmt.Sprintf("fn mut_inner(w: mut World, v: i64) {\n    if w.la.len < %d {\n        append(mut w.la, v)\n    } else {\n        w.la[0] = v\n    }\n    w.sc[1] = v\n}\n\n", c.capA))
	emitLine(b, line, "fn mut_outer(w: mut World, v: i64) {\n    defer on_defer(mut w)\n    mut_inner(mut w, v)\n    w.tag += 1\n}\n\n")

	// Attempt target: kept (mode 0), Err (mode 1), or stop after mutating every field (mode 2).
	emitLine(b, line, fmt.Sprintf("fn try_mut(w: mut World%s, mode: i64, stop_kind: i64, v: i64) -> Result[i64, i64] {\n", c.hpParam()))
	emitLine(b, line, fmt.Sprintf("    mutate_all(mut w%s, v)\n", c.hpArg()))
	emitLine(b, line, "    if mode == 0 {\n        return Ok(w.tag)\n    }\n")
	emitLine(b, line, "    if mode == 1 {\n        return Err(w.tag)\n    }\n")
	emitLine(b, line, "    if stop_kind == 0 {\n")
	c.stopLines[0] = *line
	emitLine(b, line, "        let bad = w.la[w.la.len]\n        return Ok(bad)\n    }\n")
	emitLine(b, line, fmt.Sprintf("    if stop_kind == 1 {\n        for i in 0..%d {\n", c.capA+1))
	c.stopLines[1] = *line
	emitLine(b, line, "            append(mut w.la, v + i)\n        }\n        return Ok(w.la.len)\n    }\n")
	emitLine(b, line, "    if stop_kind == 2 {\n        var big: i64 = 9223372036854775807\n")
	c.stopLines[2] = *line
	emitLine(b, line, "        big += 1\n        return Ok(big)\n    }\n")
	emitLine(b, line, "    var z: i64 = 0\n")
	c.stopLines[3] = *line
	emitLine(b, line, "    let q = w.tag / z\n    return Ok(q)\n}\n\n")

	// Nested attempt (34.4, 38.6). When inner_mode == 0 (kept), a third
	// mutate_all ensures an odd number of flips so bool fields also differ
	// before an outer discard.
	emitLine(b, line, fmt.Sprintf("fn try_nested(w: mut World%s, inner: mut Arena, keep_outer: bool, inner_mode: i64, v: i64) -> Result[i64, i64] {\n", c.hpParam()))
	emitLine(b, line, fmt.Sprintf("    mutate_all(mut w%s, v)\n", c.hpArg()))
	emitLine(b, line, fmt.Sprintf("    let r = attempt(mut inner, try_mut(mut w%s, inner_mode, 0, v + 1))\n", c.hpArg()))
	emitLine(b, line, "    show_attempt(\"att:nested_inner\", r)\n")
	emitLine(b, line, fmt.Sprintf("    if inner_mode == 0 {\n        mutate_all(mut w%s, v + 2)\n    }\n", c.hpArg()))
	emitLine(b, line, "    if keep_outer {\n        return Ok(w.tag)\n    }\n    return Err(w.tag)\n}\n\n")

	if c.numPools >= 1 {
		emitLine(b, line, "fn try_restore(w: mut World, saves: ref Saves[World], keep: bool) -> Result[i64, i64] {\n")
		emitLine(b, line, "    restore(mut w, saves, 1)\n")
		emitLine(b, line, "    if keep {\n        return Ok(w.tag)\n    }\n    return Err(w.tag)\n}\n\n")

		emitLine(b, line, "fn try_save_mut(w: ref World, saves: mut Saves[World], keep: bool) -> Result[i64, i64] {\n")
		emitLine(b, line, "    save(mut saves, 0, w)\n")
		emitLine(b, line, "    if keep {\n        return Ok(w.tag)\n    }\n    return Err(w.tag)\n}\n\n")
	}
}

func emitLine(b *strings.Builder, line *int, s string) {
	b.WriteString(s)
	*line += strings.Count(s, "\n")
}

func genManagedWideProgram(seed uint64, idx int) rmwProgram {
	c := makeRMWConfig(seed, idx)
	p0Pos, p1Pos := -1, -1
	for i, f := range c.fieldOrder {
		if f == rmwFieldP0 {
			p0Pos = i
		} else if f == rmwFieldP1 {
			p1Pos = i
		}
	}
	p := rmwProgram{
		elemOps:    make([]rmwElemOpCov, len(rmwElems)),
		numPools:   c.numPools,
		worldSize:  c.worldSize,
		elemAIdx:   c.elemAIdx,
		elemBIdx:   c.elemBIdx,
		capB:       c.capB,
		lenB:       c.lenB,
		fieldOrder: rmwWorldOrderKey(c.fieldOrder),
		p0Pos:      p0Pos,
		p1Pos:      p1Pos,
	}
	p.cov[c.elemA.cov]++
	p.cov[c.elemB.cov]++
	if c.fieldOrderVaried {
		p.cov[rmwCovFieldOrderVaried]++
	}
	p.cov[rmwCovPools0+rmwCovKind(c.numPools)]++
	p.cov[rmwCovTwoArenas]++
	if c.useGeneric {
		p.cov[rmwCovGenericBox]++
	}
	if c.capB == 0 {
		p.cov[rmwCovListCap0]++
	}
	if c.lenB == 0 {
		p.cov[rmwCovSliceLen0]++
	}
	if c.sbFilled {
		p.cov[rmwCovAllocFilled]++
		p.cov[rmwCovAllocZeroed]++ // sc uses alloc_zeroed when sb uses alloc_filled
	} else {
		p.cov[rmwCovAllocZeroed]++
		p.cov[rmwCovAllocFilled]++ // sc uses alloc_filled when sb uses alloc_zeroed
	}

	var b strings.Builder
	line := 1
	c.emitTypesAndHelpers(&b, &line)

	savesBytes := c.savesPlaces * c.placeBytes
	if c.shortSaves {
		savesBytes--
	}
	attBytes := c.placeBytes
	if c.shortAttempt {
		attBytes--
	}
	outerAttBytes := c.placeBytes + 8                // mut World + mut Arena (34.3, 38.6)
	savesAttBytes := 32 + c.savesPlaces*c.placeBytes // mut Saves[World] (34.3, 38.5)

	emitLine(&b, &line, "fn main() {\n")
	emitLine(&b, &line, "    arena a1(4096) {\n")
	emitLine(&b, &line, "        arena a2(4096) {\n")
	if c.hasHandle() {
		emitLine(&b, &line, "            var hp: Pool[i64] = alloc_pool(mut a1, 4)\n")
		emitLine(&b, &line, "            let hh0 = insert(mut hp, 101)\n")
		emitLine(&b, &line, "            let hh1 = insert(mut hp, 202)\n")
		emitLine(&b, &line, "            let hh2 = insert(mut hp, 303)\n")
		emitLine(&b, &line, "            drop insert(mut hp, 404)\n")
	}
	tagInit := 1 + c.rng.intn(9)
	emitLine(&b, &line, "            var w = World{\n")
	for _, f := range c.fieldOrder {
		switch f {
		case rmwFieldP0:
			emitLine(&b, &line, fmt.Sprintf("                p0: alloc_pool(mut a1, %d),\n", c.capP0))
		case rmwFieldP1:
			emitLine(&b, &line, fmt.Sprintf("                p1: alloc_pool(mut a2, %d),\n", c.capP1))
		case rmwFieldLA:
			emitLine(&b, &line, fmt.Sprintf("                la: alloc_list(mut a1, %d),\n", c.capA))
		case rmwFieldLB:
			emitLine(&b, &line, fmt.Sprintf("                lb: alloc_list(mut a1, %d),\n", c.capB))
		case rmwFieldSB:
			if c.sbFilled {
				emitLine(&b, &line, fmt.Sprintf("                sb: alloc_filled(mut a2, %d, %s),\n", c.lenB, c.elemB.initLit(1)))
			} else {
				emitLine(&b, &line, fmt.Sprintf("                sb: alloc_zeroed(mut a2, %d),\n", c.lenB))
			}
		case rmwFieldSC:
			if c.sbFilled {
				emitLine(&b, &line, fmt.Sprintf("                sc: alloc_zeroed(mut a2, %d),\n", c.lenC))
			} else {
				emitLine(&b, &line, fmt.Sprintf("                sc: alloc_filled(mut a2, %d, 7),\n", c.lenC))
			}
		case rmwFieldTag:
			emitLine(&b, &line, fmt.Sprintf("                tag: %d,\n", tagInit))
		case rmwFieldFlag:
			emitLine(&b, &line, fmt.Sprintf("                flag: %d,\n", tagInit))
		case rmwFieldNum:
			emitLine(&b, &line, fmt.Sprintf("                num: %d,\n", tagInit*10+1))
		}
	}
	emitLine(&b, &line, "            }\n")

	if c.useGeneric {
		seedExpr := "box_seed"
		if c.elemA.explicitCopy {
			seedExpr = "copy(box_seed)"
		}
		emitLine(&b, &line, fmt.Sprintf("            let box_seed: %s = %s\n", c.elemA.name, c.elemA.boxSeedLit))
		emitLine(&b, &line, fmt.Sprintf("            var box = Box{head: %s, items: alloc_list(mut a1, 2), buf: alloc_filled(mut a2, 3, %s)}\n", seedExpr, seedExpr))
		emitLine(&b, &line, fmt.Sprintf("            arena box_att(%d) {\n", c.computeBoxAttemptBytes()))
		emitLine(&b, &line, fmt.Sprintf("                let br0 = attempt(mut box_att, box_try(mut box, %s, false))\n", c.elemA.boxTryLit1))
		emitLine(&b, &line, "                show_attempt(\"att:box0\", br0)\n")
		p.wantAttempts = append(p.wantAttempts, rmwAttemptExpect{tag: "box0", outcome: "err", val: "1"})
		emitLine(&b, &line, c.elemA.printElem("                ", "box.head"))
		emitLine(&b, &line, "                print(box.items.len)\n")
		emitLine(&b, &line, c.elemA.printElem("                ", "box.buf[0]"))
		emitLine(&b, &line, c.elemA.printElem("                ", "box.buf[2]"))
		emitLine(&b, &line, fmt.Sprintf("                let br1 = attempt(mut box_att, box_try(mut box, %s, true))\n", c.elemA.boxTryLit2))
		emitLine(&b, &line, "                show_attempt(\"att:box1\", br1)\n")
		p.wantAttempts = append(p.wantAttempts, rmwAttemptExpect{tag: "box1", outcome: "ok", val: "1"})
		emitLine(&b, &line, c.elemA.printElem("                ", "box.head"))
		emitLine(&b, &line, "                print(box.items.len)\n")
		emitLine(&b, &line, c.elemA.printElem("                ", "box.items[0]"))
		emitLine(&b, &line, c.elemA.printElem("                ", "box.buf[0]"))
		emitLine(&b, &line, c.elemA.printElem("                ", "box.buf[2]"))
		emitLine(&b, &line, "            }\n")
	}

	// Initial writes while w.la is not full (after mut_outer, w.la.len == 3 < capA).
	emitLine(&b, &line, "            append(mut w.la, 11)\n")
	if c.capB > 0 {
		emitLine(&b, &line, fmt.Sprintf("            append(mut w.lb, %s)\n", c.elemA.initLit(2)))
	}
	if c.numPools >= 1 {
		emitLine(&b, &line, "            let hp0 = insert(mut w.p0, 41)\n")
	}
	if c.numPools >= 2 {
		emitLine(&b, &line, "            let hp1 = insert(mut w.p1, 9)\n")
	}
	emitLine(&b, &line, fmt.Sprintf("            dump(w%s)\n", c.hpArg()))

	// Two-level mut call + defer mutating fields.
	emitLine(&b, &line, fmt.Sprintf("            mut_outer(mut w, 22)\n            dump(w%s)\n", c.hpArg()))
	p.cov[rmwCovMutTwoLevels]++
	p.cov[rmwCovDeferMut]++

	// Exact or one-byte-short arena for Saves[World] (38.5, 32.3).
	indent := "            "
	if c.numPools >= 1 {
		emitLine(&b, &line, fmt.Sprintf("%sarena sa(%d) {\n", indent, savesBytes))
		indent += "    "
		if c.shortSaves {
			p.wantStopCode = "R0503"
			p.wantStopLine = line
			p.cov[rmwCovSavesShort]++
			if c.capB > 0 {
				p.elemOps[c.elemAIdx].listShortArena++
			}
			if c.lenB > 0 {
				p.elemOps[c.elemBIdx].sliceShortArena++
			}
		} else {
			p.cov[rmwCovSavesExact]++
		}
		emitLine(&b, &line, fmt.Sprintf("%svar saves: Saves[World] = alloc_saves(mut sa, w, %d)\n", indent, c.savesPlaces))
		// Save twice into place 0 with shorter, longer, or equal list (38.5, 32.2).
		emitLine(&b, &line, fmt.Sprintf("%ssave(mut saves, 0, w)\n", indent))
		switch c.saveCmp {
		case 0:
			emitLine(&b, &line, fmt.Sprintf("%sclear(mut w.la)\n%sappend(mut w.la, 55)\n", indent, indent))
			if p.wantStopCode == "" {
				p.cov[rmwCovSaveShorter]++
			}
		case 1:
			// w.la.len is 3 and capA >= 4, so this always lengthens w.la to 4.
			emitLine(&b, &line, fmt.Sprintf("%sappend(mut w.la, 66)\n", indent))
			if p.wantStopCode == "" {
				p.cov[rmwCovSaveLonger]++
			}
		default:
			emitLine(&b, &line, fmt.Sprintf("%sw.la[0] = 77\n", indent))
			if p.wantStopCode == "" {
				p.cov[rmwCovSaveEqual]++
			}
		}
		// Save State A into place 0, mutate every field to State B and save into
		// place 1, then restore place 0 and place 1 so every field changes on each restore.
		emitLine(&b, &line, fmt.Sprintf("%ssave(mut saves, 0, w)\n%smutate_all(mut w%s, 15)\n%ssave(mut saves, 1, w)\n%srestore(mut w, saves, 0)\n%sdump(w%s)\n%srestore(mut w, saves, 1)\n%sdump(w%s)\n",
			indent, indent, c.hpArg(), indent, indent, indent, c.hpArg(), indent, indent, c.hpArg()))
		if p.wantStopCode == "" {
			p.reachedSave = true
			if c.capB > 0 {
				p.elemOps[c.elemAIdx].listSaveRestore++
			}
			if c.lenB > 0 {
				p.elemOps[c.elemBIdx].sliceSaveRestore++
			}
		}
	}

	// Loop that mutates every field, clears w.la and restores place 1 (38.3, 38.5).
	if p.wantStopCode == "" {
		p.cov[rmwCovLoopOps]++
	}
	emitLine(&b, &line, fmt.Sprintf("%sfor i in 0..3 {\n%s    mutate_all(mut w%s, 18 + i)\n%s    if i == 1 {\n%s        clear(mut w.la)\n%s    }\n",
		indent, indent, c.hpArg(), indent, indent, indent))
	if c.numPools >= 1 {
		emitLine(&b, &line, fmt.Sprintf("%s    if i == 2 {\n%s        restore(mut w, saves, 1)\n%s    }\n", indent, indent, indent))
	}
	emitLine(&b, &line, fmt.Sprintf("%s    dump(w%s)\n%s}\n", indent, c.hpArg(), indent))

	// Exact or one-byte-short arena for attempts (38.6, 34.3).
	emitLine(&b, &line, fmt.Sprintf("%sarena att(%d) {\n", indent, attBytes))
	attInd := indent + "    "
	if p.wantStopCode == "" {
		if c.shortAttempt {
			p.wantStopCode = "R0503"
			p.wantStopLine = line
			p.cov[rmwCovAttemptShort]++
			if c.capB > 0 {
				p.elemOps[c.elemAIdx].listShortArena++
			}
			if c.lenB > 0 {
				p.elemOps[c.elemBIdx].sliceShortArena++
			}
		} else {
			p.cov[rmwCovAttemptExact]++
		}
	}
	emitLine(&b, &line, fmt.Sprintf("%slet r0 = attempt(mut att, try_mut(mut w%s, 0, 0, 22))\n%sshow_attempt(\"att:r0\", r0)\n%sdump(w%s)\n", attInd, c.hpArg(), attInd, attInd, c.hpArg()))
	emitLine(&b, &line, fmt.Sprintf("%slet r1 = attempt(mut att, try_mut(mut w%s, 1, 0, 23))\n%sshow_attempt(\"att:r1\", r1)\n%sdump(w%s)\n", attInd, c.hpArg(), attInd, attInd, c.hpArg()))
	emitLine(&b, &line, fmt.Sprintf("%slet r2 = attempt(mut att, try_mut(mut w%s, 2, %d, 24))\n%sshow_attempt(\"att:r2\", r2)\n%sdump(w%s)\n", attInd, c.hpArg(), c.stopKind, attInd, attInd, c.hpArg()))
	if p.wantStopCode == "" {
		p.reachedAtt = true
		p.cov[rmwCovAttemptKeep]++
		p.cov[rmwCovAttemptErr]++
		p.cov[rmwCovAttemptStopOOB+rmwCovKind(c.stopKind)]++
		p.wantAttempts = append(p.wantAttempts,
			rmwAttemptExpect{tag: "r0", outcome: "ok"},
			rmwAttemptExpect{tag: "r1", outcome: "err"},
			rmwAttemptExpect{tag: "r2", outcome: "stop", stopCode: rmwStopNums[c.stopKind]},
		)
		p.wantCaught = append(p.wantCaught, rmwStopExpect{
			code: rmwStopCodes[c.stopKind],
			line: c.stopLines[c.stopKind],
		})
		if c.capB > 0 {
			p.elemOps[c.elemAIdx].listDiscardAttempt++
		}
		if c.lenB > 0 {
			p.elemOps[c.elemBIdx].sliceDiscardAttempt++
		}
	}
	if c.numPools >= 1 {
		keepR := c.rng.intn(2) == 0
		emitLine(&b, &line, fmt.Sprintf("%slet r3 = attempt(mut att, try_restore(mut w, saves, %t))\n%sshow_attempt(\"att:r3\", r3)\n%sdump(w%s)\n", attInd, keepR, attInd, attInd, c.hpArg()))
		if p.wantStopCode == "" {
			if keepR {
				p.cov[rmwCovRestoreInAttemptKeep]++
				p.wantAttempts = append(p.wantAttempts, rmwAttemptExpect{tag: "r3", outcome: "ok"})
			} else {
				p.cov[rmwCovRestoreInAttemptDiscard]++
				p.wantAttempts = append(p.wantAttempts, rmwAttemptExpect{tag: "r3", outcome: "err"})
			}
		}
		// mut Saves[World] in an attempt with an arena of its exact room (34.3, 38.5).
		if !keepR {
			emitLine(&b, &line, fmt.Sprintf("%smutate_all(mut w%s, 26)\n", attInd, c.hpArg()))
		}
		emitLine(&b, &line, fmt.Sprintf("%sarena saves_att(%d) {\n", attInd, savesAttBytes))
		emitLine(&b, &line, fmt.Sprintf("%s    let rs0 = attempt(mut saves_att, try_save_mut(w, mut saves, false))\n", attInd))
		emitLine(&b, &line, fmt.Sprintf("%s    show_attempt(\"att:rs0\", rs0)\n", attInd))
		emitLine(&b, &line, fmt.Sprintf("%s    restore(mut w, saves, 0)\n%s    dump(w%s)\n", attInd, attInd, c.hpArg()))
		emitLine(&b, &line, fmt.Sprintf("%s    mutate_all(mut w%s, 27)\n", attInd, c.hpArg()))
		emitLine(&b, &line, fmt.Sprintf("%s    let rs1 = attempt(mut saves_att, try_save_mut(w, mut saves, true))\n", attInd))
		emitLine(&b, &line, fmt.Sprintf("%s    show_attempt(\"att:rs1\", rs1)\n", attInd))
		emitLine(&b, &line, fmt.Sprintf("%s    mutate_all(mut w%s, 28)\n", attInd, c.hpArg()))
		emitLine(&b, &line, fmt.Sprintf("%s    restore(mut w, saves, 0)\n%s    dump(w%s)\n", attInd, attInd, c.hpArg()))
		emitLine(&b, &line, fmt.Sprintf("%s}\n", attInd))
		if p.wantStopCode == "" {
			p.cov[rmwCovAttemptSavesExact]++
			p.wantAttempts = append(p.wantAttempts,
				rmwAttemptExpect{tag: "rs0", outcome: "err"},
				rmwAttemptExpect{tag: "rs1", outcome: "ok"},
			)
		}
	}
	keepOuter := c.rng.intn(2) == 0
	innerMode := c.rng.intn(3)
	emitLine(&b, &line, fmt.Sprintf("%sarena outer_att(%d) {\n%s    let r4 = attempt(mut outer_att, try_nested(mut w%s, mut att, %t, %d, 30))\n%s    show_attempt(\"att:nested_outer\", r4)\n%s    dump(w%s)\n%s}\n%s}\n",
		attInd, outerAttBytes, attInd, c.hpArg(), keepOuter, innerMode, attInd, attInd, c.hpArg(), attInd, indent))
	if p.wantStopCode == "" {
		p.cov[rmwCovNestedAttempt]++
		nestedBase := rmwCovNestedDiscardKeep
		outerOutcome := "err"
		if keepOuter {
			nestedBase = rmwCovNestedKeepKeep
			outerOutcome = "ok"
		}
		p.cov[nestedBase+rmwCovKind(innerMode)]++
		switch innerMode {
		case 0:
			p.wantAttempts = append(p.wantAttempts, rmwAttemptExpect{tag: "nested_inner", outcome: "ok"})
		case 1:
			p.wantAttempts = append(p.wantAttempts, rmwAttemptExpect{tag: "nested_inner", outcome: "err"})
		default:
			p.wantAttempts = append(p.wantAttempts, rmwAttemptExpect{tag: "nested_inner", outcome: "stop", stopCode: rmwStopNums[0]})
			p.wantCaught = append(p.wantCaught, rmwStopExpect{code: rmwStopCodes[0], line: c.stopLines[0]})
		}
		p.wantAttempts = append(p.wantAttempts, rmwAttemptExpect{tag: "nested_outer", outcome: outerOutcome})
	}

	// Optional uncaught stop at the end of main.
	if c.uncaughtEnd && p.wantStopCode == "" {
		if c.numPools >= 1 && c.uncaughtR0509 {
			p.cov[rmwCovUncaughtR0509]++
			p.wantStopCode = "R0509"
			p.wantStopLine = line
			emitLine(&b, &line, fmt.Sprintf("%srestore(mut w, saves, 2)\n", indent))
		} else {
			p.cov[rmwCovUncaughtR0201]++
			p.wantStopCode = "R0201"
			p.wantStopLine = line
			emitLine(&b, &line, fmt.Sprintf("%sprint(w.la[w.la.len])\n", indent))
		}
	}

	if c.numPools >= 1 {
		emitLine(&b, &line, "            }\n")
	}
	emitLine(&b, &line, "        }\n    }\n}\n")
	p.src = b.String()
	return p
}

// parseRMWAttempts extracts every printed attempt outcome ("att:<tag>", outcome,
// value/code) from stdout in order.
func parseRMWAttempts(stdout string) ([]rmwAttemptExpect, error) {
	trimmed := strings.TrimSuffix(stdout, "\n")
	if trimmed == "" {
		return nil, nil
	}
	lines := strings.Split(trimmed, "\n")
	var got []rmwAttemptExpect
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		tag, ok := strings.CutPrefix(line, "att:")
		if !ok {
			continue
		}
		if i+2 >= len(lines) {
			return nil, fmt.Errorf("truncated attempt outcome for %q at stdout line %d", tag, i+1)
		}
		outcome := strings.TrimSuffix(lines[i+1], "\r")
		valLine := strings.TrimSuffix(lines[i+2], "\r")
		var val string
		var stopCode int
		switch outcome {
		case "ok", "err":
			val = valLine
		case "stop":
			n, err := strconv.Atoi(valLine)
			if err != nil {
				return nil, fmt.Errorf("invalid stop code %q for attempt %q: %w", valLine, tag, err)
			}
			stopCode = n
		default:
			return nil, fmt.Errorf("unknown attempt outcome %q for %q", outcome, tag)
		}
		got = append(got, rmwAttemptExpect{tag: tag, outcome: outcome, val: val, stopCode: stopCode})
		i += 2
	}
	return got, nil
}

// checkRMWExpected verifies the program's exit code, every stderr stop line
// (caught stops in order plus any final uncaught stop), and every printed
// attempt outcome against the generator's expected outcomes. Printed ok/err
// values are checked where known (box0, box1); the other values are compared
// between the implementations only.
func checkRMWExpected(impl string, res execResult, fn string, p rmwProgram) error {
	if p.wantStopCode == "" {
		if res.exitCode != 0 {
			return fmt.Errorf("%s: exit=%d, want 0; stderr=%q", impl, res.exitCode, res.stderr)
		}
	} else {
		if res.exitCode != 101 {
			return fmt.Errorf("%s: exit=%d, want 101 (%s at line %d); stderr=%q",
				impl, res.exitCode, p.wantStopCode, p.wantStopLine, res.stderr)
		}
	}

	wantStops := make([]rmwStopExpect, 0, len(p.wantCaught)+1)
	wantStops = append(wantStops, p.wantCaught...)
	if p.wantStopCode != "" {
		wantStops = append(wantStops, rmwStopExpect{code: p.wantStopCode, line: p.wantStopLine})
	}
	var gotStops []string
	if trimmed := strings.TrimSuffix(res.stderr, "\n"); trimmed != "" {
		for _, l := range strings.Split(trimmed, "\n") {
			gotStops = append(gotStops, strings.TrimSuffix(l, "\r"))
		}
	}
	if len(gotStops) != len(wantStops) {
		return fmt.Errorf("%s: got %d stderr stop lines, want %d; stderr=%q",
			impl, len(gotStops), len(wantStops), res.stderr)
	}
	for i, w := range wantStops {
		wantPrefix := fmt.Sprintf("stop[%s] %s:%d:", w.code, fn, w.line)
		if !strings.HasPrefix(gotStops[i], wantPrefix) {
			return fmt.Errorf("%s: stderr line %d is %q, want prefix %q",
				impl, i, gotStops[i], wantPrefix)
		}
	}

	gotAttempts, err := parseRMWAttempts(res.stdout)
	if err != nil {
		return fmt.Errorf("%s: %w", impl, err)
	}
	if len(gotAttempts) != len(p.wantAttempts) {
		return fmt.Errorf("%s: got %d attempt outcomes, want %d (got=%v, want=%v)",
			impl, len(gotAttempts), len(p.wantAttempts), gotAttempts, p.wantAttempts)
	}
	for i, w := range p.wantAttempts {
		g := gotAttempts[i]
		if g.tag != w.tag || g.outcome != w.outcome ||
			(w.val != "" && g.val != w.val) ||
			(w.outcome == "stop" && g.stopCode != w.stopCode) {
			return fmt.Errorf("%s: attempt %d got %+v, want %+v", impl, i, g, w)
		}
	}
	return nil
}

// TestRandomManagedWideGenerator checks determinism and construct coverage of
// genManagedWideProgram without running the compiler.
func TestRandomManagedWideGenerator(t *testing.T) {
	t.Parallel()
	const sampleN = 400
	nElems := len(rmwElems)
	pairCount := nElems * nElems
	seenPairs := make(map[[2]int]bool, pairCount)
	var tot [rmwCovCount]int
	var defCov [rmwCovCount]int
	var sanCov [rmwCovCount]int
	elemOpsTot := make([]rmwElemOpCov, len(rmwElems))
	defElemOps := make([]rmwElemOpCov, len(rmwElems))
	sanElemReached := make([]int, len(rmwElems))
	sanElemListReached := make([]int, len(rmwElems))
	sanElemSliceReached := make([]int, len(rmwElems))
	var defOrders [3]map[string]int
	var sanOrders [3]map[string]int
	var defWorldSizes [3]map[int]int
	var defP0Pos [3]map[int]int
	defP1Pos := make(map[int]int)
	for np := range 3 {
		defOrders[np] = make(map[string]int)
		sanOrders[np] = make(map[string]int)
		defWorldSizes[np] = make(map[int]int)
		defP0Pos[np] = make(map[int]int)
	}
	for i := range sampleN {
		p := genManagedWideProgram(1, i)
		if i < pairCount {
			seenPairs[[2]int{p.elemAIdx, p.elemBIdx}] = true
		}
		if i < defaultRandomCount {
			defOrders[p.numPools][p.fieldOrder]++
			defWorldSizes[p.numPools][p.worldSize]++
			if p.numPools >= 1 {
				defP0Pos[p.numPools][p.p0Pos]++
			}
			if p.numPools >= 2 {
				defP1Pos[p.p1Pos]++
			}
			for k := rmwCovKind(0); k < rmwCovCount; k++ {
				defCov[k] += p.cov[k]
			}
			for e := range rmwElems {
				defElemOps[e].listSaveRestore += p.elemOps[e].listSaveRestore
				defElemOps[e].listDiscardAttempt += p.elemOps[e].listDiscardAttempt
				defElemOps[e].listShortArena += p.elemOps[e].listShortArena
				defElemOps[e].sliceSaveRestore += p.elemOps[e].sliceSaveRestore
				defElemOps[e].sliceDiscardAttempt += p.elemOps[e].sliceDiscardAttempt
				defElemOps[e].sliceShortArena += p.elemOps[e].sliceShortArena
			}
		}
		if i < defaultRandomCount && rmwSanitizeIndex(i) {
			sanOrders[p.numPools][p.fieldOrder]++
			for k := rmwCovKind(0); k < rmwCovCount; k++ {
				sanCov[k] += p.cov[k]
			}
			if p.reachedSave || p.reachedAtt {
				if p.capB > 0 {
					sanElemReached[p.elemAIdx]++
					sanElemListReached[p.elemAIdx]++
				}
				if p.lenB > 0 {
					sanElemReached[p.elemBIdx]++
					sanElemSliceReached[p.elemBIdx]++
				}
			}
		}
		if i < 8 {
			p2 := genManagedWideProgram(1, i)
			if p.src != p2.src || p.wantStopCode != p2.wantStopCode || p.wantStopLine != p2.wantStopLine {
				t.Fatalf("non-deterministic program for seed=1 index=%d", i)
			}
		}
		for k := rmwCovKind(0); k < rmwCovCount; k++ {
			tot[k] += p.cov[k]
		}
		for e := range rmwElems {
			elemOpsTot[e].listSaveRestore += p.elemOps[e].listSaveRestore
			elemOpsTot[e].listDiscardAttempt += p.elemOps[e].listDiscardAttempt
			elemOpsTot[e].listShortArena += p.elemOps[e].listShortArena
			elemOpsTot[e].sliceSaveRestore += p.elemOps[e].sliceSaveRestore
			elemOpsTot[e].sliceDiscardAttempt += p.elemOps[e].sliceDiscardAttempt
			elemOpsTot[e].sliceShortArena += p.elemOps[e].sliceShortArena
		}
	}
	p0 := genManagedWideProgram(1, 0)
	p1 := genManagedWideProgram(1, 1)
	p2 := genManagedWideProgram(2, 0)
	if p0.src == p1.src || p0.src == p2.src {
		t.Fatal("expected distinct managed wide programs for different indices/seeds")
	}
	if pMax := genManagedWideProgram(1, math.MaxInt); pMax.src == "" {
		t.Fatal("expected non-empty managed wide program for math.MaxInt")
	}
	for _, k := range []rmwCovKind{
		rmwCovSliceLen0,
		rmwCovNestedKeepKeep, rmwCovNestedKeepErr, rmwCovNestedKeepStop,
		rmwCovNestedDiscardKeep, rmwCovNestedDiscardErr, rmwCovNestedDiscardStop,
	} {
		if defCov[k] == 0 {
			t.Errorf("default seed=1 count=%d never covered %s", defaultRandomCount, rmwCovNames[k])
		}
	}
	for _, k := range []rmwCovKind{
		rmwCovPools0, rmwCovPools1, rmwCovPools2,
		rmwCovGenericBox, rmwCovSliceLen0, rmwCovSavesExact, rmwCovSavesShort,
		rmwCovAttemptExact, rmwCovAttemptShort,
	} {
		if sanCov[k] == 0 {
			t.Errorf("default sanitizer sample never covered %s", rmwCovNames[k])
		}
	}
	if sanCov[rmwCovUncaughtR0509]+sanCov[rmwCovUncaughtR0201] == 0 {
		t.Errorf("default sanitizer sample never covered an uncaught end stop")
	}
	for np := range 3 {
		if len(defOrders[np]) < 2 {
			t.Errorf("default seed=1 count=%d with %d pool(s) covered only %d World field order(s), want >= 2", defaultRandomCount, np, len(defOrders[np]))
		}
		if len(sanOrders[np]) < 2 {
			t.Errorf("default sanitizer sample with %d pool(s) covered only %d World field order(s), want >= 2", np, len(sanOrders[np]))
		}
		if len(defWorldSizes[np]) < 2 {
			t.Errorf("default seed=1 count=%d with %d pool(s) covered only %d World size(s), want >= 2", defaultRandomCount, np, len(defWorldSizes[np]))
		}
	}
	for np := 1; np < 3; np++ {
		if len(defP0Pos[np]) < 2 {
			t.Errorf("default seed=1 count=%d with %d pool(s) placed p0 at only %d position(s), want >= 2", defaultRandomCount, np, len(defP0Pos[np]))
		}
	}
	if len(defP1Pos) < 2 {
		t.Errorf("default seed=1 count=%d with 2 pools placed p1 at only %d position(s), want >= 2", defaultRandomCount, len(defP1Pos))
	}
	var seedOrders [3]map[string]int
	for np := range 3 {
		seedOrders[np] = make(map[string]int)
	}
	for s := uint64(1); s <= 8; s++ {
		ps := genManagedWideProgram(s, 0)
		seedOrders[ps.numPools][ps.fieldOrder]++
	}
	if len(seedOrders[p0.numPools]) < 2 {
		t.Errorf("seeds 1..8 at idx=0 (pools=%d) covered only %d World field order(s), want >= 2", p0.numPools, len(seedOrders[p0.numPools]))
	}
	if len(seenPairs) != pairCount {
		t.Errorf("first %d indices covered %d distinct (elemA, elemB) pairs, want %d", pairCount, len(seenPairs), pairCount)
	}
	newKindIndices := []int{10, 11, 12, 13} // Item, Vec3, Handle[i64], i32x4
	for _, e := range newKindIndices {
		spec := rmwElems[e]
		op := defElemOps[e]
		if op.listSaveRestore < 1 || op.listDiscardAttempt < 1 ||
			op.sliceSaveRestore < 1 || op.sliceDiscardAttempt < 1 {
			t.Errorf("default seed=1 count=%d missing op coverage for %s: list(save=%d,discard=%d) slice(save=%d,discard=%d)",
				defaultRandomCount, spec.name,
				op.listSaveRestore, op.listDiscardAttempt,
				op.sliceSaveRestore, op.sliceDiscardAttempt)
		}
		if sanElemListReached[e] == 0 {
			t.Errorf("default sanitizer sample never reached %s as a list field", spec.name)
		}
		if sanElemSliceReached[e] == 0 {
			t.Errorf("default sanitizer sample never reached %s as a slice field", spec.name)
		}
	}
	for e, spec := range rmwElems {
		if op := defElemOps[e]; op.listSaveRestore+op.sliceSaveRestore < 1 || op.listDiscardAttempt+op.sliceDiscardAttempt < 1 {
			t.Errorf("default seed=1 count=%d never saved and restored, or never discarded, %s: save=%d, discard=%d",
				defaultRandomCount, spec.name, op.listSaveRestore+op.sliceSaveRestore, op.listDiscardAttempt+op.sliceDiscardAttempt)
		}
		if sanElemReached[e] == 0 {
			t.Errorf("default sanitizer sample never ran %s to a save or attempt", spec.name)
		}
		op := elemOpsTot[e]
		if op.listSaveRestore < 1 || op.listDiscardAttempt < 1 || op.listShortArena < 1 ||
			op.sliceSaveRestore < 1 || op.sliceDiscardAttempt < 1 || op.sliceShortArena < 1 {
			t.Errorf("element %s missing op coverage over %d programs: list(save=%d,discard=%d,short=%d) slice(save=%d,discard=%d,short=%d)",
				spec.name, sampleN,
				op.listSaveRestore, op.listDiscardAttempt, op.listShortArena,
				op.sliceSaveRestore, op.sliceDiscardAttempt, op.sliceShortArena)
		}
	}
	var summary []string
	for k := rmwCovKind(0); k < rmwCovCount; k++ {
		summary = append(summary, fmt.Sprintf("%s=%d", rmwCovNames[k], tot[k]))
		if tot[k] < 2 {
			t.Errorf("managed wide generator covered %s only %d times in %d programs (want >= 2)",
				rmwCovNames[k], tot[k], sampleN)
		}
	}
	t.Logf("managed wide coverage over %d programs: %s", sampleN, strings.Join(summary, ", "))
}

// TestRandomManagedWide runs wide differential managed-struct programs through
// both the compiler and the interpreter, checking fmt --check, expected arena
// and stop outcomes, compiler-vs-interpreter agreement, and sanitizers on a subset.
func TestRandomManagedWide(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping random managed wide tests in -short mode")
	}
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.count = savesBytesProgramCount(cfg.count)

	const (
		compilerDir = "../compiler/cmd/chidoli"
		interpDir   = "../interp/cmd/interp"
	)
	requireImplDir(t, "compiler", compilerDir)
	requireImplDir(t, "interpreter", interpDir)

	compBin := buildImpl(t, compilerDir, "chidoli")
	interpBin := buildImpl(t, interpDir, "interp")
	compRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout, sanitize: cfg.sanitize}
	interpRunner := testRunner{kind: implInterp, bin: interpBin, timeout: processTimeout}
	ubsanRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout, sanitize: sanitizeUBSan}
	asanRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout, sanitize: sanitizeAddress}

	indices := []int{cfg.only}
	if !cfg.hasOnly {
		indices = make([]int, cfg.count)
		for i := range indices {
			indices[i] = i
		}
	}
	for _, idx := range indices {
		idx := idx
		t.Run(fmt.Sprintf("seed_%d/idx_%d", cfg.seed, idx), func(t *testing.T) {
			t.Parallel()
			p := genManagedWideProgram(cfg.seed, idx)
			fn := fmt.Sprintf("mw_%d.chi", idx)
			workDir := t.TempDir()
			writeCLIFile(t, filepath.Join(workDir, fn), p.src)
			repro := fmt.Sprintf("CC=%q CHIDOLI_SANITIZE=%q CHIDOLI_RANDOM_SEED=%d CHIDOLI_RANDOM_ONLY=%d go test -v -run %q ./tests/",
				os.Getenv("CC"), os.Getenv("CHIDOLI_SANITIZE"), cfg.seed, idx, t.Name())

			if err := checkFmtCheckClean(compRunner, workDir, fn, []byte(p.src)); err != nil {
				t.Fatalf("non-canonical layout\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}

			exePath, err := compRunner.buildCompiledExe(workDir, fn)
			if err != nil {
				t.Fatalf("compiler build failed\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}
			cRes := compRunner.runCompiledExe(workDir, exePath)
			iRes := interpRunner.execCmd(workDir, interpRunner.bin, fn, "--virtual-clock")
			if err := checkRMWExpected("compiler", cRes, fn, p); err != nil {
				t.Fatalf("compiler vs expected\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}
			if err := checkRMWExpected("interp", iRes, fn, p); err != nil {
				t.Fatalf("interp vs expected\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}
			if err := compareRandomRuns(cRes, iRes, map[string]string{fn: p.src}, fn); err != nil {
				t.Fatalf("compiler vs interp\nreproduce: %s\n%v", repro, err)
			}

			if cfg.sanitize == sanitizeNone && rmwSanitizeIndex(idx) {
				for _, sr := range []struct {
					name   string
					runner testRunner
				}{
					{"ubsan", ubsanRunner},
					{"asan", asanRunner},
				} {
					sDir := t.TempDir()
					writeCLIFile(t, filepath.Join(sDir, fn), p.src)
					sExe, err := sr.runner.buildCompiledExe(sDir, fn)
					if err != nil {
						t.Fatalf("%s build failed\nreproduce: %s\n%v\nprogram:\n%s", sr.name, repro, err, p.src)
					}
					sRes := sr.runner.runCompiledExe(sDir, sExe)
					if err := checkRMWExpected("compiler/"+sr.name, sRes, fn, p); err != nil {
						t.Fatalf("%s vs expected\nreproduce: %s\n%v\nprogram:\n%s", sr.name, repro, err, p.src)
					}
					if sRes.stdout != cRes.stdout || sRes.stderr != cRes.stderr {
						t.Fatalf("%s vs compiler mismatch (14.11)\nreproduce: %s\ncompiler stderr: %q\n%s stderr: %q",
							sr.name, repro, cRes.stderr, sr.name, sRes.stderr)
					}
				}
			}
		})
	}
}
