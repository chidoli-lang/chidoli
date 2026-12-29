package interp

import (
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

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
	ps        *poolStructObj
	pools     []*poolObj
	poolSnaps []savedPoolMeta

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
		s.poolSnaps[0].restore(s.pools[0], nil)
	case snapPoolStruct:
		for i := range s.poolSnaps {
			s.poolSnaps[i].restore(s.pools[i], nil)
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

type roomSum struct {
	total    uint64
	overflow bool
}

func (r *roomSum) addPart(n uint64) {
	if r.overflow {
		return
	}
	if n > math.MaxUint64-7 {
		r.overflow = true
		return
	}
	rounded := (n + 7) &^ 7
	sum, carry := bits.Add64(r.total, rounded, 0)
	if carry != 0 {
		r.overflow = true
		return
	}
	r.total = sum
}

func (r *roomSum) addMul(count, size int64) {
	if r.overflow {
		return
	}
	if count < 0 || size < 0 {
		r.overflow = true
		return
	}
	hi, lo := bits.Mul64(uint64(count), uint64(size))
	if hi != 0 {
		r.overflow = true
		return
	}
	r.addPart(lo)
}

func (r *roomSum) addRoom(other roomSum) {
	if r.overflow || other.overflow {
		r.overflow = true
		return
	}
	sum, carry := bits.Add64(r.total, other.total, 0)
	if carry != 0 {
		r.overflow = true
		return
	}
	r.total = sum
}

// attemptArgRoom validates one mut argument of f and computes its room per the
// table of 34.3, keeping exact arithmetic so overflow never wraps to a small room.
func (ev *evaluator) attemptArgRoom(pt *Type, slot localSlot) roomSum {
	var r roomSum
	switch pt.Kind {
	case TySlice:
		sv := slot.ref.(*sliceView)
		checkArena(sv.mem)
		r.addMul(sv.length, sv.elemType.Size)
	case TySoaSlice:
		sv := slot.ref.(*soaSliceView)
		checkArena(sv.mem)
		r.addPart(uint64(sv.totalSize))
	case TyList:
		lh := slot.ref.(*listHeader)
		checkArena(lh.mem)
		r.addPart(24)
		r.addMul(lh.capacity, lh.elemType.Size)
	case TyPool:
		po := slot.ref.(*poolObj)
		checkPool(po)
		r.addPart(uint64(computeSavesPlaceLayout(pt, []*poolObj{po}).placeSize))
	case TyMap:
		m := slot.ref.(*mapObj)
		checkMap(m)
		r.addPart(uint64(pt.Size))
		r.addPart(mapTableBytes(m.capacity))
		r.addMul(m.capacity, m.keyType.Size)
		r.addMul(m.capacity, m.valType.Size)
	case TySaves:
		sv := slot.ref.(*savesObj)
		checkSaves(sv)
		r.addPart(32)
		r.addMul(sv.count, sv.layout.placeSize)
	case TyArena:
		targetAr := slot.ref.(*arenaObj)
		checkArenaObj(targetAr)
		r.addPart(8)
	case TyStruct:
		if pt.IsPoolStruct {
			_, pools := ev.extractWorldPools(pt, slot.ref)
			r.addPart(uint64(computeSavesPlaceLayout(pt, pools).placeSize))
			break
		}
		r.addPart(uint64(pt.Size))
	default:
		r.addPart(uint64(pt.Size))
	}
	return r
}

// snapshotAttemptArg makes the snapshot of one validated mut argument of f
// (34.3 step 4, 34.5).
func snapshotAttemptArg(pt *Type, slot localSlot) attemptSnapshot {
	switch pt.Kind {
	case TySlice:
		sv := slot.ref.(*sliceView)
		nBytes := sv.length * sv.elemType.Size
		return attemptSnapshot{
			kind:  snapBytes,
			mem:   sv.mem,
			off:   sv.off,
			bytes: copyBytes(sv.mem.buf[sv.off : sv.off+nBytes]),
		}
	case TySoaSlice:
		sv := slot.ref.(*soaSliceView)
		return attemptSnapshot{
			kind:  snapBytes,
			mem:   sv.mem,
			off:   sv.off,
			bytes: copyBytes(sv.mem.buf[sv.off : sv.off+sv.totalSize]),
		}
	case TyList:
		lh := slot.ref.(*listHeader)
		nBytes := lh.length * lh.elemType.Size
		return attemptSnapshot{
			kind:   snapList,
			list:   lh,
			length: lh.length,
			bytes:  copyBytes(lh.mem.buf[lh.off : lh.off+nBytes]),
		}
	case TyPool:
		po := slot.ref.(*poolObj)
		var state savedPoolMeta
		state.save(po, nil)
		return attemptSnapshot{
			kind:      snapPool,
			pools:     []*poolObj{po},
			poolSnaps: []savedPoolMeta{state},
		}
	case TyMap:
		m := slot.ref.(*mapObj)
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
		return attemptSnapshot{
			kind:        snapMap,
			m:           m,
			length:      m.length,
			keyBytes:    copyBytes(m.mem.buf[m.keysOff : m.keysOff+m.length*m.keyType.Size]),
			valBytes:    copyBytes(m.mem.buf[m.valsOff : m.valsOff+m.length*m.valType.Size]),
			indexScalar: idxScalar,
			indexHandle: idxHandle,
		}
	case TySaves:
		sv := slot.ref.(*savesObj)
		var places map[int64]savedPlaceSnapshot
		if len(sv.places) > 0 {
			places = make(map[int64]savedPlaceSnapshot, len(sv.places))
			for idx, sp := range sv.places {
				if sp == nil {
					continue
				}
				meta := make([]savedPoolMeta, len(sp.pools))
				for j := range sp.pools {
					meta[j] = sp.pools[j].clone()
				}
				base := sv.placeOff(idx)
				places[idx] = savedPlaceSnapshot{
					pools: meta,
					bytes: copyBytes(sv.mem.buf[base : base+sv.layout.placeSize]),
				}
			}
		}
		return attemptSnapshot{
			kind:        snapSaves,
			saves:       sv,
			savedPlaces: places,
		}
	case TyArena:
		snap := newArenaAttemptSnap(slot.ref.(*arenaObj))
		snap.activateArena()
		return snap
	case TyStruct:
		if pt.IsPoolStruct {
			ps := slot.ref.(*poolStructObj)
			n := ps.poolCount()
			pools := make([]*poolObj, n)
			poolSnaps := make([]savedPoolMeta, n)
			for j := range n {
				po := ps.poolAt(j)
				pools[j] = po
				poolSnaps[j].save(po, nil)
			}
			return attemptSnapshot{
				kind:      snapPoolStruct,
				ps:        ps,
				pools:     pools,
				poolSnaps: poolSnaps,
				bytes:     copyBytes(ps.mem.buf),
			}
		}
		return attemptSnapshot{
			kind:  snapBytes,
			mem:   slot.mem,
			off:   slot.off,
			bytes: copyBytes(slot.mem.buf[slot.off : slot.off+pt.Size]),
		}
	default:
		return attemptSnapshot{
			kind:  snapBytes,
			mem:   slot.mem,
			off:   slot.off,
			bytes: copyBytes(slot.mem.buf[slot.off : slot.off+pt.Size]),
		}
	}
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
