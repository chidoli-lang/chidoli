package interp

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"
)

// TestAttemptRestoreState checks 34.5 and 32.4: discarding an attempt restores
// every reachable field of every kind of attemptSnapshot, for single and nested
// attempts, under both direct in-place mutations and interpreter operations.
func TestAttemptRestoreState(t *testing.T) {
	t.Parallel()
	kinds := []string{
		"value", "slice", "soa_slice", "list", "pool", "pool_struct",
		"map_i64", "map_handle", "saves", "saves_empty", "arena",
	}
	for _, kind := range kinds {
		for _, ops := range []bool{false, true} {
			for _, nested := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/ops=%v/nested=%v", kind, ops, nested), func(t *testing.T) {
					t.Parallel()
					ev, snapAr := &evaluator{}, newTestArena(64*1024)
					pt, root, slot := makeAttemptObj(ev, kind)
					var pools []*poolObj
					if p, ok := root.(*poolObj); ok {
						pools = []*poolObj{p}
					} else if ps, ok := root.(*poolStructObj); ok {
						pools = []*poolObj{ps.pools[0], ps.pools[1]}
					}
					prevLow := map[uintptr]uint32{}
					for _, p := range pools {
						prevLow[ptrAddr(p)] = p.lowGen
					}
					snap := func() (any, map[uintptr][][2]int64, *memObj) {
						img, ig := takeImage(root), ignoreFor(root)
						fn := &FnDecl{Params: []Param{{Mode: ModeMut}}, ParamTypes: []*Type{pt}, NumSlotParams: 1, NumSlots: 1, ReturnType: TypeI64}
						ev.callArgs = append(ev.callArgs, localSlot{ref: snapAr}, slot)
						ev.startAttempt(instr{typ: NewResultType(TypeI64, TypeStop), extra: &instrExtra{fn: fn}})
						if ar, ok := root.(*arenaObj); ok {
							return img, ig, ar.mem
						}
						return img, ig, nil
					}
					discard := func(before any, ig map[uintptr][][2]int64, childMem *memObj) {
						t.Helper()
						wantLow := map[uintptr]uint32{}
						for _, p := range pools {
							want := expectedLowGen(p, prevLow[ptrAddr(p)])
							wantLow[ptrAddr(p)], prevLow[ptrAddr(p)] = want, want
						}
						ev.abortAttempt(&StopError{Code: "R0101"})
						ev.popOp()
						if d := diffImage(kind, "", 0, "", before, takeImage(root), wantLow, ig); d != "" {
							t.Fatalf("state mismatch after discard: %s", d)
						}
						if childMem != nil && (!childMem.discarded || childMem.buf != nil) {
							t.Fatalf("discarded arena memObj not invalidated: discarded=%v bufNil=%v", childMem.discarded, childMem.buf == nil)
						}
					}
					img0, ig0, outerMem := snap()
					mutateAttemptObj(ev, root, ops, 0)
					if nested {
						img1, ig1, innerMem := snap()
						mutateAttemptObj(ev, root, ops, 1)
						discard(img1, ig1, innerMem)
						mutateAttemptObj(ev, root, ops, 2)
					}
					discard(img0, ig0, outerMem)
				})
			}
		}
	}
}

var (
	attemptPairTyp  = ComputeStructLayout("Pair", []StructField{{Name: "a", Type: TypeI64}, {Name: "b", Type: TypeI32}})
	attemptPoolTyp  = NewPoolType(TypeI64)
	attemptWorldTyp = ComputeStructLayout("World", []StructField{{Name: "p0", Type: attemptPoolTyp}, {Name: "p1", Type: attemptPoolTyp}, {Name: "score", Type: TypeI64}})
	attemptOptI64   = NewOptionType(TypeI64)
	typeOfType      = reflect.TypeOf((*Type)(nil))
)

func makeAttemptObj(ev *evaluator, kind string) (*Type, any, localSlot) {
	switch kind {
	case "value":
		m := &memObj{buf: make([]byte, 40)}
		writeI64s(m.buf, 8, 3, 11)
		return NewArrayType(TypeI64, 3), m, localSlot{mem: m, off: 8}
	case "slice":
		mem, off := ev.allocArena(newTestArena(128), 3, 8, 8, Pos{})
		sv := &sliceView{mem: mem, off: off, elemType: TypeI64, length: 3}
		writeI64s(sv.mem.buf, sv.off, 3, 101)
		return NewSliceType(TypeI64), sv, localSlot{ref: sv}
	case "soa_slice":
		mem, off, tot := ev.allocSoaArena(newTestArena(256), 3, attemptPairTyp, Pos{})
		sv := &soaSliceView{mem: mem, off: off, elemType: attemptPairTyp, length: 3, totalSize: tot}
		writeSoaPairs(sv, 10)
		return NewSoaSliceType(attemptPairTyp), sv, localSlot{ref: sv}
	case "list":
		mem, off := ev.allocArena(newTestArena(256), 6, 8, 8, Pos{})
		lh := &listHeader{mem: mem, off: off, elemType: TypeI64, length: 3, capacity: 6}
		writeI64s(lh.mem.buf, lh.off, 3, 201)
		return NewListType(TypeI64), lh, localSlot{ref: lh}
	case "pool":
		p := populateTestPool(ev, newTestArena(512), 10)
		return attemptPoolTyp, p, localSlot{ref: p}
	case "pool_struct":
		ar := newTestArena(1024)
		p0, p1 := populateTestPool(ev, ar, 100), populateTestPool(ev, ar, 200)
		ps := &poolStructObj{typ: attemptWorldTyp, mem: &memObj{buf: make([]byte, attemptWorldTyp.Size)}, pools: []*poolObj{p0, p1, nil}}
		writeVal(ps.mem.buf, attemptWorldTyp.Fields[2].Offset, TypeI64, Value{u: 42})
		return attemptWorldTyp, ps, localSlot{ref: ps}
	case "map_i64", "map_handle":
		kt := TypeI64
		if kind == "map_handle" {
			kt = NewHandleType(TypeI64)
		}
		m := ev.allocMap(newTestArena(512), 6, kt, TypeI64, Pos{})
		for i := range uint32(3) {
			k := Value{u: uint64(10 + i*10)}
			if kind == "map_handle" {
				k = makeHandle(1, i, i+1)
			}
			m.put(k, Value{u: uint64(100 + i*100)}, attemptOptI64, Pos{})
		}
		return NewMapType(kt, TypeI64), m, localSlot{ref: m}
	case "saves", "saves_empty":
		w := populateTestPool(ev, newTestArena(512), 300)
		sv := ev.allocSaves(newTestArena(2048), attemptPoolTyp, w, 3, Pos{})
		if kind == "saves" {
			ev.saveWorld(sv, Value{u: 0}, true, w, Pos{})
			mutatePool(w, true, 0)
			ev.saveWorld(sv, Value{u: 2}, true, w, Pos{}) // places 0 & 2 filled, 1 empty
		}
		return NewSavesType(attemptPoolTyp), sv, localSlot{ref: sv}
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

func mutateAttemptObj(ev *evaluator, root any, ops bool, s int) {
	switch o := root.(type) {
	case *memObj:
		if !ops {
			flipBytes(o.buf[8:32], byte(0x5a+s))
		} else {
			writeI64s(o.buf, 8, 3, int64(900+s*10))
		}
	case *sliceView:
		if !ops {
			flipBytes(o.mem.buf[o.off:o.off+o.length*8], byte(0x33+s))
		} else {
			writeI64s(o.mem.buf, o.off, o.length, int64(500+s*10))
		}
	case *soaSliceView:
		if !ops {
			flipBytes(o.mem.buf[o.off:o.off+o.totalSize], byte(0x44+s))
		} else {
			writeSoaPairs(o, int64(700+s*10))
		}
	case *listHeader:
		if !ops {
			flipBytes(o.mem.buf[o.off:o.off+o.capacity*8], byte(0x66+s))
			o.length = int64(1 + s%4)
		} else {
			o.length = 4
			writeI64s(o.mem.buf, o.off, 4, int64(600+s*10))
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
			flipBytes(o.mem.buf[o.valsOff:o.valsOff+o.capacity*8], byte(0x99+s))
			for k, v := range o.indexScalar {
				o.indexScalar[k] = v + int64(s+1)
			}
			for k, v := range o.indexHandle {
				o.indexHandle[k] = v + int64(s+1)
			}
			if o.keyType.Kind == TyHandle {
				o.indexHandle[handleKey(makeHandle(9, uint32(s), 7))] = 0
			} else {
				o.indexScalar[uint64(999+s)] = 0
			}
			o.length = 1
		} else {
			k0, k1, kNew := Value{u: 10}, Value{u: 20}, Value{u: uint64(50 + s)}
			if o.keyType.Kind == TyHandle {
				k0, k1, kNew = makeHandle(1, 0, 1), makeHandle(1, 1, 2), makeHandle(2, uint32(s), 5)
			}
			o.remove(k1, attemptOptI64)
			o.put(k0, Value{u: uint64(777 + s)}, attemptOptI64, Pos{})
			o.clear()
			o.put(kNew, Value{u: uint64(555 + s)}, attemptOptI64, Pos{})
		}
	case *savesObj:
		if !ops {
			flipBytes(o.mem.buf[o.off:o.off+o.count*o.layout.placeSize], byte(0xcc+s))
			for _, sp := range o.places {
				pm := &sp.pools[0]
				pm.length = int64(s + 1)
				mutatePoolTables(pm.slots, pm.rowToSlot, pm.freeStack, s)
			}
			if o.places == nil {
				o.places = map[int64]*savedPlace{}
			}
			o.places[1] = &savedPlace{pools: []savedPoolMeta{{length: int64(s + 1)}}}
		} else {
			w := populateTestPool(ev, newTestArena(512), 400+int64(s*10))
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
	ar := &arenaObj{capacity: cap}
	ar.mem = &memObj{arena: ar, buf: make([]byte, cap)}
	return ar
}

func writeI64s(buf []byte, off, n, base int64) {
	for i := range n {
		writeVal(buf, off+i*8, TypeI64, Value{u: uint64(base + i)})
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

func populateTestPool(ev *evaluator, ar *arenaObj, base int64) *poolObj {
	p := ev.allocPool(ar, 6, TypeI64, Pos{})
	var hs [5]Value
	for i := range 5 {
		hs[i] = p.insert(Value{u: uint64(base + int64(i))}, Pos{})
	}
	p.remove(hs[1], attemptOptI64)
	p.remove(hs[3], attemptOptI64)
	return p
}

func mutatePoolTables(slots []poolSlot, rowToSlot, freeStack []uint32, s int) {
	for i := range slots {
		slots[i].gen += uint32(s + 1)
		slots[i].row ^= 1
		slots[i].live = !slots[i].live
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
		p.length = 1
		return
	}
	if p.length > 0 {
		si := p.rowToSlot[0]
		p.remove(makeHandle(p.id, si, p.slots[si].gen), attemptOptI64)
	}
	p.insert(Value{u: uint64(900 + s*2)}, Pos{})
	p.insert(Value{u: uint64(901 + s*2)}, Pos{})
}

func ignoreFor(root any) map[uintptr][][2]int64 {
	m := map[uintptr][][2]int64{}
	addPool := func(p *poolObj) {
		m[ptrAddr(p.mem)] = append(m[ptrAddr(p.mem)], [2]int64{p.rowsOff + p.length*p.elemSize, p.rowsOff + p.capacity*p.elemSize})
	}
	switch o := root.(type) {
	case *listHeader:
		m[ptrAddr(o.mem)] = [][2]int64{{o.off + o.length*8, o.off + o.capacity*8}}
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
			if o.places[idx] == nil {
				base := o.placeOff(idx)
				m[ptrAddr(o.mem)] = append(m[ptrAddr(o.mem)], [2]int64{base, base + o.layout.placeSize})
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

func diffImage(path, parentType string, parentAddr uintptr, field string, a, b any, wantLow map[uintptr]uint32, ignoreBuf map[uintptr][][2]int64) string {
	// Explicit allowlist of fields permitted to differ after restore, by type and field name:
	switch parentType + "." + field {
	case "poolObj.lowGen": // 32.4: raised on restore, never lowered.
		bv, av, want := a.(uint64), b.(uint64), uint64(wantLow[parentAddr])
		if av < bv || av != want {
			return fmt.Sprintf("%s: lowGen = %d, before=%d want=%d (32.4)", path, av, bv, want)
		}
		return ""
	case "mapObj.version": // internal mutation counter incremented on restore; only grows.
		if b.(uint64) <= a.(uint64) {
			return fmt.Sprintf("%s: version = %d, want > %d", path, b.(uint64), a.(uint64))
		}
		return ""
	case "arenaObj.allocCount": // 34.5: allocation counter is not part of arena state; only grows.
		if b.(uint64) < a.(uint64) {
			return fmt.Sprintf("%s: allocCount = %d, want >= %d", path, b.(uint64), a.(uint64))
		}
		return ""
	case "memObj.buf": // bytes beyond current length of list/pool/map, empty Saves places, or arena.used.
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
		return diffImage(path, av.typ, av.addr, "", av.elem, bv.elem, wantLow, ignoreBuf)
	case imgStruct:
		bv := b.(imgStruct)
		for i := range av.fields {
			name := av.typ.Field(i).Name
			if d := diffImage(path+"."+name, av.typ.Name(), parentAddr, name, av.fields[i], bv.fields[i], wantLow, ignoreBuf); d != "" {
				return d
			}
		}
	case []any:
		bv := b.([]any)
		if len(av) != len(bv) {
			return fmt.Sprintf("%s: len %d != %d", path, len(av), len(bv))
		}
		for i := range av {
			if d := diffImage(fmt.Sprintf("%s[%d]", path, i), "", 0, "", av[i], bv[i], wantLow, ignoreBuf); d != "" {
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
			if d := diffImage(fmt.Sprintf("%s[%s]", path, k), "", 0, "", v, bvVal, wantLow, ignoreBuf); d != "" {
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
