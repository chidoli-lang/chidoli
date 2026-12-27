package interp

import (
	"fmt"
	"math"
)

// savesPoolLayout describes the byte ranges of one pool within a single place
// of a Saves[T] (32.3).
type savesPoolLayout struct {
	fieldIdx int   // -1 when T is a Pool[E] itself; field index when T is a pool struct
	slotsOff int64 // offset of the slot table within a place
	rowsOff  int64 // offset of the rows within a place
	slotsLen int64 // capacity * 12
	rowsLen  int64 // capacity * elemSize
}

// savesPlaceLayout is the single layout definition of one place in a Saves[T]
// (32.3), used by allocation, save, restore, and borrow tracking.
type savesPlaceLayout struct {
	valueSize int64 // roundUp(T.Size, 8)
	placeSize int64 // total byte size of one place, always a multiple of 8
	pools     []savesPoolLayout
}

func computeSavesPlaceLayout(typ *Type, pools []*poolObj) savesPlaceLayout {
	cur := roundUp(typ.Size, 8)
	layout := savesPlaceLayout{
		valueSize: cur,
		pools:     make([]savesPoolLayout, len(pools)),
	}
	for i, p := range pools {
		fi := -1
		if typ.Kind == TyStruct {
			fi = typ.poolFieldIdx[i]
		}
		slotsOff := cur
		slotsLen := p.capacity * 12
		cur += roundUp(slotsLen, 8)
		rowsOff := cur
		rowsLen := p.capacity * p.elemSize
		cur += roundUp(rowsLen, 8)
		layout.pools[i] = savesPoolLayout{
			fieldIdx: fi,
			slotsOff: slotsOff,
			rowsOff:  rowsOff,
			slotsLen: slotsLen,
			rowsLen:  rowsLen,
		}
	}
	layout.placeSize = cur
	return layout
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

func (ev *evaluator) extractWorldPools(typ *Type, ref any) (*poolStructObj, []*poolObj) {
	switch typ.Kind {
	case TyPool:
		p, _ := ref.(*poolObj)
		checkPool(p)
		return nil, []*poolObj{p}
	case TyStruct:
		ps, _ := ref.(*poolStructObj)
		checkPoolStruct(ps, &ev.poolFieldVisits)
		n := ps.poolCount()
		pools := make([]*poolObj, n)
		for i := range n {
			pools[i] = ps.poolAt(i)
		}
		return ps, pools
	default:
		panic(fmt.Sprintf("unexpected saves target type kind %d", typ.Kind))
	}
}

func (ev *evaluator) allocSaves(ar *arenaObj, elemTyp *Type, worldRef any, n int64, pos Pos) *savesObj {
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
	if n > 0 {
		ar.saves = appendWeak(ar.saves, s)
	}
	return s
}

func (s *savesObj) placeOff(idx int64) int64 {
	return s.off + idx*s.layout.placeSize
}

func (s *savesObj) checkWorldIDs(pools []*poolObj, pos Pos) {
	if len(pools) != len(s.poolIDs) {
		stopf("R0510", pos, "world does not match saves")
	}
	for i, p := range pools {
		if p.id != s.poolIDs[i] {
			stopf("R0510", pos, "world does not match saves")
		}
	}
}

func (ev *evaluator) saveWorld(s *savesObj, iv Value, signed bool, worldRef any, pos Pos) {
	checkSaves(s)
	ps, pools := ev.extractWorldPools(s.elemType, worldRef)
	idx := checkIndex(iv, signed, s.count, pos)
	s.checkWorldIDs(pools, pos)

	base := s.placeOff(idx)
	if ps != nil {
		copy(s.mem.buf[base:base+int64(len(ps.mem.buf))], ps.mem.buf)
	}
	meta := make([]savedPoolMeta, len(pools))
	for i, p := range pools {
		pl := s.layout.pools[i]
		rowBytes := p.length * p.elemSize
		if rowBytes > 0 {
			copy(s.mem.buf[base+pl.rowsOff:base+pl.rowsOff+rowBytes], p.mem.buf[p.rowsOff:p.rowsOff+rowBytes])
		}
		meta[i] = savedPoolMeta{
			length:    p.length,
			slots:     append([]poolSlot(nil), p.slots...),
			rowToSlot: append([]uint32(nil), p.rowToSlot...),
			freeStack: append([]uint32(nil), p.freeStack...),
		}
	}
	if s.places == nil {
		s.places = make(map[int64]*savedPlace)
	}
	s.places[idx] = &savedPlace{pools: meta}
}

func (ev *evaluator) restoreWorld(worldRef any, s *savesObj, iv Value, signed bool, pos Pos) {
	checkSaves(s)
	ps, pools := ev.extractWorldPools(s.elemType, worldRef)
	idx := checkIndex(iv, signed, s.count, pos)
	s.checkWorldIDs(pools, pos)

	saved := s.places[idx]
	if saved == nil {
		stopf("R0509", pos, "restore from empty save place")
	}

	// Update each pool's lowest generation before restoring its state (32.4, 32.7).
	for _, p := range pools {
		low := p.lowGen
		for _, sl := range p.slots {
			g := sl.gen
			if sl.live && g < math.MaxUint32 {
				g++
			}
			if g > low {
				low = g
			}
		}
		p.lowGen = low
	}

	base := s.placeOff(idx)
	if ps != nil {
		copy(ps.mem.buf, s.mem.buf[base:base+int64(len(ps.mem.buf))])
	}
	for i, p := range pools {
		pl := s.layout.pools[i]
		m := saved.pools[i]
		rowBytes := m.length * p.elemSize
		if rowBytes > 0 {
			copy(p.mem.buf[p.rowsOff:p.rowsOff+rowBytes], s.mem.buf[base+pl.rowsOff:base+pl.rowsOff+rowBytes])
		}
		p.length = m.length
		p.slots = append([]poolSlot(nil), m.slots...)
		p.rowToSlot = append([]uint32(nil), m.rowToSlot...)
		p.freeStack = append([]uint32(nil), m.freeStack...)
	}
}
