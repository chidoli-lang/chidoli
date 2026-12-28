package interp

import "testing"

// conflictsIn reports whether ev.checkBorrowConflict finds rec in conflict
// with the borrows pending in ev.
func conflictsIn(ev *evaluator, rec borrowRec) (conflict bool) {
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*StopError)
			if !ok || !se.IsInternal {
				panic(r)
			}
			conflict = true
		}
	}()
	ev.checkBorrowConflict(rec, "f")
	return false
}

// TestBorrowIdentities checks that the borrow checks tell views, saves, and
// arenas apart by their own identity (8.7, 32.5): the same view, saves, or
// arena borrowed twice is a conflict, two different ones never are. The views
// and saves are empty and share their memory and offset, so no bytes overlap
// and only the identity can decide.
func TestBorrowIdentities(t *testing.T) {
	slice := NewSliceType(TypeU8)
	pool := NewPoolType(TypeU8)
	saves := NewSavesType(pool)
	mem := &memObj{}
	ev := &evaluator{}
	borrowView := func() (*sliceView, borrowRec) {
		// As alloc_zeroed(mut a, 0) makes it.
		sv := &sliceView{mem: mem, elemType: TypeU8}
		_, rec := ev.makeBorrow(placeRef{ref: sv, typ: slice}, slice, true)
		if rec.obj != sv || rec.start != rec.end {
			t.Fatalf("borrow of an empty slice: key %v, span %d..%d, want the view %p and no bytes", rec.obj, rec.start, rec.end, sv)
		}
		return sv, rec
	}
	borrowSaves := func() (*savesObj, borrowRec) {
		// As alloc_saves(mut a, p, 0) makes it.
		s := &savesObj{mem: mem, elemType: pool}
		_, rec := ev.makeBorrow(placeRef{ref: s, typ: saves}, saves, true)
		if rec.obj != s || rec.start != rec.end {
			t.Fatalf("borrow of an empty saves: key %v, span %d..%d, want %p and no bytes", rec.obj, rec.start, rec.end, s)
		}
		return s, rec
	}
	borrowArena := func(ar *arenaObj) borrowRec {
		_, rec := ev.makeBorrow(placeRef{ref: ar, typ: TypeArena}, TypeArena, true)
		if rec.obj != ar {
			t.Fatalf("borrow of an arena: key %v, want %p", rec.obj, ar)
		}
		return rec
	}
	newArena := func() *arenaObj {
		ar := &arenaObj{}
		ar.mem = &memObj{arena: ar}
		return ar
	}

	_, firstView := borrowView()
	_, firstSaves := borrowSaves()
	firstArena := newArena()
	ev.mutBorrows.add(firstView, &ev.indexSteps)
	ev.mutBorrows.add(firstSaves, &ev.indexSteps)
	ev.mutBorrows.add(borrowArena(firstArena), &ev.indexSteps)
	if !conflictsIn(ev, firstView) {
		t.Errorf("the same view borrowed twice is not a conflict")
	}
	if !conflictsIn(ev, firstSaves) {
		t.Errorf("the same saves borrowed twice is not a conflict")
	}
	if !conflictsIn(ev, borrowArena(firstArena)) {
		t.Errorf("the same arena borrowed twice is not a conflict")
	}
	for i := range 4 {
		if _, rec := borrowView(); conflictsIn(ev, rec) {
			t.Errorf("view %d conflicts with another view of the same memory", i)
		}
		if _, rec := borrowSaves(); conflictsIn(ev, rec) {
			t.Errorf("saves %d conflicts with another saves of the same memory", i)
		}
		if conflictsIn(ev, borrowArena(newArena())) {
			t.Errorf("arena %d conflicts with another arena", i)
		}
	}

	// A non-empty saves borrows its whole byte span (32.5).
	spanMem := &memObj{buf: make([]byte, 64)}
	nonEmptySaves := &savesObj{
		mem:      spanMem,
		off:      8,
		elemType: pool,
		count:    2,
		layout:   savesPlaceLayout{placeSize: 16},
	}
	_, spanRec := ev.makeBorrow(placeRef{ref: nonEmptySaves, typ: saves}, saves, true)
	wantEnd := nonEmptySaves.off + nonEmptySaves.count*nonEmptySaves.layout.placeSize
	if spanRec.obj != nonEmptySaves || spanRec.mem != spanMem || spanRec.start != nonEmptySaves.off || spanRec.end != wantEnd {
		t.Fatalf("borrow of a two-place saves: key %v, mem %p, span %d..%d, want %p, %p, %d..%d",
			spanRec.obj, spanRec.mem, spanRec.start, spanRec.end, nonEmptySaves, spanMem, nonEmptySaves.off, wantEnd)
	}
	ev.mutBorrows.add(spanRec, &ev.indexSteps)
	lastByte := borrowRec{mem: spanMem, start: wantEnd - 1, end: wantEnd}
	if !conflictsIn(ev, lastByte) {
		t.Errorf("last byte of a two-place saves does not conflict with its borrow")
	}
	ev.mutBorrows.remove(spanRec, &ev.indexSteps)
	if conflictsIn(ev, lastByte) {
		t.Errorf("last byte of a two-place saves still conflicts after the borrow ends")
	}
}
