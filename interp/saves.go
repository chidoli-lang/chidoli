package interp

import (
	"fmt"
)

// savesPlaceLayout is the layout of one place in a Saves[T] (32.3), used by
// allocation, save, restore, and borrow tracking.
type savesPlaceLayout struct {
	placeSize int64   // total byte size of one place, always a multiple of 8
	rowsOff   []int64 // offset of each pool's rows within a place
}

func computeSavesPlaceLayout(typ *Type, pools []*poolObj) savesPlaceLayout {
	cur := roundUp(typ.Size, 8)
	rowsOff := make([]int64, len(pools))
	for i, p := range pools {
		cur += roundUp(p.capacity*12, 8)
		rowsOff[i] = cur
		cur += roundUp(p.capacity*p.elemSize, 8)
	}
	return savesPlaceLayout{
		placeSize: cur,
		rowsOff:   rowsOff,
	}
}

func savesPlaceSize(typ *Type, pools []*poolObj) int64 {
	cur := roundUp(typ.Size, 8)
	for _, p := range pools {
		cur += roundUp(p.capacity*12, 8)
		cur += roundUp(p.capacity*p.elemSize, 8)
	}
	return cur
}

func copySliceReuse[T any](dst, src []T) []T {
	if len(src) == 0 {
		return dst[:0]
	}
	if cap(dst) < len(src) {
		dst = make([]T, len(src))
	} else {
		dst = dst[:len(src)]
	}
	copy(dst, src)
	return dst
}

type savedPoolMeta struct {
	length    int64
	slots     []poolSlot
	rowToSlot []uint32
	freeStack []uint32
}

type savedPlace struct {
	pools []savedPoolMeta
}

type savesObj struct {
	mem      *memObj
	off      int64
	elemType *Type
	count    int64
	layout   savesPlaceLayout
	poolIDs  []uint32
	places   map[int64]*savedPlace
}

func checkSaves(s *savesObj) {
	if s == nil {
		internalf("access through uninitialized saves")
	}
	checkArena(s.mem)
}

func (ev *evaluator) unpackWorld(typ *Type, ref any) (ps *poolStructObj, single *poolObj, n int) {
	switch typ.Kind {
	case TyPool:
		p, _ := ref.(*poolObj)
		checkPool(p)
		return nil, p, 1
	case TyStruct:
		ps, _ := ref.(*poolStructObj)
		checkPoolStruct(ps, &ev.poolFieldVisits)
		return ps, nil, ps.poolCount()
	default:
		panic(fmt.Sprintf("unexpected saves target type kind %d", typ.Kind))
	}
}

func (ev *evaluator) extractWorldPools(typ *Type, ref any) (*poolStructObj, []*poolObj) {
	ps, single, n := ev.unpackWorld(typ, ref)
	if ps == nil {
		return nil, []*poolObj{single}
	}
	pools := make([]*poolObj, n)
	for i := range n {
		pools[i] = ps.poolAt(i)
	}
	return ps, pools
}

func (ev *evaluator) allocSaves(ar *arenaObj, elemTyp *Type, worldRef any, n int64, pos Pos) *savesObj {
	if n <= 0 {
		ev.unpackWorld(elemTyp, worldRef)
		starts := ev.reserveArena(ar, n, "negative saves count", pos,
			arenaRange{align: 8, elem: 0},
		)
		return &savesObj{
			mem:      ar.mem,
			off:      starts[0],
			elemType: elemTyp,
		}
	}
	_, pools := ev.extractWorldPools(elemTyp, worldRef)
	layout := computeSavesPlaceLayout(elemTyp, pools)
	starts := ev.reserveArena(ar, n, "negative saves count", pos,
		arenaRange{align: 8, elem: layout.placeSize},
	)
	ids := make([]uint32, len(pools))
	for i, p := range pools {
		ids[i] = p.id
	}
	s := &savesObj{
		mem:      ar.mem,
		off:      starts[0],
		elemType: elemTyp,
		count:    n,
		layout:   layout,
		poolIDs:  ids,
	}
	ar.saves = appendWeak(ar.saves, s)
	return s
}

func (s *savesObj) placeOff(idx int64) int64 {
	return s.off + idx*s.layout.placeSize
}

func (s *savesObj) checkWorldIDs(ps *poolStructObj, single *poolObj, n int, pos Pos) {
	if n != len(s.poolIDs) {
		stopf("R0510", pos, "world does not match saves")
	}
	for i := range n {
		p := single
		if ps != nil {
			p = ps.poolAt(i)
		}
		if p.id != s.poolIDs[i] {
			stopf("R0510", pos, "world does not match saves")
		}
	}
}

func (ev *evaluator) saveWorld(s *savesObj, iv Value, signed bool, worldRef any, pos Pos) {
	checkSaves(s)
	ps, single, n := ev.unpackWorld(s.elemType, worldRef)
	idx := checkIndex(iv, signed, s.count, pos)
	s.checkWorldIDs(ps, single, n, pos)

	base := s.placeOff(idx)
	if ps != nil {
		copy(s.mem.buf[base:base+int64(len(ps.mem.buf))], ps.mem.buf)
	}
	if s.places == nil {
		s.places = make(map[int64]*savedPlace)
	}
	place := s.places[idx]
	if place == nil {
		place = &savedPlace{pools: make([]savedPoolMeta, n)}
		s.places[idx] = place
	}
	for i := range n {
		p := single
		if ps != nil {
			p = ps.poolAt(i)
		}
		rowsOff := s.layout.rowsOff[i]
		rowBytes := p.length * p.elemSize
		if rowBytes > 0 {
			copy(s.mem.buf[base+rowsOff:base+rowsOff+rowBytes], p.mem.buf[p.rowsOff:p.rowsOff+rowBytes])
		}
		m := &place.pools[i]
		m.length = p.length
		m.slots = copySliceReuse(m.slots, p.slots)
		m.rowToSlot = copySliceReuse(m.rowToSlot, p.rowToSlot)
		m.freeStack = copySliceReuse(m.freeStack, p.freeStack)
	}
}

func (ev *evaluator) restoreWorld(worldRef any, s *savesObj, iv Value, signed bool, pos Pos) {
	checkSaves(s)
	ps, single, n := ev.unpackWorld(s.elemType, worldRef)
	idx := checkIndex(iv, signed, s.count, pos)
	s.checkWorldIDs(ps, single, n, pos)

	saved := s.places[idx]
	if saved == nil {
		stopf("R0509", pos, "restore from empty save place")
	}

	// Update each pool's lowest generation before restoring its state (32.4, 32.7).
	for i := range n {
		p := single
		if ps != nil {
			p = ps.poolAt(i)
		}
		p.raiseLowGen()
	}

	base := s.placeOff(idx)
	if ps != nil {
		copy(ps.mem.buf, s.mem.buf[base:base+int64(len(ps.mem.buf))])
	}
	for i := range n {
		p := single
		if ps != nil {
			p = ps.poolAt(i)
		}
		rowsOff := s.layout.rowsOff[i]
		m := &saved.pools[i]
		rowBytes := m.length * p.elemSize
		if rowBytes > 0 {
			copy(p.mem.buf[p.rowsOff:p.rowsOff+rowBytes], s.mem.buf[base+rowsOff:base+rowsOff+rowBytes])
		}
		p.length = m.length
		p.slots = copySliceReuse(p.slots, m.slots)
		p.rowToSlot = copySliceReuse(p.rowToSlot, m.rowToSlot)
		p.freeStack = copySliceReuse(p.freeStack, m.freeStack)
	}
}
