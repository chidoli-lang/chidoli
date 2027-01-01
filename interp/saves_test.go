package interp

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestSavesEndOfGenerations(t *testing.T) {
	t.Parallel()

	// 32.4: starting from generation MaxUint32-3 (4,294,967,292), the loop
	// restoring an empty pool and inserting gives generations 4,294,967,292,
	// 4,294,967,293, 4,294,967,294 and ends cleanly for n = 3.
	mkLoop := func(n string) string {
		return `fn main() {
    arena a(256) {
        var p: Pool[u8] = alloc_pool(mut a, 2)
        var s: Saves[Pool[u8]] = alloc_saves(mut a, p, 1)
        save(mut s, 0, p)
        for i in 0..` + n + ` {
            restore(mut p, s, 0)
            let h = insert(mut p, 1)
        }
        print(p.rows.len)
    }
}
`
	}

	out, stop := runPoolProg(t, mkLoop("3"), 0, math.MaxUint32-3)
	if stop != nil {
		t.Fatalf("n=3 from MaxUint32-3: unexpected stop %+v (stdout=%q)", stop, out)
	}
	if out != "1\n" {
		t.Fatalf("n=3 from MaxUint32-3: got stdout %q, want %q", out, "1\n")
	}

	// With n = 4, the 4th iteration's restore raises lowGen to 4,294,967,295
	// (MaxUint32), so insert stops with R0506 even though both slots are free.
	out, stop = runPoolProg(t, mkLoop("4"), 0, math.MaxUint32-3)
	if stop == nil || stop.Code != "R0506" || stop.Pos.Line != 8 || stop.Pos.Col != 21 {
		t.Fatalf("n=4 from MaxUint32-3: got stop=%+v, want R0506 at 8:21 (stdout=%q)", stop, out)
	}
	if out != "" {
		t.Fatalf("n=4 from MaxUint32-3: got stdout %q, want empty", out)
	}

	// 32.4 point 3: once lowGen reaches MaxUint32 after a restore, save,
	// restore, get, set, remove, handle_at, rows, and inserts into another
	// pool of the same world all continue to work; only insert into the
	// exhausted pool stops with R0506 (even after another restore).
	srcOtherOps := `struct World {
    a: Pool[i64]
    b: Pool[i64]
}

fn main() {
    arena mem(2048) {
        var w = World{a: alloc_pool(mut mem, 2), b: alloc_pool(mut mem, 2)}
        var s: Saves[World] = alloc_saves(mut mem, w, 2)
        let ha = insert(mut w.a, 10)
        save(mut s, 0, w)

        // Restore sets w.a's lowGen to MaxUint32 (since ha had gen MaxUint32-1).
        restore(mut w, s, 0)
        // A second restore does not lower lowGen.
        restore(mut w, s, 0)

        // Everything else on w.a still works: get, set, handle_at, rows, save, remove.
        assert(handle_at(w.a, 0) == ha)
        print(w.a.rows[0])
        match set(mut w.a, ha, 25) {
            Some(old) {
                print(old)
            }
            None {
                print(-1)
            }
        }
        save(mut s, 1, w)
        match get(w.a, ha) {
            Some(v) {
                print(v)
            }
            None {
                print(-1)
            }
        }
        match remove(mut w.a, ha) {
            Some(v) {
                print(v)
            }
            None {
                print(-1)
            }
        }
        // Restoring place 1 brings ha back with 25.
        restore(mut w, s, 1)
        print(w.a.rows[0])

        // Another pool in the same world (w.b) had no insert before restore,
        // so its lowGen is still MaxUint32-1 and insert succeeds.
        let hb = insert(mut w.b, 99)
        print(w.b.rows[0])
        assert(handle_at(w.b, 0) == hb)

        // Insert into w.a stops with R0506 even though slot 1 is free.
        let fail = insert(mut w.a, 30)
    }
}
`
	out, stop = runPoolProg(t, srcOtherOps, 0, math.MaxUint32-1)
	if stop == nil || stop.Code != "R0506" || stop.Pos.Line != 57 || stop.Pos.Col != 20 {
		t.Fatalf("other ops after exhaustion: got stop=%+v, want R0506 at 57:20 (stdout=%q)", stop, out)
	}
	want := "10\n10\n25\n25\n25\n99\n"
	if out != want {
		t.Fatalf("other ops after exhaustion: got stdout %q, want %q", out, want)
	}

	// 32.4 point 3: without a restore after giving generation MaxUint32-1,
	// only that one slot is retired when removed; the second slot still works.
	srcNoRestore := `fn main() {
    arena mem(256) {
        var p: Pool[i64] = alloc_pool(mut mem, 2)
        let h0 = insert(mut p, 1)
        let r0 = remove(mut p, h0)
        let h1 = insert(mut p, 2)
        print(p.rows[0])
        assert(h0 != h1)
    }
}
`
	out, stop = runPoolProg(t, srcNoRestore, 0, math.MaxUint32-1)
	if stop != nil || out != "2\n" {
		t.Fatalf("without restore: got out=%q stop=%+v, want 2\\n and nil", out, stop)
	}
}

func TestSavesRestoreLowGen(t *testing.T) {
	t.Parallel()

	ar := &arenaObj{capacity: 2048}
	ar.mem = &memObj{arena: ar, buf: make([]byte, 2048)}
	ev := &evaluator{}
	pos := Pos{Line: 1, Col: 1}
	optI64 := NewOptionType(TypeI64)

	p := ev.allocPool(ar, 4, TypeI64, pos)
	if p.lowGen != 1 {
		t.Fatalf("initial lowGen = %d, want 1", p.lowGen)
	}
	s := ev.allocSaves(ar, NewPoolType(TypeI64), p, 2, pos)

	// Save empty pool and restore before any insert: lowGen stays 1 (32.4).
	ev.saveWorld(s, Value{u: 0}, true, p, pos)
	ev.restoreWorld(p, s, Value{u: 0}, true, pos)
	if p.lowGen != 1 {
		t.Fatalf("lowGen after restore with no insert = %d, want 1", p.lowGen)
	}

	// Trace 32.4 example:
	// first = insert -> slot 0 gen 1; save place 0
	first := p.insert(Value{u: 7}, pos)
	_, s0, g0 := unpackHandle(first)
	if s0 != 0 || g0 != 1 {
		t.Fatalf("first = (%d, %d), want (0, 1)", s0, g0)
	}
	ev.saveWorld(s, Value{u: 0}, true, p, pos)

	// remove first (slot 0 gen becomes 2, not live); restore -> lowGen must be 2, not 3.
	p.remove(first, optI64)
	ev.restoreWorld(p, s, Value{u: 0}, true, pos)
	if p.lowGen != 2 {
		t.Fatalf("lowGen after remove(gen 1) + restore = %d, want 2", p.lowGen)
	}
	if p.slots[0].gen != 1 || !p.slots[0].live {
		t.Fatalf("slot 0 after restore = %+v, want {gen:1 live:true}", p.slots[0])
	}

	// Now remove first (slot 0 gen becomes 2) and insert second -> gen 2;
	// restore -> slot 0 back to gen 1, lowGen becomes 3.
	p.remove(first, optI64)
	second := p.insert(Value{u: 9}, pos)
	_, s1, g1 := unpackHandle(second)
	if s1 != 0 || g1 != 2 {
		t.Fatalf("second = (%d, %d), want (0, 2)", s1, g1)
	}
	ev.restoreWorld(p, s, Value{u: 0}, true, pos)
	if p.lowGen != 3 {
		t.Fatalf("lowGen after insert(gen 2) + restore = %d, want 3", p.lowGen)
	}
	if p.slots[0].gen != 1 || !p.slots[0].live {
		t.Fatalf("slot 0 after restore = %+v, want {gen:1 live:true}", p.slots[0])
	}

	// Second restore directly after leaves lowGen at 3 (32.4).
	ev.restoreWorld(p, s, Value{u: 0}, true, pos)
	if p.lowGen != 3 {
		t.Fatalf("lowGen after immediate second restore = %d, want 3", p.lowGen)
	}

	// Remove first (gen becomes 2), then insert third -> must jump to lowGen 3.
	p.remove(first, optI64)
	third := p.insert(Value{u: 5}, pos)
	_, s2, g2 := unpackHandle(third)
	if s2 != 0 || g2 != 3 {
		t.Fatalf("third = (%d, %d), want (0, 3)", s2, g2)
	}
}

func TestSavesFreeOrderAndRetiredSlots(t *testing.T) {
	t.Parallel()

	// Free order of an empty pool that was once full is part of the saved state (32.4).
	t.Run("free_order_empty_once_full", func(t *testing.T) {
		t.Parallel()
		ar := &arenaObj{capacity: 2048}
		ar.mem = &memObj{arena: ar, buf: make([]byte, 2048)}
		ev := &evaluator{}
		pos := Pos{Line: 1, Col: 1}
		optI64 := NewOptionType(TypeI64)

		p := ev.allocPool(ar, 3, TypeI64, pos)
		s := ev.allocSaves(ar, NewPoolType(TypeI64), p, 2, pos)

		h0 := p.insert(Value{u: 1}, pos)
		h1 := p.insert(Value{u: 2}, pos)
		h2 := p.insert(Value{u: 3}, pos)
		// Free in order 0, 1, 2 -> freeStack is [0, 1, 2] (LIFO pops 2, 1, 0).
		p.remove(h0, optI64)
		p.remove(h1, optI64)
		p.remove(h2, optI64)
		ev.saveWorld(s, Value{u: 0}, true, p, pos)

		// Refill and free in order 2, 1, 0 -> freeStack is [2, 1, 0] (LIFO pops 0, 1, 2).
		a0 := p.insert(Value{u: 10}, pos)
		a1 := p.insert(Value{u: 20}, pos)
		a2 := p.insert(Value{u: 30}, pos)
		p.remove(a0, optI64) // slot 2
		p.remove(a1, optI64) // slot 1
		p.remove(a2, optI64) // slot 0
		ev.saveWorld(s, Value{u: 1}, true, p, pos)

		// Restore place 0: next inserts must take slots 2, 1, 0.
		ev.restoreWorld(p, s, Value{u: 0}, true, pos)
		_, r0, _ := unpackHandle(p.insert(Value{u: 100}, pos))
		_, r1, _ := unpackHandle(p.insert(Value{u: 200}, pos))
		_, r2, _ := unpackHandle(p.insert(Value{u: 300}, pos))
		if r0 != 2 || r1 != 1 || r2 != 0 {
			t.Fatalf("place 0 free order = (%d, %d, %d), want (2, 1, 0)", r0, r1, r2)
		}

		// Restore place 1: next inserts must take slots 0, 1, 2.
		ev.restoreWorld(p, s, Value{u: 1}, true, pos)
		_, q0, _ := unpackHandle(p.insert(Value{u: 400}, pos))
		_, q1, _ := unpackHandle(p.insert(Value{u: 500}, pos))
		_, q2, _ := unpackHandle(p.insert(Value{u: 600}, pos))
		if q0 != 0 || q1 != 1 || q2 != 2 {
			t.Fatalf("place 1 free order = (%d, %d, %d), want (0, 1, 2)", q0, q1, q2)
		}
	})

	// Retired slots are part of the saved state (32.4).
	t.Run("retired_slot_saved_and_restored", func(t *testing.T) {
		t.Parallel()
		ar := &arenaObj{capacity: 2048}
		ar.mem = &memObj{arena: ar, buf: make([]byte, 2048)}
		ev := &evaluator{initialSlotGen: math.MaxUint32 - 2}
		pos := Pos{Line: 1, Col: 1}
		optI64 := NewOptionType(TypeI64)

		p := ev.allocPool(ar, 2, TypeI64, pos)
		s := ev.allocSaves(ar, NewPoolType(TypeI64), p, 2, pos)

		// Save empty pool with no retired slots in place 0.
		ev.saveWorld(s, Value{u: 0}, true, p, pos)

		// Use slot 0 twice so removing retires it (gen becomes MaxUint32).
		h0 := p.insert(Value{u: 1}, pos) // gen MaxUint32-2
		p.remove(h0, optI64)             // gen MaxUint32-1
		h1 := p.insert(Value{u: 2}, pos) // gen MaxUint32-1
		p.remove(h1, optI64)             // gen MaxUint32 (retired!)
		if len(p.freeStack) != 0 || p.slots[0].gen != math.MaxUint32 {
			t.Fatalf("slot 0 not retired: freeStack=%v slot0=%+v", p.freeStack, p.slots[0])
		}
		// Save state with retired slot 0 in place 1.
		ev.saveWorld(s, Value{u: 1}, true, p, pos)

		// Place 0 has no slot in use, but the lowest generation stays at its end.
		ev.restoreWorld(p, s, Value{u: 0}, true, pos)
		if len(p.slots) != 0 || p.lowGen != math.MaxUint32 {
			t.Fatalf("after restore place 0: slots=%+v lowGen=%d, want none and MaxUint32", p.slots, p.lowGen)
		}

		// Restoring place 1 preserves slot 0 as retired (empty freeStack, slot 0 gen MaxUint32).
		ev.restoreWorld(p, s, Value{u: 1}, true, pos)
		if len(p.freeStack) != 0 || len(p.slots) != 1 || p.slots[0].gen != math.MaxUint32 {
			t.Fatalf("after restore place 1: freeStack=%v slots=%+v", p.freeStack, p.slots)
		}
		if got := catchStop(func() { p.insert(Value{u: 3}, pos) }); got == nil || got.Code != "R0506" {
			t.Fatalf("insert after restore place 1 = %+v, want R0506", got)
		}
	})
}

func TestSavesPlaceLayoutAndTypeSize(t *testing.T) {
	t.Parallel()

	// 32.1, 5.11: Saves[T] has size 32, align 8.
	st := NewSavesType(NewPoolType(TypeI64))
	if st.Size != 32 || st.Align != 8 {
		t.Fatalf("Saves[Pool[i64]] layout = (%d, %d), want (32, 8)", st.Size, st.Align)
	}

	// 32.3: Pool[u8] cap 3 -> place size 40 + 40 + 8 = 88.
	ar := &arenaObj{capacity: 512}
	ar.mem = &memObj{arena: ar, buf: make([]byte, 512)}
	ev := &evaluator{}
	pos := Pos{Line: 1, Col: 1}
	pU8 := ev.allocPool(ar, 3, TypeU8, pos)
	layoutU8 := computeManagedPlaceLayout(NewPoolType(TypeU8), []*poolObj{pU8}, nil, nil)
	if layoutU8.placeSize != 88 || len(layoutU8.rowsOff) != 1 || layoutU8.rowsOff[0] != 80 {
		t.Fatalf("Saves[Pool[u8](3)] layout = (place=%d, rowsOff=%v), want (88, [80])", layoutU8.placeSize, layoutU8.rowsOff)
	}

	// 32.3: Pool[i64] cap 0 -> place size 40 + 0 + 0 = 40.
	pZero := ev.allocPool(ar, 0, TypeI64, pos)
	layoutZero := computeManagedPlaceLayout(NewPoolType(TypeI64), []*poolObj{pZero}, nil, nil)
	if layoutZero.placeSize != 40 || len(layoutZero.rowsOff) != 1 || layoutZero.rowsOff[0] != 40 {
		t.Fatalf("Saves[Pool[i64](0)] layout = (place=%d, rowsOff=%v), want (40, [40])", layoutZero.placeSize, layoutZero.rowsOff)
	}
}

type poolSnapshot struct {
	buf       []byte
	slots     []poolSlot
	rowToSlot []uint32
	freeStack []uint32
	length    int64
	lowGen    uint32
}

func snapshotPool(p *poolObj) poolSnapshot {
	return poolSnapshot{
		buf:       append([]byte(nil), p.mem.buf...),
		slots:     append([]poolSlot(nil), p.slots...),
		rowToSlot: append([]uint32(nil), p.rowToSlot...),
		freeStack: append([]uint32(nil), p.freeStack...),
		length:    p.length,
		lowGen:    p.lowGen,
	}
}

func assertPoolUnchanged(t *testing.T, label string, p *poolObj, want poolSnapshot, h Value, wantVal uint64) {
	t.Helper()
	if !bytes.Equal(p.mem.buf, want.buf) {
		t.Fatalf("%s: pool memory changed", label)
	}
	if !slices.Equal(p.slots, want.slots) {
		t.Fatalf("%s: pool slots = %+v, want %+v", label, p.slots, want.slots)
	}
	if !slices.Equal(p.rowToSlot, want.rowToSlot) {
		t.Fatalf("%s: pool rowToSlot = %v, want %v", label, p.rowToSlot, want.rowToSlot)
	}
	if !slices.Equal(p.freeStack, want.freeStack) {
		t.Fatalf("%s: pool freeStack = %v, want %v", label, p.freeStack, want.freeStack)
	}
	if p.length != want.length || p.lowGen != want.lowGen {
		t.Fatalf("%s: pool length=%d lowGen=%d, want %d, %d", label, p.length, p.lowGen, want.length, want.lowGen)
	}
	row, _, ok := p.lookupHandle(h)
	if !ok {
		t.Fatalf("%s: handle lookup failed, want live handle with value %d", label, wantVal)
	}
	if gotVal := p.readRow(row).u; gotVal != wantVal {
		t.Fatalf("%s: handle lookup val=%d, want %d", label, gotVal, wantVal)
	}
}

type savesSnapshot struct {
	buf    []byte
	places map[int64]*savedPlace
}

func snapshotSaves(s *savesObj) savesSnapshot {
	size := s.count * s.layout.placeSize
	snap := savesSnapshot{
		buf:    append([]byte(nil), s.mem.buf[s.off:s.off+size]...),
		places: make(map[int64]*savedPlace, len(s.places)),
	}
	for idx, sp := range s.places {
		if sp == nil {
			snap.places[idx] = nil
			continue
		}
		pools := make([]savedPoolMeta, len(sp.pools))
		for i, pm := range sp.pools {
			pools[i] = savedPoolMeta{
				length:    pm.length,
				slots:     append([]poolSlot(nil), pm.slots...),
				rowToSlot: append([]uint32(nil), pm.rowToSlot...),
				freeStack: append([]uint32(nil), pm.freeStack...),
			}
		}
		snap.places[idx] = &savedPlace{pools: pools}
	}
	return snap
}

func assertSavesUnchanged(t *testing.T, label string, s *savesObj, want savesSnapshot) {
	t.Helper()
	size := s.count * s.layout.placeSize
	if !bytes.Equal(s.mem.buf[s.off:s.off+size], want.buf) {
		t.Fatalf("%s: saves memory changed", label)
	}
	if len(s.places) != len(want.places) {
		t.Fatalf("%s: saves places count = %d, want %d", label, len(s.places), len(want.places))
	}
	for idx, wantPlace := range want.places {
		gotPlace, ok := s.places[idx]
		if !ok {
			t.Fatalf("%s: saves place %d missing", label, idx)
		}
		if (gotPlace == nil) != (wantPlace == nil) {
			t.Fatalf("%s: saves place %d nil=%v, want %v", label, idx, gotPlace == nil, wantPlace == nil)
		}
		if gotPlace == nil {
			continue
		}
		if len(gotPlace.pools) != len(wantPlace.pools) {
			t.Fatalf("%s: saves place %d pool count = %d, want %d", label, idx, len(gotPlace.pools), len(wantPlace.pools))
		}
		for i, wantMeta := range wantPlace.pools {
			gotMeta := gotPlace.pools[i]
			if gotMeta.length != wantMeta.length ||
				!slices.Equal(gotMeta.slots, wantMeta.slots) ||
				!slices.Equal(gotMeta.rowToSlot, wantMeta.rowToSlot) ||
				!slices.Equal(gotMeta.freeStack, wantMeta.freeStack) {
				t.Fatalf("%s: saves place %d pool %d changed: got %+v, want %+v", label, idx, i, gotMeta, wantMeta)
			}
		}
	}
}

func TestSavesWatchAndStopInvariants(t *testing.T) {
	t.Parallel()

	// Uninitialized savesObj triggers internal watch.
	got := catchStop(func() { checkSaves(nil) })
	if got == nil || !got.IsInternal || got.Msg != "access through uninitialized saves" {
		t.Fatalf("checkSaves(nil) = %+v, want internal uninitialized saves", got)
	}

	ev := &evaluator{}
	pos := Pos{Line: 1, Col: 1}
	optI64 := NewOptionType(TypeI64)

	// Closed arena of the saves alone triggers internal watch on saveWorld and restoreWorld.
	newArena := func(cap int64) *arenaObj {
		ar := &arenaObj{capacity: cap}
		ar.mem = &memObj{arena: ar, buf: make([]byte, cap)}
		return ar
	}
	arPool := newArena(512)
	arSaves := newArena(512)
	p := ev.allocPool(arPool, 2, TypeI64, pos)
	s := ev.allocSaves(arSaves, NewPoolType(TypeI64), p, 1, pos)
	ev.saveWorld(s, Value{u: 0}, true, p, pos)

	arSaves.closed = true
	gotSave := catchStop(func() { ev.saveWorld(s, Value{u: 0}, true, p, pos) })
	if gotSave == nil || !gotSave.IsInternal || gotSave.Msg != "access through closed arena" {
		t.Fatalf("saveWorld on closed saves arena = %+v, want internal closed arena", gotSave)
	}
	gotRestore := catchStop(func() { ev.restoreWorld(p, s, Value{u: 0}, true, pos) })
	if gotRestore == nil || !gotRestore.IsInternal || gotRestore.Msg != "access through closed arena" {
		t.Fatalf("restoreWorld on closed saves arena = %+v, want internal closed arena", gotRestore)
	}

	// Closed arena of the pool alone triggers internal watch on saveWorld and restoreWorld.
	arPool2 := newArena(512)
	arSaves2 := newArena(512)
	pClosed := ev.allocPool(arPool2, 2, TypeI64, pos)
	sOpen := ev.allocSaves(arSaves2, NewPoolType(TypeI64), pClosed, 1, pos)
	ev.saveWorld(sOpen, Value{u: 0}, true, pClosed, pos)

	arPool2.closed = true
	gotSave = catchStop(func() { ev.saveWorld(sOpen, Value{u: 0}, true, pClosed, pos) })
	if gotSave == nil || !gotSave.IsInternal || gotSave.Msg != "access through closed arena" {
		t.Fatalf("saveWorld on closed pool arena = %+v, want internal closed arena", gotSave)
	}
	gotRestore = catchStop(func() { ev.restoreWorld(pClosed, sOpen, Value{u: 0}, true, pos) })
	if gotRestore == nil || !gotRestore.IsInternal || gotRestore.Msg != "access through closed arena" {
		t.Fatalf("restoreWorld on closed pool arena = %+v, want internal closed arena", gotRestore)
	}

	// R0503 on allocSaves leaves ar.used unchanged.
	ar2 := newArena(120)
	p2 := ev.allocPool(ar2, 3, TypeU8, pos)
	usedBefore := ar2.used
	gotOOM := catchStop(func() { ev.allocSaves(ar2, NewPoolType(TypeU8), p2, 1, pos) })
	if gotOOM == nil || gotOOM.Code != "R0503" {
		t.Fatalf("allocSaves OOM = %+v, want R0503", gotOOM)
	}
	if ar2.used != usedBefore {
		t.Fatalf("allocSaves OOM changed ar2.used from %d to %d", usedBefore, ar2.used)
	}

	// 32.2: R0509, R0201, and R0510 on restore and save leave the entire pool
	// and saves state unchanged and live handles still find their values.
	ar3 := newArena(2048)
	p3 := ev.allocPool(ar3, 4, TypeI64, pos)
	s3 := ev.allocSaves(ar3, NewPoolType(TypeI64), p3, 2, pos)
	otherPool := ev.allocPool(ar3, 4, TypeI64, pos)
	otherSaves := ev.allocSaves(ar3, NewPoolType(TypeI64), otherPool, 2, pos)
	// Each saves has a full place, so that a stop that clears one shows.
	otherPool.insert(Value{u: 55}, pos)
	ev.saveWorld(otherSaves, Value{u: 0}, true, otherPool, pos)

	hDrop := p3.insert(Value{u: 11}, pos)
	hKeep := p3.insert(Value{u: 77}, pos)
	ev.saveWorld(s3, Value{u: 0}, true, p3, pos)
	p3.remove(hDrop, optI64)
	snap := snapshotPool(p3)
	s3Snap := snapshotSaves(s3)
	otherSavesSnap := snapshotSaves(otherSaves)

	stopCases := []struct {
		name string
		code string
		fn   func()
	}{
		{"restore_R0509", "R0509", func() { ev.restoreWorld(p3, s3, Value{u: 1}, true, pos) }},
		{"restore_R0201_neg", "R0201", func() { ev.restoreWorld(p3, s3, Value{u: ^uint64(0)}, true, pos) }},
		{"restore_R0201_hi", "R0201", func() { ev.restoreWorld(p3, s3, Value{u: 2}, true, pos) }},
		{"restore_R0201_wrong_world", "R0201", func() { ev.restoreWorld(p3, otherSaves, Value{u: 2}, true, pos) }},
		{"restore_R0510", "R0510", func() { ev.restoreWorld(p3, otherSaves, Value{u: 0}, true, pos) }},
		{"restore_R0510_empty", "R0510", func() { ev.restoreWorld(p3, otherSaves, Value{u: 1}, true, pos) }},
		{"save_R0201_neg", "R0201", func() { ev.saveWorld(s3, Value{u: ^uint64(0)}, true, p3, pos) }},
		{"save_R0201_hi", "R0201", func() { ev.saveWorld(s3, Value{u: 2}, true, p3, pos) }},
		{"save_R0201_wrong_world", "R0201", func() { ev.saveWorld(otherSaves, Value{u: 2}, true, p3, pos) }},
		{"save_R0510", "R0510", func() { ev.saveWorld(otherSaves, Value{u: 0}, true, p3, pos) }},
	}
	for _, tc := range stopCases {
		got := catchStop(tc.fn)
		if got == nil || got.Code != tc.code {
			t.Fatalf("%s: got stop=%+v, want %s", tc.name, got, tc.code)
		}
		assertPoolUnchanged(t, tc.name, p3, snap, hKeep, 77)
		assertSavesUnchanged(t, tc.name+" s3", s3, s3Snap)
		assertSavesUnchanged(t, tc.name+" otherSaves", otherSaves, otherSavesSnap)
	}
	// The place still holds the pool of the save: the later element goes.
	hLater := otherPool.insert(Value{u: 66}, pos)
	if got := catchStop(func() { ev.restoreWorld(otherPool, otherSaves, Value{u: 0}, true, pos) }); got != nil {
		t.Fatalf("restore otherSaves[0] into otherPool: unexpected stop %+v", got)
	}
	if otherPool.length != 1 {
		t.Fatalf("otherPool.length after restore = %d, want 1", otherPool.length)
	}
	if _, _, ok := otherPool.lookupHandle(hLater); ok {
		t.Fatal("restore otherSaves[0] into otherPool: the later handle is still valid")
	}
}

func TestSavesUntypedConstantIndexIsI64(t *testing.T) {
	t.Parallel()

	// 32.2: untyped constant index of save and restore defaults to i64. The steps of
	// the sum fit no other integer type.
	src := `fn main() {
    arena a(256) {
        var p: Pool[i64] = alloc_pool(mut a, 2)
        var s: Saves[Pool[i64]] = alloc_saves(mut a, p, 2)
        let h = insert(mut p, 42)
        save(mut s, 1 - 4294967296 + 4294967296, p)
        let dead = remove(mut p, h)
        restore(mut p, s, 1 - 4294967296 + 4294967296)
        print(p.rows[0])
        assert(handle_at(p, 0) == h)
    }
}
`
	out, stop := runPoolProg(t, src, 0, 1)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v (stdout=%q)", stop, out)
	}
	if out != "42\n" {
		t.Fatalf("got stdout %q, want %q", out, "42\n")
	}
}

func TestSavesCopyTablesOnSaveAndRestore(t *testing.T) {
	t.Parallel()

	// 32.2, 32.4: save and restore copy rowToSlot and freeStack rather than
	// sharing backing slices with the pool.
	t.Run("repeated_restore_rows", func(t *testing.T) {
		t.Parallel()
		src := `fn main() {
    arena a(512) {
        var p: Pool[i64] = alloc_pool(mut a, 4)
        var s: Saves[Pool[i64]] = alloc_saves(mut a, p, 1)
        let x = insert(mut p, 10)
        let y = insert(mut p, 20)
        save(mut s, 0, p)
        restore(mut p, s, 0)
        let dead = remove(mut p, x)
        restore(mut p, s, 0)
        assert(handle_at(p, 0) == x)
        print(p.rows[0])
    }
}
`
		out, stop := runPoolProg(t, src, 0, 1)
		if stop != nil || out != "10\n" {
			t.Fatalf("got out=%q stop=%+v, want 10\\n and nil", out, stop)
		}
	})

	t.Run("mutate_rows_after_save", func(t *testing.T) {
		t.Parallel()
		src := `fn main() {
    arena a(512) {
        var p: Pool[i64] = alloc_pool(mut a, 4)
        var s: Saves[Pool[i64]] = alloc_saves(mut a, p, 1)
        let x = insert(mut p, 10)
        let y = insert(mut p, 20)
        save(mut s, 0, p)
        let dead = remove(mut p, x)
        restore(mut p, s, 0)
        assert(handle_at(p, 0) == x)
        print(p.rows[0])
    }
}
`
		out, stop := runPoolProg(t, src, 0, 1)
		if stop != nil || out != "10\n" {
			t.Fatalf("got out=%q stop=%+v, want 10\\n and nil", out, stop)
		}
	})

	t.Run("repeated_restore_free_slots", func(t *testing.T) {
		t.Parallel()
		ar := &arenaObj{capacity: 2048}
		ar.mem = &memObj{arena: ar, buf: make([]byte, 2048)}
		ev := &evaluator{}
		pos := Pos{Line: 1, Col: 1}
		optI64 := NewOptionType(TypeI64)

		p := ev.allocPool(ar, 4, TypeI64, pos)
		s := ev.allocSaves(ar, NewPoolType(TypeI64), p, 1, pos)
		h0 := p.insert(Value{u: 10}, pos) // slot 0
		h1 := p.insert(Value{u: 20}, pos) // slot 1
		p.remove(h0, optI64)              // free slot 0
		ev.saveWorld(s, Value{u: 0}, true, p, pos)

		ev.restoreWorld(p, s, Value{u: 0}, true, pos)
		_ = p.insert(Value{u: 30}, pos) // pops slot 0
		p.remove(h1, optI64)            // pushes slot 1
		ev.restoreWorld(p, s, Value{u: 0}, true, pos)

		next := p.insert(Value{u: 40}, pos)
		_, slot, gen := unpackHandle(next)
		if slot != 0 || gen != 3 {
			t.Fatalf("next insert after repeated restore = (slot %d, gen %d), want (0, 3)", slot, gen)
		}
	})

	t.Run("mutate_free_slots_after_save", func(t *testing.T) {
		t.Parallel()
		ar := &arenaObj{capacity: 2048}
		ar.mem = &memObj{arena: ar, buf: make([]byte, 2048)}
		ev := &evaluator{}
		pos := Pos{Line: 1, Col: 1}
		optI64 := NewOptionType(TypeI64)

		p := ev.allocPool(ar, 4, TypeI64, pos)
		s := ev.allocSaves(ar, NewPoolType(TypeI64), p, 1, pos)
		h0 := p.insert(Value{u: 10}, pos) // slot 0
		h1 := p.insert(Value{u: 20}, pos) // slot 1
		p.remove(h0, optI64)              // free slot 0
		ev.saveWorld(s, Value{u: 0}, true, p, pos)

		_ = p.insert(Value{u: 30}, pos) // pops slot 0
		p.remove(h1, optI64)            // pushes slot 1
		ev.restoreWorld(p, s, Value{u: 0}, true, pos)

		next := p.insert(Value{u: 40}, pos)
		_, slot, gen := unpackHandle(next)
		if slot != 0 || gen != 3 {
			t.Fatalf("next insert after restore = (slot %d, gen %d), want (0, 3)", slot, gen)
		}
	})
}

func TestAllocSavesZeroPlacesRoundsUpTo8(t *testing.T) {
	t.Parallel()

	// 32.3: alloc_saves with 0 places still rounds arena used up to 8.
	srcCap7 := `fn main() {
    arena b(64) {
        var p: Pool[u8] = alloc_pool(mut b, 2)
        arena a(7) {
            var x: []u8 = alloc_zeroed(mut a, 1)
            var s: Saves[Pool[u8]] = alloc_saves(mut a, p, 0)
        }
    }
}
`
	out, stop := runPoolProg(t, srcCap7, 0, 1)
	if stop == nil || stop.Code != "R0503" || stop.Pos.Line != 6 || stop.Pos.Col != 38 {
		t.Fatalf("cap 7: got stop=%+v (out=%q), want R0503 at 6:38", stop, out)
	}

	srcCap8 := `fn main() {
    arena b(64) {
        var p: Pool[u8] = alloc_pool(mut b, 2)
        arena a(8) {
            var x: []u8 = alloc_zeroed(mut a, 1)
            var s: Saves[Pool[u8]] = alloc_saves(mut a, p, 0)
            print(1)
            var y: []u8 = alloc_zeroed(mut a, 1)
        }
    }
}
`
	out, stop = runPoolProg(t, srcCap8, 0, 1)
	if stop == nil || stop.Code != "R0503" || stop.Pos.Line != 8 || stop.Pos.Col != 27 {
		t.Fatalf("cap 8: got stop=%+v (out=%q), want R0503 at 8:27", stop, out)
	}
	if out != "1\n" {
		t.Fatalf("cap 8: got out=%q, want %q", out, "1\n")
	}
}

func TestSavesExpectedTypeErrorsAndEvalOrder(t *testing.T) {
	t.Parallel()

	// 32.2 and 13.3: when the outer expected type or first argument is wrong
	// or missing, the ref argument has an unknown expected type, so the error
	// is on the outer call and not E4009 on the nested alloc_pool/alloc_saves.
	errCases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "alloc_saves_no_expected_with_alloc_pool",
			src: `fn main() {
    arena a(256) {
        arena b(128) {
            let s = alloc_saves(mut a, alloc_pool(mut b, 4), 2)
        }
    }
}
`,
			want: "E4009: alloc_saves() without expected saves type at 4:21",
		},
		{
			name: "alloc_saves_wrong_expected_with_alloc_pool",
			src: `fn main() {
    arena a(256) {
        arena b(128) {
            let s: i64 = alloc_saves(mut a, alloc_pool(mut b, 4), 2)
        }
    }
}
`,
			want: "E4001: alloc_saves() with non-saves expected type at 4:26",
		},
		{
			name: "save_wrong_first_with_alloc_pool",
			src: `fn main() {
    arena b(128) {
        var n: i64 = 0
        save(mut n, 0, alloc_pool(mut b, 4))
    }
}
`,
			want: "E4001: save() target is not a Saves at 4:18",
		},
		{
			name: "restore_wrong_first_with_alloc_saves",
			src: `fn main() {
    arena a(512) {
        var n: i64 = 0
        var other: Pool[i64] = alloc_pool(mut a, 4)
        restore(mut n, alloc_saves(mut a, other, 1), 0)
    }
}
`,
			want: "E4001: restore() target is not a pool or pool struct at 5:21",
		},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			toks, err := Lex([]byte(tc.src))
			if err != nil {
				t.Fatalf("Lex: %v", err)
			}
			prog, err := Parse(toks)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = Check(prog)
			if err == nil {
				t.Fatalf("Check succeeded, want %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Check error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}

	// 32.2: arguments are evaluated once, from left to right.
	evalCases := []struct {
		name     string
		src      string
		wantOut  string
		wantStop string
	}{
		{
			name: "alloc_saves_eval_order",
			src: `fn tick(v: i64) -> i64 {
    print(v)
    return v
}

fn main() {
    arena a(512) {
        arena b(128) {
            var s: Saves[Pool[i64]] = alloc_saves(mut a, alloc_pool(mut b, tick(2)), tick(1))
        }
    }
}
`,
			wantOut: "2\n1\n",
		},
		{
			name: "save_eval_order",
			src: `fn tick(v: i64) -> i64 {
    print(v)
    return v
}

fn main() {
    arena a(512) {
        arena b(128) {
            var p: Pool[i64] = alloc_pool(mut a, 4)
            var s: Saves[Pool[i64]] = alloc_saves(mut a, p, 2)
            save(mut s, tick(0), alloc_pool(mut b, tick(4)))
        }
    }
}
`,
			wantOut:  "0\n4\n",
			wantStop: "R0510",
		},
		{
			name: "restore_eval_order",
			src: `fn tick(v: i64) -> i64 {
    print(v)
    return v
}

fn main() {
    arena a(512) {
        var p: Pool[i64] = alloc_pool(mut a, 4)
        var other: Pool[i64] = alloc_pool(mut a, 4)
        restore(mut p, alloc_saves(mut a, other, tick(1)), tick(0))
    }
}
`,
			wantOut:  "1\n0\n",
			wantStop: "R0510",
		},
	}
	for _, tc := range evalCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, stop := runPoolProg(t, tc.src, 0, 1)
			if out != tc.wantOut {
				t.Fatalf("stdout = %q, want %q (stop=%+v)", out, tc.wantOut, stop)
			}
			if tc.wantStop == "" {
				if stop != nil {
					t.Fatalf("unexpected stop: %+v", stop)
				}
			} else if stop == nil || stop.Code != tc.wantStop {
				t.Fatalf("stop = %+v, want %s", stop, tc.wantStop)
			}
		})
	}
}

func TestAllocSavesZeroPlacesNoWorldMemory(t *testing.T) {
	// A Saves with 0 places keeps no host memory proportional to the
	// world (layout.rowsOff and poolIDs are nil), and still stops with R0201
	// on save/restore (32.3).
	const numPools = 4096
	st, ps := makeWidePoolStruct(numPools)
	ar := &arenaObj{capacity: 64}
	ar.mem = &memObj{arena: ar, buf: make([]byte, 64)}
	ev := &evaluator{}
	pos := Pos{Line: 1, Col: 1}

	s := ev.allocSaves(ar, st, ps, 0, pos)
	if s.count != 0 || s.layout.rowsOff != nil || s.poolIDs != nil || s.places != nil {
		t.Fatalf("zero-place saves retained host memory: count=%d rowsOff=%d poolIDs=%d places=%d",
			s.count, len(s.layout.rowsOff), len(s.poolIDs), len(s.places))
	}
	if got := catchStop(func() { ev.saveWorld(s, Value{u: 0}, true, ps, pos) }); got == nil || got.Code != "R0201" {
		t.Fatalf("save on 0-place saves = %+v, want R0201", got)
	}
	if got := catchStop(func() { ev.restoreWorld(ps, s, Value{u: 0}, true, pos) }); got == nil || got.Code != "R0201" {
		t.Fatalf("restore on 0-place saves = %+v, want R0201", got)
	}

	// The world is checked with 0 places too.
	expectInternal(t, "0 places of a world that is not there", "pool", func() {
		ev.allocSaves(ar, st, (*poolStructObj)(nil), 0, pos)
	})

	allocs := testing.AllocsPerRun(50, func() {
		ar.used = 0
		_ = ev.allocSaves(ar, st, ps, 0, pos)
	})
	if allocs > 2 {
		t.Fatalf("allocSaves(..., 0) for %d pools allocated %.1f allocs/run, want <= 2", numPools, allocs)
	}
}

func TestSavesReuseTablesOnSaveAndRestore(t *testing.T) {
	// Repeated save and restore into an already-sized place reuse
	// pool tables instead of reallocating them each time.
	const elems = 4096
	ar := &arenaObj{capacity: 1 << 20}
	ar.mem = &memObj{arena: ar, buf: make([]byte, ar.capacity)}
	ev := &evaluator{}
	pos := Pos{Line: 1, Col: 1}

	p := ev.allocPool(ar, elems, TypeI64, pos)
	for i := range elems {
		p.insert(Value{u: uint64(i)}, pos)
	}
	s := ev.allocSaves(ar, NewPoolType(TypeI64), p, 1, pos)
	ev.saveWorld(s, Value{u: 0}, true, p, pos)

	allocs := testing.AllocsPerRun(50, func() {
		ev.saveWorld(s, Value{u: 0}, true, p, pos)
		ev.restoreWorld(p, s, Value{u: 0}, true, pos)
	})
	if allocs > 2 {
		t.Fatalf("steady-state save+restore (%d elems) allocated %.1f allocs/run, want <= 2", elems, allocs)
	}

	// Same for a multi-pool struct.
	st, ps := makeWidePoolStruct(8)
	for i := range 8 {
		ps.poolAt(i).insert(Value{u: uint64(i)}, pos)
	}
	ss := ev.allocSaves(ar, st, ps, 1, pos)
	ev.saveWorld(ss, Value{u: 0}, true, ps, pos)
	structAllocs := testing.AllocsPerRun(50, func() {
		ev.saveWorld(ss, Value{u: 0}, true, ps, pos)
		ev.restoreWorld(ps, ss, Value{u: 0}, true, pos)
	})
	if structAllocs > 2 {
		t.Fatalf("steady-state pool-struct save+restore allocated %.1f allocs/run, want <= 2", structAllocs)
	}
}

func TestSavesIsolationAfterReuse(t *testing.T) {
	t.Parallel()

	// Reusing slice storage on save and restore must never alias
	// backing arrays between the world and a place, or between two places,
	// including after restore, after a discarded attempt (34.5), and across
	// pools that shrank and grew.
	t.Run("shrink_grow_and_cross_place", func(t *testing.T) {
		t.Parallel()
		ar := &arenaObj{capacity: 1 << 16}
		ar.mem = &memObj{arena: ar, buf: make([]byte, ar.capacity)}
		ev := &evaluator{}
		pos := Pos{Line: 1, Col: 1}
		optI64 := NewOptionType(TypeI64)

		p := ev.allocPool(ar, 32, TypeI64, pos)
		s := ev.allocSaves(ar, NewPoolType(TypeI64), p, 2, pos)

		// Grow to 16 elements, remove even ones -> non-empty freeStack.
		hs := make([]Value, 16)
		for i := range 16 {
			hs[i] = p.insert(Value{u: uint64(100 + i)}, pos)
		}
		for i := 0; i < 16; i += 2 {
			p.remove(hs[i], optI64)
		}
		ev.saveWorld(s, Value{u: 0}, true, p, pos)
		snap0 := snapshotPool(p)

		// Shrink down to 2 elements and save in place 1.
		for i := 1; i < 12; i += 2 {
			p.remove(hs[i], optI64)
		}
		ev.saveWorld(s, Value{u: 1}, true, p, pos)
		snap1 := snapshotPool(p)

		// Place 0 still holds the first state.
		ev.restoreWorld(p, s, Value{u: 0}, true, pos)
		if p.length != snap0.length || !slices.Equal(p.slots, snap0.slots) ||
			!slices.Equal(p.rowToSlot, snap0.rowToSlot) || !slices.Equal(p.freeStack, snap0.freeStack) {
			t.Fatalf("place 0 corrupted by world mutation or save(1)")
		}
		ev.restoreWorld(p, s, Value{u: 1}, true, pos)

		// Grow past 16 (to 24 live elements) and mutate further.
		for i := range 22 {
			p.insert(Value{u: uint64(500 + i)}, pos)
		}
		// Overwrite place 0 with the larger state, then verify place 1 is intact.
		ev.saveWorld(s, Value{u: 0}, true, p, pos)
		snap0Big := snapshotPool(p)

		// Restore place 1 (shrinks p's tables in place), mutate p, and verify
		// place 1 still holds snap1 and place 0 still holds snap0Big.
		ev.restoreWorld(p, s, Value{u: 1}, true, pos)
		if p.length != snap1.length || !slices.Equal(p.slots, snap1.slots) ||
			!slices.Equal(p.rowToSlot, snap1.rowToSlot) || !slices.Equal(p.freeStack, snap1.freeStack) {
			t.Fatalf("after restore(1): len=%d slots=%d rowToSlot=%d free=%d, want %d/%d/%d/%d",
				p.length, len(p.slots), len(p.rowToSlot), len(p.freeStack),
				snap1.length, len(snap1.slots), len(snap1.rowToSlot), len(snap1.freeStack))
		}
		// Mutate world after restore(1) — must not show in place 1 or place 0.
		hNew := p.insert(Value{u: 999}, pos)
		p.remove(hs[15], optI64)
		p.remove(hNew, optI64)

		ev.restoreWorld(p, s, Value{u: 1}, true, pos)
		if p.length != snap1.length || !slices.Equal(p.slots, snap1.slots) ||
			!slices.Equal(p.rowToSlot, snap1.rowToSlot) || !slices.Equal(p.freeStack, snap1.freeStack) {
			t.Fatalf("place 1 corrupted by world mutation after restore")
		}
		if row, _, ok := p.lookupHandle(hs[15]); !ok || p.readRow(row).u != 115 {
			t.Fatalf("hs[15] missing or wrong after second restore(1)")
		}

		// Restore place 0 (grows p back to 24 elements) and verify intact.
		ev.restoreWorld(p, s, Value{u: 0}, true, pos)
		if p.length != snap0Big.length || !slices.Equal(p.slots, snap0Big.slots) ||
			!slices.Equal(p.rowToSlot, snap0Big.rowToSlot) || !slices.Equal(p.freeStack, snap0Big.freeStack) {
			t.Fatalf("place 0 corrupted by place 1 restore/mutation")
		}

		// Overwrite place 0 again with a smaller state (shrinks place 0's reused
		// slices), mutate world, then restore place 0 and check it did not alias.
		ev.restoreWorld(p, s, Value{u: 1}, true, pos)
		ev.saveWorld(s, Value{u: 0}, true, p, pos)
		p.insert(Value{u: 777}, pos)
		p.remove(hs[13], optI64)
		ev.restoreWorld(p, s, Value{u: 0}, true, pos)
		if p.length != snap1.length || !slices.Equal(p.slots, snap1.slots) ||
			!slices.Equal(p.rowToSlot, snap1.rowToSlot) || !slices.Equal(p.freeStack, snap1.freeStack) {
			t.Fatalf("shrunk place 0 corrupted by subsequent world mutation")
		}
	})

	t.Run("after_discarded_attempt", func(t *testing.T) {
		t.Parallel()
		src := `struct World {
    items: Pool[i64]
    step: i64
}

fn fail_mutate(w: mut World, s: mut Saves[World], h0: Handle[i64]) -> Result[i64, i64] {
    // Mutate both places and the world, then discard via Err.
    restore(mut w, s, 0)
    let dead = remove(mut w.items, h0)
    let extra = insert(mut w.items, 999)
    w.step = 99
    save(mut s, 0, w)
    save(mut s, 1, w)
    return Err(1)
}

fn main() {
    arena a(4096) {
        var w = World{items: alloc_pool(mut a, 8), step: 1}
        var s: Saves[World] = alloc_saves(mut a, w, 2)
        let h0 = insert(mut w.items, 10)
        let h1 = insert(mut w.items, 20)
        save(mut s, 0, w)

        // Shrink and save in place 1.
        let r0 = remove(mut w.items, h0)
        w.step = 2
        save(mut s, 1, w)

        // Grow again before the attempt.
        let h2 = insert(mut w.items, 30)
        let h3 = insert(mut w.items, 40)
        w.step = 3

        let res = attempt(mut a, fail_mutate(mut w, mut s, h0))

        // World must still be at step 3 with h1, h2, h3.
        print(w.step)
        print(w.items.rows.len)

        // Mutate world now; must not affect places 0 or 1 restored from attempt.
        let r2 = remove(mut w.items, h2)
        let h4 = insert(mut w.items, 50)
        w.step = 4

        // Place 0 must still have step 1 with h0=10, h1=20.
        restore(mut w, s, 0)
        print(w.step)
        print(w.items.rows.len)
        match get(w.items, h0) {
            Some(v) {
                print(v)
            }
            None {
                print(-1)
            }
        }
        // Mutate after restore(0) and save into place 0; place 1 must stay step 2 with only h1=20.
        let h5 = insert(mut w.items, 60)
        w.step = 5
        save(mut s, 0, w)

        restore(mut w, s, 1)
        print(w.step)
        print(w.items.rows.len)
        match get(w.items, h1) {
            Some(v) {
                print(v)
            }
            None {
                print(-1)
            }
        }
    }
}
`
		out, stop := runPoolProg(t, src, 0, 1)
		want := "3\n3\n1\n2\n10\n2\n1\n20\n"
		if stop != nil || out != want {
			t.Fatalf("after discarded attempt: out=%q stop=%+v, want %q and nil", out, stop, want)
		}
	})
}

func makeWidePoolStruct(numPools int) (*Type, *poolStructObj) {
	ar := &arenaObj{capacity: int64(numPools)*64 + 4096}
	ar.mem = &memObj{arena: ar, buf: make([]byte, ar.capacity)}
	ev := &evaluator{}
	pos := Pos{Line: 1, Col: 1}
	poolTyp := NewPoolType(TypeU8)
	fields := make([]StructField, numPools)
	pools := make([]*poolObj, numPools)
	for i := range numPools {
		fields[i] = StructField{Name: fmt.Sprintf("p%d", i), Type: poolTyp}
		pools[i] = ev.allocPool(ar, 1, TypeU8, pos)
	}
	st := ComputeStructLayout("WideWorld", fields)
	ps := &poolStructObj{
		typ:   st,
		mem:   &memObj{buf: make([]byte, st.Size)},
		pools: pools,
	}
	return st, ps
}

func BenchmarkAllocSavesZeroPlaces(b *testing.B) {
	const numPools = 4096
	st, ps := makeWidePoolStruct(numPools)
	ar := &arenaObj{capacity: 64}
	ar.mem = &memObj{arena: ar, buf: make([]byte, 64)}
	ev := &evaluator{}
	pos := Pos{Line: 1, Col: 1}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		ar.used = 0
		_ = ev.allocSaves(ar, st, ps, 0, pos)
	}
}

func BenchmarkSaveRestorePool16K(b *testing.B) {
	const elems = 16384
	ar := &arenaObj{capacity: 1 << 20}
	ar.mem = &memObj{arena: ar, buf: make([]byte, ar.capacity)}
	ev := &evaluator{}
	pos := Pos{Line: 1, Col: 1}
	p := ev.allocPool(ar, elems, TypeI64, pos)
	for i := range elems {
		p.insert(Value{u: uint64(i)}, pos)
	}
	s := ev.allocSaves(ar, NewPoolType(TypeI64), p, 1, pos)
	ev.saveWorld(s, Value{u: 0}, true, p, pos)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		ev.saveWorld(s, Value{u: 0}, true, p, pos)
		ev.restoreWorld(p, s, Value{u: 0}, true, pos)
	}
}
