package interp

import (
	"fmt"
	"math"
)

// savesPlaceLayout is the layout of one place in a Saves[T] (32.3, 38.5), used
// by allocation, save, restore, and borrow tracking.
type savesPlaceLayout struct {
	placeSize int64   // total byte size of one place, always a multiple of 8
	rowsOff   []int64 // offset of each pool's rows within a place
	listOff   []int64 // offset of each list field's elements within a place
	sliceOff  []int64 // offset of each slice field's elements within a place
	sliceSize []int64 // byte size of each slice field's elements
}

// managedPlaceSize computes the exact byte size of one Saves place (32.3,
// 38.5) and the attempt room of a Pool or managed struct argument (34.3,
// 38.6) without allocating offset tables. When layout is non-nil, it also
// records the offsets and slice byte sizes in layout.
func managedPlaceSize(typ *Type, ms *managedStructObj, single *poolObj, layout *savesPlaceLayout) roomSum {
	var r roomSum
	r.addPart(uint64(typ.Size))
	if ms == nil {
		if single == nil {
			internalf("nil pool in managedPlaceSize")
		}
		r.addMul(single.capacity, 12)
		if layout != nil {
			layout.rowsOff[0] = int64(r.total)
		}
		r.addMul(single.capacity, single.elemSize)
	} else {
		for i := range ms.poolCount() {
			p := ms.poolAt(i)
			if p == nil {
				internalf("nil pool field in managedPlaceSize")
			}
			r.addMul(p.capacity, 12)
			if layout != nil {
				layout.rowsOff[i] = int64(r.total)
			}
			r.addMul(p.capacity, p.elemSize)
		}
		for i := range ms.listCount() {
			lh := ms.listAt(i)
			if lh == nil {
				internalf("nil list field in managedPlaceSize")
			}
			if layout != nil {
				layout.listOff[i] = int64(r.total)
			}
			r.addMul(lh.capacity, lh.elemType.Size)
		}
		for i := range ms.sliceCount() {
			sv := ms.sliceAt(i)
			if sv == nil {
				internalf("nil slice field in managedPlaceSize")
			}
			if layout != nil {
				layout.sliceOff[i] = int64(r.total)
				layout.sliceSize[i] = sv.length * sv.elemType.Size
			}
			r.addMul(sv.length, sv.elemType.Size)
		}
	}
	if layout != nil {
		layout.placeSize = int64(r.total)
	}
	return r
}

func computeManagedPlaceLayout(typ *Type, ms *managedStructObj, single *poolObj) savesPlaceLayout {
	var layout savesPlaceLayout
	if ms == nil {
		layout.rowsOff = make([]int64, 1)
	} else {
		layout.rowsOff = make([]int64, ms.poolCount())
		layout.listOff = make([]int64, ms.listCount())
		layout.sliceOff = make([]int64, ms.sliceCount())
		layout.sliceSize = make([]int64, ms.sliceCount())
	}
	r := managedPlaceSize(typ, ms, single, &layout)
	if r.overflow || r.total > math.MaxInt64 {
		internalf("managed place size overflow")
	}
	return layout
}

type savedPlace struct {
	pools    []savedPoolMeta
	listLens []int64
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

func (ev *evaluator) unpackWorld(typ *Type, ref any) (ms *managedStructObj, single *poolObj, n int) {
	switch typ.Kind {
	case TyPool:
		p, _ := ref.(*poolObj)
		checkPool(p)
		return nil, p, 1
	case TyStruct:
		ms, _ := ref.(*managedStructObj)
		checkManagedStruct(ms, &ev.managedFieldVisits)
		return ms, nil, ms.poolCount()
	default:
		panic(fmt.Sprintf("unexpected saves target type kind %d", typ.Kind))
	}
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
	ms, single, nPools := ev.unpackWorld(elemTyp, worldRef)
	layout := computeManagedPlaceLayout(elemTyp, ms, single)
	starts := ev.reserveArena(ar, n, "negative saves count", pos,
		arenaRange{align: 8, elem: layout.placeSize},
	)
	ids := make([]uint32, nPools)
	for i := range nPools {
		p := single
		if ms != nil {
			p = ms.poolAt(i)
		}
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

func (s *savesObj) poolElemSize(i int) int64 {
	if s.elemType.Kind == TyPool {
		return s.elemType.Elem.Size
	}
	return s.elemType.Fields[s.elemType.poolFieldIdx[i]].Type.Elem.Size
}

func (s *savesObj) listElemSize(i int) int64 {
	return s.elemType.Fields[s.elemType.listFieldIdx[i]].Type.Elem.Size
}

func (s *savesObj) checkWorldIDs(ms *managedStructObj, single *poolObj, n int, pos Pos) {
	if n != len(s.poolIDs) {
		stopf("R0510", pos, "world does not match saves")
	}
	for i := range n {
		p := single
		if ms != nil {
			p = ms.poolAt(i)
		}
		if p.id != s.poolIDs[i] {
			stopf("R0510", pos, "world does not match saves")
		}
	}
}

func (ev *evaluator) saveWorld(s *savesObj, iv Value, signed bool, worldRef any, pos Pos) {
	checkSaves(s)
	ms, single, n := ev.unpackWorld(s.elemType, worldRef)
	idx := checkIndex(iv, signed, s.count, pos)
	s.checkWorldIDs(ms, single, n, pos)

	base := s.placeOff(idx)
	if ms != nil {
		copy(s.mem.buf[base:base+int64(len(ms.mem.buf))], ms.mem.buf)
	}
	if s.places == nil {
		s.places = make(map[int64]*savedPlace)
	}
	place := s.places[idx]
	if place == nil {
		var listLens []int64
		if ms != nil && ms.listCount() > 0 {
			listLens = make([]int64, ms.listCount())
		}
		place = &savedPlace{
			pools:    make([]savedPoolMeta, n),
			listLens: listLens,
		}
		s.places[idx] = place
	}
	for i := range n {
		p := single
		if ms != nil {
			p = ms.poolAt(i)
		}
		place.pools[i].save(p, s.mem.buf[base+s.layout.rowsOff[i]:])
	}
	if ms != nil {
		for i := range ms.listCount() {
			lh := ms.listAt(i)
			place.listLens[i] = lh.length
			nBytes := lh.length * lh.elemType.Size
			if nBytes > 0 {
				copy(s.mem.buf[base+s.layout.listOff[i]:base+s.layout.listOff[i]+nBytes], lh.mem.buf[lh.off:lh.off+nBytes])
			}
		}
		for i := range ms.sliceCount() {
			sv := ms.sliceAt(i)
			nBytes := sv.length * sv.elemType.Size
			if nBytes > 0 {
				copy(s.mem.buf[base+s.layout.sliceOff[i]:base+s.layout.sliceOff[i]+nBytes], sv.mem.buf[sv.off:sv.off+nBytes])
			}
		}
	}
}

func (ev *evaluator) restoreWorld(worldRef any, s *savesObj, iv Value, signed bool, pos Pos) {
	checkSaves(s)
	ms, single, n := ev.unpackWorld(s.elemType, worldRef)
	idx := checkIndex(iv, signed, s.count, pos)
	s.checkWorldIDs(ms, single, n, pos)

	saved := s.places[idx]
	if saved == nil {
		stopf("R0509", pos, "restore from empty save place")
	}

	base := s.placeOff(idx)
	if ms != nil {
		copy(ms.mem.buf, s.mem.buf[base:base+int64(len(ms.mem.buf))])
	}
	for i := range n {
		p := single
		if ms != nil {
			p = ms.poolAt(i)
		}
		saved.pools[i].restore(p, s.mem.buf[base+s.layout.rowsOff[i]:])
	}
	if ms != nil {
		for i := range ms.listCount() {
			lh := ms.listAt(i)
			lh.length = saved.listLens[i]
			nBytes := lh.length * lh.elemType.Size
			if nBytes > 0 {
				copy(lh.mem.buf[lh.off:lh.off+nBytes], s.mem.buf[base+s.layout.listOff[i]:base+s.layout.listOff[i]+nBytes])
			}
		}
		for i := range ms.sliceCount() {
			sv := ms.sliceAt(i)
			nBytes := sv.length * sv.elemType.Size
			if nBytes > 0 {
				copy(sv.mem.buf[sv.off:sv.off+nBytes], s.mem.buf[base+s.layout.sliceOff[i]:base+s.layout.sliceOff[i]+nBytes])
			}
		}
	}
}
