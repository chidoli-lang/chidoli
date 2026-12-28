package interp

import (
	"fmt"
	"math/bits"
	"strconv"
	"strings"
)

type attemptPoolSnap struct {
	pool      *poolObj
	length    int64
	slots     []poolSlot
	rowToSlot []uint32
	freeStack []uint32
	rows      []byte
}

func takeAttemptPoolSnap(p *poolObj) attemptPoolSnap {
	rowBytes := p.length * p.elemSize
	var rows []byte
	if rowBytes > 0 {
		rows = make([]byte, rowBytes)
		copy(rows, p.mem.buf[p.rowsOff:p.rowsOff+rowBytes])
	}
	return attemptPoolSnap{
		pool:      p,
		length:    p.length,
		slots:     append([]poolSlot(nil), p.slots...),
		rowToSlot: append([]uint32(nil), p.rowToSlot...),
		freeStack: append([]uint32(nil), p.freeStack...),
		rows:      rows,
	}
}

func (s *attemptPoolSnap) restore() {
	p := s.pool
	p.raiseLowGen()
	p.length = s.length
	p.slots = s.slots
	p.rowToSlot = s.rowToSlot
	p.freeStack = s.freeStack
	if len(s.rows) > 0 {
		copy(p.mem.buf[p.rowsOff:p.rowsOff+int64(len(s.rows))], s.rows)
	}
}

type savedPlaceSnapshot struct {
	pools []savedPoolMeta
	bytes []byte
}

type attemptSnapKind uint8

const (
	snapBytes attemptSnapKind = iota
	snapList
	snapPool
	snapPoolStruct
	snapMap
	snapSaves
	snapArena
)

type attemptSnapshot struct {
	kind attemptSnapKind

	// snapBytes: value, []E, soa []E
	mem   *memObj
	off   int64
	bytes []byte

	// snapList
	list   *listHeader
	length int64

	// snapPool / snapPoolStruct
	ps    *poolStructObj
	pools []attemptPoolSnap

	// snapMap
	m           *mapObj
	keyBytes    []byte
	valBytes    []byte
	indexScalar map[uint64]int64
	indexHandle map[[12]byte]int64

	// snapSaves
	saves       *savesObj
	savedPlaces map[int64]savedPlaceSnapshot

	// snapArena
	arena      *arenaObj
	arenaUsed  int64
	arenaMem   *memObj
	memsLen    int
	allocCount uint64
}

func (s *attemptSnapshot) restore() {
	switch s.kind {
	case snapBytes:
		if len(s.bytes) > 0 {
			copy(s.mem.buf[s.off:s.off+int64(len(s.bytes))], s.bytes)
		}
	case snapList:
		s.list.length = s.length
		if len(s.bytes) > 0 {
			copy(s.list.mem.buf[s.list.off:s.list.off+int64(len(s.bytes))], s.bytes)
		}
	case snapPool:
		s.pools[0].restore()
	case snapPoolStruct:
		for i := range s.pools {
			s.pools[i].restore()
		}
		if len(s.bytes) > 0 {
			copy(s.ps.mem.buf, s.bytes)
		}
	case snapMap:
		m := s.m
		m.length = s.length
		if len(s.keyBytes) > 0 {
			copy(m.mem.buf[m.keysOff:m.keysOff+int64(len(s.keyBytes))], s.keyBytes)
		}
		if len(s.valBytes) > 0 {
			copy(m.mem.buf[m.valsOff:m.valsOff+int64(len(s.valBytes))], s.valBytes)
		}
		m.indexScalar = s.indexScalar
		m.indexHandle = s.indexHandle
		m.version++
	case snapSaves:
		sv := s.saves
		if len(s.savedPlaces) == 0 {
			sv.places = nil
		} else {
			sv.places = make(map[int64]*savedPlace, len(s.savedPlaces))
			for idx, sp := range s.savedPlaces {
				base := sv.placeOff(idx)
				copy(sv.mem.buf[base:base+int64(len(sp.bytes))], sp.bytes)
				sv.places[idx] = &savedPlace{pools: sp.pools}
			}
		}
	case snapArena:
		ar := s.arena
		ar.attemptDepth--
		ar.used = s.arenaUsed
		for _, m := range ar.mems[s.memsLen:] {
			m.discarded = true
			m.buf = nil
		}
		ar.mems = truncate(ar.mems, s.memsLen)
		ar.mem = s.arenaMem
	default:
		panic(fmt.Sprintf("unexpected attemptSnapKind %d", s.kind))
	}
}

func newArenaAttemptSnap(a *arenaObj) attemptSnapshot {
	return attemptSnapshot{
		kind:       snapArena,
		arena:      a,
		arenaUsed:  a.used,
		arenaMem:   a.mem,
		memsLen:    len(a.mems),
		allocCount: a.allocCount,
	}
}

func (s *attemptSnapshot) activateArena() {
	if s.kind != snapArena {
		return
	}
	ar := s.arena
	ar.attemptDepth++
	newMem := &memObj{arena: ar, buf: ar.mem.buf}
	ar.mems = append(ar.mems, newMem)
	ar.mem = newMem
}

func (s *attemptSnapshot) finishKept() {
	if s.kind != snapArena {
		return
	}
	ar := s.arena
	ar.attemptDepth--
	if ar.allocCount == s.allocCount {
		ar.mems = truncate(ar.mems, s.memsLen)
		ar.mem = s.arenaMem
	} else if ar.attemptDepth == 0 {
		clear(ar.mems)
		ar.mems = ar.mems[:0]
	}
}

func copyBytes(src []byte) []byte {
	if len(src) == 0 {
		return nil
	}
	dst := make([]byte, len(src))
	copy(dst, src)
	return dst
}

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

	// 34.3 steps 2-3: compute exact room and check capacity of a.
	start := roundUp(ar.used, 8)
	if start > ar.capacity {
		stopf("R0503", ins.extra.pos, "arena out of space")
	}
	avail := uint64(ar.capacity - start)
	var room uint64
	addPart := func(n uint64) bool {
		if n > avail {
			return false
		}
		r := (n + 7) &^ 7
		if r > avail-room {
			return false
		}
		room += r
		return true
	}
	addMul := func(count, size int64) bool {
		hi, lo := bits.Mul64(uint64(count), uint64(size))
		if hi != 0 {
			return false
		}
		return addPart(lo)
	}

	slotArgs := ev.callArgs[slotBase:]
	var snaps []attemptSnapshot
	slotIdx := 0
	for i, p := range fn.Params {
		pt := fn.ParamTypes[i]
		isScalarVal := (p.Mode == ModeNone || p.Mode == ModeMove) && pt.storage() == storeScalar
		if isScalarVal {
			continue
		}
		slot := slotArgs[slotIdx]
		slotIdx++
		if p.Mode != ModeMut {
			continue
		}
		switch pt.Kind {
		case TySlice:
			sv := slot.ref.(*sliceView)
			checkArena(sv.mem)
			if !addMul(sv.length, sv.elemType.Size) {
				stopf("R0503", ins.extra.pos, "arena out of space")
			}
			nBytes := sv.length * sv.elemType.Size
			snaps = append(snaps, attemptSnapshot{
				kind:  snapBytes,
				mem:   sv.mem,
				off:   sv.off,
				bytes: copyBytes(sv.mem.buf[sv.off : sv.off+nBytes]),
			})
		case TySoaSlice:
			sv := slot.ref.(*soaSliceView)
			checkArena(sv.mem)
			if !addPart(uint64(sv.totalSize)) {
				stopf("R0503", ins.extra.pos, "arena out of space")
			}
			snaps = append(snaps, attemptSnapshot{
				kind:  snapBytes,
				mem:   sv.mem,
				off:   sv.off,
				bytes: copyBytes(sv.mem.buf[sv.off : sv.off+sv.totalSize]),
			})
		case TyList:
			lh := slot.ref.(*listHeader)
			checkArena(lh.mem)
			if !addPart(24) || !addMul(lh.capacity, lh.elemType.Size) {
				stopf("R0503", ins.extra.pos, "arena out of space")
			}
			nBytes := lh.length * lh.elemType.Size
			snaps = append(snaps, attemptSnapshot{
				kind:   snapList,
				list:   lh,
				length: lh.length,
				bytes:  copyBytes(lh.mem.buf[lh.off : lh.off+nBytes]),
			})
		case TyPool:
			po := slot.ref.(*poolObj)
			checkPool(po)
			if !addPart(uint64(savesPlaceSize(pt, []*poolObj{po}))) {
				stopf("R0503", ins.extra.pos, "arena out of space")
			}
			snaps = append(snaps, attemptSnapshot{
				kind:  snapPool,
				pools: []attemptPoolSnap{takeAttemptPoolSnap(po)},
			})
		case TyMap:
			m := slot.ref.(*mapObj)
			checkMap(m)
			if !addPart(uint64(pt.Size)) ||
				!addPart(mapTableBytes(m.capacity)) ||
				!addMul(m.capacity, m.keyType.Size) ||
				!addMul(m.capacity, m.valType.Size) {
				stopf("R0503", ins.extra.pos, "arena out of space")
			}
			var idxScalar map[uint64]int64
			if len(m.indexScalar) > 0 {
				idxScalar = make(map[uint64]int64, len(m.indexScalar))
				for k, v := range m.indexScalar {
					idxScalar[k] = v
				}
			}
			var idxHandle map[[12]byte]int64
			if len(m.indexHandle) > 0 {
				idxHandle = make(map[[12]byte]int64, len(m.indexHandle))
				for k, v := range m.indexHandle {
					idxHandle[k] = v
				}
			}
			snaps = append(snaps, attemptSnapshot{
				kind:        snapMap,
				m:           m,
				length:      m.length,
				keyBytes:    copyBytes(m.mem.buf[m.keysOff : m.keysOff+m.length*m.keyType.Size]),
				valBytes:    copyBytes(m.mem.buf[m.valsOff : m.valsOff+m.length*m.valType.Size]),
				indexScalar: idxScalar,
				indexHandle: idxHandle,
			})
		case TySaves:
			sv := slot.ref.(*savesObj)
			checkSaves(sv)
			if !addPart(32) || !addMul(sv.count, sv.layout.placeSize) {
				stopf("R0503", ins.extra.pos, "arena out of space")
			}
			var places map[int64]savedPlaceSnapshot
			if len(sv.places) > 0 {
				places = make(map[int64]savedPlaceSnapshot, len(sv.places))
				for idx, sp := range sv.places {
					if sp == nil {
						continue
					}
					meta := make([]savedPoolMeta, len(sp.pools))
					for j, pm := range sp.pools {
						meta[j] = savedPoolMeta{
							length:    pm.length,
							slots:     append([]poolSlot(nil), pm.slots...),
							rowToSlot: append([]uint32(nil), pm.rowToSlot...),
							freeStack: append([]uint32(nil), pm.freeStack...),
						}
					}
					base := sv.placeOff(idx)
					places[idx] = savedPlaceSnapshot{
						pools: meta,
						bytes: copyBytes(sv.mem.buf[base : base+sv.layout.placeSize]),
					}
				}
			}
			snaps = append(snaps, attemptSnapshot{
				kind:        snapSaves,
				saves:       sv,
				savedPlaces: places,
			})
		case TyArena:
			targetAr := slot.ref.(*arenaObj)
			checkArenaObj(targetAr)
			if !addPart(8) {
				stopf("R0503", ins.extra.pos, "arena out of space")
			}
			snaps = append(snaps, newArenaAttemptSnap(targetAr))
		case TyStruct:
			if pt.IsPoolStruct {
				ps, pools := ev.extractWorldPools(pt, slot.ref)
				if !addPart(uint64(savesPlaceSize(pt, pools))) {
					stopf("R0503", ins.extra.pos, "arena out of space")
				}
				poolSnaps := make([]attemptPoolSnap, len(pools))
				for j, po := range pools {
					poolSnaps[j] = takeAttemptPoolSnap(po)
				}
				snaps = append(snaps, attemptSnapshot{
					kind:  snapPoolStruct,
					ps:    ps,
					pools: poolSnaps,
					bytes: copyBytes(ps.mem.buf),
				})
				break
			}
			if !addPart(uint64(pt.Size)) {
				stopf("R0503", ins.extra.pos, "arena out of space")
			}
			snaps = append(snaps, attemptSnapshot{
				kind:  snapBytes,
				mem:   slot.mem,
				off:   slot.off,
				bytes: copyBytes(slot.mem.buf[slot.off : slot.off+pt.Size]),
			})
		default:
			if !addPart(uint64(pt.Size)) {
				stopf("R0503", ins.extra.pos, "arena out of space")
			}
			snaps = append(snaps, attemptSnapshot{
				kind:  snapBytes,
				mem:   slot.mem,
				off:   slot.off,
				bytes: copyBytes(slot.mem.buf[slot.off : slot.off+pt.Size]),
			})
		}
	}

	// Activate arena snapshots (creating fresh memObjs for invalid-memory watch)
	// only after all R0503 checks have succeeded.
	for i := range snaps {
		snaps[i].activateArena()
	}

	// Remove the attempt's arena slot from ev.callArgs while keeping f's slot args on top.
	copy(ev.callArgs[arenaSlotIdx:], ev.callArgs[slotBase:])
	ev.callArgs = truncate(ev.callArgs, len(ev.callArgs)-1)

	oldUsed := ar.used
	ar.used = start + int64(room)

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
	if ev.stackUsed+fn.FrameCost > StackBudget {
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
	for i := range a.snaps {
		a.snaps[i].restore()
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
	retVal := ev.popOp()
	resTyp := a.fn.ReturnType
	discard := false
	if resTyp.Kind == TyResult && caseTag(resTyp, retVal.bytes()) == 1 {
		discard = true
	} else if resTyp.Kind == TyOption && caseTag(resTyp, retVal.bytes()) == 0 {
		discard = true
	}
	if discard {
		for i := range a.snaps {
			a.snaps[i].restore()
		}
	} else {
		for i := range a.snaps {
			a.snaps[i].finishKept()
		}
	}
	a.ar.used = a.oldUsed
	ev.pushOp(makeCase(a.resultTyp, 0, retVal))
}
