package interp

import (
	"math"
	"strings"
	"testing"
	"unsafe"
)

func savesSnapHeldBytes(s *savesSnap) (logical, backing int64) {
	slotSize := int64(unsafe.Sizeof(poolSlot{}))
	for _, sp := range s.savedPlaces {
		logical += int64(len(sp.structBytes))
		backing += int64(cap(sp.structBytes))
		for _, rows := range sp.poolRows {
			logical += int64(len(rows))
			backing += int64(cap(rows))
		}
		for _, pm := range sp.pools {
			logical += int64(len(pm.slots))*slotSize + int64(len(pm.rowToSlot))*4 + int64(len(pm.freeStack))*4 + int64(len(pm.rows))
			backing += int64(cap(pm.slots))*slotSize + int64(cap(pm.rowToSlot))*4 + int64(cap(pm.freeStack))*4 + int64(cap(pm.rows))
		}
	}
	return logical, backing
}

// TestAttemptSavesSnapshotByteBound checks that snapshotSavesArg holds only
// used rows, used-slot metadata, and non-pool struct bytes rather than the
// full reserved placeSize, while savesArgRoom still charges the full reserved
// size (32.3, 34.3, 34.9).
func TestAttemptSavesSnapshotByteBound(t *testing.T) {
	t.Parallel()

	t.Run("PoolF64x8_262144", func(t *testing.T) {
		t.Parallel()
		const capacity = 262144
		const arenaCap = 48 << 20
		ar := &arenaObj{capacity: arenaCap}
		ar.mem = &memObj{arena: ar, buf: make([]byte, arenaCap)}
		ev := &evaluator{}
		pos := Pos{Line: 1, Col: 1}

		p := ev.allocPool(ar, capacity, TypeF64x8, pos)
		sv := ev.allocSaves(ar, NewPoolType(TypeF64x8), p, 1, pos)
		wantRoom := uint64(32 + sv.layout.placeSize)
		if sv.layout.placeSize != 19922984 {
			t.Fatalf("placeSize = %d, want 19922984", sv.layout.placeSize)
		}

		// Case 1: 1 non-empty place with 0 live rows and 0 slots ever used.
		ev.saveWorld(sv, Value{u: 0}, true, p, pos)
		slot := localSlot{ref: sv}
		if room := savesArgRoom(slot); room.overflow || room.total != wantRoom {
			t.Fatalf("savesArgRoom = (%d, overflow=%v), want %d (34.3)", room.total, room.overflow, wantRoom)
		}
		snap := snapshotSavesArg(slot).(*savesSnap)
		if got, capGot := savesSnapHeldBytes(snap); got != 0 || capGot != 0 {
			t.Fatalf("empty-pool place snapshot held (%d len, %d cap) bytes, want (0, 0) (placeSize=%d)", got, capGot, sv.layout.placeSize)
		}

		// Case 2: 0 live rows, 3 slots ever used (all removed -> freeStack len 3).
		elem := make([]byte, TypeF64x8.Size)
		hs := make([]Value, 3)
		for i := range 3 {
			elem[0] = byte(10 + i)
			hs[i] = p.insert(Value{ref: elem}, pos)
		}
		opt := NewOptionType(TypeF64x8)
		for _, h := range hs {
			p.remove(h, opt)
		}
		ev.saveWorld(sv, Value{u: 0}, true, p, pos)
		snap = snapshotSavesArg(slot).(*savesSnap)
		wantUsed3 := 3*int64(unsafe.Sizeof(poolSlot{})) + 3*4
		if got, capGot := savesSnapHeldBytes(snap); got != wantUsed3 || capGot > 256 {
			t.Fatalf("0-live/3-used snapshot held (%d len, %d cap) bytes, want (%d, <=256) (placeSize=%d)", got, capGot, wantUsed3, sv.layout.placeSize)
		}

		// Case 3: 2 live rows, 3 slots ever used (1 freed).
		elem[0] = 0x41
		p.insert(Value{ref: elem}, pos)
		elem[0] = 0x42
		p.insert(Value{ref: elem}, pos)
		ev.saveWorld(sv, Value{u: 0}, true, p, pos)
		snap = snapshotSavesArg(slot).(*savesSnap)
		wantLive2 := 2*TypeF64x8.Size + 3*int64(unsafe.Sizeof(poolSlot{})) + 2*4 + 1*4
		if got, capGot := savesSnapHeldBytes(snap); got != wantLive2 || capGot > 512 {
			t.Fatalf("2-live/3-used snapshot held (%d len, %d cap) bytes, want (%d, <=512) (placeSize=%d)", got, capGot, wantLive2, sv.layout.placeSize)
		}
		if room := savesArgRoom(slot); room.overflow || room.total != wantRoom {
			t.Fatalf("savesArgRoom = (%d, overflow=%v), want %d (34.3)", room.total, room.overflow, wantRoom)
		}
	})

	t.Run("PoolStructTwoLargePools", func(t *testing.T) {
		t.Parallel()
		const capacity = 65536
		const arenaCap = 16 << 20
		ar := &arenaObj{capacity: arenaCap}
		ar.mem = &memObj{arena: ar, buf: make([]byte, arenaCap)}
		ev := &evaluator{}
		pos := Pos{Line: 1, Col: 1}

		metaTyp := ComputeStructLayout("Meta", []StructField{
			{Name: "tick", Type: TypeI64},
			{Name: "flags", Type: TypeU8},
		})
		unitTyp := ComputeStructLayout("Unit", []StructField{
			{Name: "x", Type: TypeF64},
			{Name: "y", Type: TypeF64},
			{Name: "hp", Type: TypeI32},
			{Name: "tag", Type: TypeU8},
		})
		worldTyp := ComputeStructLayout("World", []StructField{
			{Name: "units", Type: NewPoolType(unitTyp)},
			{Name: "meta", Type: metaTyp},
			{Name: "items", Type: NewPoolType(TypeI64)},
			{Name: "frame", Type: TypeI64},
		})
		pUnits := ev.allocPool(ar, capacity, unitTyp, pos)
		pItems := ev.allocPool(ar, capacity, TypeI64, pos)
		ps := &managedStructObj{
			typ:   worldTyp,
			mem:   &memObj{buf: make([]byte, worldTyp.Size)},
			pools: []*poolObj{pUnits, nil, pItems, nil},
		}
		writeVal(ps.mem.buf, worldTyp.Fields[3].Offset, TypeI64, Value{u: 77})
		pUnits.insert(Value{ref: make([]byte, unitTyp.Size)}, pos)
		pUnits.insert(Value{ref: make([]byte, unitTyp.Size)}, pos)
		pItems.insert(Value{u: 5}, pos)

		sv := ev.allocSaves(ar, worldTyp, ps, 2, pos)
		ev.saveWorld(sv, Value{u: 0}, true, ps, pos)

		slot := localSlot{ref: sv}
		wantRoom := uint64(32 + 2*sv.layout.placeSize)
		if room := savesArgRoom(slot); room.overflow || room.total != wantRoom {
			t.Fatalf("savesArgRoom = (%d, overflow=%v), want %d (34.3)", room.total, room.overflow, wantRoom)
		}
		snap := snapshotSavesArg(slot).(*savesSnap)
		wantHeld := worldTyp.Size + 2*unitTyp.Size + TypeI64.Size + 3*int64(unsafe.Sizeof(poolSlot{})) + 3*4
		got, capGot := savesSnapHeldBytes(snap)
		if got != wantHeld || capGot >= sv.layout.placeSize/1000 {
			t.Fatalf("pool-struct snapshot held (%d len, %d cap) bytes, want (%d, <%d) (placeSize=%d)",
				got, capGot, wantHeld, sv.layout.placeSize/1000, sv.layout.placeSize)
		}
	})
}

// TestAttemptSavesDiscardRestoresUsedState checks 34.5, 32.4 and 34.3 end to
// end for Saves[World] with multiple pools, multi-column element structs,
// nested value structs, overwriting places with more or fewer slots, filling
// empty places, nested attempts, handle generations, pool growth after
// restore, and unchanged R0503 room accounting.
func TestAttemptSavesDiscardRestoresUsedState(t *testing.T) {
	t.Parallel()

	const src = `struct Meta {
    tick: i64
    flags: u8
}

struct Unit {
    x: f64
    y: f64
    hp: i32
    tag: u8
}

struct World {
    items: Pool[i64]
    meta: Meta
    units: Pool[Unit]
    frame: i64
}

fn try_restore(w: mut World, s: ref Saves[World], idx: i64) -> i64 {
    restore(mut w, s, idx)
    return 1
}

fn inner_discard(w: mut World, s: mut Saves[World]) -> Result[i64, i64] {
    w.frame = 999
    w.meta = Meta{tick: 9999, flags: 99}
    let h = insert(mut w.units, Unit{x: 9.0, y: 9.0, hp: 99, tag: 9})
    save(mut s, 0, w)
    save(mut s, 2, w)
    return Err(1)
}

fn inner_keep(w: mut World, s: mut Saves[World]) -> i64 {
    w.frame = 555
    w.meta = Meta{tick: 5555, flags: 55}
    for w.items.rows.len > 0 {
        let h = handle_at(w.items, 0)
        let old = remove(mut w.items, h)
    }
    for i in 0..6 {
        let hu = insert(mut w.units, Unit{x: 5.0 + f64(i), y: 6.0 + f64(i), hp: i32(50 + i), tag: u8(50 + i)})
        let hi = insert(mut w.items, 500 + i)
    }
    save(mut s, 0, w)
    save(mut s, 1, w)
    save(mut s, 2, w)
    return 1
}

fn outer_nested_stop(a: mut Arena, w: mut World, s: mut Saves[World]) -> i64 {
    w.frame = 333
    w.meta = Meta{tick: 3333, flags: 33}
    let h = insert(mut w.units, Unit{x: 3.0, y: 4.0, hp: 33, tag: 3})
    save(mut s, 0, w)

    match attempt(mut a, inner_discard(mut w, mut s)) {
        Ok(r) {
            match r {
                Ok(v) {
                    print(v)
                }
                Err(e) {
                    print(e)
                }
            }
        }
        Err(st) {
            print(st.code)
        }
    }

    restore(mut w, s, 0)
    print(w.frame)
    print(w.meta.tick)

    match attempt(mut a, try_restore(mut w, s, 2)) {
        Ok(v) {
            print(v)
        }
        Err(st) {
            print(st.code)
        }
    }

    match attempt(mut a, inner_keep(mut w, mut s)) {
        Ok(v) {
            print(v)
        }
        Err(st) {
            print(st.code)
        }
    }

    let z: i64 = 0
    return 1 / z
}

fn empty_and_err(w: mut World, s: mut Saves[World]) -> Result[i64, Handle[Unit]] {
    for w.units.rows.len > 0 {
        let h = handle_at(w.units, 0)
        let old = remove(mut w.units, h)
    }
    w.frame = 777
    w.meta = Meta{tick: 7777, flags: 77}
    save(mut s, 0, w)
    let ghost = insert(mut w.units, Unit{x: 8.0, y: 8.0, hp: 88, tag: 8})
    save(mut s, 2, w)
    return Err(ghost)
}

fn main() {
    arena mem(32768) {
        arena scratch(16384) {
            arena inner(8192) {
                var w = World{
                    items: alloc_pool(mut mem, 16),
                    meta: Meta{tick: 100, flags: 7},
                    units: alloc_pool(mut mem, 16),
                    frame: 10,
                }
                var s: Saves[World] = alloc_saves(mut mem, w, 3)

                let u0 = insert(mut w.units, Unit{x: 1.5, y: 2.5, hp: 11, tag: 1})
                let u1 = insert(mut w.units, Unit{x: 3.5, y: 4.5, hp: 22, tag: 2})
                let u2 = insert(mut w.units, Unit{x: 5.5, y: 6.5, hp: 33, tag: 3})
                let r1 = remove(mut w.units, u1)
                let it0 = insert(mut w.items, 42)
                save(mut s, 0, w)

                let r0 = remove(mut w.units, u0)
                let r2 = remove(mut w.units, u2)
                let it1 = insert(mut w.items, 84)
                w.frame = 20
                w.meta = Meta{tick: 200, flags: 9}
                save(mut s, 1, w)

                match attempt(mut scratch, outer_nested_stop(mut inner, mut w, mut s)) {
                    Ok(v) {
                        print(v)
                    }
                    Err(st) {
                        print(st.code)
                    }
                }

                var ghost: Handle[Unit] = u1
                match attempt(mut scratch, empty_and_err(mut w, mut s)) {
                    Ok(r) {
                        match r {
                            Ok(v) {
                                print(v)
                            }
                            Err(h) {
                                ghost = h
                            }
                        }
                    }
                    Err(st) {
                        print(st.code)
                    }
                }

                match attempt(mut scratch, try_restore(mut w, s, 2)) {
                    Ok(v) {
                        print(v)
                    }
                    Err(st) {
                        print(st.code)
                    }
                }

                restore(mut w, s, 0)
                print(w.frame)
                print(w.meta.tick)
                print(w.meta.flags)
                print(w.units.rows.len)
                match get(w.units, u0) {
                    Some(u) {
                        print(u.x)
                        print(u.y)
                        print(u.hp)
                        print(u.tag)
                    }
                    None {
                        print(-1)
                    }
                }
                match get(w.units, u2) {
                    Some(u) {
                        print(u.x)
                        print(u.y)
                        print(u.hp)
                        print(u.tag)
                    }
                    None {
                        print(-1)
                    }
                }
                match get(w.units, u1) {
                    Some(u) {
                        print(-1)
                    }
                    None {
                        print(1)
                    }
                }
                match get(w.units, ghost) {
                    Some(u) {
                        print(-1)
                    }
                    None {
                        print(1)
                    }
                }
                match get(w.items, it0) {
                    Some(v) {
                        print(v)
                    }
                    None {
                        print(-1)
                    }
                }

                let grown1 = insert(mut w.units, Unit{x: 10.5, y: 11.5, hp: 44, tag: 4})
                let grown2 = insert(mut w.units, Unit{x: 12.5, y: 13.5, hp: 55, tag: 5})
                print(grown1 == u1)
                print(grown1 == ghost)
                print(w.units.rows.len)
                match get(w.units, grown2) {
                    Some(u) {
                        print(u.hp)
                        print(u.tag)
                    }
                    None {
                        print(-1)
                    }
                }

                restore(mut w, s, 1)
                print(w.frame)
                print(w.meta.tick)
                print(w.meta.flags)
                print(w.units.rows.len)
                print(w.items.rows.len)
                match get(w.items, it1) {
                    Some(v) {
                        print(v)
                    }
                    None {
                        print(-1)
                    }
                }
                let reused = insert(mut w.units, Unit{x: 7.0, y: 8.0, hp: 66, tag: 6})
                print(reused == u0)
                print(reused == u2)
            }
        }
    }
}
`
	want := "" +
		"1\n" + // inner_discard returned Err(1)
		"333\n3333\n" + // outer still sees its own saved place 0
		"509\n" + // place 2 still empty after inner_discard
		"1\n" + // inner_keep returned 1
		"102\n" + // outer_nested_stop divided by zero
		"509\n" + // place 2 still empty after both discarded attempts
		"10\n100\n7\n2\n" + // place 0 non-pool fields + nested Meta + units len
		"1.5\n2.5\n11\n1\n" + // u0 all columns
		"5.5\n6.5\n33\n3\n" + // u2 all columns
		"1\n1\n" + // u1 and ghost are None
		"42\n" + // it0 restored
		"false\nfalse\n4\n55\n5\n" + // grown1 != u1, grown1 != ghost, len=4, grown2 fields
		"20\n200\n9\n0\n2\n84\n" + // place 1 non-pool fields + empty units + 2 items + it1
		"false\nfalse\n" // reused handle != u0 and != u2

	out, _, finalStop := runWithStops(t, src, 0, 1)
	if finalStop != nil {
		t.Fatalf("unexpected stop: %v\nstdout:\n%s", finalStop, out)
	}
	if out != want {
		t.Fatalf("stdout =\n%s\nwant:\n%s", out, want)
	}

	// 34.3, 34.9: room for Saves[Pool[i64]] (cap 100, 1 empty place) is still
	// 32 + (40 + 1200 + 800) = 2072 bytes; 1 byte short stops with R0503.
	const roomSrcExact = `fn noop(s: mut Saves[Pool[i64]]) -> i64 {
    return 1
}

fn main() {
    arena mem(4096) {
        var p: Pool[i64] = alloc_pool(mut mem, 100)
        var s: Saves[Pool[i64]] = alloc_saves(mut mem, p, 1)
        save(mut s, 0, p)
        arena exact(2072) {
            match attempt(mut exact, noop(mut s)) {
                Ok(v) {
                    print(v)
                }
                Err(st) {
                    print(st.code)
                }
            }
        }
    }
}
`
	out, _, finalStop = runWithStops(t, roomSrcExact, 0, 1)
	if finalStop != nil || out != "1\n" {
		t.Fatalf("exact room: out=%q stop=%v, want \"1\\n\", nil", out, finalStop)
	}

	const roomSrcShort = `fn noop(s: mut Saves[Pool[i64]]) -> i64 {
    return 1
}

fn main() {
    arena mem(4096) {
        var p: Pool[i64] = alloc_pool(mut mem, 100)
        var s: Saves[Pool[i64]] = alloc_saves(mut mem, p, 1)
        save(mut s, 0, p)
        arena short(2071) {
            match attempt(mut short, noop(mut s)) {
                Ok(v) {
                    print(v)
                }
                Err(st) {
                    print(st.code)
                }
            }
        }
    }
}
`
	_, _, finalStop = runWithStops(t, roomSrcShort, 0, 1)
	if finalStop == nil || finalStop.Code != "R0503" {
		t.Fatalf("short room: stop=%v, want R0503 (34.3)", finalStop)
	}
}

func BenchmarkSnapshotSaves(b *testing.B) {
	const capacity = 262144
	const arenaCap = 48 << 20

	b.Run("Empty", func(b *testing.B) {
		ar := &arenaObj{capacity: arenaCap}
		ar.mem = &memObj{arena: ar, buf: make([]byte, arenaCap)}
		ev := &evaluator{}
		pos := Pos{Line: 1, Col: 1}
		p := ev.allocPool(ar, capacity, TypeF64x8, pos)
		sv := ev.allocSaves(ar, NewPoolType(TypeF64x8), p, 1, pos)
		ev.saveWorld(sv, Value{u: 0}, true, p, pos)
		slot := localSlot{ref: sv}

		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			snap := snapshotSavesArg(slot)
			snap.restore()
		}
	})

	b.Run("FewRows", func(b *testing.B) {
		ar := &arenaObj{capacity: arenaCap}
		ar.mem = &memObj{arena: ar, buf: make([]byte, arenaCap)}
		ev := &evaluator{}
		pos := Pos{Line: 1, Col: 1}
		p := ev.allocPool(ar, capacity, TypeF64x8, pos)
		for i := range 8 {
			p.insert(Value{ref: make([]byte, TypeF64x8.Size)}, pos)
			if i == 3 {
				h := makeHandle(p.id, 3, p.slots[3].gen)
				p.remove(h, NewOptionType(TypeF64x8))
			}
		}
		sv := ev.allocSaves(ar, NewPoolType(TypeF64x8), p, 1, pos)
		ev.saveWorld(sv, Value{u: 0}, true, p, pos)
		slot := localSlot{ref: sv}

		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			snap := snapshotSavesArg(slot)
			snap.restore()
		}
	})
}

// TestManagedArgRoomUsesPlaceSize checks that managedArgRoom and
// computeManagedPlaceLayout match the constants of 38.5 with zero allocations
// on the attempt room path, handle a struct with no list or slice field, stop
// on a nil field, preserve overflow detection (including in
// computeManagedPlaceLayout), and stop on a closed list or slice arena (32.3,
// 34.3, 38.5, 38.6).
func TestManagedArgRoomUsesPlaceSize(t *testing.T) {
	openMem := &memObj{buf: make([]byte, 256)}
	// Struct size (38.1): Pool[i64] (40) + List[i64] (24) + []i32 (16) + i64 (8) = 88.
	// Place size (32.3, 38.5):
	//   struct bytes: 88
	//   pool metadata: roundUp8(2 * 12) = 24  -> rowsOff[0]  = 88 + 24 = 112
	//   pool rows:     roundUp8(2 * 8)  = 16  -> listOff[0]  = 112 + 16 = 128
	//   list elements: roundUp8(3 * 8)  = 24  -> sliceOff[0] = 128 + 24 = 152
	//   slice elems:   roundUp8(3 * 4)  = 16  (sliceSize[0] = 12)
	//   total: 88 + 24 + 16 + 24 + 16 = 168.
	const (
		wantPlaceSize  = 168
		wantRowsOff0   = 112
		wantListOff0   = 128
		wantSliceOff0  = 152
		wantSliceSize0 = 12
	)
	typ := ComputeStructLayout("W", []StructField{
		{Name: "p", Type: NewPoolType(TypeI64)},
		{Name: "l", Type: NewListType(TypeI64)},
		{Name: "s", Type: NewSliceType(TypeI32)},
		{Name: "n", Type: TypeI64},
	})
	p := &poolObj{id: 1, mem: openMem, elemSize: 8, elemType: TypeI64, capacity: 2}
	lh := &listHeader{mem: openMem, elemType: TypeI64, capacity: 3}
	sv := &sliceView{mem: openMem, elemType: TypeI32, length: 3}
	ms := &managedStructObj{
		typ:    typ,
		mem:    &memObj{buf: make([]byte, typ.Size)},
		pools:  []*poolObj{p, nil, nil, nil},
		lists:  []*listHeader{nil, lh, nil, nil},
		slices: []*sliceView{nil, nil, sv, nil},
	}

	ev := &evaluator{}
	slot := localSlot{ref: ms}
	room := ev.managedArgRoom(typ, slot)
	layout := computeManagedPlaceLayout(typ, ms, nil)
	if room.overflow || room.total != wantPlaceSize {
		t.Fatalf("managedArgRoom = (%d, overflow=%v), want (%d, false)", room.total, room.overflow, wantPlaceSize)
	}
	if layout.placeSize != wantPlaceSize || layout.rowsOff[0] != wantRowsOff0 ||
		layout.listOff[0] != wantListOff0 || layout.sliceOff[0] != wantSliceOff0 ||
		layout.sliceSize[0] != wantSliceSize0 {
		t.Fatalf("layout = %+v, want placeSize=%d rowsOff[0]=%d listOff[0]=%d sliceOff[0]=%d sliceSize[0]=%d",
			layout, wantPlaceSize, wantRowsOff0, wantListOff0, wantSliceOff0, wantSliceSize0)
	}

	// Zero allocations on the attempt room path.
	if allocs := testing.AllocsPerRun(100, func() {
		r := ev.managedArgRoom(typ, slot)
		if r.overflow || r.total != wantPlaceSize {
			t.Fatalf("unexpected room: %+v", r)
		}
	}); allocs != 0 {
		t.Fatalf("managedArgRoom allocated %.1f times per run, want 0", allocs)
	}

	// Struct with no list and no slice field (lists and slices nil).
	// Struct size: Pool[i64] (40) + i64 (8) = 48.
	// Pool capacity 5: metadata roundUp8(5 * 12) = 64 -> rowsOff[0] = 48 + 64 = 112;
	// rows roundUp8(5 * 8) = 40; total = 48 + 64 + 40 = 152.
	const (
		wantPoolOnlySize = 152
		wantPoolOnlyRows = 112
	)
	typPoolOnly := ComputeStructLayout("PoolOnly", []StructField{
		{Name: "p", Type: NewPoolType(TypeI64)},
		{Name: "n", Type: TypeI64},
	})
	p5 := &poolObj{id: 2, mem: openMem, elemSize: 8, elemType: TypeI64, capacity: 5}
	msPoolOnly := &managedStructObj{
		typ:   typPoolOnly,
		mem:   &memObj{buf: make([]byte, typPoolOnly.Size)},
		pools: []*poolObj{p5, nil},
	}
	roomPoolOnly := ev.managedArgRoom(typPoolOnly, localSlot{ref: msPoolOnly})
	layoutPoolOnly := computeManagedPlaceLayout(typPoolOnly, msPoolOnly, nil)
	if roomPoolOnly.overflow || roomPoolOnly.total != wantPoolOnlySize {
		t.Fatalf("pool-only managedArgRoom = (%d, overflow=%v), want (%d, false)",
			roomPoolOnly.total, roomPoolOnly.overflow, wantPoolOnlySize)
	}
	if layoutPoolOnly.placeSize != wantPoolOnlySize || layoutPoolOnly.rowsOff[0] != wantPoolOnlyRows ||
		len(layoutPoolOnly.listOff) != 0 || len(layoutPoolOnly.sliceOff) != 0 {
		t.Fatalf("pool-only layout = %+v, want placeSize=%d rowsOff[0]=%d empty lists/slices",
			layoutPoolOnly, wantPoolOnlySize, wantPoolOnlyRows)
	}

	// Nil pool, list or slice slot stops via internalf.
	for _, tc := range []struct {
		name    string
		pools   []*poolObj
		lists   []*listHeader
		slices  []*sliceView
		wantMsg string
	}{
		{
			name:    "nil_pool",
			pools:   []*poolObj{nil, nil, nil, nil},
			lists:   []*listHeader{nil, lh, nil, nil},
			slices:  []*sliceView{nil, nil, sv, nil},
			wantMsg: "nil pool field",
		},
		{
			name:    "nil_list",
			pools:   []*poolObj{p, nil, nil, nil},
			lists:   []*listHeader{nil, nil, nil, nil},
			slices:  []*sliceView{nil, nil, sv, nil},
			wantMsg: "nil list field",
		},
		{
			name:    "nil_slice",
			pools:   []*poolObj{p, nil, nil, nil},
			lists:   []*listHeader{nil, lh, nil, nil},
			slices:  []*sliceView{nil, nil, nil, nil},
			wantMsg: "nil slice field",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msNil := &managedStructObj{
				typ:    typ,
				mem:    &memObj{buf: make([]byte, typ.Size)},
				pools:  tc.pools,
				lists:  tc.lists,
				slices: tc.slices,
			}
			defer func() {
				se, ok := recover().(*StopError)
				if !ok || !se.IsInternal || !strings.Contains(se.Msg, tc.wantMsg) {
					t.Fatalf("%s managedArgRoom: want internal %q stop, got %v", tc.name, tc.wantMsg, se)
				}
			}()
			ev.managedArgRoom(typ, localSlot{ref: msNil})
		})
	}

	// Overflow on huge list capacity never wraps in managedArgRoom, and stops
	// in computeManagedPlaceLayout (both uint64 overflow and total > MaxInt64).
	msOverflow := &managedStructObj{
		typ:    typ,
		mem:    &memObj{buf: make([]byte, typ.Size)},
		pools:  []*poolObj{p, nil, nil, nil},
		lists:  []*listHeader{nil, {mem: openMem, elemType: TypeI64, capacity: math.MaxInt64}, nil, nil},
		slices: []*sliceView{nil, nil, sv, nil},
	}
	if r := ev.managedArgRoom(typ, localSlot{ref: msOverflow}); !r.overflow {
		t.Fatalf("overflow managedArgRoom = %+v, want overflow=true", r)
	}
	func() {
		defer func() {
			se, ok := recover().(*StopError)
			if !ok || !se.IsInternal || !strings.Contains(se.Msg, "overflow") {
				t.Fatalf("overflow computeManagedPlaceLayout: want internal overflow stop, got %v", se)
			}
		}()
		computeManagedPlaceLayout(typ, msOverflow, nil)
	}()

	// Total fits in uint64 (no roomSum.overflow) but exceeds math.MaxInt64.
	msOverMaxInt64 := &managedStructObj{
		typ:    typ,
		mem:    &memObj{buf: make([]byte, typ.Size)},
		pools:  []*poolObj{p, nil, nil, nil},
		lists:  []*listHeader{nil, {mem: openMem, elemType: TypeI64, capacity: 1 << 60}, nil, nil},
		slices: []*sliceView{nil, nil, sv, nil},
	}
	func() {
		defer func() {
			se, ok := recover().(*StopError)
			if !ok || !se.IsInternal || !strings.Contains(se.Msg, "overflow") {
				t.Fatalf("MaxInt64 computeManagedPlaceLayout: want internal overflow stop, got %v", se)
			}
		}()
		computeManagedPlaceLayout(typ, msOverMaxInt64, nil)
	}()

	// Closed arena on second list field and on second slice field stops.
	typTwo := ComputeStructLayout("W2", []StructField{
		{Name: "p", Type: NewPoolType(TypeI64)},
		{Name: "l0", Type: NewListType(TypeI64)},
		{Name: "l1", Type: NewListType(TypeI64)},
		{Name: "s0", Type: NewSliceType(TypeI32)},
		{Name: "s1", Type: NewSliceType(TypeI32)},
	})
	closedMem := &memObj{arena: &arenaObj{closed: true}}
	for _, tc := range []struct {
		name   string
		lists  []*listHeader
		slices []*sliceView
	}{
		{
			name: "closed_second_list",
			lists: []*listHeader{
				nil,
				{mem: openMem, elemType: TypeI64, capacity: 1},
				{mem: closedMem, elemType: TypeI64, capacity: 1},
				nil,
				nil,
			},
			slices: []*sliceView{
				nil,
				nil,
				nil,
				{mem: openMem, elemType: TypeI32, length: 1},
				{mem: openMem, elemType: TypeI32, length: 1},
			},
		},
		{
			name: "closed_second_slice",
			lists: []*listHeader{
				nil,
				{mem: openMem, elemType: TypeI64, capacity: 1},
				{mem: openMem, elemType: TypeI64, capacity: 1},
				nil,
				nil,
			},
			slices: []*sliceView{
				nil,
				nil,
				nil,
				{mem: openMem, elemType: TypeI32, length: 1},
				{mem: closedMem, elemType: TypeI32, length: 1},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msClosed := &managedStructObj{
				typ:    typTwo,
				mem:    &memObj{buf: make([]byte, typTwo.Size)},
				pools:  []*poolObj{p, nil, nil, nil, nil},
				lists:  tc.lists,
				slices: tc.slices,
			}
			defer func() {
				se, ok := recover().(*StopError)
				if !ok || !se.IsInternal || !strings.Contains(se.Msg, "closed arena") {
					t.Fatalf("%s managedArgRoom: want closed arena stop, got %v", tc.name, se)
				}
			}()
			ev.managedArgRoom(typTwo, localSlot{ref: msClosed})
		})
	}
}
