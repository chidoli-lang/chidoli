package interp

import "fmt"

type borrowRec struct {
	isMut         bool
	obj           any               // *arenaObj, *listHeader, *poolObj, *mapObj, *sliceView, *strView, *soaSliceView, or soaColKey
	managedStruct *managedStructObj // expands to all pools, lists and slices in managedStruct
	mapObj        *mapObj           // expands to keys and values tags and spans
	soaEmpty      *soaSliceView     // non-nil for a whole 0-length column slice; conflicts with soaColKey{sv, -1}
	soaEmptyCol   *soaSliceView     // non-nil for a column of a 0-length column slice; counts soaColKey{sv, -1} and conflicts with objs[sv]
	mem           *memObj
	start         int64
	end           int64
}

// borrowIndex holds the pending borrows of one kind (mut or ref) for overlap
// queries: counts of borrowed objects (arenas, lists, pools and views), counts
// of whole-borrowed managed structs (so repeated borrows of one struct enter its
// spans once), and a tree of byte spans for each memory.
type borrowIndex struct {
	count          int
	objs           map[any]int
	managedStructs map[*managedStructObj]int
	spans          map[*memObj]*spanNode
}

func (p placeRef) borrowRec(isMut bool) borrowRec {
	switch p.typ.Kind {
	case TySlice:
		return sliceBorrowRec(p.ref.(*sliceView), isMut)
	case TySoaSlice:
		return soaSliceBorrowRec(p.ref.(*soaSliceView), isMut)
	case TyList:
		return listBorrowRec(p.ref.(*listHeader), isMut)
	case TyStr:
		return strBorrowRec(p.ref.(*strView), isMut)
	case TyArena:
		return borrowRec{isMut: isMut, obj: p.ref.(*arenaObj)}
	case TyPool, TyPoolRows:
		return poolBorrowRec(p.ref.(*poolObj), isMut)
	case TyMap:
		return mapBorrowRec(p.ref.(*mapObj), isMut)
	case TyMapKeys:
		return mapKeysBorrowRec(p.ref.(*mapObj), isMut)
	case TyMapValues:
		return mapValuesBorrowRec(p.ref.(*mapObj), isMut)
	case TySaves:
		return savesBorrowRec(p.ref.(*savesObj), isMut)
	case TySoaColumn:
		internalf("unexpected direct borrowRec for column place")
		return borrowRec{}
	case TyStruct:
		if p.typ.IsPoolStruct {
			return managedStructBorrowRec(p.ref.(*managedStructObj), isMut)
		}
		return borrowRec{isMut: isMut, mem: p.mem, start: p.off, end: p.off + p.typ.Size}
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool,
		TyArray, TySoaArray, TyUnion, TyOption, TyResult, TyDistinct, TyHandle, TyResource,
		TyF32x4, TyF32x8, TyI32x4, TyI32x8, TyU32x4, TyU32x8, TyF64x4, TyF64x8, TyBoolx4, TyBoolx8:
		return borrowRec{isMut: isMut, mem: p.mem, start: p.off, end: p.off + p.typ.Size}
	default:
		panic(fmt.Sprintf("unexpected place type kind %d in borrowRec", p.typ.Kind))
	}
}

func (idx *borrowIndex) addObj(obj any) {
	if idx.objs == nil {
		idx.objs = make(map[any]int)
	}
	idx.objs[obj]++
}

func (idx *borrowIndex) removeObj(obj any) {
	if n := idx.objs[obj] - 1; n <= 0 {
		delete(idx.objs, obj)
	} else {
		idx.objs[obj] = n
	}
}

func (idx *borrowIndex) addSpan(mem *memObj, start, end int64, steps *uint64) {
	if mem != nil && start < end {
		if idx.spans == nil {
			idx.spans = make(map[*memObj]*spanNode)
		}
		idx.spans[mem] = spanInsert(idx.spans[mem], start, end, steps)
	}
}

func (idx *borrowIndex) removeSpan(mem *memObj, start, end int64, steps *uint64) {
	if mem != nil && start < end {
		if root := spanRemove(idx.spans[mem], start, end, steps); root != nil {
			idx.spans[mem] = root
		} else {
			delete(idx.spans, mem)
		}
	}
}

func (idx *borrowIndex) overlapsSpan(mem *memObj, start, end int64, comparisons *uint64) bool {
	return mem != nil && start < end && spanOverlaps(idx.spans[mem], start, end, comparisons)
}

// add notes rec as pending; steps counts the tree nodes visited.
func (idx *borrowIndex) add(rec borrowRec, steps *uint64) {
	idx.count++
	if rec.obj != nil {
		idx.addObj(rec.obj)
	}
	if rec.managedStruct != nil {
		internalf("managed struct borrow must go through pushManagedStructBorrow")
	}
	if rec.mapObj != nil {
		m := rec.mapObj
		idx.addObj(&m.keysTag)
		idx.addObj(&m.valsTag)
		ks, ke := m.keysSpan()
		idx.addSpan(m.mem, ks, ke, steps)
		vs, ve := m.valsSpan()
		idx.addSpan(m.mem, vs, ve, steps)
	}
	if rec.soaEmptyCol != nil {
		idx.addObj(soaColKey{sv: rec.soaEmptyCol, field: -1})
	}
	idx.addSpan(rec.mem, rec.start, rec.end, steps)
}

// remove ends rec; steps counts the tree nodes visited.
func (idx *borrowIndex) remove(rec borrowRec, steps *uint64) {
	idx.count--
	if rec.obj != nil {
		idx.removeObj(rec.obj)
	}
	if rec.managedStruct != nil {
		if n := idx.managedStructs[rec.managedStruct] - 1; n > 0 {
			idx.managedStructs[rec.managedStruct] = n
			return
		}
		delete(idx.managedStructs, rec.managedStruct)
		for i := range rec.managedStruct.poolCount() {
			if p := rec.managedStruct.poolAt(i); p != nil {
				idx.removeObj(p)
				start, end := p.rowsSpan()
				idx.removeSpan(p.mem, start, end, steps)
			}
		}
		for i := range rec.managedStruct.listCount() {
			if lh := rec.managedStruct.listAt(i); lh != nil {
				idx.removeObj(lh)
				idx.removeSpan(lh.mem, lh.off, lh.off+lh.capacity*lh.elemType.Size, steps)
			}
		}
		for i := range rec.managedStruct.sliceCount() {
			if sv := rec.managedStruct.sliceAt(i); sv != nil {
				idx.removeObj(sliceViewKey(sv))
				idx.removeSpan(sv.mem, sv.off, sv.off+sv.length*sv.elemType.Size, steps)
			}
		}
	}
	if rec.mapObj != nil {
		m := rec.mapObj
		idx.removeObj(&m.keysTag)
		idx.removeObj(&m.valsTag)
		ks, ke := m.keysSpan()
		idx.removeSpan(m.mem, ks, ke, steps)
		vs, ve := m.valsSpan()
		idx.removeSpan(m.mem, vs, ve, steps)
	}
	if rec.soaEmptyCol != nil {
		idx.removeObj(soaColKey{sv: rec.soaEmptyCol, field: -1})
	}
	idx.removeSpan(rec.mem, rec.start, rec.end, steps)
}

func (idx *borrowIndex) conflicts(rec borrowRec, comparisons *uint64) bool {
	if idx.count == 0 {
		return false
	}
	if rec.obj != nil && idx.objs[rec.obj] > 0 {
		*comparisons++
		return true
	}
	if rec.managedStruct != nil {
		internalf("managed struct borrow must go through pushManagedStructBorrow")
	}
	if rec.mapObj != nil {
		m := rec.mapObj
		if idx.objs[&m.keysTag] > 0 || idx.objs[&m.valsTag] > 0 {
			*comparisons++
			return true
		}
		ks, ke := m.keysSpan()
		if idx.overlapsSpan(m.mem, ks, ke, comparisons) {
			return true
		}
		vs, ve := m.valsSpan()
		if idx.overlapsSpan(m.mem, vs, ve, comparisons) {
			return true
		}
	}
	if rec.soaEmpty != nil && idx.objs[soaColKey{sv: rec.soaEmpty, field: -1}] > 0 {
		*comparisons++
		return true
	}
	if rec.soaEmptyCol != nil && idx.objs[rec.soaEmptyCol] > 0 {
		*comparisons++
		return true
	}
	return idx.overlapsSpan(rec.mem, rec.start, rec.end, comparisons)
}

func sliceBorrowRec(sv *sliceView, isMut bool) borrowRec {
	return borrowRec{
		isMut: isMut,
		obj:   sliceViewKey(sv),
		mem:   sv.mem,
		start: sv.off,
		end:   sv.off + sv.length*sv.elemType.Size,
	}
}

func soaSliceBorrowRec(sv *soaSliceView, isMut bool) borrowRec {
	var soaEmpty *soaSliceView
	if sv.length == 0 {
		soaEmpty = sv
	}
	return borrowRec{
		isMut:    isMut,
		obj:      sv,
		soaEmpty: soaEmpty,
		mem:      sv.mem,
		start:    sv.off,
		end:      sv.off + sv.totalSize,
	}
}

func poolBorrowRec(p *poolObj, isMut bool) borrowRec {
	start, end := p.rowsSpan()
	return borrowRec{
		isMut: isMut,
		obj:   p,
		mem:   p.mem,
		start: start,
		end:   end,
	}
}

func mapBorrowRec(m *mapObj, isMut bool) borrowRec {
	return borrowRec{
		isMut:  isMut,
		obj:    m,
		mapObj: m,
	}
}

func mapKeysBorrowRec(m *mapObj, isMut bool) borrowRec {
	start, end := m.keysSpan()
	return borrowRec{
		isMut: isMut,
		obj:   &m.keysTag,
		mem:   m.mem,
		start: start,
		end:   end,
	}
}

func mapValuesBorrowRec(m *mapObj, isMut bool) borrowRec {
	start, end := m.valsSpan()
	return borrowRec{
		isMut: isMut,
		obj:   &m.valsTag,
		mem:   m.mem,
		start: start,
		end:   end,
	}
}

func savesBorrowRec(s *savesObj, isMut bool) borrowRec {
	return borrowRec{
		isMut: isMut,
		obj:   s,
		mem:   s.mem,
		start: s.off,
		end:   s.off + s.count*s.layout.placeSize,
	}
}

func managedStructBorrowRec(ms *managedStructObj, isMut bool) borrowRec {
	return borrowRec{
		isMut:         isMut,
		managedStruct: ms,
		mem:           ms.mem,
		start:         0,
		end:           int64(len(ms.mem.buf)),
	}
}

func listBorrowRec(lh *listHeader, isMut bool) borrowRec {
	return borrowRec{
		isMut: isMut,
		obj:   lh,
		mem:   lh.mem,
		start: lh.off,
		end:   lh.off + lh.capacity*lh.elemType.Size,
	}
}

func strBorrowRec(sv *strView, isMut bool) borrowRec {
	return borrowRec{
		isMut: isMut,
		obj:   sv,
		mem:   sv.mem,
		start: sv.off,
		end:   sv.off + sv.length,
	}
}

func (ev *evaluator) checkBorrowConflict(rec borrowRec, callName string) {
	if ev.mutBorrows.conflicts(rec, &ev.borrowChecks) {
		internalf("conflicting borrows in call to %s", callName)
	}
	if rec.isMut && ev.refBorrows.conflicts(rec, &ev.borrowChecks) {
		internalf("conflicting borrows in call to %s", callName)
	}
}

func (ev *evaluator) checkMutRead(rec borrowRec) {
	if ev.mutBorrows.conflicts(rec, &ev.borrowChecks) {
		internalf("read of place with pending mut borrow")
	}
}

func (ev *evaluator) pushPendingBorrow(rec borrowRec, callName string) {
	if rec.managedStruct != nil {
		ev.pushManagedStructBorrow(rec, callName)
		return
	}
	ev.checkBorrowConflict(rec, callName)
	ev.pendingBorrows = append(ev.pendingBorrows, rec)
	if rec.isMut {
		ev.mutBorrows.add(rec, &ev.indexSteps)
	} else {
		ev.refBorrows.add(rec, &ev.indexSteps)
	}
}

// pushManagedStructBorrow checks arenas and borrow conflicts while recording each
// pool, list and slice field in a single pass, rolling back what it recorded if a check stops.
func (ev *evaluator) pushManagedStructBorrow(rec borrowRec, callName string) {
	ms := rec.managedStruct
	dst := &ev.refBorrows
	if rec.isMut {
		dst = &ev.mutBorrows
	}
	hasMut := ev.mutBorrows.count > 0
	checkRefIdx := rec.isMut && ev.refBorrows.count > 0
	if hasMut {
		if ev.mutBorrows.managedStructs[ms] > 0 {
			ev.borrowChecks++
			internalf("conflicting borrows in call to %s", callName)
		}
		if ev.mutBorrows.overlapsSpan(rec.mem, rec.start, rec.end, &ev.borrowChecks) {
			internalf("conflicting borrows in call to %s", callName)
		}
	}
	if checkRefIdx {
		if ev.refBorrows.managedStructs[ms] > 0 {
			ev.borrowChecks++
			internalf("conflicting borrows in call to %s", callName)
		}
		if ev.refBorrows.overlapsSpan(rec.mem, rec.start, rec.end, &ev.borrowChecks) {
			internalf("conflicting borrows in call to %s", callName)
		}
	}
	if dst.managedStructs[ms] > 0 {
		ev.pendingBorrows = append(ev.pendingBorrows, rec)
		dst.count++
		dst.managedStructs[ms]++
		return
	}
	addedPools := 0
	addedLists := 0
	addedSlices := 0
	committed := false
	defer func() {
		if committed {
			return
		}
		for j := range addedPools {
			if p := ms.poolAt(j); p != nil {
				dst.removeObj(p)
				start, end := p.rowsSpan()
				dst.removeSpan(p.mem, start, end, &ev.indexSteps)
			}
		}
		for j := range addedLists {
			if lh := ms.listAt(j); lh != nil {
				dst.removeObj(lh)
				dst.removeSpan(lh.mem, lh.off, lh.off+lh.capacity*lh.elemType.Size, &ev.indexSteps)
			}
		}
		for j := range addedSlices {
			if sv := ms.sliceAt(j); sv != nil {
				dst.removeObj(sliceViewKey(sv))
				dst.removeSpan(sv.mem, sv.off, sv.off+sv.length*sv.elemType.Size, &ev.indexSteps)
			}
		}
	}()
	n := ms.poolCount()
	for i := range n {
		ev.managedFieldVisits++
		p := ms.poolAt(i)
		if p == nil {
			continue
		}
		checkArena(p.mem)
		start, end := p.rowsSpan()
		if hasMut {
			if ev.mutBorrows.objs[p] > 0 {
				ev.borrowChecks++
				internalf("conflicting borrows in call to %s", callName)
			}
			if ev.mutBorrows.overlapsSpan(p.mem, start, end, &ev.borrowChecks) {
				internalf("conflicting borrows in call to %s", callName)
			}
		}
		if checkRefIdx {
			if ev.refBorrows.objs[p] > 0 {
				ev.borrowChecks++
				internalf("conflicting borrows in call to %s", callName)
			}
			if ev.refBorrows.overlapsSpan(p.mem, start, end, &ev.borrowChecks) {
				internalf("conflicting borrows in call to %s", callName)
			}
		}
		dst.addObj(p)
		dst.addSpan(p.mem, start, end, &ev.indexSteps)
		addedPools = i + 1
	}
	for i := range ms.listCount() {
		ev.managedFieldVisits++
		lh := ms.listAt(i)
		if lh == nil {
			continue
		}
		checkArena(lh.mem)
		start, end := lh.off, lh.off+lh.capacity*lh.elemType.Size
		if hasMut {
			if ev.mutBorrows.objs[lh] > 0 {
				ev.borrowChecks++
				internalf("conflicting borrows in call to %s", callName)
			}
			if ev.mutBorrows.overlapsSpan(lh.mem, start, end, &ev.borrowChecks) {
				internalf("conflicting borrows in call to %s", callName)
			}
		}
		if checkRefIdx {
			if ev.refBorrows.objs[lh] > 0 {
				ev.borrowChecks++
				internalf("conflicting borrows in call to %s", callName)
			}
			if ev.refBorrows.overlapsSpan(lh.mem, start, end, &ev.borrowChecks) {
				internalf("conflicting borrows in call to %s", callName)
			}
		}
		dst.addObj(lh)
		dst.addSpan(lh.mem, start, end, &ev.indexSteps)
		addedLists = i + 1
	}
	for i := range ms.sliceCount() {
		ev.managedFieldVisits++
		sv := ms.sliceAt(i)
		if sv == nil {
			continue
		}
		checkArena(sv.mem)
		key := sliceViewKey(sv)
		start, end := sv.off, sv.off+sv.length*sv.elemType.Size
		if hasMut {
			if ev.mutBorrows.objs[key] > 0 {
				ev.borrowChecks++
				internalf("conflicting borrows in call to %s", callName)
			}
			if ev.mutBorrows.overlapsSpan(sv.mem, start, end, &ev.borrowChecks) {
				internalf("conflicting borrows in call to %s", callName)
			}
		}
		if checkRefIdx {
			if ev.refBorrows.objs[key] > 0 {
				ev.borrowChecks++
				internalf("conflicting borrows in call to %s", callName)
			}
			if ev.refBorrows.overlapsSpan(sv.mem, start, end, &ev.borrowChecks) {
				internalf("conflicting borrows in call to %s", callName)
			}
		}
		dst.addObj(key)
		dst.addSpan(sv.mem, start, end, &ev.indexSteps)
		addedSlices = i + 1
	}
	ev.pendingBorrows = append(ev.pendingBorrows, rec)
	dst.count++
	if dst.managedStructs == nil {
		dst.managedStructs = make(map[*managedStructObj]int)
	}
	dst.managedStructs[ms] = 1
	dst.addSpan(rec.mem, rec.start, rec.end, &ev.indexSteps)
	committed = true
}

// borrowTempSlice wraps a temporary array value as a sliceView for a ref []T
// parameter, checking the element type as makeBorrow does.
func (ev *evaluator) borrowTempSlice(pt, argTyp *Type, v Value) localSlot {
	if argTyp == nil || argTyp.Kind != TyArray || !ev.sameType(argTyp.Elem, pt.Elem) {
		internalf("cannot borrow temporary as slice")
	}
	b, ok := v.ref.([]byte)
	if !ok || int64(len(b)) != argTyp.Size {
		internalf("temporary array size mismatch")
	}
	return localSlot{ref: &sliceView{
		mem:      &memObj{buf: b},
		off:      0,
		elemType: pt.Elem,
		length:   argTyp.Len,
	}}
}

func (ev *evaluator) makeBorrow(p placeRef, pt *Type, isMut bool) (localSlot, borrowRec) {
	if p.soaLen > 0 && p.typ.Kind != TySoaColumn {
		internalf("cannot borrow element of column array or slice")
	}
	if isMut && p.readOnly {
		internalf("cannot borrow read-only place as mut")
	}
	if pt.Kind == TySoaSlice {
		if (p.typ.Kind != TySoaSlice && p.typ.Kind != TySoaArray) || !ev.sameType(p.typ.Elem, pt.Elem) {
			internalf("cannot borrow type kind %d as column slice", p.typ.Kind)
		}
		switch p.typ.Kind {
		case TySoaSlice:
			checkRef(TySoaSlice, p.ref)
			ev.checkRefType(pt, p.ref)
			sv := p.ref.(*soaSliceView)
			return localSlot{ref: sv}, soaSliceBorrowRec(sv, isMut)
		case TySoaArray:
			p.checkBytePlace("access to", true)
			var totalSize int64
			if p.typ.Len > 0 {
				totalSize = p.typ.Size
			}
			sv := &soaSliceView{
				mem:       p.mem,
				off:       p.off,
				elemType:  p.typ.Elem,
				length:    p.typ.Len,
				totalSize: totalSize,
			}
			rec := borrowRec{
				isMut: isMut,
				obj:   sv,
				mem:   p.mem,
				start: p.off,
				end:   p.off + p.typ.Size,
			}
			return localSlot{ref: sv}, rec
		}
	}
	if pt.Kind == TySlice {
		if !ev.sameType(p.typ.Elem, pt.Elem) {
			internalf("cannot borrow type kind %d as slice", p.typ.Kind)
		}
		switch p.typ.Kind {
		case TySlice:
			checkRef(TySlice, p.ref)
			ev.checkRefType(pt, p.ref)
			sv := p.ref.(*sliceView)
			if isMut && sv.readOnly {
				internalf("cannot borrow read-only place as mut")
			}
			return localSlot{ref: sv, readOnly: sv.readOnly}, sliceBorrowRec(sv, isMut)
		case TyArray:
			p.checkBytePlace("access to", true)
			sv := &sliceView{
				mem:      p.mem,
				off:      p.off,
				elemType: p.typ.Elem,
				length:   p.typ.Len,
				readOnly: p.readOnly,
			}
			rec := borrowRec{
				isMut: isMut,
				obj:   sv,
				mem:   p.mem,
				start: p.off,
				end:   p.off + p.typ.Size,
			}
			return localSlot{ref: sv, readOnly: p.readOnly}, rec
		case TyList:
			checkRef(TyList, p.ref)
			lh := p.ref.(*listHeader)
			if !ev.sameType(lh.elemType, pt.Elem) {
				internalf("list element type mismatch")
			}
			sv := &sliceView{
				mem:      lh.mem,
				off:      lh.off,
				elemType: lh.elemType,
				length:   lh.length,
				owner:    lh,
			}
			return localSlot{ref: sv}, sliceBorrowRec(sv, isMut)
		case TyPoolRows:
			checkRef(TyPoolRows, p.ref)
			pool := p.ref.(*poolObj)
			if !ev.sameType(pool.elemType, pt.Elem) {
				internalf("pool element type mismatch")
			}
			sv := pool.rowsSlice()
			return localSlot{ref: sv}, sliceBorrowRec(sv, isMut)
		case TyMapKeys:
			checkRef(TyMapKeys, p.ref)
			m := p.ref.(*mapObj)
			if !ev.sameType(m.keyType, pt.Elem) {
				internalf("map key type mismatch")
			}
			sv := m.keysSlice()
			return localSlot{ref: sv, readOnly: true}, mapKeysBorrowRec(m, isMut)
		case TyMapValues:
			checkRef(TyMapValues, p.ref)
			m := p.ref.(*mapObj)
			if !ev.sameType(m.valType, pt.Elem) {
				internalf("map value type mismatch")
			}
			sv := m.valsSlice()
			return localSlot{ref: sv}, mapValuesBorrowRec(m, isMut)
		case TySoaColumn:
			var sv *sliceView
			var rec borrowRec
			if soaSV, ok := p.ref.(*soaSliceView); ok {
				checkRef(TySoaSlice, soaSV)
				sv = &sliceView{
					mem:      soaSV.mem,
					off:      p.off,
					elemType: p.typ.Elem,
					length:   p.soaLen,
					readOnly: p.readOnly,
				}
				if p.soaLen > 0 {
					rec = sliceBorrowRec(sv, isMut)
				} else {
					rec = borrowRec{
						isMut:       isMut,
						obj:         soaColKey{sv: soaSV, field: int(p.soaIndex)},
						soaEmptyCol: soaSV,
					}
				}
			} else {
				p.checkBytePlace("access to", true)
				sv = &sliceView{
					mem:      p.mem,
					off:      p.off,
					elemType: p.typ.Elem,
					length:   p.soaLen,
					readOnly: p.readOnly,
				}
				end := p.off + p.soaLen*p.typ.Elem.Size
				if p.soaLen == 0 {
					end = p.off + 1
				}
				rec = borrowRec{
					isMut: isMut,
					obj:   sv,
					mem:   p.mem,
					start: p.off,
					end:   end,
				}
			}
			return localSlot{ref: sv, readOnly: p.readOnly}, rec
		default:
			internalf("cannot borrow type kind %d as slice", p.typ.Kind)
			return localSlot{}, borrowRec{}
		}
	}
	if !ev.sameType(p.typ, pt) {
		internalf("cannot borrow type kind %d as kind %d", p.typ.Kind, pt.Kind)
	}
	switch pt.Kind {
	case TyList, TyPool, TyMap, TySaves, TyStr, TyArena:
		checkRef(pt.Kind, p.ref)
		ev.checkRefType(pt, p.ref)
		return localSlot{ref: p.ref}, p.borrowRec(isMut)
	case TyStruct:
		if pt.IsPoolStruct {
			ev.checkRef(TyStruct, p.ref)
			ev.checkRefType(pt, p.ref)
			return localSlot{ref: p.ref}, p.borrowRec(isMut)
		}
		p.checkBytePlace("access to", true)
		return localSlot{mem: p.mem, off: p.off, readOnly: p.readOnly}, p.borrowRec(isMut)
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64, TyF32, TyF64, TyBool,
		TyArray, TySoaArray, TyUnion, TyOption, TyResult, TyDistinct, TyHandle, TyResource,
		TyF32x4, TyF32x8, TyI32x4, TyI32x8, TyU32x4, TyU32x8, TyF64x4, TyF64x8, TyBoolx4, TyBoolx8:
		p.checkBytePlace("access to", true)
		return localSlot{mem: p.mem, off: p.off, readOnly: p.readOnly}, p.borrowRec(isMut)
	default:
		panic(fmt.Sprintf("unexpected borrowed type kind %d", pt.Kind))
	}
}

// sliceViewKey is the identity of a slice view in the borrow checks: the
// view itself, except for a list or pool rows seen as a slice, which count as
// the list or pool.
func sliceViewKey(sv *sliceView) any {
	if sv.owner != nil {
		return sv.owner
	}
	return sv
}
