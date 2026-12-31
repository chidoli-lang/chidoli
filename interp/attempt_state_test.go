package interp

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestAttemptRestoreState checks 34.5 and 32.4: discarding an attempt via
// abortAttempt restores every reachable field (and pointer identity) of every
// kind of attemptSnapshot, plus the attempt's arena used, stackUsed and the
// lengths of the evaluator's stacks (frames, operands, places, callArgs,
// borrows, openArenas, attempts), for single, nested, and multi-parameter
// attempts, under both direct in-place mutations and interpreter operations.
// Every attempt also has a scalar and a ref parameter before the mut ones.
// Kinds ending in _wide have elements of 16 bytes, those in _empty none.
//
// The few fields that may differ afterwards are listed in diffImage.
//
// Not covered here: the result of the attempt and its room (34.3); discard by
// a returned Err or None, and an inner attempt that is kept; closing the
// arenas and releasing the borrows that a stop leaves open (covered by other
// tests and the random programs).
func TestAttemptRestoreState(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		kinds []string
	}{
		{"value", []string{"value"}},
		{"struct", []string{"struct"}},
		{"slice", []string{"slice"}},
		{"slice_wide", []string{"slice_wide"}},
		{"soa_slice", []string{"soa_slice"}},
		{"list", []string{"list"}},
		{"list_wide", []string{"list_wide"}},
		{"list_empty", []string{"list_empty"}},
		{"pool", []string{"pool"}},
		{"pool_wide", []string{"pool_wide"}},
		{"pool_empty", []string{"pool_empty"}},
		{"pool_struct", []string{"pool_struct"}},
		{"map_i64", []string{"map_i64"}},
		{"map_i64_wide", []string{"map_i64_wide"}},
		{"map_i64_empty", []string{"map_i64_empty"}},
		{"map_handle", []string{"map_handle"}},
		{"saves", []string{"saves"}},
		{"saves_wide", []string{"saves_wide"}},
		{"saves_empty", []string{"saves_empty"}},
		{"saves_struct", []string{"saves_struct"}},
		{"arena", []string{"arena"}},
		{"multi_param", []string{"slice", "pool"}},
	}
	for _, tc := range cases {
		for _, ops := range []bool{false, true} {
			for _, nested := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/ops=%v/nested=%v", tc.name, ops, nested), func(t *testing.T) {
					t.Parallel()
					ev, snapAr := &evaluator{}, newTestArena(64*1024)
					n := len(tc.kinds)
					params := make([]Param, n)
					paramTypes := make([]*Type, n)
					roots := make([]any, n)
					slots := make([]localSlot, n)
					var pools []*poolObj
					var arenas []*arenaObj
					for i, k := range tc.kinds {
						params[i] = Param{Mode: ModeMut}
						paramTypes[i], roots[i], slots[i] = makeAttemptObj(ev, k)
						switch r := roots[i].(type) {
						case *poolObj:
							pools = append(pools, r)
						case *poolStructObj:
							pools = append(pools, r.pools[0], r.pools[1])
						case *arenaObj:
							arenas = append(arenas, r)
						}
					}
					prevLow := map[uintptr]uint32{}
					for _, p := range pools {
						prevLow[ptrAddr(p)] = p.lowGen
					}
					type snapRecord struct {
						evState   evState
						imgs      []any
						igs       []map[uintptr][][2]int64
						childMems []*memObj
					}
					snap := func() snapRecord {
						rec := snapRecord{
							evState: captureEvState(ev, snapAr),
							imgs:    make([]any, n),
							igs:     make([]map[uintptr][][2]int64, n),
						}
						for i, root := range roots {
							rec.imgs[i], rec.igs[i] = takeImage(root), ignoreFor(root)
						}
						fn := &FnDecl{
							Params:          append([]Param{{Mode: ModeNone}, {Mode: ModeRef}}, params...),
							ParamTypes:      append([]*Type{TypeI64, TypeI64}, paramTypes...),
							NumScalarParams: 1,
							NumSlotParams:   n + 1,
							NumSlots:        n + 1,
							FrameCost:       64,
							ReturnType:      TypeI64,
						}
						ev.pushOp(Value{u: 7})
						ev.callArgs = append(ev.callArgs, localSlot{ref: snapAr})
						ev.callArgs = append(ev.callArgs, localSlot{mem: &memObj{buf: make([]byte, 8)}})
						ev.callArgs = append(ev.callArgs, slots...)
						ev.startAttempt(instr{typ: NewResultType(TypeI64, TypeStop), extra: &instrExtra{fn: fn}})
						for _, ar := range arenas {
							rec.childMems = append(rec.childMems, ar.mem)
						}
						return rec
					}
					discard := func(rec snapRecord) {
						t.Helper()
						wantLow := map[uintptr]uint32{}
						for _, p := range pools {
							want := expectedLowGen(p, prevLow[ptrAddr(p)])
							wantLow[ptrAddr(p)], prevLow[ptrAddr(p)] = want, want
						}
						wantAlloc := map[uintptr]uint64{}
						for _, ar := range arenas {
							wantAlloc[ptrAddr(ar)] = ar.allocCount
						}
						// What a stop in the middle of f leaves behind.
						ev.operands = append(ev.operands, Value{})
						ev.places = append(ev.places, placeRef{})
						ev.callArgs = append(ev.callArgs, localSlot{})
						ev.pendingBorrows = append(ev.pendingBorrows, borrowRec{})
						ev.openArenas = append(ev.openArenas, &arenaObj{})
						ev.abortAttempt(&StopError{Code: "R0101"})
						ev.popOp()
						if got := captureEvState(ev, snapAr); got != rec.evState {
							t.Fatalf("evaluator state mismatch after discard:\n got: %+v\nwant: %+v", got, rec.evState)
						}
						for i, root := range roots {
							if d := diffImage(tc.kinds[i], "", 0, "", rec.imgs[i], takeImage(root), wantLow, wantAlloc, rec.igs[i]); d != "" {
								t.Fatalf("state mismatch after discard: %s", d)
							}
						}
						for _, cm := range rec.childMems {
							if !cm.discarded || cm.buf != nil {
								t.Fatalf("discarded arena memObj not invalidated: discarded=%v bufNil=%v", cm.discarded, cm.buf == nil)
							}
						}
					}
					mutateAll := func(step int) {
						for i, root := range roots {
							mutateAttemptObj(ev, paramTypes[i], slots[i], root, ops, step)
						}
					}
					rec0 := snap()
					mutateAll(0)
					if nested {
						rec1 := snap()
						mutateAll(1)
						discard(rec1)
						mutateAll(2)
					}
					discard(rec0)
				})
			}
		}
	}
}

type evState struct {
	arUsed         int64
	stackUsed      int64
	attempts       int
	frames         int
	operands       int
	places         int
	callArgs       int
	pendingBorrows int
	openArenas     int
}

func captureEvState(ev *evaluator, ar *arenaObj) evState {
	return evState{
		arUsed:         ar.used,
		stackUsed:      ev.stackUsed,
		attempts:       len(ev.attempts),
		frames:         len(ev.frames),
		operands:       len(ev.operands),
		places:         len(ev.places),
		callArgs:       len(ev.callArgs),
		pendingBorrows: len(ev.pendingBorrows),
		openArenas:     len(ev.openArenas),
	}
}

var (
	attemptPairTyp  = ComputeStructLayout("Pair", []StructField{{Name: "a", Type: TypeI64}, {Name: "b", Type: TypeI32}})
	attemptPoolTyp  = NewPoolType(TypeI64)
	attemptWorldTyp = ComputeStructLayout("World", []StructField{{Name: "p0", Type: attemptPoolTyp}, {Name: "p1", Type: attemptPoolTyp}, {Name: "score", Type: TypeI64}})
	attemptWideTyp  = ComputeStructLayout("Wide", []StructField{{Name: "a", Type: TypeI64}, {Name: "b", Type: TypeI64}})
	typeOfType      = reflect.TypeOf((*Type)(nil))
)

func makeAttemptPoolStruct(ev *evaluator, base0, base1 int64) *poolStructObj {
	ar := newTestArena(1024)
	p0, p1 := populateTestPool(ev, ar, TypeI64, base0), populateTestPool(ev, ar, TypeI64, base1)
	ps := &poolStructObj{
		typ:   attemptWorldTyp,
		mem:   &memObj{buf: make([]byte, attemptWorldTyp.Size)},
		pools: []*poolObj{p0, p1, nil},
	}
	writeVal(ps.mem.buf, attemptWorldTyp.Fields[2].Offset, TypeI64, Value{u: uint64(base0 + 42)})
	return ps
}

func makeAttemptObj(ev *evaluator, kind string) (*Type, any, localSlot) {
	elem := TypeI64
	kind, wide := strings.CutSuffix(kind, "_wide")
	if wide {
		elem = attemptWideTyp
	}
	switch kind {
	case "value":
		m := &memObj{buf: make([]byte, 40)}
		for i := range 8 {
			m.buf[i] = byte(0xb0 + i)
		}
		writeI64s(m.buf, 8, 3, 11)
		return NewArrayType(TypeI64, 3), m, localSlot{mem: m, off: 8}
	case "struct":
		m := &memObj{buf: make([]byte, 16+attemptPairTyp.Size+8)}
		for i := range 16 {
			m.buf[i] = byte(0xb0 + i)
		}
		writeVal(m.buf, 16+attemptPairTyp.Fields[0].Offset, TypeI64, Value{u: 31})
		writeVal(m.buf, 16+attemptPairTyp.Fields[1].Offset, TypeI32, Value{u: 41})
		return attemptPairTyp, m, localSlot{mem: m, off: 16}
	case "slice":
		mem, off := ev.allocArena(newTestArena(128), 3, elem.Size, 8, Pos{})
		sv := &sliceView{mem: mem, off: off, elemType: elem, length: 3}
		writeElems(sv.mem.buf, sv.off, elem, 3, 101)
		return NewSliceType(elem), sv, localSlot{ref: sv}
	case "soa_slice":
		mem, off, tot := ev.allocSoaArena(newTestArena(256), 3, attemptPairTyp, Pos{})
		sv := &soaSliceView{mem: mem, off: off, elemType: attemptPairTyp, length: 3, totalSize: tot}
		writeSoaPairs(sv, 10)
		return NewSoaSliceType(attemptPairTyp), sv, localSlot{ref: sv}
	case "list", "list_empty":
		mem, off := ev.allocArena(newTestArena(256), 6, elem.Size, 8, Pos{})
		lh := &listHeader{mem: mem, off: off, elemType: elem, capacity: 6}
		if kind == "list" {
			lh.length = 3
			writeElems(lh.mem.buf, lh.off, elem, 3, 201)
		}
		return NewListType(elem), lh, localSlot{ref: lh}
	case "pool":
		p := populateTestPool(ev, newTestArena(512), elem, 10)
		return NewPoolType(elem), p, localSlot{ref: p}
	case "pool_empty":
		p := ev.allocPool(newTestArena(512), 6, elem, Pos{})
		return NewPoolType(elem), p, localSlot{ref: p}
	case "pool_struct":
		ps := makeAttemptPoolStruct(ev, 100, 200)
		return attemptWorldTyp, ps, localSlot{ref: ps}
	case "map_i64", "map_handle", "map_i64_empty":
		kt := TypeI64
		if kind == "map_handle" {
			kt = NewHandleType(TypeI64)
		}
		m := ev.allocMap(newTestArena(512), 6, kt, elem, Pos{})
		for i := range uint32(3) {
			if kind == "map_i64_empty" {
				break
			}
			k := Value{u: uint64(10 + i*10)}
			if kind == "map_handle" {
				k = makeHandle(1, i, i+1)
			}
			m.put(k, elemVal(elem, int64(100+i*100)), NewOptionType(elem), Pos{})
		}
		return NewMapType(kt, elem), m, localSlot{ref: m}
	case "saves", "saves_empty":
		pt := NewPoolType(elem)
		w := populateTestPool(ev, newTestArena(512), elem, 300)
		sv := ev.allocSaves(newTestArena(2048), pt, w, 3, Pos{})
		if kind == "saves" {
			ev.saveWorld(sv, Value{u: 0}, true, w, Pos{})
			mutatePool(w, true, 0)
			ev.saveWorld(sv, Value{u: 2}, true, w, Pos{}) // places 0 & 2 filled, 1 empty
		}
		return NewSavesType(pt), sv, localSlot{ref: sv}
	case "saves_struct":
		ps := makeAttemptPoolStruct(ev, 300, 400)
		sv := ev.allocSaves(newTestArena(4096), attemptWorldTyp, ps, 3, Pos{})
		ev.saveWorld(sv, Value{u: 0}, true, ps, Pos{})
		mutateAttemptObj(ev, attemptWorldTyp, localSlot{ref: ps}, ps, true, 0)
		ev.saveWorld(sv, Value{u: 2}, true, ps, Pos{}) // places 0 & 2 filled, 1 empty
		return NewSavesType(attemptWorldTyp), sv, localSlot{ref: sv}
	case "arena":
		ar := newTestArena(1024)
		for i := range int64(3) {
			mem, off := ev.allocArena(ar, 2, 8, 8, Pos{})
			writeVal(mem.buf, off, TypeI64, Value{u: uint64(701 + i)})
		}
		return TypeArena, ar, localSlot{ref: ar}
	}
	panic(kind)
}

func mutateAttemptObj(ev *evaluator, pt *Type, slot localSlot, root any, ops bool, s int) {
	switch o := root.(type) {
	case *memObj:
		if !ops {
			flipBytes(o.buf[slot.off:slot.off+pt.Size], byte(0x5a+s))
		} else if pt.Kind == TyStruct {
			writeVal(o.buf, slot.off+pt.Fields[0].Offset, TypeI64, Value{u: uint64(900 + s*10)})
			writeVal(o.buf, slot.off+pt.Fields[1].Offset, TypeI32, Value{u: uint64(950 + s*10)})
		} else {
			writeI64s(o.buf, slot.off, 3, int64(900+s*10))
		}
	case *sliceView:
		if !ops {
			flipBytes(o.mem.buf[o.off:o.off+o.length*o.elemType.Size], byte(0x33+s))
		} else {
			writeElems(o.mem.buf, o.off, o.elemType, o.length, int64(500+s*10))
		}
	case *soaSliceView:
		if !ops {
			flipBytes(o.mem.buf[o.off:o.off+o.totalSize], byte(0x44+s))
		} else {
			writeSoaPairs(o, int64(700+s*10))
		}
	case *listHeader:
		if !ops {
			flipBytes(o.mem.buf[o.off:o.off+o.capacity*o.elemType.Size], byte(0x66+s))
			o.length = int64(1 + s%4)
		} else {
			o.length = int64(4 + s%2)
			writeElems(o.mem.buf, o.off, o.elemType, o.length, int64(600+s*10))
		}
	case *poolObj:
		mutatePool(o, ops, s)
	case *poolStructObj:
		mutatePool(o.pools[0], ops, s)
		mutatePool(o.pools[1], ops, s+1)
		if !ops {
			flipBytes(o.mem.buf, byte(0x77+s))
		} else {
			writeVal(o.mem.buf, attemptWorldTyp.Fields[2].Offset, TypeI64, Value{u: uint64(999 + s)})
		}
	case *mapObj:
		if !ops {
			flipBytes(o.mem.buf[o.keysOff:o.keysOff+o.capacity*o.keyType.Size], byte(0x88+s))
			flipBytes(o.mem.buf[o.valsOff:o.valsOff+o.capacity*o.valType.Size], byte(0x99+s))
			for k, v := range o.indexScalar {
				o.indexScalar[k] = v + int64(s+1)
			}
			for k, v := range o.indexHandle {
				o.indexHandle[k] = v + int64(s+1)
			}
			// setKeyIndex also makes the index of a map that was empty.
			if o.keyType.Kind == TyHandle {
				o.setKeyIndex(makeHandle(9, uint32(s), 7), 0)
			} else {
				o.setKeyIndex(Value{u: uint64(999 + s)}, 0)
			}
			o.length = int64(1 + s%2)
		} else {
			k0, k1, kNew := Value{u: 10}, Value{u: 20}, Value{u: uint64(50 + s)}
			if o.keyType.Kind == TyHandle {
				k0, k1, kNew = makeHandle(1, 0, 1), makeHandle(1, 1, 2), makeHandle(2, uint32(s), 5)
			}
			opt := NewOptionType(o.valType)
			o.remove(k1, opt)
			o.put(k0, elemVal(o.valType, int64(777+s)), opt, Pos{})
			o.clear()
			o.put(kNew, elemVal(o.valType, int64(555+s)), opt, Pos{})
			if s%2 == 1 { // another length than step 0 leaves
				o.put(k0, elemVal(o.valType, int64(333+s)), opt, Pos{})
			}
		}
	case *savesObj:
		if !ops {
			flipBytes(o.mem.buf[o.off:o.off+o.count*o.layout.placeSize], byte(0xcc+s))
			for _, sp := range o.places {
				for i := range sp.pools {
					pm := &sp.pools[i]
					pm.length = int64(s + 1 + i)
					mutatePoolTables(pm.slots, pm.rowToSlot, pm.freeStack, s+i)
				}
			}
			if o.places == nil {
				o.places = map[int64]*savedPlace{}
			}
			sp := &savedPlace{pools: make([]savedPoolMeta, len(o.poolIDs))}
			sp.pools[0].length = int64(s + 1)
			o.places[1] = sp
		} else if o.elemType.Kind == TyStruct {
			ps := makeAttemptPoolStruct(ev, 400+int64(s*10), 500+int64(s*10))
			ps.pools[0].id = o.poolIDs[0]
			ps.pools[1].id = o.poolIDs[1]
			if o.places[0] != nil {
				ev.restoreWorld(ps, o, Value{u: 0}, true, Pos{})
				mutateAttemptObj(ev, attemptWorldTyp, localSlot{ref: ps}, ps, true, s+1)
			}
			for idx := range uint64(o.count) {
				ev.saveWorld(o, Value{u: idx}, true, ps, Pos{})
			}
		} else {
			w := populateTestPool(ev, newTestArena(512), o.elemType.Elem, 400+int64(s*10))
			w.id = o.poolIDs[0]
			if o.places[0] != nil {
				ev.restoreWorld(w, o, Value{u: 0}, true, Pos{})
				mutatePool(w, true, s+1)
			}
			for idx := range uint64(o.count) {
				ev.saveWorld(o, Value{u: idx}, true, w, Pos{})
			}
		}
	case *arenaObj:
		if !ops {
			old := o.used
			o.used += 32
			flipBytes(o.mem.buf[old:o.used], byte(0xdd+s))
			o.mems = append(o.mems, &memObj{arena: o, buf: o.mem.buf})
		} else {
			mem, off := ev.allocArena(o, 4, 8, 8, Pos{})
			writeVal(mem.buf, off, TypeI64, Value{u: uint64(800 + s)})
		}
	}
}

func newTestArena(cap int64) *arenaObj {
	ar := &arenaObj{capacity: cap, used: 16}
	buf := make([]byte, cap)
	for i := range 16 {
		buf[i] = byte(0xa0 + i)
	}
	ar.mem = &memObj{arena: ar, buf: buf}
	return ar
}

func writeI64s(buf []byte, off, n, base int64) {
	for i := range n {
		writeVal(buf, off+i*8, TypeI64, Value{u: uint64(base + i)})
	}
}

func elemVal(t *Type, u int64) Value {
	if t == TypeI64 {
		return Value{u: uint64(u)}
	}
	b := make([]byte, attemptWideTyp.Size)
	writeI64s(b, 0, 2, u*1000)
	return Value{ref: b}
}

func writeElems(buf []byte, off int64, t *Type, n, base int64) {
	for i := range n {
		writeVal(buf, off+i*t.Size, t, elemVal(t, base+i))
	}
}

func writeSoaPairs(sv *soaSliceView, base int64) {
	buf := make([]byte, attemptPairTyp.Size)
	for i := range sv.length {
		writeVal(buf, attemptPairTyp.Fields[0].Offset, TypeI64, Value{u: uint64(base + i)})
		writeVal(buf, attemptPairTyp.Fields[1].Offset, TypeI32, Value{u: uint64(base + 100 + i)})
		writeSoaElem(sv.mem.buf, sv.off, attemptPairTyp, sv.length, i, Value{ref: buf})
	}
}

func populateTestPool(ev *evaluator, ar *arenaObj, elem *Type, base int64) *poolObj {
	p := ev.allocPool(ar, 6, elem, Pos{})
	var hs [5]Value
	for i := range 5 {
		hs[i] = p.insert(elemVal(elem, base+int64(i)), Pos{})
	}
	p.remove(hs[1], NewOptionType(elem))
	p.remove(hs[3], NewOptionType(elem))
	return p
}

func mutatePoolTables(slots []poolSlot, rowToSlot, freeStack []uint32, s int) {
	for i := range slots {
		slots[i].gen += uint32(s + 1)
		slots[i].row ^= uint32(s + 1)
		slots[i].live = s%2 == 1
	}
	for i := range rowToSlot {
		rowToSlot[i] ^= uint32(s + 1)
	}
	for i := range freeStack {
		freeStack[i] ^= uint32(s + 1)
	}
}

func mutatePool(p *poolObj, ops bool, s int) {
	if !ops {
		flipBytes(p.mem.buf[p.rowsOff:p.rowsOff+p.capacity*p.elemSize], byte(0x21+s))
		mutatePoolTables(p.slots, p.rowToSlot, p.freeStack, s)
		p.freeStack = append(p.freeStack, uint32(s)) // it may have been empty
		p.length = int64(1 + s%2)                    // another length than step 0 leaves
		return
	}
	if p.length > 0 {
		si := p.rowToSlot[0]
		p.remove(makeHandle(p.id, si, p.slots[si].gen), NewOptionType(p.elemType))
	}
	p.insert(elemVal(p.elemType, int64(900+s*2)), Pos{})
	p.insert(elemVal(p.elemType, int64(901+s*2)), Pos{})
}

func ignoreFor(root any) map[uintptr][][2]int64 {
	m := map[uintptr][][2]int64{}
	addPool := func(p *poolObj) {
		m[ptrAddr(p.mem)] = append(m[ptrAddr(p.mem)], [2]int64{p.rowsOff + p.length*p.elemSize, p.rowsOff + p.capacity*p.elemSize})
	}
	switch o := root.(type) {
	case *listHeader:
		m[ptrAddr(o.mem)] = [][2]int64{{o.off + o.length*o.elemType.Size, o.off + o.capacity*o.elemType.Size}}
	case *poolObj:
		addPool(o)
	case *poolStructObj:
		addPool(o.pools[0])
		addPool(o.pools[1])
	case *mapObj:
		m[ptrAddr(o.mem)] = [][2]int64{
			{o.keysOff + o.length*o.keyType.Size, o.keysOff + o.capacity*o.keyType.Size},
			{o.valsOff + o.length*o.valType.Size, o.valsOff + o.capacity*o.valType.Size},
		}
	case *savesObj:
		for idx := range o.count {
			base := o.placeOff(idx)
			sp := o.places[idx]
			if sp == nil {
				m[ptrAddr(o.mem)] = append(m[ptrAddr(o.mem)], [2]int64{base, base + o.layout.placeSize})
				continue
			}
			// The sizes come from the type, not from the code under test.
			cur := base
			elemSizes := []int64{}
			if o.elemType.Kind == TyStruct {
				cur = base + o.elemType.Size
				for _, f := range o.elemType.Fields {
					if f.Type.Kind == TyPool {
						elemSizes = append(elemSizes, f.Type.Elem.Size)
					}
				}
			} else {
				elemSizes = append(elemSizes, o.elemType.Elem.Size)
			}
			for j := range sp.pools {
				rowStart := base + o.layout.rowsOff[j]
				if rowStart > cur {
					m[ptrAddr(o.mem)] = append(m[ptrAddr(o.mem)], [2]int64{cur, rowStart})
				}
				cur = rowStart + sp.pools[j].length*elemSizes[j]
			}
			if end := base + o.layout.placeSize; end > cur {
				m[ptrAddr(o.mem)] = append(m[ptrAddr(o.mem)], [2]int64{cur, end})
			}
		}
	case *arenaObj:
		m[ptrAddr(o.mem)] = [][2]int64{{o.used, o.capacity}}
		for _, mo := range o.mems {
			m[ptrAddr(mo)] = [][2]int64{{o.used, o.capacity}}
		}
	}
	return m
}

func flipBytes(b []byte, mask byte) {
	for i := range b {
		b[i] ^= mask
	}
}

func ptrAddr(p any) uintptr { return reflect.ValueOf(p).Pointer() }

func expectedLowGen(p *poolObj, prevLow uint32) uint32 {
	want := max(prevLow, p.lowGen)
	for _, sl := range p.slots {
		g := sl.gen
		if sl.live && g < math.MaxUint32 {
			g++
		}
		want = max(want, g)
	}
	return want
}

type imgRef int
type imgPtr struct {
	id   int
	typ  string
	addr uintptr
	elem any
}
type imgStruct struct {
	typ    reflect.Type
	fields []any
}

func takeImage(root any) any { return snapValue(reflect.ValueOf(root), map[[2]uintptr]int{}) }

func snapValue(v reflect.Value, seen map[[2]uintptr]int) any {
	if !v.IsValid() {
		return nil
	}
	t := v.Type()
	switch v.Kind() {
	case reflect.Bool:
		return v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint()
	case reflect.Float32, reflect.Float64:
		return v.Float()
	case reflect.String:
		return v.String()
	case reflect.UnsafePointer:
		return v.Pointer()
	case reflect.Pointer:
		if v.IsNil() {
			return nil
		}
		if t == typeOfType {
			return v.Pointer()
		}
		key := [2]uintptr{reflect.ValueOf(t).Pointer(), v.Pointer()}
		if id, ok := seen[key]; ok {
			return imgRef(id)
		}
		seen[key] = len(seen) + 1
		return imgPtr{seen[key], t.Elem().Name(), v.Pointer(), snapValue(v.Elem(), seen)}
	case reflect.Interface:
		if v.IsNil() {
			return nil
		}
		return snapValue(v.Elem(), seen)
	case reflect.Struct:
		if t.PkgPath() == "weak" {
			return v.FieldByName("u").Pointer()
		}
		fields := make([]any, v.NumField())
		for i := range fields {
			fields[i] = snapValue(v.Field(i), seen)
		}
		return imgStruct{t, fields}
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 {
			return slices.Clone(v.Bytes())
		}
		elems := make([]any, v.Len())
		for i := range elems {
			elems[i] = snapValue(v.Index(i), seen)
		}
		return elems
	case reflect.Map:
		ks, byKey := make([]string, 0, v.Len()), make(map[string]reflect.Value, v.Len())
		for it := v.MapRange(); it.Next(); {
			s := fmt.Sprint(snapValue(it.Key(), nil))
			ks = append(ks, s)
			byKey[s] = it.Value()
		}
		slices.Sort(ks)
		out := make(map[string]any, len(ks))
		for _, k := range ks {
			out[k] = snapValue(byKey[k], seen)
		}
		return out
	default:
		panic(fmt.Sprintf("unsupported reflect kind %v (%v)", v.Kind(), t))
	}
}

func diffImage(path, parentType string, parentAddr uintptr, field string, a, b any, wantLow map[uintptr]uint32, wantAlloc map[uintptr]uint64, ignoreBuf map[uintptr][][2]int64) string {
	// Explicit allowlist of fields and pointer identities permitted to differ after restore:
	//   - poolObj.lowGen: 32.4, raised on restore, never lowered.
	//   - mapObj.version: internal mutation counter incremented on restore; only grows.
	//   - arenaObj.allocCount: internal allocation counter; not rolled back on discard, stays at pre-discard value.
	//   - memObj.buf: bytes beyond current length of list/pool/map, unused bytes of Saves places, or arena.used.
	//   - savedPlace pointer address: snapSaves.restore allocates new savedPlace structs.
	switch parentType + "." + field {
	case "poolObj.lowGen":
		bv, av, want := a.(uint64), b.(uint64), uint64(wantLow[parentAddr])
		if av < bv || av != want {
			return fmt.Sprintf("%s: lowGen = %d, before=%d want=%d (32.4)", path, av, bv, want)
		}
		return ""
	case "mapObj.version":
		if b.(uint64) <= a.(uint64) {
			return fmt.Sprintf("%s: version = %d, want > %d", path, b.(uint64), a.(uint64))
		}
		return ""
	case "arenaObj.allocCount":
		want, ok := wantAlloc[parentAddr]
		if !ok {
			want = a.(uint64)
		}
		if b.(uint64) != want {
			return fmt.Sprintf("%s: allocCount = %d, want %d", path, b.(uint64), want)
		}
		return ""
	case "memObj.buf":
		return diffBytes(path, a.([]byte), b.([]byte), ignoreBuf[parentAddr])
	}
	if reflect.TypeOf(a) != reflect.TypeOf(b) {
		return fmt.Sprintf("%s: type %T != %T", path, a, b)
	}
	switch av := a.(type) {
	case nil:
	case []byte:
		return diffBytes(path, av, b.([]byte), nil)
	case imgPtr:
		bv := b.(imgPtr)
		if av.id != bv.id || av.typ != bv.typ {
			return fmt.Sprintf("%s: ptr #%d/%s != #%d/%s", path, av.id, av.typ, bv.id, bv.typ)
		}
		if av.typ != "savedPlace" && av.addr != bv.addr {
			return fmt.Sprintf("%s: ptr %s addr 0x%x != 0x%x", path, av.typ, av.addr, bv.addr)
		}
		return diffImage(path, av.typ, av.addr, "", av.elem, bv.elem, wantLow, wantAlloc, ignoreBuf)
	case imgStruct:
		bv := b.(imgStruct)
		for i := range av.fields {
			name := av.typ.Field(i).Name
			if d := diffImage(path+"."+name, av.typ.Name(), parentAddr, name, av.fields[i], bv.fields[i], wantLow, wantAlloc, ignoreBuf); d != "" {
				return d
			}
		}
	case []any:
		bv := b.([]any)
		if len(av) != len(bv) {
			return fmt.Sprintf("%s: len %d != %d", path, len(av), len(bv))
		}
		for i := range av {
			if d := diffImage(fmt.Sprintf("%s[%d]", path, i), "", 0, "", av[i], bv[i], wantLow, wantAlloc, ignoreBuf); d != "" {
				return d
			}
		}
	case map[string]any:
		bv := b.(map[string]any)
		if len(av) != len(bv) {
			return fmt.Sprintf("%s: map len %d != %d", path, len(av), len(bv))
		}
		for k, v := range av {
			bvVal, ok := bv[k]
			if !ok {
				return fmt.Sprintf("%s: missing map key %s", path, k)
			}
			if d := diffImage(fmt.Sprintf("%s[%s]", path, k), "", 0, "", v, bvVal, wantLow, wantAlloc, ignoreBuf); d != "" {
				return d
			}
		}
	default:
		if a != b {
			return fmt.Sprintf("%s: %v != %v", path, a, b)
		}
	}
	return ""
}

func diffBytes(path string, a, b []byte, ignore [][2]int64) string {
	if len(a) != len(b) {
		return fmt.Sprintf("%s: len %d != %d", path, len(a), len(b))
	}
	for i := range a {
		if !slices.ContainsFunc(ignore, func(r [2]int64) bool { return int64(i) >= r[0] && int64(i) < r[1] }) && a[i] != b[i] {
			return fmt.Sprintf("%s[%d]: 0x%02x != 0x%02x", path, i, a[i], b[i])
		}
	}
	return ""
}
