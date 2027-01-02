package interp

import (
	"strconv"
	"strings"
)

type activeAttempt struct {
	resultTyp       *Type
	fn              *FnDecl
	ar              *arenaObj
	oldUsed         int64
	snaps           []attemptSnapshot
	savedFrameDepth int
	savedOpenArenas int
	savedStackUsed  int64
	savedOpBase     int
	savedPlaceBase  int
	savedArgBase    int
	savedBorrowBase int
}

func (ev *evaluator) startAttempt(ins instr) {
	if ins.arg > 0 {
		ev.popBorrows(ins.arg)
	}
	fn := ins.extra.fn
	slotBase := len(ev.callArgs) - fn.NumSlotParams
	arenaSlotIdx := slotBase - 1
	ar := ev.callArgs[arenaSlotIdx].ref.(*arenaObj)
	checkArenaObj(ar)
	slotArgs := ev.callArgs[slotBase:]

	// 34.3 step 2: compute exact room and start.
	start := roundUp(ar.used, 8)
	var room roomSum
	fn.forEachParam(func(p Param, pt *Type, isScalar bool, slotIdx int) {
		if isScalar || p.Mode != ModeMut {
			return
		}
		room.addRoom(ev.attemptArgRoom(pt, slotArgs[slotIdx]))
	})

	// 34.3 step 3: check end against capacity of a once.
	if start > ar.capacity || room.overflow || room.total > uint64(ar.capacity-start) {
		stopf("R0503", ins.extra.pos, "arena out of space")
	}

	// 34.3 step 4: used becomes the end, and the copy is made.
	oldUsed := ar.used
	ar.used = start + int64(room.total)
	var snaps []attemptSnapshot
	fn.forEachParam(func(p Param, pt *Type, isScalar bool, slotIdx int) {
		if isScalar || p.Mode != ModeMut {
			return
		}
		snaps = append(snaps, snapshotAttemptArg(pt, slotArgs[slotIdx]))
	})

	// Remove the attempt's arena slot from ev.callArgs while keeping f's slot args on top.
	copy(ev.callArgs[arenaSlotIdx:], ev.callArgs[slotBase:])
	ev.callArgs = truncate(ev.callArgs, len(ev.callArgs)-1)

	ev.attempts = append(ev.attempts, activeAttempt{
		resultTyp:       ins.typ,
		fn:              fn,
		ar:              ar,
		oldUsed:         oldUsed,
		snaps:           snaps,
		savedFrameDepth: len(ev.frames),
		savedOpenArenas: len(ev.openArenas),
		savedStackUsed:  ev.stackUsed,
		savedOpBase:     len(ev.operands) - fn.NumScalarParams,
		savedPlaceBase:  len(ev.places),
		savedArgBase:    len(ev.callArgs) - fn.NumSlotParams,
		savedBorrowBase: len(ev.pendingBorrows),
	})

	// 34.3: First step of the attempt is checking the stack budget for f.
	if ev.stackUsed+fn.FrameCost > ev.effectiveStackBudget() {
		stopf("R0401", ins.extra.pos2, "stack budget exceeded")
	}
	ev.stackUsed += fn.FrameCost
	ev.pushFrame(fn, fn.code)
}

func (ev *evaluator) popAttempt() activeAttempt {
	last := len(ev.attempts) - 1
	a := ev.attempts[last]
	ev.attempts[last] = activeAttempt{}
	ev.attempts = ev.attempts[:last]
	return a
}

func (ev *evaluator) abortAttempt(caught *StopError) {
	a := ev.popAttempt()
	// Unwind frames, temporaries, borrows, arenas and stack budget (34.4, 34.5).
	ev.frames = truncate(ev.frames, a.savedFrameDepth)
	ev.operands = truncate(ev.operands, a.savedOpBase)
	ev.places = truncate(ev.places, a.savedPlaceBase)
	ev.callArgs = truncate(ev.callArgs, a.savedArgBase)
	ev.popBorrows(len(ev.pendingBorrows) - a.savedBorrowBase)
	for len(ev.openArenas) > a.savedOpenArenas {
		ev.closeLastArena()
	}
	ev.stackUsed = a.savedStackUsed
	if ev.onStop != nil {
		ev.onStop(caught)
	}
	for _, s := range a.snaps {
		s.restore()
	}
	a.ar.used = a.oldUsed

	codeNum, err := strconv.ParseInt(strings.TrimPrefix(caught.Code, "R"), 10, 64)
	if err != nil {
		internalf("unexpected stop code %q", caught.Code)
	}
	stopBytes := make([]byte, TypeStop.Size)
	writeVal(stopBytes, 0, TypeI64, Value{u: uint64(codeNum)})
	ev.pushOp(makeCase(a.resultTyp, 1, Value{ref: stopBytes}))
}

func (ev *evaluator) finishAttempt() {
	a := ev.popAttempt()
	resTyp := a.fn.ReturnType
	if resTyp == nil {
		for _, s := range a.snaps {
			s.finishKept()
		}
		a.ar.used = a.oldUsed
		ev.pushOp(makeCase(a.resultTyp, 0, Value{}))
		return
	}
	retVal := ev.popOp()
	discard := false
	if resTyp.Kind == TyResult && caseTag(resTyp, retVal.bytes()) == 1 {
		discard = true
	} else if resTyp.Kind == TyOption && caseTag(resTyp, retVal.bytes()) == 0 {
		discard = true
	}
	if discard {
		for _, s := range a.snaps {
			s.restore()
		}
	} else {
		for _, s := range a.snaps {
			s.finishKept()
		}
	}
	a.ar.used = a.oldUsed
	ev.pushOp(makeCase(a.resultTyp, 0, retVal))
}
