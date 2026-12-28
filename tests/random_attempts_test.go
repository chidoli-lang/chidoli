package tests

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/interp"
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
	attCovMutValue
	attCovMutSlice
	attCovMutSOA
	attCovMutColumn
	attCovMutList
	attCovMutMap
	attCovMutPool
	attCovMutWorldSaves
	attCovMutArena
	attCovKeptHandle
	attCovRoomExact
	attCovRoomShortCaught
	attCovRoomShortUncaught
	attCovStopR0101
	attCovStopR0102
	attCovStopR0201
	attCovStopR0301
	attCovStopR0502
	attCovStopR0503
	attCovStopR0504
	attCovStopR0506
	attCovStopR0508
	attCovStopR0509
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
	attCovMutValue:          "mut_value",
	attCovMutSlice:          "mut_slice",
	attCovMutSOA:            "mut_soa",
	attCovMutColumn:         "mut_column",
	attCovMutList:           "mut_list",
	attCovMutMap:            "mut_map",
	attCovMutPool:           "mut_pool",
	attCovMutWorldSaves:     "mut_world_saves",
	attCovMutArena:          "mut_arena",
	attCovKeptHandle:        "kept_handle",
	attCovRoomExact:         "room_exact",
	attCovRoomShortCaught:   "room_short_caught",
	attCovRoomShortUncaught: "room_short_uncaught",
	attCovStopR0101:         "stop_R0101",
	attCovStopR0102:         "stop_R0102",
	attCovStopR0201:         "stop_R0201",
	attCovStopR0301:         "stop_R0301",
	attCovStopR0502:         "stop_R0502",
	attCovStopR0503:         "stop_R0503",
	attCovStopR0504:         "stop_R0504",
	attCovStopR0506:         "stop_R0506",
	attCovStopR0508:         "stop_R0508",
	attCovStopR0509:         "stop_R0509",
}

type attProfile int

const (
	attProfFull attProfile = iota
	attProfCols
	attProfColl
	attProfPoolSaves
	attProfPoolOnly
)

type attRetKind int

const (
	attRetI64 attRetKind = iota
	attRetOption
	attRetResult
	attRetResultHandle
	attRetStop
)

type attRoomMode int

const (
	attRoomSpare attRoomMode = iota
	attRoomExact
	attRoomExactPadded
	attRoomShort
)

// Exact room sizes per rule 34.3 for the fixed capacities used in generated
// attempt programs:
//   - val: i64 -> 8
//   - sl: []i64 (len 3) -> 24
//   - pts: soa []Pt (len 3; Pt{x: i64, y: u8}) -> round8(3*8 + 3*1) = 32
//   - col_x: []i64 (len 3) -> 24; col_y: []u8 (len 3) -> round8(3) = 8
//   - xs: List[i64] (cap 4) -> 24 + 4*8 = 56
//   - mp: Map[i64, i64] (cap 4, b=8) -> 40 + 32 + 32 + 32 = 136
//   - p: Pool[i64] (cap 3) -> 40 + round8(3*12) + 3*8 = 104
//   - w: World{a: Pool[i64](3), b: Pool[i64](3), tick: i64} -> 88 + 40 + 24 + 40 + 24 = 216
//   - sv: Saves[World] (2 places) -> 32 + 2*216 = 464
//   - scratch: Arena -> 8
func attProfileRoom(prof attProfile) int {
	switch prof {
	case attProfFull:
		return 8 + 24 + 32 + 56 + 136 + 104 + 216 + 464 // 1040
	case attProfCols:
		return 8 + 24 + 8 // 40
	case attProfColl:
		return 8 + 24 + 56 + 136 // 224
	case attProfPoolSaves:
		return 216 + 464 + 8 // 688
	case attProfPoolOnly:
		return 104 + 8 // 112
	default:
		panic(fmt.Sprintf("unexpected attProfile %d", prof))
	}
}

func attProfileParams(prof attProfile) string {
	switch prof {
	case attProfFull:
		return "val: mut i64, sl: mut []i64, pts: mut soa []Pt, xs: mut List[i64], mp: mut Map[i64, i64], p: mut Pool[i64], w: mut World, sv: mut Saves[World], bp: ref [4]Option[Handle[i64]], ba: ref [4]Option[Handle[i64]], bb: ref [4]Option[Handle[i64]]"
	case attProfCols:
		return "val: mut i64, col_x: mut []i64, col_y: mut []u8"
	case attProfColl:
		return "val: mut i64, sl: mut []i64, xs: mut List[i64], mp: mut Map[i64, i64]"
	case attProfPoolSaves:
		return "w: mut World, sv: mut Saves[World], scratch: mut Arena, ba: ref [4]Option[Handle[i64]], bb: ref [4]Option[Handle[i64]]"
	case attProfPoolOnly:
		return "p: mut Pool[i64], val: mut i64, bp: ref [4]Option[Handle[i64]]"
	default:
		panic(fmt.Sprintf("unexpected attProfile %d", prof))
	}
}

func attCallArgs(caller, callee attProfile, scratchName string) string {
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
		return "mut val, mut sl, mut xs, mut mp"
	case attProfPoolSaves:
		return fmt.Sprintf("mut w, mut sv, mut %s, ba, bb", scratchName)
	case attProfPoolOnly:
		return "mut p, mut val, bp"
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
	attStepCall
)

type attGen struct {
	r     *splitMix64
	fnID  int
	arID  int
	cov   [attCovCount]int
	funcs []*attFn
}

func (g *attGen) recordProfile(prof attProfile) {
	switch prof {
	case attProfFull:
		g.cov[attCovMutValue]++
		g.cov[attCovMutSlice]++
		g.cov[attCovMutSOA]++
		g.cov[attCovMutList]++
		g.cov[attCovMutMap]++
		g.cov[attCovMutPool]++
		g.cov[attCovMutWorldSaves]++
	case attProfCols:
		g.cov[attCovMutValue]++
		g.cov[attCovMutColumn]++
	case attProfColl:
		g.cov[attCovMutValue]++
		g.cov[attCovMutSlice]++
		g.cov[attCovMutList]++
		g.cov[attCovMutMap]++
	case attProfPoolSaves:
		g.cov[attCovMutWorldSaves]++
		g.cov[attCovMutArena]++
	case attProfPoolOnly:
		g.cov[attCovMutPool]++
		g.cov[attCovMutValue]++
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
	default:
		panic(fmt.Sprintf("unexpected attProfile %d", parent))
	}
}

func (g *attGen) pickRetKind(prof attProfile) attRetKind {
	hasPool := prof == attProfFull || prof == attProfPoolSaves || prof == attProfPoolOnly
	if hasPool {
		return attRetKind(g.r.intn(5))
	}
	choices := []attRetKind{attRetI64, attRetOption, attRetResult, attRetStop}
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
				case roll < 7:
					rm = attRoomShort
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
		g.cov[attCovStopR0101+attCovKind(fn.stopKind-1)]++
	} else {
		fn.stopPos = -1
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

func emitStopSnippet(b *strings.Builder, ind string, stopKind int, prof attProfile, uid int) {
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
		fmt.Fprintf(b, "%sfor fi_%d in 0..5 {\n", ind, uid)
		fmt.Fprintf(b, "%s    let fm_%d = put(mut mp, 100 + fi_%d, fi_%d)\n", ind, uid, uid, uid)
		fmt.Fprintf(b, "%s}\n", ind)
	case 10: // R0509
		fmt.Fprintf(b, "%sarena esv_%d(512) {\n", ind, uid)
		fmt.Fprintf(b, "%s    var es_%d: Saves[World] = alloc_saves(mut esv_%d, w, 1)\n", ind, uid, uid)
		fmt.Fprintf(b, "%s    restore(mut w, es_%d, 0)\n", ind, uid)
		fmt.Fprintf(b, "%s}\n", ind)
	}
}

func emitCallSite(b *strings.Builder, ind string, caller attProfile, c attCall, inMain bool) {
	scratchName := "scratch"
	openScratch := c.fn.prof == attProfPoolSaves && caller != attProfPoolSaves
	if openScratch {
		scratchName = fmt.Sprintf("sc_%d", c.id)
		fmt.Fprintf(b, "%sarena %s(64) {\n", ind, scratchName)
		ind += "    "
	}
	args := attCallArgs(caller, c.fn.prof, scratchName)
	if !c.byAtt {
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
		}
	} else {
		room := attProfileRoom(c.fn.prof)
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
		}
		arName := fmt.Sprintf("ar_%d", c.id)
		fmt.Fprintf(b, "%sarena %s(%d) {\n", ind, arName, arCap)
		if padded {
			fmt.Fprintf(b, "%s    let pad_%d: []u8 = alloc_zeroed(mut %s, 1)\n", ind, c.id, arName)
		}
		fmt.Fprintf(b, "%s    match attempt(mut %s, %s(%s)) {\n", ind, arName, c.fn.name, args)
		switch c.fn.ret {
		case attRetI64:
			fmt.Fprintf(b, "%s        Ok(v) {\n", ind)
			fmt.Fprintf(b, "%s            print(\"KEEP\")\n", ind)
			fmt.Fprintf(b, "%s            print(v)\n", ind)
			fmt.Fprintf(b, "%s        }\n", ind)
		case attRetOption:
			fmt.Fprintf(b, "%s        Ok(ov) {\n", ind)
			fmt.Fprintf(b, "%s            match ov {\n", ind)
			fmt.Fprintf(b, "%s                Some(v) {\n", ind)
			fmt.Fprintf(b, "%s                    print(\"KEEP\")\n", ind)
			fmt.Fprintf(b, "%s                    print(v)\n", ind)
			fmt.Fprintf(b, "%s                }\n", ind)
			fmt.Fprintf(b, "%s                None {\n", ind)
			fmt.Fprintf(b, "%s                    print(\"DISC_NONE\")\n", ind)
			fmt.Fprintf(b, "%s                }\n", ind)
			fmt.Fprintf(b, "%s            }\n", ind)
			fmt.Fprintf(b, "%s        }\n", ind)
		case attRetResult:
			fmt.Fprintf(b, "%s        Ok(rv) {\n", ind)
			fmt.Fprintf(b, "%s            match rv {\n", ind)
			fmt.Fprintf(b, "%s                Ok(v) {\n", ind)
			fmt.Fprintf(b, "%s                    print(\"KEEP\")\n", ind)
			fmt.Fprintf(b, "%s                    print(v)\n", ind)
			fmt.Fprintf(b, "%s                }\n", ind)
			fmt.Fprintf(b, "%s                Err(e) {\n", ind)
			fmt.Fprintf(b, "%s                    print(\"DISC_ERR\")\n", ind)
			fmt.Fprintf(b, "%s                    print(e)\n", ind)
			fmt.Fprintf(b, "%s                }\n", ind)
			fmt.Fprintf(b, "%s            }\n", ind)
			fmt.Fprintf(b, "%s        }\n", ind)
		case attRetResultHandle:
			fmt.Fprintf(b, "%s        Ok(rv) {\n", ind)
			fmt.Fprintf(b, "%s            match rv {\n", ind)
			fmt.Fprintf(b, "%s                Ok(v) {\n", ind)
			fmt.Fprintf(b, "%s                    print(\"KEEP\")\n", ind)
			fmt.Fprintf(b, "%s                    print(v)\n", ind)
			fmt.Fprintf(b, "%s                }\n", ind)
			fmt.Fprintf(b, "%s                Err(oh) {\n", ind)
			fmt.Fprintf(b, "%s                    print(\"DISC_ERR\")\n", ind)
			if inMain {
				bankName := "bp"
				poolName := "p"
				if c.fn.prof == attProfPoolSaves {
					bankName = "ba"
					poolName = "w.a"
				}
				fmt.Fprintf(b, "%s                    match oh {\n", ind)
				fmt.Fprintf(b, "%s                        Some(h) {\n", ind)
				fmt.Fprintf(b, "%s                            %s[%d] = Some(h)\n", ind, bankName, c.bankSlot)
				fmt.Fprintf(b, "%s                            if %s.rows.len < 3 {\n", ind, poolName)
				fmt.Fprintf(b, "%s                                let nh = insert(mut %s, 77)\n", ind, poolName)
				fmt.Fprintf(b, "%s                                %s[%d] = Some(nh)\n", ind, bankName, (c.bankSlot+1)%4)
				fmt.Fprintf(b, "%s                            }\n", ind)
				fmt.Fprintf(b, "%s                        }\n", ind)
				fmt.Fprintf(b, "%s                        None {}\n", ind)
				fmt.Fprintf(b, "%s                    }\n", ind)
			}
			fmt.Fprintf(b, "%s                }\n", ind)
			fmt.Fprintf(b, "%s            }\n", ind)
			fmt.Fprintf(b, "%s        }\n", ind)
		case attRetStop:
			fmt.Fprintf(b, "%s        Ok(sv_res) {\n", ind)
			fmt.Fprintf(b, "%s            print(\"KEEP\")\n", ind)
			fmt.Fprintf(b, "%s            print(sv_res.code)\n", ind)
			fmt.Fprintf(b, "%s        }\n", ind)
		}
		fmt.Fprintf(b, "%s        Err(stop) {\n", ind)
		fmt.Fprintf(b, "%s            print(\"DISC_STOP\")\n", ind)
		fmt.Fprintf(b, "%s            print(stop.code)\n", ind)
		fmt.Fprintf(b, "%s        }\n", ind)
		fmt.Fprintf(b, "%s    }\n", ind)
		fmt.Fprintf(b, "%s}\n", ind)
	}
	if openScratch {
		ind = ind[:len(ind)-4]
		fmt.Fprintf(b, "%s}\n", ind)
	}
}

func emitAttFn(b *strings.Builder, fn *attFn) {
	fmt.Fprintf(b, "fn %s(%s) -> %s {\n", fn.name, attProfileParams(fn.prof), attRetType(fn.ret))
	if fn.ret == attRetResultHandle {
		b.WriteString("    var last_h: Option[Handle[i64]] = None\n")
	}
	uid := 0
	for si, st := range fn.bodySteps {
		if si == fn.stopPos {
			uid++
			emitStopSnippet(b, "    ", fn.stopKind, fn.prof, uid)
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
			// Restore only after saving into slot 0 to avoid accidental early
			// R0509; deliberate R0509 is injected via stopKind 10.
			fmt.Fprintf(b, "    save(mut sv, 0, w)\n")
			fmt.Fprintf(b, "    w.tick += %d\n", st.delta)
			b.WriteString("    restore(mut w, sv, 0)\n")
		case attStepScratch:
			fmt.Fprintf(b, "    let tmp_%d: []i64 = alloc_zeroed(mut scratch, 2)\n", uid)
		case attStepCall:
			emitCallSite(b, "    ", fn.prof, fn.children[st.callIdx], false)
		}
	}
	if fn.stopPos == len(fn.bodySteps) {
		uid++
		emitStopSnippet(b, "    ", fn.stopKind, fn.prof, uid)
	}
	retVal := "val"
	if fn.prof == attProfPoolSaves {
		retVal = "w.tick"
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
	}
	b.WriteString("}\n\n")
}

// generateRandomAttemptProgramWithStats builds a deterministic Chidoli program
// exercising section 34 (attempts) and returns both source and coverage counts.
func generateRandomAttemptProgramWithStats(seed uint64, index int) (string, [attCovCount]int) {
	// Derive a distinct RNG stream from other generators for the same (seed, index).
	r := newRNG(seed^0x34a77e1b5f2c9d03, index)
	g := &attGen{r: r}

	// Build 5 top-level attempt calls covering all five profiles in a
	// seed-shuffled order so every program exercises all mut argument kinds.
	profs := []attProfile{attProfFull, attProfCols, attProfColl, attProfPoolSaves, attProfPoolOnly}
	for i := len(profs) - 1; i > 0; i-- {
		j := r.intn(i + 1)
		profs[i], profs[j] = profs[j], profs[i]
	}

	var topCalls []attCall
	for i, prof := range profs {
		var forceRet *attRetKind
		var forceDisc *bool
		// Guarantee at least one kept attempt and one Err(Some(handle))
		// discarded attempt per program so kept and discarded runs both
		// happen frequently across seeds.
		if i == 0 {
			rk := attRetI64
			d := false
			forceRet, forceDisc = &rk, &d
		} else if prof == attProfPoolOnly || (i == 1 && (prof == attProfFull || prof == attProfPoolSaves)) {
			rk := attRetResultHandle
			d := true
			forceRet, forceDisc = &rk, &d
			g.cov[attCovKeptHandle]++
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

	// Optionally add one final uncaught 1-byte-short attempt at the very end
	// of main (about 1/4 of programs) so exit 101 after caught stops is also
	// exercised without stopping programs early.
	var tailShort *attCall
	if r.chance(1, 4) {
		prof := profs[r.intn(len(profs))]
		fn := g.buildFn(prof, 3, nil, nil, 0)
		g.arID++
		tc := attCall{
			fn:       fn,
			byAtt:    true,
			roomMode: attRoomShort,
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

fn dump_state(val: i64, sl: ref []i64, pts: ref soa []Pt, xs: ref List[i64], mp: ref Map[i64, i64], p: ref Pool[i64], w: ref World, bp: ref [4]Option[Handle[i64]], ba: ref [4]Option[Handle[i64]], bb: ref [4]Option[Handle[i64]]) {
    print(val)
    for i in 0..sl.len {
        print(sl[i])
    }
    for i in 0..pts.len {
        print(pts[i].x)
        print(pts[i].y)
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
    print(w.tick)
    dump_pool(p, bp, 100)
    dump_pool(w.a, ba, 200)
    dump_pool(w.b, bb, 300)
}

`)
	for _, fn := range g.funcs {
		emitAttFn(&b, fn)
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
        var mp: Map[i64, i64] = alloc_map(mut storage, 4)
        let m0 = put(mut mp, 1, 100)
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
        bp[0] = Some(insert(mut p, 11))
        ba[0] = Some(insert(mut w.a, 21))
        bb[0] = Some(insert(mut w.b, 31))
`)
	for _, tc := range topCalls {
		emitCallSite(&b, "        ", attProfFull, tc, true)
		b.WriteString("        dump_state(val, sl, pts, xs, mp, p, w, bp, ba, bb)\n")
	}
	if tailShort != nil {
		emitCallSite(&b, "        ", attProfFull, *tailShort, true)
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
	var cleanExits, stopExits, keptCount, discRetCount, discStopCount int

	for i := 0; i < sampleN; i++ {
		src, cov := generateRandomAttemptProgramWithStats(defaultRandomSeed, i)
		if i < 8 {
			if src2 := generateRandomAttemptProgram(defaultRandomSeed, i); src != src2 {
				t.Fatalf("non-deterministic attempt program for seed=%d index=%d", defaultRandomSeed, i)
			}
		}
		for k := attCovKind(0); k < attCovCount; k++ {
			tot[k] += cov[k]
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
		if stop == nil {
			cleanExits++
		} else {
			stopExits++
		}
		for _, line := range strings.Split(out.String(), "\n") {
			switch line {
			case "KEEP":
				keptCount++
			case "DISC_ERR", "DISC_NONE":
				discRetCount++
			case "DISC_STOP":
				discStopCount++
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
	t.Logf("attempts coverage over %d programs: %s", sampleN, strings.Join(summary, ", "))
	t.Logf("attempts outcomes over %d programs: cleanExits=%d stopExits=%d kept=%d discRet=%d discStop=%d",
		sampleN, cleanExits, stopExits, keptCount, discRetCount, discStopCount)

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
