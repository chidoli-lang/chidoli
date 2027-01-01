package interp

import (
	"math"
	"math/bits"
)

type attemptSnapshot interface {
	restore()
	finishKept()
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

func copyBytes(src []byte) []byte {
	if len(src) == 0 {
		return nil
	}
	dst := make([]byte, len(src))
	copy(dst, src)
	return dst
}

// attemptArgRoom validates one mut argument of f and computes its room per the
// table of 34.3, keeping exact arithmetic so overflow never wraps to a small room.
func (ev *evaluator) attemptArgRoom(pt *Type, slot localSlot) roomSum {
	switch pt.Kind {
	case TySlice:
		return sliceArgRoom(slot)
	case TySoaSlice:
		return soaSliceArgRoom(slot)
	case TyList:
		return listArgRoom(slot)
	case TyPool:
		return ev.poolArgRoom(pt, slot)
	case TyMap:
		return mapArgRoom(pt, slot)
	case TySaves:
		return savesArgRoom(slot)
	case TyArena:
		return arenaArgRoom(slot)
	case TyStruct:
		if pt.IsPoolStruct {
			return ev.poolArgRoom(pt, slot)
		}
		return valueArgRoom(pt)
	default:
		return valueArgRoom(pt)
	}
}

// snapshotAttemptArg makes the snapshot of one validated mut argument of f
// (34.3 step 4, 34.5).
func snapshotAttemptArg(pt *Type, slot localSlot) attemptSnapshot {
	switch pt.Kind {
	case TySlice:
		return snapshotSliceArg(slot)
	case TySoaSlice:
		return snapshotSoaSliceArg(slot)
	case TyList:
		return snapshotListArg(slot)
	case TyPool:
		return snapshotPoolArg(slot)
	case TyMap:
		return snapshotMapArg(slot)
	case TySaves:
		return snapshotSavesArg(slot)
	case TyArena:
		return snapshotArenaArg(slot)
	case TyStruct:
		if pt.IsPoolStruct {
			return snapshotPoolStructArg(slot)
		}
		return snapshotValueArg(pt, slot)
	default:
		return snapshotValueArg(pt, slot)
	}
}

// Value, []E and soa []E snapshots.

type bytesSnap struct {
	mem   *memObj
	off   int64
	bytes []byte
}

func valueArgRoom(pt *Type) roomSum {
	var r roomSum
	r.addPart(uint64(pt.Size))
	return r
}

func snapshotValueArg(pt *Type, slot localSlot) attemptSnapshot {
	return &bytesSnap{
		mem:   slot.mem,
		off:   slot.off,
		bytes: copyBytes(slot.mem.buf[slot.off : slot.off+pt.Size]),
	}
}

func sliceArgRoom(slot localSlot) roomSum {
	sv := slot.ref.(*sliceView)
	checkArena(sv.mem)
	var r roomSum
	r.addMul(sv.length, sv.elemType.Size)
	return r
}

func snapshotSliceArg(slot localSlot) attemptSnapshot {
	sv := slot.ref.(*sliceView)
	nBytes := sv.length * sv.elemType.Size
	return &bytesSnap{
		mem:   sv.mem,
		off:   sv.off,
		bytes: copyBytes(sv.mem.buf[sv.off : sv.off+nBytes]),
	}
}

func soaSliceArgRoom(slot localSlot) roomSum {
	sv := slot.ref.(*soaSliceView)
	checkArena(sv.mem)
	var r roomSum
	r.addPart(uint64(sv.totalSize))
	return r
}

func snapshotSoaSliceArg(slot localSlot) attemptSnapshot {
	sv := slot.ref.(*soaSliceView)
	return &bytesSnap{
		mem:   sv.mem,
		off:   sv.off,
		bytes: copyBytes(sv.mem.buf[sv.off : sv.off+sv.totalSize]),
	}
}

func (s *bytesSnap) restore() {
	if len(s.bytes) > 0 {
		copy(s.mem.buf[s.off:s.off+int64(len(s.bytes))], s.bytes)
	}
}

func (s *bytesSnap) finishKept() {}

// List[E] snapshots.

type listSnap struct {
	list   *listHeader
	length int64
	bytes  []byte
}

func listArgRoom(slot localSlot) roomSum {
	lh := slot.ref.(*listHeader)
	checkArena(lh.mem)
	var r roomSum
	r.addPart(24)
	r.addMul(lh.capacity, lh.elemType.Size)
	return r
}

func snapshotListArg(slot localSlot) attemptSnapshot {
	lh := slot.ref.(*listHeader)
	nBytes := lh.length * lh.elemType.Size
	return &listSnap{
		list:   lh,
		length: lh.length,
		bytes:  copyBytes(lh.mem.buf[lh.off : lh.off+nBytes]),
	}
}

func (s *listSnap) restore() {
	s.list.length = s.length
	if len(s.bytes) > 0 {
		copy(s.list.mem.buf[s.list.off:s.list.off+int64(len(s.bytes))], s.bytes)
	}
}

func (s *listSnap) finishKept() {}

// Pool[E] and pool struct snapshots.

type poolSnap struct {
	ps         *poolStructObj
	pools      []*poolObj
	poolSnaps  []savedPoolMeta
	listSnaps  []listSnap
	sliceSnaps []bytesSnap
	bytes      []byte
}

func (ev *evaluator) poolArgRoom(pt *Type, slot localSlot) roomSum {
	pools, lists, slices := ev.extractWorldParts(pt, slot.ref)
	var r roomSum
	r.addPart(uint64(pt.Size))
	for _, p := range pools {
		r.addMul(p.capacity, 12)
		r.addMul(p.capacity, p.elemSize)
	}
	for _, lh := range lists {
		r.addMul(lh.capacity, lh.elemType.Size)
	}
	for _, sv := range slices {
		r.addMul(sv.length, sv.elemType.Size)
	}
	return r
}

func snapshotPoolArg(slot localSlot) attemptSnapshot {
	po := slot.ref.(*poolObj)
	var state savedPoolMeta
	state.save(po, nil)
	return &poolSnap{
		pools:     []*poolObj{po},
		poolSnaps: []savedPoolMeta{state},
	}
}

func snapshotPoolStructArg(slot localSlot) attemptSnapshot {
	ps := slot.ref.(*poolStructObj)
	n := ps.poolCount()
	pools := make([]*poolObj, n)
	poolSnaps := make([]savedPoolMeta, n)
	for j := range n {
		po := ps.poolAt(j)
		pools[j] = po
		poolSnaps[j].save(po, nil)
	}
	listSnaps := make([]listSnap, ps.listCount())
	for j := range listSnaps {
		lh := ps.listAt(j)
		nBytes := lh.length * lh.elemType.Size
		listSnaps[j] = listSnap{
			list:   lh,
			length: lh.length,
			bytes:  copyBytes(lh.mem.buf[lh.off : lh.off+nBytes]),
		}
	}
	sliceSnaps := make([]bytesSnap, ps.sliceCount())
	for j := range sliceSnaps {
		sv := ps.sliceAt(j)
		nBytes := sv.length * sv.elemType.Size
		sliceSnaps[j] = bytesSnap{
			mem:   sv.mem,
			off:   sv.off,
			bytes: copyBytes(sv.mem.buf[sv.off : sv.off+nBytes]),
		}
	}
	return &poolSnap{
		ps:         ps,
		pools:      pools,
		poolSnaps:  poolSnaps,
		listSnaps:  listSnaps,
		sliceSnaps: sliceSnaps,
		bytes:      copyBytes(ps.mem.buf),
	}
}

func (s *poolSnap) restore() {
	for i := range s.poolSnaps {
		s.poolSnaps[i].restore(s.pools[i], nil)
	}
	for i := range s.listSnaps {
		s.listSnaps[i].restore()
	}
	for i := range s.sliceSnaps {
		s.sliceSnaps[i].restore()
	}
	if len(s.bytes) > 0 {
		copy(s.ps.mem.buf, s.bytes)
	}
}

func (s *poolSnap) finishKept() {}

// Map[K, V] snapshots.

type mapSnap struct {
	m           *mapObj
	length      int64
	keyBytes    []byte
	valBytes    []byte
	indexScalar map[uint64]int64
	indexHandle map[[12]byte]int64
}

func mapArgRoom(pt *Type, slot localSlot) roomSum {
	m := slot.ref.(*mapObj)
	checkMap(m)
	var r roomSum
	r.addPart(uint64(pt.Size))
	r.addPart(mapTableBytes(m.capacity))
	r.addMul(m.capacity, m.keyType.Size)
	r.addMul(m.capacity, m.valType.Size)
	return r
}

func snapshotMapArg(slot localSlot) attemptSnapshot {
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
	return &mapSnap{
		m:           m,
		length:      m.length,
		keyBytes:    copyBytes(m.mem.buf[m.keysOff : m.keysOff+m.length*m.keyType.Size]),
		valBytes:    copyBytes(m.mem.buf[m.valsOff : m.valsOff+m.length*m.valType.Size]),
		indexScalar: idxScalar,
		indexHandle: idxHandle,
	}
}

func (s *mapSnap) restore() {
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
}

func (s *mapSnap) finishKept() {}

// Saves[U] snapshots.

type savedPlaceSnapshot struct {
	pools       []savedPoolMeta
	listLens    []int64
	structBytes []byte
	poolRows    [][]byte
	listBytes   [][]byte
	sliceBytes  [][]byte
}

type savesSnap struct {
	saves       *savesObj
	savedPlaces map[int64]savedPlaceSnapshot
}

func savesArgRoom(slot localSlot) roomSum {
	sv := slot.ref.(*savesObj)
	checkSaves(sv)
	var r roomSum
	r.addPart(32)
	r.addMul(sv.count, sv.layout.placeSize)
	return r
}

func snapshotSavesArg(slot localSlot) attemptSnapshot {
	sv := slot.ref.(*savesObj)
	var places map[int64]savedPlaceSnapshot
	if len(sv.places) > 0 {
		places = make(map[int64]savedPlaceSnapshot, len(sv.places))
		isStruct := sv.elemType.Kind == TyStruct
		for idx, sp := range sv.places {
			if sp == nil {
				continue
			}
			base := sv.placeOff(idx)
			var structBytes []byte
			if isStruct {
				structBytes = copyBytes(sv.mem.buf[base : base+sv.elemType.Size])
			}
			meta := make([]savedPoolMeta, len(sp.pools))
			var poolRows [][]byte
			for j := range sp.pools {
				meta[j] = sp.pools[j].clone()
				rowBytes := sp.pools[j].length * sv.poolElemSize(j)
				if rowBytes > 0 {
					if poolRows == nil {
						poolRows = make([][]byte, len(sp.pools))
					}
					off := base + sv.layout.rowsOff[j]
					poolRows[j] = copyBytes(sv.mem.buf[off : off+rowBytes])
				}
			}
			var listLens []int64
			var listBytes [][]byte
			if len(sp.listLens) > 0 {
				listLens = append([]int64(nil), sp.listLens...)
				for j, n := range sp.listLens {
					nBytes := n * sv.listElemSize(j)
					if nBytes > 0 {
						if listBytes == nil {
							listBytes = make([][]byte, len(sp.listLens))
						}
						off := base + sv.layout.listOff[j]
						listBytes[j] = copyBytes(sv.mem.buf[off : off+nBytes])
					}
				}
			}
			var sliceBytes [][]byte
			for j, nBytes := range sv.layout.sliceSize {
				if nBytes > 0 {
					if sliceBytes == nil {
						sliceBytes = make([][]byte, len(sv.layout.sliceSize))
					}
					off := base + sv.layout.sliceOff[j]
					sliceBytes[j] = copyBytes(sv.mem.buf[off : off+nBytes])
				}
			}
			places[idx] = savedPlaceSnapshot{
				pools:       meta,
				listLens:    listLens,
				structBytes: structBytes,
				poolRows:    poolRows,
				listBytes:   listBytes,
				sliceBytes:  sliceBytes,
			}
		}
	}
	return &savesSnap{
		saves:       sv,
		savedPlaces: places,
	}
}

func (s *savesSnap) restore() {
	sv := s.saves
	if len(s.savedPlaces) == 0 {
		sv.places = nil
	} else {
		sv.places = make(map[int64]*savedPlace, len(s.savedPlaces))
		for idx, sp := range s.savedPlaces {
			base := sv.placeOff(idx)
			if len(sp.structBytes) > 0 {
				copy(sv.mem.buf[base:base+int64(len(sp.structBytes))], sp.structBytes)
			}
			for j, rowBytes := range sp.poolRows {
				if len(rowBytes) > 0 {
					off := base + sv.layout.rowsOff[j]
					copy(sv.mem.buf[off:off+int64(len(rowBytes))], rowBytes)
				}
			}
			for j, b := range sp.listBytes {
				if len(b) > 0 {
					off := base + sv.layout.listOff[j]
					copy(sv.mem.buf[off:off+int64(len(b))], b)
				}
			}
			for j, b := range sp.sliceBytes {
				if len(b) > 0 {
					off := base + sv.layout.sliceOff[j]
					copy(sv.mem.buf[off:off+int64(len(b))], b)
				}
			}
			sv.places[idx] = &savedPlace{
				pools:    sp.pools,
				listLens: sp.listLens,
			}
		}
	}
}

func (s *savesSnap) finishKept() {}

// Arena snapshots.

type arenaSnap struct {
	arena     *arenaObj
	arenaUsed int64
	arenaMem  *memObj
	ownMem    *memObj
}

func arenaArgRoom(slot localSlot) roomSum {
	targetAr := slot.ref.(*arenaObj)
	checkArenaObj(targetAr)
	var r roomSum
	r.addPart(8)
	return r
}

func newArenaAttemptSnap(a *arenaObj) *arenaSnap {
	return &arenaSnap{
		arena:     a,
		arenaUsed: a.used,
		arenaMem:  a.mem,
	}
}

func (s *arenaSnap) activateArena() {
	ar := s.arena
	ar.attemptDepth++
	s.ownMem = &memObj{arena: ar, parent: ar.mem, buf: ar.mem.buf}
	ar.mem = s.ownMem
}

func snapshotArenaArg(slot localSlot) attemptSnapshot {
	snap := newArenaAttemptSnap(slot.ref.(*arenaObj))
	snap.activateArena()
	return snap
}

func (s *arenaSnap) restore() {
	ar := s.arena
	ar.attemptDepth--
	ar.used = s.arenaUsed
	s.ownMem.discarded = true
	s.ownMem.buf = nil
	ar.mem = s.arenaMem
}

func (s *arenaSnap) finishKept() {
	ar := s.arena
	ar.attemptDepth--
	s.ownMem.kept = true
	ar.mem = s.arenaMem
}
