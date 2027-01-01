package interp

import (
	"fmt"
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

func computeManagedPlaceLayout(typ *Type, pools []*poolObj, lists []*listHeader, slices []*sliceView) savesPlaceLayout {
	cur := roundUp(typ.Size, 8)
	rowsOff := make([]int64, len(pools))
	for i, p := range pools {
		cur += roundUp(p.capacity*12, 8)
		rowsOff[i] = cur
		cur += roundUp(p.capacity*p.elemSize, 8)
	}
	listOff := make([]int64, len(lists))
	for i, lh := range lists {
		listOff[i] = cur
		cur += roundUp(lh.capacity*lh.elemType.Size, 8)
	}
	sliceOff := make([]int64, len(slices))
	sliceSize := make([]int64, len(slices))
	for i, sv := range slices {
		sliceOff[i] = cur
		nBytes := sv.length * sv.elemType.Size
		sliceSize[i] = nBytes
		cur += roundUp(nBytes, 8)
	}
	return savesPlaceLayout{
		placeSize: cur,
		rowsOff:   rowsOff,
		listOff:   listOff,
		sliceOff:  sliceOff,
		sliceSize: sliceSize,
	}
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

func (ev *evaluator) extractWorldParts(typ *Type, ref any) ([]*poolObj, []*listHeader, []*sliceView) {
	ps, single, n := ev.unpackWorld(typ, ref)
	if ps == nil {
		return []*poolObj{single}, nil, nil
	}
	pools := make([]*poolObj, n)
	for i := range n {
		pools[i] = ps.poolAt(i)
	}
	lists := make([]*listHeader, ps.listCount())
	for i := range lists {
		lists[i] = ps.listAt(i)
	}
	slices := make([]*sliceView, ps.sliceCount())
	for i := range slices {
		slices[i] = ps.sliceAt(i)
	}
	return pools, lists, slices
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
	pools, lists, slices := ev.extractWorldParts(elemTyp, worldRef)
	layout := computeManagedPlaceLayout(elemTyp, pools, lists, slices)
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

func (s *savesObj) poolElemSize(i int) int64 {
	if s.elemType.Kind == TyPool {
		return s.elemType.Elem.Size
	}
	return s.elemType.Fields[s.elemType.poolFieldIdx[i]].Type.Elem.Size
}

func (s *savesObj) listElemSize(i int) int64 {
	return s.elemType.Fields[s.elemType.listFieldIdx[i]].Type.Elem.Size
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
		var listLens []int64
		if ps != nil && ps.listCount() > 0 {
			listLens = make([]int64, ps.listCount())
		}
		place = &savedPlace{
			pools:    make([]savedPoolMeta, n),
			listLens: listLens,
		}
		s.places[idx] = place
	}
	for i := range n {
		p := single
		if ps != nil {
			p = ps.poolAt(i)
		}
		place.pools[i].save(p, s.mem.buf[base+s.layout.rowsOff[i]:])
	}
	if ps != nil {
		for i := range ps.listCount() {
			lh := ps.listAt(i)
			place.listLens[i] = lh.length
			nBytes := lh.length * lh.elemType.Size
			if nBytes > 0 {
				copy(s.mem.buf[base+s.layout.listOff[i]:base+s.layout.listOff[i]+nBytes], lh.mem.buf[lh.off:lh.off+nBytes])
			}
		}
		for i := range ps.sliceCount() {
			sv := ps.sliceAt(i)
			nBytes := sv.length * sv.elemType.Size
			if nBytes > 0 {
				copy(s.mem.buf[base+s.layout.sliceOff[i]:base+s.layout.sliceOff[i]+nBytes], sv.mem.buf[sv.off:sv.off+nBytes])
			}
		}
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

	base := s.placeOff(idx)
	if ps != nil {
		copy(ps.mem.buf, s.mem.buf[base:base+int64(len(ps.mem.buf))])
	}
	for i := range n {
		p := single
		if ps != nil {
			p = ps.poolAt(i)
		}
		saved.pools[i].restore(p, s.mem.buf[base+s.layout.rowsOff[i]:])
	}
	if ps != nil {
		for i := range ps.listCount() {
			lh := ps.listAt(i)
			lh.length = saved.listLens[i]
			nBytes := lh.length * lh.elemType.Size
			if nBytes > 0 {
				copy(lh.mem.buf[lh.off:lh.off+nBytes], s.mem.buf[base+s.layout.listOff[i]:base+s.layout.listOff[i]+nBytes])
			}
		}
		for i := range ps.sliceCount() {
			sv := ps.sliceAt(i)
			nBytes := sv.length * sv.elemType.Size
			if nBytes > 0 {
				copy(sv.mem.buf[sv.off:sv.off+nBytes], s.mem.buf[base+s.layout.sliceOff[i]:base+s.layout.sliceOff[i]+nBytes])
			}
		}
	}
}
