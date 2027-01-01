package tests

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/interp"
)

// Random program generator for section 34 (attempts), compared between the
// compiler and the interpreter via TestRandomDifferential.

type attCovKind int

const (
	attCovDirectCall attCovKind = iota
	attCovNestedDepth2
	attCovNestedDepth3
	attCovRetI64
	attCovRetOption
	attCovRetResult
	attCovRetResultHandle
	attCovRetStop
	attCovRetVoid
	attCovRetResultStop
	attCovVoidKeep
	attCovVoidKeepNested
	attCovVoidStop
	attCovTryStmt
	attCovDropTry
	attCovPropKeep
	attCovPropStop
	attCovPropTryStop
	attCovPropDropStop
	attCovPropDirect
	attCovMutValue
	attCovMutSlice
	attCovMutSOA
	attCovMutColumn
	attCovMutList
	attCovMutMap
	attCovMutHandleMap
	attCovMutPool
	attCovMutWorldSaves
	attCovMutArena
	attCovNoMut
	attCovNoMutVoidKeep
	attCovNoMutVoidStop
	attCovNoMutValKeep
	attCovNoMutValStop
	attCovKeptHandle
	attCovRoomExact
	attCovRoomExactZero
	attCovRoomShortCaught
	attCovRoomShortUncaught
	attCovCount
)

var attCovNames = [attCovCount]string{
	attCovDirectCall:        "direct_call",
	attCovNestedDepth2:      "nested_depth2",
	attCovNestedDepth3:      "nested_depth3",
	attCovRetI64:            "ret_i64",
	attCovRetOption:         "ret_Option",
	attCovRetResult:         "ret_Result",
	attCovRetResultHandle:   "ret_Result_Handle",
	attCovRetStop:           "ret_Stop",
	attCovRetVoid:           "ret_void",
	attCovRetResultStop:     "ret_Result_Stop",
	attCovVoidKeep:          "void_keep",
	attCovVoidKeepNested:    "void_keep_nested",
	attCovVoidStop:          "void_stop",
	attCovTryStmt:           "attempt_try_stmt",
	attCovDropTry:           "drop_attempt_try",
	attCovPropKeep:          "prop_keep",
	attCovPropStop:          "prop_stop",
	attCovPropTryStop:       "prop_try_stop",
	attCovPropDropStop:      "prop_drop_stop",
	attCovPropDirect:        "prop_direct",
	attCovMutValue:          "mut_value",
	attCovMutSlice:          "mut_slice",
	attCovMutSOA:            "mut_soa",
	attCovMutColumn:         "mut_column",
	attCovMutList:           "mut_list",
	attCovMutMap:            "mut_map",
	attCovMutHandleMap:      "mut_handle_map",
	attCovMutPool:           "mut_pool",
	attCovMutWorldSaves:     "mut_world_saves",
	attCovMutArena:          "mut_arena",
	attCovNoMut:             "no_mut",
	attCovNoMutVoidKeep:     "no_mut_void_keep",
	attCovNoMutVoidStop:     "no_mut_void_stop",
	attCovNoMutValKeep:      "no_mut_val_keep",
	attCovNoMutValStop:      "no_mut_val_stop",
	attCovKeptHandle:        "kept_handle",
	attCovRoomExact:         "room_exact",
	attCovRoomExactZero:     "room_exact_zero",
	attCovRoomShortCaught:   "room_short_caught",
	attCovRoomShortUncaught: "room_short_uncaught",
}

type attProfile int

const (
	attProfFull attProfile = iota
	attProfCols
	attProfColl
	attProfPoolSaves
	attProfPoolOnly
	attProfNoMut
)

type attRetKind int

const (
	attRetI64 attRetKind = iota
	attRetOption
	attRetResult
	attRetResultHandle
	attRetStop
	attRetVoid
	attRetResultStop
)

const (
	attCallMatch = iota
	attCallTryStmt
	attCallDropTry
)

type attRoomMode int

const (
	attRoomSpare attRoomMode = iota
	attRoomExact
	attRoomExactPadded
	attRoomShort
	attRoomShortPadded
)

// Exact room sizes per rule 34.3 for the fixed capacities used in generated
// attempt programs:
//   - val: i64 -> 8
//   - sl: []i64 (len 3) -> 24
//   - pts: soa []Pt (len 3; Pt{x: i64, y: u8}) -> round8(3*8 + 3*1) = 32
//   - col_x: []i64 (len 3) -> 24; col_y: []u8 (len 3) -> round8(3) = 8
//   - xs: List[i64] (cap 4) -> 24 + 4*8 = 56
//   - mp: Map[i64, i64] (cap 4, b=8) -> 40 + 32 + 32 + 32 = 136
//     Map[Handle[i64], i64] (cap 4, b=8) -> 40 + 32 + 48 + 32 = 152
//   - p: Pool[i64] (cap 3) -> 40 + round8(3*12) + 3*8 = 104
//   - w: World{a: Pool[i64](3), b: Pool[i64](3), tick: i64} -> 88 + 40 + 24 + 40 + 24 = 216
//   - sv: Saves[World] (2 places) -> 32 + 2*216 = 464
//   - scratch: Arena -> 8
func attProfileRoom(prof attProfile, handleMap bool) int {
	mpRoom := 136
	if handleMap {
		mpRoom = 152
	}
	switch prof {
	case attProfFull:
		return 8 + 24 + 32 + 56 + mpRoom + 104 + 216 + 464 // 1040 or 1056
	case attProfCols:
		return 8 + 24 + 8 // 40
	case attProfColl:
		return 8 + 24 + 56 + mpRoom // 224 or 240
	case attProfPoolSaves:
		return 216 + 464 + 8 // 688
	case attProfPoolOnly:
		return 104 + 8 // 112
	case attProfNoMut:
		return 0
	default:
		panic(fmt.Sprintf("unexpected attProfile %d", prof))
	}
}

func attProfileParams(prof attProfile, handleMap bool) string {
	mpType := "Map[i64, i64]"
	if handleMap {
		mpType = "Map[Handle[i64], i64]"
	}
	switch prof {
	case attProfFull:
		return fmt.Sprintf("val: mut i64, sl: mut []i64, pts: mut soa []Pt, xs: mut List[i64], mp: mut %s, p: mut Pool[i64], w: mut World, sv: mut Saves[World], bp: ref [4]Option[Handle[i64]], ba: ref [4]Option[Handle[i64]], bb: ref [4]Option[Handle[i64]]", mpType)
	case attProfCols:
		return "val: mut i64, col_x: mut []i64, col_y: mut []u8"
	case attProfColl:
		if handleMap {
			return "val: mut i64, sl: mut []i64, xs: mut List[i64], mp: mut Map[Handle[i64], i64], bp: ref [4]Option[Handle[i64]]"
		}
		return "val: mut i64, sl: mut []i64, xs: mut List[i64], mp: mut Map[i64, i64]"
	case attProfPoolSaves:
		return "w: mut World, sv: mut Saves[World], scratch: mut Arena, ba: ref [4]Option[Handle[i64]], bb: ref [4]Option[Handle[i64]]"
	case attProfPoolOnly:
		return "p: mut Pool[i64], val: mut i64, bp: ref [4]Option[Handle[i64]]"
	case attProfNoMut:
		return "n: i64"
	default:
		panic(fmt.Sprintf("unexpected attProfile %d", prof))
	}
}

func attCallArgs(caller, callee attProfile, scratchName string, handleMap bool) string {
	switch callee {
	case attProfFull:
		if caller != attProfFull {
			panic("only full caller can pass full args")
		}
		return "mut val, mut sl, mut pts, mut xs, mut mp, mut p, mut w, mut sv, bp, ba, bb"
	case attProfCols:
		if caller == attProfCols {
			return "mut val, mut col_x, mut col_y"
		}
		return "mut val, mut pts.x, mut pts.y"
	case attProfColl:
		if handleMap {
			return "mut val, mut sl, mut xs, mut mp, bp"
		}
		return "mut val, mut sl, mut xs, mut mp"
	case attProfPoolSaves:
		return fmt.Sprintf("mut w, mut sv, mut %s, ba, bb", scratchName)
	case attProfPoolOnly:
		return "mut p, mut val, bp"
	case attProfNoMut:
		return "7"
	default:
		panic(fmt.Sprintf("unexpected attProfile %d", callee))
	}
}

func attRetType(rk attRetKind) string {
	switch rk {
	case attRetI64:
		return "i64"
	case attRetOption:
		return "Option[i64]"
	case attRetResult:
		return "Result[i64, i64]"
	case attRetResultHandle:
		return "Result[i64, Option[Handle[i64]]]"
	case attRetStop:
		return "Stop"
	case attRetVoid:
		return ""
	case attRetResultStop:
		return "Result[Stop]"
	default:
		panic(fmt.Sprintf("unexpected attRetKind %d", rk))
	}
}

type attFn struct {
	name      string
	prof      attProfile
	ret       attRetKind
	depth     int
	discard   bool // return None / Err when possible
	stopKind  int  // 0 = none, 1..10 = stop code
	stopPos   int  // step index at which to inject stop
	children  []attCall
	bodySteps []attStep
}

type attCall struct {
	fn       *attFn
	byAtt    bool
	tryKind  int
	roomMode attRoomMode
	id       int
	bankSlot int // for retResultHandle in main
}

type attStep struct {
	kind    int
	idx     int
	delta   int64
	key     int64
	val     int64
	callIdx int // index into children if kind == stepCall
}

const (
	attStepVal = iota
	attStepSlice
	attStepSOA
	attStepCols
	attStepList
	attStepMap
	attStepPool
	attStepWorld
	attStepSave
	attStepRestore
	attStepScratch
	attStepNoMut
	attStepCall
)

type attGen struct {
	r         *splitMix64
	handleMap bool
	fnID      int
	arID      int
	cov       [attCovCount]int
	funcs     []*attFn
}

func (g *attGen) recordProfile(prof attProfile) {
	switch prof {
	case attProfFull:
		g.cov[attCovMutValue]++
		g.cov[attCovMutSlice]++
		g.cov[attCovMutSOA]++
		g.cov[attCovMutList]++
		if g.handleMap {
			g.cov[attCovMutHandleMap]++
		} else {
			g.cov[attCovMutMap]++
		}
		g.cov[attCovMutPool]++
		g.cov[attCovMutWorldSaves]++
	case attProfCols:
		g.cov[attCovMutValue]++
		g.cov[attCovMutColumn]++
	case attProfColl:
		g.cov[attCovMutValue]++
		g.cov[attCovMutSlice]++
		g.cov[attCovMutList]++
		if g.handleMap {
			g.cov[attCovMutHandleMap]++
		} else {
			g.cov[attCovMutMap]++
		}
	case attProfPoolSaves:
		g.cov[attCovMutWorldSaves]++
		g.cov[attCovMutArena]++
	case attProfPoolOnly:
		g.cov[attCovMutPool]++
		g.cov[attCovMutValue]++
	case attProfNoMut:
		g.cov[attCovNoMut]++
	}
}

func (g *attGen) recordRet(rk attRetKind) {
	switch rk {
	case attRetI64:
		g.cov[attCovRetI64]++
	case attRetOption:
		g.cov[attCovRetOption]++
	case attRetResult:
		g.cov[attCovRetResult]++
	case attRetResultHandle:
		g.cov[attCovRetResultHandle]++
	case attRetStop:
		g.cov[attCovRetStop]++
	case attRetVoid:
		g.cov[attCovRetVoid]++
	case attRetResultStop:
		g.cov[attCovRetResultStop]++
	}
}

func (g *attGen) pickChildProfile(parent attProfile) attProfile {
	switch parent {
	case attProfFull:
		return attProfile(g.r.intn(5))
	case attProfCols:
		return attProfCols
	case attProfColl:
		return attProfColl
	case attProfPoolSaves:
		return attProfPoolSaves
	case attProfPoolOnly:
		return attProfPoolOnly
	case attProfNoMut:
		return attProfNoMut
	default:
		panic(fmt.Sprintf("unexpected attProfile %d", parent))
	}
}

func (g *attGen) pickRetKind(prof attProfile) attRetKind {
	hasPool := prof == attProfFull || prof == attProfPoolSaves || prof == attProfPoolOnly
	if hasPool {
		choices := []attRetKind{attRetI64, attRetOption, attRetResult, attRetResultHandle, attRetStop, attRetVoid}
		return choices[g.r.intn(len(choices))]
	}
	choices := []attRetKind{attRetI64, attRetOption, attRetResult, attRetStop, attRetVoid}
	return choices[g.r.intn(len(choices))]
}

func (g *attGen) pickStopKind(prof attProfile) int {
	// Available stop kinds for this profile:
	// 1=R0101, 2=R0102, 3=R0201, 4=R0301, 5=R0502, 6=R0503, 7=R0504, 8=R0506, 9=R0508, 10=R0509
	opts := []int{1, 2, 4, 5, 6}
	switch prof {
	case attProfFull:
		opts = append(opts, 3, 7, 8, 9, 10)
	case attProfCols:
		opts = append(opts, 3)
	case attProfColl:
		opts = append(opts, 3, 7, 9)
	case attProfPoolSaves:
		opts = append(opts, 8, 10)
	case attProfPoolOnly:
		opts = append(opts, 8)
	}
	return opts[g.r.intn(len(opts))]
}

func (g *attGen) buildFn(prof attProfile, depth int, forceRet *attRetKind, forceDiscard *bool, forceStop int) *attFn {
	g.fnID++
	rk := g.pickRetKind(prof)
	if forceRet != nil {
		rk = *forceRet
	}
	discard := g.r.chance(1, 2)
	if forceDiscard != nil {
		discard = *forceDiscard
	}
	stopKind := forceStop
	if stopKind == 0 && g.r.chance(2, 7) {
		stopKind = g.pickStopKind(prof)
	}
	fn := &attFn{
		name:     fmt.Sprintf("fn_%d", g.fnID),
		prof:     prof,
		ret:      rk,
		depth:    depth,
		discard:  discard,
		stopKind: stopKind,
	}
	g.recordProfile(prof)
	g.recordRet(rk)

	nSteps := 2 + g.r.intn(3)
	if depth < 3 {
		nCalls := 1 + g.r.intn(2)
		if depth == 2 {
			nCalls = 1
		}
		for c := 0; c < nCalls; c++ {
			cProf := g.pickChildProfile(prof)
			byAtt := g.r.chance(2, 3)
			child := g.buildFn(cProf, depth+1, nil, nil, 0)
			if !byAtt {
				g.cov[attCovDirectCall]++
			} else {
				if depth == 1 {
					g.cov[attCovNestedDepth2]++
				} else if depth == 2 {
					g.cov[attCovNestedDepth3]++
				}
			}
			rm := attRoomSpare
			if byAtt {
				roll := g.r.intn(10)
				switch {
				case roll < 3:
					rm = attRoomExact
					g.cov[attCovRoomExact]++
				case roll < 5:
					rm = attRoomExactPadded
					g.cov[attCovRoomExact]++
				case roll < 6:
					rm = attRoomShort
					g.cov[attCovRoomShortCaught]++
				case roll < 7:
					rm = attRoomShortPadded
					g.cov[attCovRoomShortCaught]++
				default:
					rm = attRoomSpare
				}
			}
			g.arID++
			fn.children = append(fn.children, attCall{
				fn:       child,
				byAtt:    byAtt,
				roomMode: rm,
				id:       g.arID,
				bankSlot: 1 + g.r.intn(3),
			})
		}
	}

	// Build mutation steps for this profile.
	for i := 0; i < nSteps; i++ {
		fn.bodySteps = append(fn.bodySteps, g.genMutStep(prof))
	}
	// Interleave child calls into bodySteps.
	for ci := range fn.children {
		pos := g.r.intn(len(fn.bodySteps) + 1)
		step := attStep{kind: attStepCall, callIdx: ci}
		fn.bodySteps = append(fn.bodySteps, attStep{})
		copy(fn.bodySteps[pos+1:], fn.bodySteps[pos:])
		fn.bodySteps[pos] = step
	}
	if fn.stopKind > 0 {
		fn.stopPos = g.r.intn(len(fn.bodySteps) + 1)
	} else {
		fn.stopPos = -1
	}

	g.funcs = append(g.funcs, fn)
	return fn
}

// buildKeptVoidWithNested builds a void function with no direct stop that
// contains a nested attempt with spare room, so the outer void attempt is
// always kept even if the inner attempt catches a stop.
func (g *attGen) buildKeptVoidWithNested(prof attProfile) *attFn {
	g.fnID++
	fn := &attFn{
		name:     fmt.Sprintf("fn_%d", g.fnID),
		prof:     prof,
		ret:      attRetVoid,
		depth:    1,
		stopKind: 0,
		stopPos:  -1,
	}
	g.recordProfile(prof)
	g.recordRet(attRetVoid)
	g.cov[attCovVoidKeepNested]++

	cProf := g.pickChildProfile(prof)
	child := g.buildFn(cProf, 3, nil, nil, 0)
	g.cov[attCovNestedDepth2]++
	g.arID++
	fn.children = append(fn.children, attCall{
		fn:       child,
		byAtt:    true,
		roomMode: attRoomSpare,
		id:       g.arID,
		bankSlot: 1,
	})
	fn.bodySteps = []attStep{
		g.genMutStep(prof),
		{kind: attStepCall, callIdx: 0},
		g.genMutStep(prof),
	}
	g.funcs = append(g.funcs, fn)
	return fn
}

// buildPropFn builds a Result[Stop] function that passes errors on via both
// `attempt(...)?` as a statement (void callee) and `drop attempt(...)?` (value
// callee). stopWhich: 0 = neither stops, 1 = try-stmt child stops, 2 = drop-try
// child stops.
func (g *attGen) buildPropFn(prof attProfile, stopWhich int) *attFn {
	g.fnID++
	fn := &attFn{
		name:     fmt.Sprintf("fn_%d", g.fnID),
		prof:     prof,
		ret:      attRetResultStop,
		depth:    1,
		stopKind: 0,
		stopPos:  -1,
	}
	g.recordProfile(prof)
	g.recordRet(attRetResultStop)

	cProf1 := g.pickChildProfile(prof)
	rkVoid := attRetVoid
	stop1 := 0
	if stopWhich == 1 {
		stop1 = g.pickStopKind(cProf1)
	}
	child1 := g.buildFn(cProf1, 3, &rkVoid, nil, stop1)
	if stopWhich != 1 {
		child1.stopKind = 0
		child1.stopPos = -1
	}
	g.cov[attCovNestedDepth2]++
	g.cov[attCovTryStmt]++
	g.arID++
	rm1 := attRoomSpare
	if g.r.chance(1, 2) {
		rm1 = attRoomExact
		g.cov[attCovRoomExact]++
	}
	fn.children = append(fn.children, attCall{
		fn:       child1,
		byAtt:    true,
		tryKind:  attCallTryStmt,
		roomMode: rm1,
		id:       g.arID,
		bankSlot: 1,
	})

	cProf2 := g.pickChildProfile(prof)
	nonKept := []attRetKind{attRetI64, attRetOption, attRetStop}
	rkVal := nonKept[g.r.intn(len(nonKept))]
	stop2 := 0
	if stopWhich == 2 {
		stop2 = g.pickStopKind(cProf2)
	}
	child2 := g.buildFn(cProf2, 3, &rkVal, nil, stop2)
	if stopWhich != 2 {
		child2.stopKind = 0
		child2.stopPos = -1
	}
	g.cov[attCovNestedDepth2]++
	g.cov[attCovDropTry]++
	g.arID++
	rm2 := attRoomSpare
	if g.r.chance(1, 2) {
		rm2 = attRoomExact
		g.cov[attCovRoomExact]++
	}
	fn.children = append(fn.children, attCall{
		fn:       child2,
		byAtt:    true,
		tryKind:  attCallDropTry,
		roomMode: rm2,
		id:       g.arID,
		bankSlot: 2,
	})

	fn.bodySteps = []attStep{
		g.genMutStep(prof),
		{kind: attStepCall, callIdx: 0},
		g.genMutStep(prof),
		{kind: attStepCall, callIdx: 1},
		g.genMutStep(prof),
	}
	g.funcs = append(g.funcs, fn)
	return fn
}

func (g *attGen) genMutStep(prof attProfile) attStep {
	var kinds []int
	switch prof {
	case attProfFull:
		kinds = []int{attStepVal, attStepSlice, attStepSOA, attStepList, attStepMap, attStepPool, attStepWorld, attStepSave, attStepRestore}
	case attProfCols:
		kinds = []int{attStepVal, attStepCols}
	case attProfColl:
		kinds = []int{attStepVal, attStepSlice, attStepList, attStepMap}
	case attProfPoolSaves:
		kinds = []int{attStepWorld, attStepSave, attStepRestore, attStepScratch}
	case attProfPoolOnly:
		kinds = []int{attStepPool, attStepVal}
	case attProfNoMut:
		kinds = []int{attStepNoMut}
	}
	k := kinds[g.r.intn(len(kinds))]
	return attStep{
		kind:  k,
		idx:   g.r.intn(4),
		delta: int64(1 + g.r.intn(9)),
		key:   int64(1 + g.r.intn(4)),
		val:   int64(10 + g.r.intn(80)),
	}
}

func emitStopSnippet(b *strings.Builder, ind string, stopKind int, prof attProfile, handleMap bool, uid int) {
	switch stopKind {
	case 1: // R0101
		fmt.Fprintf(b, "%svar ov_%d: i64 = 9223372036854775807\n", ind, uid)
		fmt.Fprintf(b, "%sov_%d += 1\n", ind, uid)
	case 2: // R0102
		fmt.Fprintf(b, "%svar z_%d: i64 = 0\n", ind, uid)
		fmt.Fprintf(b, "%slet q_%d = 10 / z_%d\n", ind, uid, uid)
	case 3: // R0201
		fmt.Fprintf(b, "%svar oob_%d: i64 = 5\n", ind, uid)
		if prof == attProfCols {
			fmt.Fprintf(b, "%scol_x[oob_%d] = 1\n", ind, uid)
		} else {
			fmt.Fprintf(b, "%ssl[oob_%d] = 1\n", ind, uid)
		}
	case 4: // R0301
		fmt.Fprintf(b, "%sassert(false)\n", ind)
	case 5: // R0502
		fmt.Fprintf(b, "%sarena big_%d(1073741824) {}\n", ind, uid)
	case 6: // R0503
		fmt.Fprintf(b, "%sarena tiny_%d(4) {\n", ind, uid)
		fmt.Fprintf(b, "%s    let bad_%d: []i64 = alloc_zeroed(mut tiny_%d, 2)\n", ind, uid, uid)
		fmt.Fprintf(b, "%s}\n", ind)
	case 7: // R0504
		fmt.Fprintf(b, "%sfor fi_%d in 0..5 {\n", ind, uid)
		fmt.Fprintf(b, "%s    append(mut xs, fi_%d)\n", ind, uid)
		fmt.Fprintf(b, "%s}\n", ind)
	case 8: // R0506
		target := "p"
		if prof == attProfPoolSaves {
			target = "w.a"
		}
		fmt.Fprintf(b, "%sfor fi_%d in 0..4 {\n", ind, uid)
		fmt.Fprintf(b, "%s    let fh_%d = insert(mut %s, fi_%d)\n", ind, uid, target, uid)
		fmt.Fprintf(b, "%s}\n", ind)
	case 9: // R0508
		if handleMap {
			fmt.Fprintf(b, "%sarena mfull_%d(256) {\n", ind, uid)
			fmt.Fprintf(b, "%s    var fp_%d: Pool[i64] = alloc_pool(mut mfull_%d, 5)\n", ind, uid, uid)
			fmt.Fprintf(b, "%s    for fi_%d in 0..5 {\n", ind, uid)
			fmt.Fprintf(b, "%s        let fh_%d = insert(mut fp_%d, fi_%d)\n", ind, uid, uid, uid)
			fmt.Fprintf(b, "%s        let fm_%d = put(mut mp, fh_%d, fi_%d)\n", ind, uid, uid, uid)
			fmt.Fprintf(b, "%s    }\n", ind)
			fmt.Fprintf(b, "%s}\n", ind)
		} else {
			fmt.Fprintf(b, "%sfor fi_%d in 0..5 {\n", ind, uid)
			fmt.Fprintf(b, "%s    let fm_%d = put(mut mp, 100 + fi_%d, fi_%d)\n", ind, uid, uid, uid)
			fmt.Fprintf(b, "%s}\n", ind)
		}
	case 10: // R0509
		fmt.Fprintf(b, "%sarena esv_%d(512) {\n", ind, uid)
		fmt.Fprintf(b, "%s    var es_%d: Saves[World] = alloc_saves(mut esv_%d, w, 1)\n", ind, uid, uid)
		fmt.Fprintf(b, "%s    restore(mut w, es_%d, 0)\n", ind, uid)
		fmt.Fprintf(b, "%s}\n", ind)
	}
}

func emitProfileDump(b *strings.Builder, ind string, caller, prof attProfile, handleMap bool) {
	switch prof {
	case attProfFull:
		fmt.Fprintf(b, "%sdump_state(val, sl, pts, xs, mp, p, w, bp, ba, bb)\n", ind)
		fmt.Fprintf(b, "%sdump_saves(mut w, sv, ba, bb)\n", ind)
	case attProfCols:
		if caller == attProfCols {
			fmt.Fprintf(b, "%sdump_cols(val, col_x, col_y)\n", ind)
		} else {
			fmt.Fprintf(b, "%sdump_cols(val, pts.x, pts.y)\n", ind)
		}
	case attProfColl:
		if handleMap {
			fmt.Fprintf(b, "%sdump_coll(val, sl, xs, mp, bp)\n", ind)
		} else {
			fmt.Fprintf(b, "%sdump_coll(val, sl, xs, mp)\n", ind)
		}
	case attProfPoolSaves:
		fmt.Fprintf(b, "%sdump_world(w, ba, bb)\n", ind)
		fmt.Fprintf(b, "%sdump_saves(mut w, sv, ba, bb)\n", ind)
	case attProfPoolOnly:
		fmt.Fprintf(b, "%sprint(val)\n", ind)
		fmt.Fprintf(b, "%sdump_pool(p, bp, 100)\n", ind)
	}
}

func emitScratchFill(b *strings.Builder, ind, scratchName string, tag string) {
	fmt.Fprintf(b, "%slet fill_%s: []i64 = alloc_zeroed(mut %s, 64)\n", ind, tag, scratchName)
	fmt.Fprintf(b, "%sprint(fill_%s.len)\n", ind, tag)
}

func emitAttemptOnce(b *strings.Builder, ind, arName string, caller attProfile, c attCall, inMain, handleMap bool, suffix string) {
	scratchName := "scratch"
	openScratch := c.fn.prof == attProfPoolSaves && caller != attProfPoolSaves
	if openScratch {
		scratchName = fmt.Sprintf("sc_%d%s", c.id, suffix)
		fmt.Fprintf(b, "%sarena %s(512) {\n", ind, scratchName)
		ind += "    "
	}
	args := attCallArgs(caller, c.fn.prof, scratchName, handleMap)
	tag := fmt.Sprintf("%d%s", c.id, suffix)
	if c.tryKind == attCallTryStmt {
		fmt.Fprintf(b, "%sattempt(mut %s, %s(%s))?\n", ind, arName, c.fn.name, args)
		fmt.Fprintf(b, "%sprint(\"PROP_TRY_OK\")\n", ind)
		if openScratch {
			ind = ind[:len(ind)-4]
			fmt.Fprintf(b, "%s}\n", ind)
		}
		return
	}
	if c.tryKind == attCallDropTry {
		fmt.Fprintf(b, "%sdrop attempt(mut %s, %s(%s))?\n", ind, arName, c.fn.name, args)
		fmt.Fprintf(b, "%sprint(\"PROP_DROP_OK\")\n", ind)
		if openScratch {
			ind = ind[:len(ind)-4]
			fmt.Fprintf(b, "%s}\n", ind)
		}
		return
	}
	fmt.Fprintf(b, "%smatch attempt(mut %s, %s(%s)) {\n", ind, arName, c.fn.name, args)
	switch c.fn.ret {
	case attRetI64:
		fmt.Fprintf(b, "%s    Ok(v) {\n", ind)
		if c.fn.prof == attProfNoMut {
			fmt.Fprintf(b, "%s        print(\"NOMUT_VAL_KEEP\")\n", ind)
		} else {
			fmt.Fprintf(b, "%s        print(\"KEEP\")\n", ind)
		}
		fmt.Fprintf(b, "%s        print(v)\n", ind)
		fmt.Fprintf(b, "%s    }\n", ind)
	case attRetOption:
		fmt.Fprintf(b, "%s    Ok(ov) {\n", ind)
		fmt.Fprintf(b, "%s        match ov {\n", ind)
		fmt.Fprintf(b, "%s            Some(v) {\n", ind)
		fmt.Fprintf(b, "%s                print(\"KEEP\")\n", ind)
		fmt.Fprintf(b, "%s                print(v)\n", ind)
		fmt.Fprintf(b, "%s            }\n", ind)
		fmt.Fprintf(b, "%s            None {\n", ind)
		fmt.Fprintf(b, "%s                print(\"DISC_NONE\")\n", ind)
		if openScratch {
			emitScratchFill(b, ind+"                ", scratchName, tag+"n")
		}
		fmt.Fprintf(b, "%s            }\n", ind)
		fmt.Fprintf(b, "%s        }\n", ind)
		fmt.Fprintf(b, "%s    }\n", ind)
	case attRetResult:
		fmt.Fprintf(b, "%s    Ok(rv) {\n", ind)
		fmt.Fprintf(b, "%s        match rv {\n", ind)
		fmt.Fprintf(b, "%s            Ok(v) {\n", ind)
		fmt.Fprintf(b, "%s                print(\"KEEP\")\n", ind)
		fmt.Fprintf(b, "%s                print(v)\n", ind)
		fmt.Fprintf(b, "%s            }\n", ind)
		fmt.Fprintf(b, "%s            Err(e) {\n", ind)
		fmt.Fprintf(b, "%s                print(\"DISC_ERR\")\n", ind)
		fmt.Fprintf(b, "%s                print(e)\n", ind)
		if openScratch {
			emitScratchFill(b, ind+"                ", scratchName, tag+"e")
		}
		fmt.Fprintf(b, "%s            }\n", ind)
		fmt.Fprintf(b, "%s        }\n", ind)
		fmt.Fprintf(b, "%s    }\n", ind)
	case attRetResultHandle:
		fmt.Fprintf(b, "%s    Ok(rv) {\n", ind)
		fmt.Fprintf(b, "%s        match rv {\n", ind)
		fmt.Fprintf(b, "%s            Ok(v) {\n", ind)
		fmt.Fprintf(b, "%s                print(\"KEEP\")\n", ind)
		fmt.Fprintf(b, "%s                print(v)\n", ind)
		fmt.Fprintf(b, "%s            }\n", ind)
		fmt.Fprintf(b, "%s            Err(oh) {\n", ind)
		fmt.Fprintf(b, "%s                print(\"DISC_ERR\")\n", ind)
		if openScratch {
			emitScratchFill(b, ind+"                ", scratchName, tag+"h")
		}
		bankName := "bp"
		poolName := "p"
		if c.fn.prof == attProfPoolSaves {
			bankName = "ba"
			poolName = "w.a"
		}
		fmt.Fprintf(b, "%s                match oh {\n", ind)
		fmt.Fprintf(b, "%s                    Some(h) {\n", ind)
		fmt.Fprintf(b, "%s                        match get(%s, h) {\n", ind, poolName)
		fmt.Fprintf(b, "%s                            Some(v) {\n", ind)
		fmt.Fprintf(b, "%s                                print(v)\n", ind)
		fmt.Fprintf(b, "%s                            }\n", ind)
		fmt.Fprintf(b, "%s                            None {\n", ind)
		fmt.Fprintf(b, "%s                                print(-2)\n", ind)
		fmt.Fprintf(b, "%s                            }\n", ind)
		fmt.Fprintf(b, "%s                        }\n", ind)
		fmt.Fprintf(b, "%s                        print(\"KEPT_HANDLE\")\n", ind)
		if inMain {
			fmt.Fprintf(b, "%s                        %s[%d] = Some(h)\n", ind, bankName, c.bankSlot)
			fmt.Fprintf(b, "%s                        if %s.rows.len < 3 {\n", ind, poolName)
			fmt.Fprintf(b, "%s                            let nh = insert(mut %s, 77)\n", ind, poolName)
			fmt.Fprintf(b, "%s                            %s[%d] = Some(nh)\n", ind, bankName, (c.bankSlot+1)%4)
			fmt.Fprintf(b, "%s                        }\n", ind)
		} else {
			fmt.Fprintf(b, "%s                        if %s.rows.len < 3 {\n", ind, poolName)
			fmt.Fprintf(b, "%s                            let nh = insert(mut %s, 77)\n", ind, poolName)
			fmt.Fprintf(b, "%s                            print(select(nh == h, 1, 0))\n", ind)
			fmt.Fprintf(b, "%s                            match get(%s, h) {\n", ind, poolName)
			fmt.Fprintf(b, "%s                                Some(v) {\n", ind)
			fmt.Fprintf(b, "%s                                    print(v)\n", ind)
			fmt.Fprintf(b, "%s                                }\n", ind)
			fmt.Fprintf(b, "%s                                None {\n", ind)
			fmt.Fprintf(b, "%s                                    print(-2)\n", ind)
			fmt.Fprintf(b, "%s                                }\n", ind)
			fmt.Fprintf(b, "%s                            }\n", ind)
			fmt.Fprintf(b, "%s                        }\n", ind)
		}
		fmt.Fprintf(b, "%s                    }\n", ind)
		fmt.Fprintf(b, "%s                    None {}\n", ind)
		fmt.Fprintf(b, "%s                }\n", ind)
		fmt.Fprintf(b, "%s            }\n", ind)
		fmt.Fprintf(b, "%s        }\n", ind)
		fmt.Fprintf(b, "%s    }\n", ind)
	case attRetStop:
		fmt.Fprintf(b, "%s    Ok(sv_res) {\n", ind)
		fmt.Fprintf(b, "%s        print(\"KEEP\")\n", ind)
		fmt.Fprintf(b, "%s        print(sv_res.code)\n", ind)
		fmt.Fprintf(b, "%s    }\n", ind)
	case attRetVoid:
		fmt.Fprintf(b, "%s    Ok {\n", ind)
		if c.fn.prof == attProfNoMut {
			fmt.Fprintf(b, "%s        print(\"NOMUT_VOID_KEEP\")\n", ind)
		} else {
			fmt.Fprintf(b, "%s        print(\"KEEP\")\n", ind)
			fmt.Fprintf(b, "%s        print(\"VOID_KEEP\")\n", ind)
		}
		fmt.Fprintf(b, "%s    }\n", ind)
	case attRetResultStop:
		fmt.Fprintf(b, "%s    Ok(rv) {\n", ind)
		fmt.Fprintf(b, "%s        match rv {\n", ind)
		fmt.Fprintf(b, "%s            Ok {\n", ind)
		fmt.Fprintf(b, "%s                print(\"KEEP\")\n", ind)
		fmt.Fprintf(b, "%s                print(\"PROP_KEEP\")\n", ind)
		fmt.Fprintf(b, "%s            }\n", ind)
		fmt.Fprintf(b, "%s            Err(e) {\n", ind)
		fmt.Fprintf(b, "%s                print(\"DISC_ERR\")\n", ind)
		fmt.Fprintf(b, "%s                print(e.code)\n", ind)
		fmt.Fprintf(b, "%s                print(\"PROP_STOP\")\n", ind)
		if openScratch {
			emitScratchFill(b, ind+"                ", scratchName, tag+"p")
		}
		fmt.Fprintf(b, "%s            }\n", ind)
		fmt.Fprintf(b, "%s        }\n", ind)
		fmt.Fprintf(b, "%s    }\n", ind)
	}
	fmt.Fprintf(b, "%s    Err(stop) {\n", ind)
	if c.fn.prof == attProfNoMut {
		if c.fn.ret == attRetVoid {
			fmt.Fprintf(b, "%s        print(\"NOMUT_VOID_STOP\")\n", ind)
		} else {
			fmt.Fprintf(b, "%s        print(\"NOMUT_VAL_STOP\")\n", ind)
		}
		fmt.Fprintf(b, "%s        print(stop.code)\n", ind)
	} else {
		fmt.Fprintf(b, "%s        print(\"DISC_STOP\")\n", ind)
		fmt.Fprintf(b, "%s        print(stop.code)\n", ind)
		if c.fn.ret == attRetVoid {
			fmt.Fprintf(b, "%s        print(\"VOID_STOP\")\n", ind)
		}
	}
	if openScratch {
		emitScratchFill(b, ind+"        ", scratchName, tag+"s")
	}
	fmt.Fprintf(b, "%s    }\n", ind)
	fmt.Fprintf(b, "%s}\n", ind)
	if openScratch {
		ind = ind[:len(ind)-4]
		fmt.Fprintf(b, "%s}\n", ind)
	}
}

func emitCallSite(b *strings.Builder, ind string, caller attProfile, c attCall, inMain, handleMap bool) {
	if !c.byAtt {
		scratchName := "scratch"
		openScratch := c.fn.prof == attProfPoolSaves && caller != attProfPoolSaves
		if openScratch {
			scratchName = fmt.Sprintf("sc_%d", c.id)
			fmt.Fprintf(b, "%sarena %s(512) {\n", ind, scratchName)
			ind += "    "
		}
		args := attCallArgs(caller, c.fn.prof, scratchName, handleMap)
		if c.fn.ret == attRetVoid {
			fmt.Fprintf(b, "%s%s(%s)\n", ind, c.fn.name, args)
		} else {
			if c.fn.ret == attRetResultStop {
				fmt.Fprintf(b, "%sprint(\"PROP_DIRECT\")\n", ind)
			}
			resVar := fmt.Sprintf("dr_%d", c.id)
			fmt.Fprintf(b, "%slet %s = %s(%s)\n", ind, resVar, c.fn.name, args)
			switch c.fn.ret {
			case attRetI64:
				fmt.Fprintf(b, "%sprint(%s)\n", ind, resVar)
			case attRetOption:
				fmt.Fprintf(b, "%smatch %s {\n", ind, resVar)
				fmt.Fprintf(b, "%s    Some(v) {\n%s        print(v)\n%s    }\n", ind, ind, ind)
				fmt.Fprintf(b, "%s    None {\n%s        print(-2)\n%s    }\n", ind, ind, ind)
				fmt.Fprintf(b, "%s}\n", ind)
			case attRetResult:
				fmt.Fprintf(b, "%smatch %s {\n", ind, resVar)
				fmt.Fprintf(b, "%s    Ok(v) {\n%s        print(v)\n%s    }\n", ind, ind, ind)
				fmt.Fprintf(b, "%s    Err(e) {\n%s        print(-e)\n%s    }\n", ind, ind, ind)
				fmt.Fprintf(b, "%s}\n", ind)
			case attRetResultHandle:
				fmt.Fprintf(b, "%smatch %s {\n", ind, resVar)
				fmt.Fprintf(b, "%s    Ok(v) {\n%s        print(v)\n%s    }\n", ind, ind, ind)
				fmt.Fprintf(b, "%s    Err(oh) {\n%s        print(-3)\n%s    }\n", ind, ind, ind)
				fmt.Fprintf(b, "%s}\n", ind)
			case attRetStop:
				fmt.Fprintf(b, "%sprint(%s.code)\n", ind, resVar)
			case attRetResultStop:
				fmt.Fprintf(b, "%smatch %s {\n", ind, resVar)
				fmt.Fprintf(b, "%s    Ok {\n%s        print(\"PROP_KEEP\")\n%s    }\n", ind, ind, ind)
				fmt.Fprintf(b, "%s    Err(e) {\n%s        print(e.code)\n%s        print(\"PROP_STOP\")\n%s    }\n", ind, ind, ind, ind)
				fmt.Fprintf(b, "%s}\n", ind)
			}
		}
		if openScratch {
			ind = ind[:len(ind)-4]
			fmt.Fprintf(b, "%s}\n", ind)
		}
		return
	}
	room := attProfileRoom(c.fn.prof, handleMap)
	arCap := room + 32
	padded := false
	switch c.roomMode {
	case attRoomExact:
		arCap = room
	case attRoomExactPadded:
		arCap = room + 8
		padded = true
	case attRoomShort:
		arCap = room - 1
	case attRoomShortPadded:
		arCap = room + 7
		padded = true
	}
	arName := fmt.Sprintf("ar_%d", c.id)
	fmt.Fprintf(b, "%sarena %s(%d) {\n", ind, arName, arCap)
	if padded {
		fmt.Fprintf(b, "%s    let pad_%d: []u8 = alloc_zeroed(mut %s, 1)\n", ind, c.id, arName)
	}
	emitAttemptOnce(b, ind+"    ", arName, caller, c, inMain, handleMap, "")
	if inMain && (c.roomMode == attRoomExact || c.roomMode == attRoomExactPadded) {
		// The second attempt may write the same places for handles.
		emitProfileDump(b, ind+"    ", caller, attProfFull, handleMap)
		emitAttemptOnce(b, ind+"    ", arName, caller, c, inMain, handleMap, "_2")
	}
	fmt.Fprintf(b, "%s}\n", ind)
	if !inMain {
		emitProfileDump(b, ind, caller, c.fn.prof, handleMap)
	}
}

func emitAttFn(b *strings.Builder, fn *attFn, handleMap bool) {
	if fn.ret == attRetVoid {
		fmt.Fprintf(b, "fn %s(%s) {\n", fn.name, attProfileParams(fn.prof, handleMap))
	} else {
		fmt.Fprintf(b, "fn %s(%s) -> %s {\n", fn.name, attProfileParams(fn.prof, handleMap), attRetType(fn.ret))
	}
	if fn.prof == attProfPoolSaves {
		b.WriteString("    let sc_init: []i64 = alloc_zeroed(mut scratch, 2)\n")
	}
	if fn.ret == attRetResultHandle {
		b.WriteString("    var last_h: Option[Handle[i64]] = None\n")
	}
	uid := 0
	for si, st := range fn.bodySteps {
		if si == fn.stopPos {
			uid++
			emitStopSnippet(b, "    ", fn.stopKind, fn.prof, handleMap, uid)
		}
		uid++
		switch st.kind {
		case attStepVal:
			fmt.Fprintf(b, "    val += %d\n", st.delta)
		case attStepSlice:
			fmt.Fprintf(b, "    sl[%d] += %d\n", st.idx%3, st.delta)
		case attStepSOA:
			fmt.Fprintf(b, "    pts[%d].x += %d\n", st.idx%3, st.delta)
			fmt.Fprintf(b, "    pts[%d].y = u8((i64(pts[%d].y) + %d) %% 200)\n", st.idx%3, st.idx%3, st.delta)
		case attStepCols:
			fmt.Fprintf(b, "    col_x[%d] += %d\n", st.idx%3, st.delta)
			fmt.Fprintf(b, "    col_y[%d] = u8((i64(col_y[%d]) + %d) %% 200)\n", st.idx%3, st.idx%3, st.delta)
		case attStepList:
			switch st.idx % 3 {
			case 0:
				fmt.Fprintf(b, "    if xs.len < 4 {\n        append(mut xs, %d)\n    }\n", st.val)
			case 1:
				fmt.Fprintf(b, "    if xs.len > 0 {\n        xs[0] += %d\n    }\n", st.delta)
			case 2:
				b.WriteString("    clear(mut xs)\n")
			}
		case attStepMap:
			if handleMap {
				slot := int(st.key-1) % 4
				switch st.idx % 4 {
				case 0:
					fmt.Fprintf(b, "    match bp[%d] {\n", slot)
					fmt.Fprintf(b, "        Some(hk_%d) {\n", uid)
					fmt.Fprintf(b, "            if mp.keys.len < 4 {\n                let old_%d = put(mut mp, hk_%d, %d)\n            }\n", uid, uid, st.val)
					b.WriteString("        }\n        None {}\n    }\n")
				case 1:
					fmt.Fprintf(b, "    match bp[%d] {\n", slot)
					fmt.Fprintf(b, "        Some(hk_%d) {\n            let rem_%d = remove(mut mp, hk_%d)\n        }\n", uid, uid, uid)
					b.WriteString("        None {}\n    }\n")
				case 2:
					fmt.Fprintf(b, "    if mp.values.len > 0 {\n        mp.values[0] += %d\n    }\n", st.delta)
				case 3:
					b.WriteString("    clear(mut mp)\n")
				}
			} else {
				switch st.idx % 4 {
				case 0:
					fmt.Fprintf(b, "    if mp.keys.len < 4 {\n        let old_%d = put(mut mp, %d, %d)\n    }\n", uid, st.key, st.val)
				case 1:
					fmt.Fprintf(b, "    let rem_%d = remove(mut mp, %d)\n", uid, st.key)
				case 2:
					fmt.Fprintf(b, "    if mp.values.len > 0 {\n        mp.values[0] += %d\n    }\n", st.delta)
				case 3:
					b.WriteString("    clear(mut mp)\n")
				}
			}
		case attStepPool:
			switch st.idx % 3 {
			case 0:
				b.WriteString("    if p.rows.len < 3 {\n")
				fmt.Fprintf(b, "        let nh_%d = insert(mut p, %d)\n", uid, st.val)
				if fn.ret == attRetResultHandle {
					fmt.Fprintf(b, "        last_h = Some(nh_%d)\n", uid)
				}
				b.WriteString("    }\n")
			case 1:
				fmt.Fprintf(b, "    match bp[%d] {\n", st.idx%4)
				fmt.Fprintf(b, "        Some(h) {\n            let old_%d = set(mut p, h, %d)\n        }\n", uid, st.val)
				b.WriteString("        None {}\n    }\n")
			case 2:
				fmt.Fprintf(b, "    match bp[%d] {\n", st.idx%4)
				fmt.Fprintf(b, "        Some(h) {\n            let old_%d = remove(mut p, h)\n        }\n", uid)
				b.WriteString("        None {}\n    }\n")
			}
		case attStepWorld:
			fmt.Fprintf(b, "    w.tick += %d\n", st.delta)
			target := "w.a"
			bank := "ba"
			if st.idx%2 == 1 {
				target = "w.b"
				bank = "bb"
			}
			switch (st.idx / 2) % 2 {
			case 0:
				fmt.Fprintf(b, "    if %s.rows.len < 3 {\n", target)
				fmt.Fprintf(b, "        let wh_%d = insert(mut %s, %d)\n", uid, target, st.val)
				if fn.ret == attRetResultHandle && fn.prof == attProfPoolSaves && target == "w.a" {
					fmt.Fprintf(b, "        last_h = Some(wh_%d)\n", uid)
				}
				b.WriteString("    }\n")
			case 1:
				fmt.Fprintf(b, "    match %s[%d] {\n", bank, st.idx%4)
				fmt.Fprintf(b, "        Some(h) {\n            let old_%d = set(mut %s, h, %d)\n        }\n", uid, target, st.val)
				b.WriteString("        None {}\n    }\n")
			}
		case attStepSave:
			fmt.Fprintf(b, "    save(mut sv, %d, w)\n", st.idx%2)
		case attStepRestore:
			fmt.Fprintf(b, "    restore(mut w, sv, %d)\n", st.idx%2)
		case attStepScratch:
			fmt.Fprintf(b, "    let tmp_%d: []i64 = alloc_zeroed(mut scratch, 2)\n", uid)
		case attStepNoMut:
			fmt.Fprintf(b, "    print(n + %d)\n", st.delta)
		case attStepCall:
			emitCallSite(b, "    ", fn.prof, fn.children[st.callIdx], false, handleMap)
		}
	}
	if fn.stopPos == len(fn.bodySteps) {
		uid++
		emitStopSnippet(b, "    ", fn.stopKind, fn.prof, handleMap, uid)
	}
	retVal := "val"
	if fn.prof == attProfPoolSaves {
		retVal = "w.tick"
	} else if fn.prof == attProfNoMut {
		retVal = "n"
	}
	switch fn.ret {
	case attRetI64:
		fmt.Fprintf(b, "    return %s\n", retVal)
	case attRetOption:
		if fn.discard {
			b.WriteString("    return None\n")
		} else {
			fmt.Fprintf(b, "    return Some(%s)\n", retVal)
		}
	case attRetResult:
		if fn.discard {
			fmt.Fprintf(b, "    return Err(%d)\n", 10+fn.depth)
		} else {
			fmt.Fprintf(b, "    return Ok(%s)\n", retVal)
		}
	case attRetResultHandle:
		if fn.discard {
			// Ensure a fresh handle is created if none was yet so discarded
			// handle return is exercised whenever capacity allows.
			poolName := "p"
			if fn.prof == attProfPoolSaves {
				poolName = "w.a"
			}
			fmt.Fprintf(b, "    if %s.rows.len < 3 {\n", poolName)
			fmt.Fprintf(b, "        last_h = Some(insert(mut %s, 66))\n", poolName)
			b.WriteString("    }\n")
			b.WriteString("    return Err(last_h)\n")
		} else {
			fmt.Fprintf(b, "    return Ok(%s)\n", retVal)
		}
	case attRetStop:
		fmt.Fprintf(b, "    return Stop{code: %d}\n", 101+fn.depth)
	case attRetVoid:
	case attRetResultStop:
		b.WriteString("    return Ok\n")
	}
	b.WriteString("}\n\n")
}

// generateRandomAttemptProgramWithStats builds a deterministic Chidoli program
// exercising section 34 (attempts) and returns both source and coverage counts.
func generateRandomAttemptProgramWithStats(seed uint64, index int) (string, [attCovCount]int) {
	// Derive a distinct RNG stream from other generators for the same (seed, index).
	r := newRNG(seed^0x34a77e1b5f2c9d03, index)
	g := &attGen{r: r, handleMap: r.chance(1, 2)}

	// Build 5 top-level attempt calls covering all five profiles in a
	// seed-shuffled order so every program exercises all mut argument kinds.
	profs := []attProfile{attProfFull, attProfCols, attProfColl, attProfPoolSaves, attProfPoolOnly}
	for i := len(profs) - 1; i > 0; i-- {
		j := r.intn(i + 1)
		profs[i], profs[j] = profs[j], profs[i]
	}

	var topCalls []attCall
	forcedHandle := false
	for i, prof := range profs {
		var forceRet *attRetKind
		var forceDisc *bool
		if i == 0 {
			rk := attRetI64
			d := false
			forceRet, forceDisc = &rk, &d
		} else if !forcedHandle && (prof == attProfPoolOnly || prof == attProfFull || prof == attProfPoolSaves) {
			rk := attRetResultHandle
			d := true
			forceRet, forceDisc = &rk, &d
			forcedHandle = true
		}
		fn := g.buildFn(prof, 1, forceRet, forceDisc, 0)
		if i == 0 && fn.stopKind != 0 {
			// Keep the first top-level call free of a direct stop so at least
			// one attempt is likely kept unless an inner call stops.
			fn.stopKind = 0
			fn.stopPos = -1
		}
		rm := attRoomSpare
		switch r.intn(4) {
		case 0:
			rm = attRoomExact
			g.cov[attCovRoomExact]++
		case 1:
			rm = attRoomExactPadded
			g.cov[attCovRoomExact]++
		}
		g.arID++
		topCalls = append(topCalls, attCall{
			fn:       fn,
			byAtt:    true,
			roomMode: rm,
			id:       g.arID,
			bankSlot: 1 + (i % 2),
		})
	}

	// Extra top-level call 1: void attempt (37.6), rotating kept (with and
	// without a nested attempt) and stopping so no earlier profile slot is lost.
	ord := index / 4
	voidProf := profs[r.intn(len(profs))]
	var voidFn *attFn
	if ord%2 == 1 {
		rk := attRetVoid
		voidFn = g.buildFn(voidProf, 1, &rk, nil, g.pickStopKind(voidProf))
	} else if ord%4 == 2 {
		voidFn = g.buildKeptVoidWithNested(voidProf)
	} else {
		rk := attRetVoid
		voidFn = g.buildFn(voidProf, 3, &rk, nil, 0)
		voidFn.stopKind = 0
		voidFn.stopPos = -1
	}
	voidRM := attRoomSpare
	if r.chance(1, 2) {
		voidRM = attRoomExact
		g.cov[attCovRoomExact]++
	}
	g.arID++
	topCalls = append(topCalls, attCall{
		fn:       voidFn,
		byAtt:    true,
		roomMode: voidRM,
		id:       g.arID,
		bankSlot: 1,
	})

	// Extra top-level call 2: propagating Result[Stop] function using both
	// `attempt(...)?` and `drop attempt(...)?`. In some programs call it
	// directly from main so put-back of the inner attempts is visible without
	// an outer attempt masking it.
	propProf := profs[r.intn(len(profs))]
	var stopWhich int
	var propByAtt bool
	switch ord % 5 {
	case 0:
		stopWhich, propByAtt = 0, (ord/5)%2 == 0
	case 1:
		stopWhich, propByAtt = 1, false
	case 2:
		stopWhich, propByAtt = 2, false
	case 3:
		stopWhich, propByAtt = 1, true
	case 4:
		stopWhich, propByAtt = 2, true
	}
	propFn := g.buildPropFn(propProf, stopWhich)
	propRM := attRoomSpare
	if propByAtt && r.chance(1, 2) {
		propRM = attRoomExact
		g.cov[attCovRoomExact]++
	}
	g.arID++
	topCalls = append(topCalls, attCall{
		fn:       propFn,
		byAtt:    propByAtt,
		roomMode: propRM,
		id:       g.arID,
		bankSlot: 2,
	})

	// Extra top-level call 3: attempt of a function without any mut argument
	// (37.6), rotating success/stop and void/value result.
	var noMutRet attRetKind
	noMutStop := 0
	noMutDisc := false
	switch ord % 4 {
	case 0:
		noMutRet = attRetVoid
	case 1:
		noMutRet = attRetVoid
		noMutStop = g.pickStopKind(attProfNoMut)
	case 2:
		noMutRet = attRetI64
	case 3:
		noMutRet = attRetI64
		noMutStop = g.pickStopKind(attProfNoMut)
	}
	noMutFn := g.buildFn(attProfNoMut, 3, &noMutRet, &noMutDisc, noMutStop)
	if noMutStop == 0 {
		noMutFn.stopKind = 0
		noMutFn.stopPos = -1
	}
	noMutRM := attRoomSpare
	if r.chance(1, 2) {
		noMutRM = attRoomExact
		g.cov[attCovRoomExactZero]++
	}
	g.arID++
	topCalls = append(topCalls, attCall{
		fn:       noMutFn,
		byAtt:    true,
		roomMode: noMutRM,
		id:       g.arID,
		bankSlot: 1,
	})

	// Optionally add one final uncaught 1-byte-short attempt at the very end
	// of main (about 1/4 of programs) so exit 101 after caught stops is also
	// exercised without stopping programs early.
	var tailShort *attCall
	if r.chance(1, 4) {
		prof := profs[r.intn(len(profs))]
		fn := g.buildFn(prof, 3, nil, nil, 0)
		rm := attRoomShort
		if r.chance(1, 2) {
			rm = attRoomShortPadded
		}
		g.arID++
		tc := attCall{
			fn:       fn,
			byAtt:    true,
			roomMode: rm,
			id:       g.arID,
			bankSlot: 1,
		}
		tailShort = &tc
		g.cov[attCovRoomShortUncaught]++
	}

	var b strings.Builder
	b.WriteString(`struct Pt {
    x: i64
    y: u8
}

struct World {
    a: Pool[i64]
    b: Pool[i64]
    tick: i64
}

fn dump_pool(p: ref Pool[i64], bk: ref [4]Option[Handle[i64]], tag: i64) {
    print(tag)
    print(p.rows.len)
    for i in 0..p.rows.len {
        print(p.rows[i])
    }
    for i in 0..4 {
        match bk[i] {
            Some(h) {
                match get(p, h) {
                    Some(v) {
                        print(v)
                    }
                    None {
                        print(-2)
                    }
                }
            }
            None {
                print(-1)
            }
        }
    }
    for i in 0..4 {
        for j in (i + 1)..4 {
            match bk[i] {
                Some(hi) {
                    match bk[j] {
                        Some(hj) {
                            print(select(hi == hj, 1, 0))
                        }
                        None {}
                    }
                }
                None {}
            }
        }
    }
}

fn dump_cols(val: i64, col_x: ref []i64, col_y: ref []u8) {
    print(val)
    for i in 0..col_x.len {
        print(col_x[i])
        print(col_y[i])
    }
}

`)
	if g.handleMap {
		b.WriteString(`fn dump_coll(val: i64, sl: ref []i64, xs: ref List[i64], mp: ref Map[Handle[i64], i64], bp: ref [4]Option[Handle[i64]]) {
    print(val)
    for i in 0..sl.len {
        print(sl[i])
    }
    print(xs.len)
    for i in 0..xs.len {
        print(xs[i])
    }
    print(mp.keys.len)
    for i in 0..mp.keys.len {
        print(mp.values[i])
    }
    for i in 0..4 {
        match bp[i] {
            Some(h) {
                for k in 0..mp.keys.len {
                    print(select(mp.keys[k] == h, 1, 0))
                }
                match get(mp, h) {
                    Some(v) {
                        print(v)
                    }
                    None {
                        print(-9)
                    }
                }
            }
            None {
                print(-8)
            }
        }
    }
}

`)
	} else {
		b.WriteString(`fn dump_coll(val: i64, sl: ref []i64, xs: ref List[i64], mp: ref Map[i64, i64]) {
    print(val)
    for i in 0..sl.len {
        print(sl[i])
    }
    print(xs.len)
    for i in 0..xs.len {
        print(xs[i])
    }
    print(mp.keys.len)
    for i in 0..mp.keys.len {
        print(mp.keys[i])
        print(mp.values[i])
    }
    for k in 1..4 {
        match get(mp, k) {
            Some(v) {
                print(v)
            }
            None {
                print(-9)
            }
        }
    }
}

`)
	}
	b.WriteString(`fn dump_world(w: ref World, ba: ref [4]Option[Handle[i64]], bb: ref [4]Option[Handle[i64]]) {
    print(w.tick)
    dump_pool(w.a, ba, 200)
    dump_pool(w.b, bb, 300)
}

fn dump_saves(w: mut World, sv: ref Saves[World], ba: ref [4]Option[Handle[i64]], bb: ref [4]Option[Handle[i64]]) {
    arena wtmp(256) {
        var wbak: Saves[World] = alloc_saves(mut wtmp, w, 1)
        save(mut wbak, 0, w)
        for slot in 0..2 {
            restore(mut w, sv, slot)
            print(400 + slot)
            print(w.tick)
            dump_pool(w.a, ba, 410 + slot)
            dump_pool(w.b, bb, 420 + slot)
        }
        restore(mut w, wbak, 0)
    }
}

`)
	if g.handleMap {
		b.WriteString(`fn dump_state(val: i64, sl: ref []i64, pts: ref soa []Pt, xs: ref List[i64], mp: ref Map[Handle[i64], i64], p: ref Pool[i64], w: ref World, bp: ref [4]Option[Handle[i64]], ba: ref [4]Option[Handle[i64]], bb: ref [4]Option[Handle[i64]]) {
    dump_coll(val, sl, xs, mp, bp)
`)
	} else {
		b.WriteString(`fn dump_state(val: i64, sl: ref []i64, pts: ref soa []Pt, xs: ref List[i64], mp: ref Map[i64, i64], p: ref Pool[i64], w: ref World, bp: ref [4]Option[Handle[i64]], ba: ref [4]Option[Handle[i64]], bb: ref [4]Option[Handle[i64]]) {
    dump_coll(val, sl, xs, mp)
`)
	}
	b.WriteString(`    for i in 0..pts.len {
        print(pts[i].x)
        print(pts[i].y)
    }
    dump_pool(p, bp, 100)
    dump_world(w, ba, bb)
}

`)
	for _, fn := range g.funcs {
		emitAttFn(&b, fn, g.handleMap)
	}
	b.WriteString(`fn main() {
    arena storage(4096) {
        var val: i64 = 10
        var sl: []i64 = alloc_zeroed(mut storage, 3)
        sl[0] = 1
        sl[1] = 2
        sl[2] = 3
        var pts: soa []Pt = alloc_zeroed(mut storage, 3)
        pts[0].x = 10
        pts[0].y = 1
        pts[1].x = 20
        pts[1].y = 2
        pts[2].x = 30
        pts[2].y = 3
        var xs: List[i64] = alloc_list(mut storage, 4)
        append(mut xs, 5)
        var p: Pool[i64] = alloc_pool(mut storage, 3)
        var w = World{
            a: alloc_pool(mut storage, 3),
            b: alloc_pool(mut storage, 3),
            tick: 0,
        }
        var sv: Saves[World] = alloc_saves(mut storage, w, 2)
        var bp: [4]Option[Handle[i64]] = zeroed()
        var ba: [4]Option[Handle[i64]] = zeroed()
        var bb: [4]Option[Handle[i64]] = zeroed()
        let h0 = insert(mut p, 11)
        bp[0] = Some(h0)
        ba[0] = Some(insert(mut w.a, 21))
        bb[0] = Some(insert(mut w.b, 31))
`)
	if g.handleMap {
		b.WriteString(`        let h1 = insert(mut p, 12)
        bp[1] = Some(h1)
        var mp: Map[Handle[i64], i64] = alloc_map(mut storage, 4)
        let m0 = put(mut mp, h0, 100)
`)
	} else {
		b.WriteString(`        var mp: Map[i64, i64] = alloc_map(mut storage, 4)
        let m0 = put(mut mp, 1, 100)
`)
	}
	b.WriteString(`        w.tick = 1
        save(mut sv, 0, w)
        w.tick = 2
        save(mut sv, 1, w)
        w.tick = 0
`)
	for _, tc := range topCalls {
		emitCallSite(&b, "        ", attProfFull, tc, true, g.handleMap)
		b.WriteString("        dump_state(val, sl, pts, xs, mp, p, w, bp, ba, bb)\n")
		b.WriteString("        dump_saves(mut w, sv, ba, bb)\n")
	}
	if tailShort != nil {
		emitCallSite(&b, "        ", attProfFull, *tailShort, true, g.handleMap)
	}
	b.WriteString("    }\n}\n")
	return b.String(), g.cov
}

func generateRandomAttemptProgram(seed uint64, index int) string {
	src, _ := generateRandomAttemptProgramWithStats(seed, index)
	return src
}

// TestRandomAttemptsGenerator checks determinism, coverage of all attempt
// constructs/stop codes, and that over many seeds both kept and discarded
// attempts happen often without stopping every program early.
func TestRandomAttemptsGenerator(t *testing.T) {
	t.Parallel()
	const sampleN = 64
	var tot [attCovCount]int
	var defCov [attCovCount]int
	var cleanExits, stopExits, keptCount, discRetCount, discStopCount int
	var defKeptCount, defKeptHandleCount int
	var defPropTryOK, defPropDropOK int
	wantStops := []string{"101", "102", "201", "301", "502", "503", "504", "506", "508", "509"}
	obsStops := make(map[string]int, len(wantStops))

	for i := 0; i < sampleN; i++ {
		src, cov := generateRandomAttemptProgramWithStats(defaultRandomSeed, i)
		if i < 8 {
			if src2 := generateRandomAttemptProgram(defaultRandomSeed, i); src != src2 {
				t.Fatalf("non-deterministic attempt program for seed=%d index=%d", defaultRandomSeed, i)
			}
		}
		inDefault := i < defaultRandomCount && i%4 == 0
		for k := attCovKind(0); k < attCovCount; k++ {
			tot[k] += cov[k]
			if inDefault {
				defCov[k] += cov[k]
			}
		}
		toks, err := interp.Lex([]byte(src))
		if err != nil {
			t.Fatalf("index %d: Lex: %v\n%s", i, err, src)
		}
		prog, err := interp.Parse(toks)
		if err != nil {
			t.Fatalf("index %d: Parse: %v\n%s", i, err, src)
		}
		cp, err := interp.Check(prog)
		if err != nil {
			t.Fatalf("index %d: Check: %v\n%s", i, err, src)
		}
		var out bytes.Buffer
		stop := interp.Run(cp, interp.RunOptions{
			VirtualClock: true,
			WriteLine: func(b []byte) error {
				out.Write(b)
				return nil
			},
		})
		wantUncaught := cov[attCovRoomShortUncaught] > 0
		if err := checkAttemptRunStop(stop, wantUncaught); err != nil {
			t.Fatalf("index %d: %v\n%s", i, err, src)
		}
		if wantUncaught {
			// The short attempt is the last one in main (34.3 gives its place).
			at := strings.LastIndex(src, "attempt(")
			line, col := 1+strings.Count(src[:at], "\n"), at-strings.LastIndexByte(src[:at], '\n')
			if stop.Pos.Line != line || stop.Pos.Col != col {
				t.Fatalf("index %d: stop R0503 at %d:%d, want it at the last attempt, %d:%d\n%s",
					i, stop.Pos.Line, stop.Pos.Col, line, col, src)
			}
		}
		if stop == nil {
			cleanExits++
		} else {
			stopExits++
		}
		lines := strings.Split(out.String(), "\n")
		sawTryOK := false
		for li, line := range lines {
			switch line {
			case "KEEP":
				keptCount++
				if inDefault {
					defKeptCount++
				}
			case "DISC_ERR", "DISC_NONE":
				discRetCount++
			case "DISC_STOP":
				discStopCount++
				if li+1 < len(lines) {
					obsStops[lines[li+1]]++
				}
			case "KEPT_HANDLE":
				tot[attCovKeptHandle]++
				if inDefault {
					defKeptHandleCount++
					defCov[attCovKeptHandle]++
				}
			case "VOID_KEEP":
				tot[attCovVoidKeep]++
				if inDefault {
					defCov[attCovVoidKeep]++
				}
			case "VOID_STOP":
				tot[attCovVoidStop]++
				if inDefault {
					defCov[attCovVoidStop]++
				}
			case "NOMUT_VOID_KEEP":
				tot[attCovNoMutVoidKeep]++
				if inDefault {
					defCov[attCovNoMutVoidKeep]++
				}
			case "NOMUT_VOID_STOP":
				tot[attCovNoMutVoidStop]++
				if inDefault {
					defCov[attCovNoMutVoidStop]++
				}
			case "NOMUT_VAL_KEEP":
				tot[attCovNoMutValKeep]++
				if inDefault {
					defCov[attCovNoMutValKeep]++
				}
			case "NOMUT_VAL_STOP":
				tot[attCovNoMutValStop]++
				if inDefault {
					defCov[attCovNoMutValStop]++
				}
			case "PROP_DIRECT":
				tot[attCovPropDirect]++
				if inDefault {
					defCov[attCovPropDirect]++
				}
			case "PROP_KEEP":
				sawTryOK = false
				tot[attCovPropKeep]++
				if inDefault {
					defCov[attCovPropKeep]++
				}
			case "PROP_STOP":
				tot[attCovPropStop]++
				if inDefault {
					defCov[attCovPropStop]++
				}
				if !sawTryOK {
					tot[attCovPropTryStop]++
					if inDefault {
						defCov[attCovPropTryStop]++
					}
				} else {
					tot[attCovPropDropStop]++
					if inDefault {
						defCov[attCovPropDropStop]++
					}
				}
				sawTryOK = false
			case "PROP_TRY_OK":
				sawTryOK = true
				if inDefault {
					defPropTryOK++
				}
			case "PROP_DROP_OK":
				if inDefault {
					defPropDropOK++
				}
			}
		}
	}

	if generateRandomAttemptProgram(1, 0) == generateRandomAttemptProgram(1, 1) ||
		generateRandomAttemptProgram(1, 0) == generateRandomAttemptProgram(2, 0) {
		t.Fatal("expected distinct attempt programs for different indices/seeds")
	}
	if generateRandomAttemptProgram(1, math.MaxInt) == "" {
		t.Fatal("expected non-empty attempt program for math.MaxInt")
	}

	var summary []string
	for k := attCovKind(0); k < attCovCount; k++ {
		summary = append(summary, fmt.Sprintf("%s=%d", attCovNames[k], tot[k]))
		if tot[k] == 0 {
			t.Errorf("attempts generator never covered %s in %d programs", attCovNames[k], sampleN)
		}
	}
	var stopSummary []string
	for _, code := range wantStops {
		stopSummary = append(stopSummary, fmt.Sprintf("R0%s=%d", code, obsStops[code]))
		if obsStops[code] == 0 {
			t.Errorf("stop code R0%s was never caught in %d programs", code, sampleN)
		}
	}
	t.Logf("attempts coverage over %d programs: %s", sampleN, strings.Join(summary, ", "))
	t.Logf("caught stops observed over %d programs: %s", sampleN, strings.Join(stopSummary, ", "))
	t.Logf("attempts outcomes over %d programs: cleanExits=%d stopExits=%d kept=%d discRet=%d discStop=%d (default sample: kept=%d kept_handle=%d)",
		sampleN, cleanExits, stopExits, keptCount, discRetCount, discStopCount, defKeptCount, defKeptHandleCount)

	checkAttProfileRooms(t)
	checkAttemptRunStopCases(t)

	if defKeptCount == 0 {
		t.Errorf("default attempts sample (seed=%d, indices 0..%d step 4) never reached a kept attempt", defaultRandomSeed, defaultRandomCount-1)
	}
	if defKeptHandleCount == 0 {
		t.Errorf("default attempts sample (seed=%d, indices 0..%d step 4) never reached a discarded Err(Some(handle))", defaultRandomSeed, defaultRandomCount-1)
	}
	defSec37 := []attCovKind{
		attCovRetVoid, attCovRetResultStop, attCovVoidKeep, attCovVoidKeepNested, attCovVoidStop,
		attCovTryStmt, attCovDropTry, attCovPropKeep, attCovPropStop,
		attCovPropTryStop, attCovPropDropStop, attCovPropDirect,
		attCovNoMut, attCovNoMutVoidKeep, attCovNoMutVoidStop, attCovNoMutValKeep, attCovNoMutValStop,
	}
	var defSec37Parts []string
	for _, k := range defSec37 {
		defSec37Parts = append(defSec37Parts, fmt.Sprintf("%s=%d", attCovNames[k], defCov[k]))
		if defCov[k] == 0 {
			t.Errorf("default attempts sample (seed=%d, indices 0..%d step 4) never covered %s",
				defaultRandomSeed, defaultRandomCount-1, attCovNames[k])
		}
	}
	t.Logf("default attempts section 37 counts: %s, prop_try_ok=%d, prop_drop_ok=%d",
		strings.Join(defSec37Parts, ", "), defPropTryOK, defPropDropOK)
	if defPropTryOK == 0 {
		t.Errorf("default attempts sample never reached a succeeding attempt(...)? statement")
	}
	if defPropDropOK == 0 {
		t.Errorf("default attempts sample never reached a succeeding drop attempt(...)?")
	}

	if cleanExits < sampleN/2 {
		t.Errorf("too few clean exits (%d/%d): too many programs stopped early", cleanExits, sampleN)
	}
	if stopExits == 0 {
		t.Errorf("expected some programs with uncaught stops (exit 101)")
	}
	if keptCount < sampleN {
		t.Errorf("too few kept attempts (%d across %d programs)", keptCount, sampleN)
	}
	if discRetCount < sampleN {
		t.Errorf("too few Err/None-discarded attempts (%d across %d programs)", discRetCount, sampleN)
	}
	if discStopCount < sampleN/2 {
		t.Errorf("too few stop-discarded attempts (%d across %d programs)", discStopCount, sampleN)
	}
	if tot[attCovKeptHandle] < sampleN/2 {
		t.Errorf("too few kept handles looked up (%d across %d programs)", tot[attCovKeptHandle], sampleN)
	}
	if !testing.Short() {
		const compilerDir = "../compiler/cmd/chidoli"
		requireImplDir(t, "compiler", compilerDir)
		compRunner := testRunner{kind: implCompiler, bin: buildImpl(t, compilerDir, "chidoli"), timeout: processTimeout}
		dir := t.TempDir()
		for i := 0; i < 8; i++ {
			src := generateRandomAttemptProgram(defaultRandomSeed, i)
			fn := fmt.Sprintf("attempt_%d.chi", i)
			if err := os.WriteFile(filepath.Join(dir, fn), []byte(src), 0o644); err != nil {
				t.Fatalf("writing %s: %v", fn, err)
			}
			if err := checkFmtCheckClean(compRunner, dir, fn, []byte(src)); err != nil {
				t.Fatalf("index %d: non-canonical layout: %v\n%s", i, err, src)
			}
		}
	}
}

// checkAttProfileRooms verifies directly for every arena profile that exact
// room (and room + 8 with 1 byte used) runs cleanly, while room - 1 (and
// room + 7 with 1 byte used, testing 34.3 step 2 rounding) stops with R0503.
func checkAttProfileRooms(t *testing.T) {
	t.Helper()
	profs := []attProfile{attProfFull, attProfCols, attProfColl, attProfPoolSaves, attProfPoolOnly, attProfNoMut}
	for _, handleMap := range []bool{false, true} {
		mpType := "Map[i64, i64]"
		if handleMap {
			mpType = "Map[Handle[i64], i64]"
		}
		for _, prof := range profs {
			if handleMap && prof != attProfFull && prof != attProfColl {
				continue
			}
			room := attProfileRoom(prof, handleMap)
			cases := []struct {
				name     string
				arCap    int
				pad      bool
				wantStop string
			}{
				{"exact", room, false, ""},
				{"exact_padded", room + 8, true, ""},
				{"short_padded", room + 7, true, "R0503"},
			}
			if room > 0 {
				cases = append(cases, struct {
					name     string
					arCap    int
					pad      bool
					wantStop string
				}{"short", room - 1, false, "R0503"})
			}
			for _, tc := range cases {
				var b strings.Builder
				b.WriteString(`struct Pt {
    x: i64
    y: u8
}

struct World {
    a: Pool[i64]
    b: Pool[i64]
    tick: i64
}

`)
				fmt.Fprintf(&b, "fn probe(%s) -> i64 {\n    return 1\n}\n\n", attProfileParams(prof, handleMap))
				fmt.Fprintf(&b, `fn main() {
    arena storage(4096) {
        var val: i64 = 10
        var sl: []i64 = alloc_zeroed(mut storage, 3)
        var pts: soa []Pt = alloc_zeroed(mut storage, 3)
        var xs: List[i64] = alloc_list(mut storage, 4)
        var mp: %s = alloc_map(mut storage, 4)
        var p: Pool[i64] = alloc_pool(mut storage, 3)
        var w = World{
            a: alloc_pool(mut storage, 3),
            b: alloc_pool(mut storage, 3),
            tick: 0,
        }
        var sv: Saves[World] = alloc_saves(mut storage, w, 2)
        var bp: [4]Option[Handle[i64]] = zeroed()
        var ba: [4]Option[Handle[i64]] = zeroed()
        var bb: [4]Option[Handle[i64]] = zeroed()
        arena scratch(64) {
`, mpType)
				fmt.Fprintf(&b, "            arena ar(%d) {\n", tc.arCap)
				if tc.pad {
					b.WriteString("                let pad: []u8 = alloc_zeroed(mut ar, 1)\n")
				}
				args := attCallArgs(attProfFull, prof, "scratch", handleMap)
				fmt.Fprintf(&b, "                let r = attempt(mut ar, probe(%s))\n", args)
				b.WriteString(`                match r {
                    Ok(v) {
                        print(v == 1)
                    }
                    Err(e) {
                        print(false)
                    }
                }
            }
        }
    }
}
`)
				src := b.String()
				toks, err := interp.Lex([]byte(src))
				if err != nil {
					t.Fatalf("prof=%d handleMap=%v %s: Lex: %v\n%s", prof, handleMap, tc.name, err, src)
				}
				prog, err := interp.Parse(toks)
				if err != nil {
					t.Fatalf("prof=%d handleMap=%v %s: Parse: %v\n%s", prof, handleMap, tc.name, err, src)
				}
				cp, err := interp.Check(prog)
				if err != nil {
					t.Fatalf("prof=%d handleMap=%v %s: Check: %v\n%s", prof, handleMap, tc.name, err, src)
				}
				var out bytes.Buffer
				stop := interp.Run(cp, interp.RunOptions{
					VirtualClock: true,
					WriteLine: func(line []byte) error {
						out.Write(line)
						return nil
					},
					OnStop: func(se *interp.StopError) {
						t.Errorf("prof=%d handleMap=%v %s (cap=%d pad=%v): unexpected caught stop %s at %d:%d: %s\n%s",
							prof, handleMap, tc.name, tc.arCap, tc.pad, se.Code, se.Pos.Line, se.Pos.Col, se.Msg, src)
					},
				})
				if err := checkStopNotSpecial(stop); err != nil {
					t.Errorf("prof=%d handleMap=%v %s (cap=%d pad=%v): %v\n%s",
						prof, handleMap, tc.name, tc.arCap, tc.pad, err, src)
				}
				if tc.wantStop == "" {
					if stop != nil {
						t.Errorf("prof=%d handleMap=%v %s (cap=%d pad=%v): got stop %q (%s), want nil\n%s",
							prof, handleMap, tc.name, tc.arCap, tc.pad, stop.Code, stop.Msg, src)
					}
					if out.String() != "true\n" {
						t.Errorf("prof=%d handleMap=%v %s (cap=%d pad=%v): got output %q, want %q\n%s",
							prof, handleMap, tc.name, tc.arCap, tc.pad, out.String(), "true\n", src)
					}
				} else {
					if stop == nil || stop.Code != tc.wantStop {
						got := "<nil>"
						if stop != nil {
							got = fmt.Sprintf("%q (%s)", stop.Code, stop.Msg)
						}
						t.Errorf("prof=%d handleMap=%v %s (cap=%d pad=%v): got stop %s, want %q\n%s",
							prof, handleMap, tc.name, tc.arCap, tc.pad, got, tc.wantStop, src)
					}
					if out.String() != "" {
						t.Errorf("prof=%d handleMap=%v %s (cap=%d pad=%v): got output %q, want empty\n%s",
							prof, handleMap, tc.name, tc.arCap, tc.pad, out.String(), src)
					}
				}
			}
		}
	}
}

func checkStopNotSpecial(stop *interp.StopError) error {
	if stop == nil {
		return nil
	}
	if stop.IsInternal {
		return fmt.Errorf("unexpected internal error: %s", stop.Msg)
	}
	if stop.IsMemErr {
		return fmt.Errorf("unexpected memory error: %s", stop.Msg)
	}
	if stop.IsWriteErr || stop.IsReadErr || stop.IsExtern {
		return fmt.Errorf("unexpected special stop (write=%v read=%v extern=%v): %s",
			stop.IsWriteErr, stop.IsReadErr, stop.IsExtern, stop.Msg)
	}
	return nil
}

func checkAttemptRunStop(stop *interp.StopError, wantUncaught bool) error {
	if stop == nil {
		if wantUncaught {
			return fmt.Errorf("expected uncaught stop R0503 from tail short attempt, got clean exit")
		}
		return nil
	}
	if err := checkStopNotSpecial(stop); err != nil {
		return err
	}
	if !wantUncaught {
		return fmt.Errorf("unexpected uncaught stop %s at %d:%d: %s", stop.Code, stop.Pos.Line, stop.Pos.Col, stop.Msg)
	}
	if stop.Code != "R0503" {
		return fmt.Errorf("expected uncaught stop R0503 from tail short attempt, got %q at %d:%d: %s",
			stop.Code, stop.Pos.Line, stop.Pos.Col, stop.Msg)
	}
	return nil
}

func checkAttemptRunStopCases(t *testing.T) {
	t.Helper()
	if err := checkAttemptRunStop(nil, false); err != nil {
		t.Fatalf("clean exit without tail short failed: %v", err)
	}
	if err := checkAttemptRunStop(&interp.StopError{Code: "R0503"}, true); err != nil {
		t.Fatalf("R0503 with tail short failed: %v", err)
	}
	for _, bad := range []struct {
		name         string
		stop         *interp.StopError
		wantUncaught bool
	}{
		{"clean_when_tail_short_expected", nil, true},
		{"uncaught_r0503_when_clean_expected", &interp.StopError{Code: "R0503"}, false},
		{"wrong_code_r0301_assert_false", &interp.StopError{Code: "R0301"}, true},
		{"wrong_code_r0301_without_tail_short", &interp.StopError{Code: "R0301"}, false},
		{"internal_error", &interp.StopError{IsInternal: true, Code: "R0503", Msg: "bug"}, true},
		{"internal_error_clean_expected", &interp.StopError{IsInternal: true, Msg: "bug"}, false},
		{"mem_error", &interp.StopError{IsMemErr: true, Code: "R0503"}, true},
		{"mem_error_clean_expected", &interp.StopError{IsMemErr: true}, false},
	} {
		if err := checkAttemptRunStop(bad.stop, bad.wantUncaught); err == nil {
			t.Fatalf("%s: expected checkAttemptRunStop to fail", bad.name)
		}
	}
}
