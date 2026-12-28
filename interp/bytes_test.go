package interp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"runtime"
	"strings"
	"testing"
)

func TestAppendBytesUnchangedOnR0504(t *testing.T) {
	t.Parallel()

	// Verify that when append_bytes stops with R0504 (short by 1 byte),
	// neither lh.length nor any byte in the list's backing memory changes (33.2).
	mem := &memObj{buf: []byte{0x11, 0x22, 0xaa, 0xbb, 0xcc}}
	lh := &listHeader{mem: mem, off: 0, elemType: TypeU8, length: 2, capacity: 5}
	// 3 bytes of room left, i32 needs 4 bytes.
	vMem := &memObj{buf: []byte{0x02, 0x01, 0x00, 0x00}}

	var caught *StopError
	func() {
		defer func() {
			if r := recover(); r != nil {
				if se, ok := r.(*StopError); ok {
					caught = se
				} else {
					panic(r)
				}
			}
		}()
		appendBytes(lh, TypeI32, vMem, 0, Pos{Line: 10, Col: 5})
	}()

	if caught == nil || caught.Code != "R0504" {
		t.Fatalf("got stop %+v, want R0504", caught)
	}
	if lh.length != 2 {
		t.Fatalf("list length changed to %d, want 2", lh.length)
	}
	wantBuf := []byte{0x11, 0x22, 0xaa, 0xbb, 0xcc}
	if !bytes.Equal(mem.buf, wantBuf) {
		t.Fatalf("list buffer changed to %x, want %x", mem.buf, wantBuf)
	}
}

func writeTypeBytes(t *testing.T, typ *Type, src []byte, dst []byte) int64 {
	t.Helper()
	w := byteWriter{dst: dst[:0:len(dst)], limit: int64(len(dst))}
	if !w.writeType(typ, src, 0) {
		t.Fatalf("value has more than %d bytes", len(dst))
	}
	return int64(len(w.dst))
}

func TestWriteReadCanonicalNaNs(t *testing.T) {
	t.Parallel()

	// Every f32 NaN bit pattern writes as 00 00 c0 7f; only that pattern reads back (33.1, 33.3).
	nan32s := []uint32{
		0x7fc00000, // canonical qNaN
		0x7fc00001, // payloaded qNaN
		0x7f800001, // signaling NaN
		0xffc00000, // negative qNaN
		0xff800001, // negative signaling NaN
		0xffffffff, // all-ones NaN
	}
	want32 := []byte{0x00, 0x00, 0xc0, 0x7f}
	for _, bits := range nan32s {
		var src [4]byte
		binary.LittleEndian.PutUint32(src[:], bits)
		var dst [4]byte
		n := writeTypeBytes(t, TypeF32, src[:], dst[:])
		if n != 4 || !bytes.Equal(dst[:], want32) {
			t.Fatalf("f32 NaN 0x%08x wrote %x (n=%d), want %x", bits, dst, n, want32)
		}
		var out [4]byte
		endPos, ok := readTypeBytes(TypeF32, src[:], 0, out[:], 0)
		wantOK := bits == canonNaN32
		if ok != wantOK || (wantOK && endPos != 4) {
			t.Fatalf("read f32 NaN 0x%08x: ok=%v endPos=%d, want ok=%v", bits, ok, endPos, wantOK)
		}
	}

	// Same for f64: canonical 00 00 00 00 00 00 f8 7f.
	nan64s := []uint64{
		0x7ff8000000000000, // canonical qNaN
		0x7ff8000000000001, // payloaded qNaN
		0x7ff0000000000001, // signaling NaN
		0xfff8000000000000, // negative qNaN
		0xfff0000000000001, // negative signaling NaN
		0xffffffffffffffff, // all-ones NaN
	}
	want64 := []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xf8, 0x7f}
	for _, bits := range nan64s {
		var src [8]byte
		binary.LittleEndian.PutUint64(src[:], bits)
		var dst [8]byte
		n := writeTypeBytes(t, TypeF64, src[:], dst[:])
		if n != 8 || !bytes.Equal(dst[:], want64) {
			t.Fatalf("f64 NaN 0x%016x wrote %x (n=%d), want %x", bits, dst, n, want64)
		}
		var out [8]byte
		endPos, ok := readTypeBytes(TypeF64, src[:], 0, out[:], 0)
		wantOK := bits == canonNaN64
		if ok != wantOK || (wantOK && endPos != 8) {
			t.Fatalf("read f64 NaN 0x%016x: ok=%v endPos=%d, want ok=%v", bits, ok, endPos, wantOK)
		}
	}
}

func TestReadBytesNeverStopsOrOverAllocates(t *testing.T) {
	// 33.3: huge tag values, extreme at positions, and malformed bytes never
	// stop. The allocation checks below are bounds on the interpreter, not 33.3.
	uType := NewUnionType("U", []UnionCase{
		{Name: "A"},
		{Name: "B", Payload: TypeU64},
	})
	optU := NewOptionType(uType)
	data := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	sv := &sliceView{mem: &memObj{buf: data}, off: 0, elemType: TypeU8, length: int64(len(data))}

	positions := []int64{math.MinInt64, -100, -1, 0, 1, 11, 12, 13, math.MaxInt64}
	for _, p := range positions {
		atMem := &memObj{buf: make([]byte, 8)}
		writeVal(atMem.buf, 0, TypeI64, Value{u: uint64(p)})
		res := readBytes(optU, sv, atMem, 0)
		if tag := caseTag(optU, res.bytes()); tag != 0 {
			t.Fatalf("at=%d: got Some, want None", p)
		}
		gotAt := int64(readVal(atMem.buf, 0, TypeI64).u)
		if gotAt != p {
			t.Fatalf("at=%d: at changed to %d after None", p, gotAt)
		}
	}

	// Interpreter bound: reads with huge tags must not allocate more bytes than
	// a read with a small invalid tag plus a small margin.
	const rounds = 5
	const reads = 1000
	const byteMargin = 64
	atMem := &memObj{buf: make([]byte, 8)}
	measureBytesPerRead := func(name string, tag uint32) uint64 {
		buf := make([]byte, 12)
		binary.LittleEndian.PutUint32(buf[:4], tag)
		caseSV := &sliceView{mem: &memObj{buf: buf}, off: 0, elemType: TypeU8, length: int64(len(buf))}
		writeVal(atMem.buf, 0, TypeI64, Value{u: 0})
		// Warm up once before measuring.
		if gotTag := caseTag(optU, readBytes(optU, caseSV, atMem, 0).bytes()); gotTag != 0 {
			t.Fatalf("%s: warmup got Some, want None", name)
		}
		// TotalAlloc counts the whole process, so the smallest of several rounds
		// counts: something else would have to allocate in each of them.
		perRead := uint64(math.MaxUint64)
		for range rounds {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for range reads {
				res := readBytes(optU, caseSV, atMem, 0)
				if gotTag := caseTag(optU, res.bytes()); gotTag != 0 {
					t.Fatalf("%s: got Some, want None", name)
				}
			}
			runtime.ReadMemStats(&after)
			perRead = min(perRead, (after.TotalAlloc-before.TotalAlloc)/reads)
		}
		t.Logf("%s: %d bytes/read", name, perRead)
		return perRead
	}
	baseBytes := measureBytesPerRead("small_invalid_tag", 2)
	if baseBytes > 256 {
		t.Fatalf("small_invalid_tag: allocated %d bytes/read, want <= 256", baseBytes)
	}
	for _, tc := range []struct {
		name string
		tag  uint32
	}{
		{"tag_65535", 65535},
		{"tag_max_u32", math.MaxUint32},
	} {
		perRead := measureBytesPerRead(tc.name, tc.tag)
		if perRead > baseBytes+byteMargin {
			t.Fatalf("%s: allocated %d bytes/read, want <= %d (base %d + margin %d)", tc.name, perRead, baseBytes+byteMargin, baseBytes, byteMargin)
		}
	}

	// Interpreter bound: decoding a value with many tags must take O(1)
	// allocations, so allocating per tag fails.
	const tagCount = 100
	const maxAllocs = 10
	optMany := NewOptionType(NewArrayType(uType, tagCount))
	manyBuf := make([]byte, tagCount*4) // tagCount copies of case 0 (A)
	manySV := &sliceView{mem: &memObj{buf: manyBuf}, off: 0, elemType: TypeU8, length: int64(len(manyBuf))}
	allocs := testing.AllocsPerRun(100, func() {
		binary.LittleEndian.PutUint64(atMem.buf, 0)
		res := readBytes(optMany, manySV, atMem, 0)
		if caseTag(optMany, res.bytes()) != 1 {
			t.Fatalf("many tags: got None, want Some")
		}
		if at := binary.LittleEndian.Uint64(atMem.buf); at != tagCount*4 {
			t.Fatalf("many tags: at = %d after the read, want %d", at, tagCount*4)
		}
	})
	t.Logf("many_tags (%d tags): %.1f allocs/run", tagCount, allocs)
	if allocs > maxAllocs {
		t.Fatalf("many tags (%d tags): %.1f allocs/run, want <= %d", tagCount, allocs, maxAllocs)
	}
}

func TestIsByteType(t *testing.T) {
	t.Parallel()

	enemy := ComputeStructLayout("Enemy", []StructField{{Name: "hp", Type: TypeI64}})
	handle := NewHandleType(enemy)
	res := &Type{Kind: TyResource, Name: "File", Size: 8, Align: 8}
	withHandle := ComputeStructLayout("WithHandle", []StructField{{Name: "h", Type: handle}})
	tagUnused := ComputeStructLayout("Tag", []StructField{{Name: "number", Type: TypeI64}})
	tagUnused.TypeArgs = []*Type{handle}

	cases := []struct {
		name string
		typ  *Type
		want bool
	}{
		{"i64", TypeI64, true},
		{"f32x8", TypeF32x8, true},
		{"boolx4", TypeBoolx4, true},
		{"Vec3", TypeVec3, true},
		{"Option[Vec3]", NewOptionType(TypeVec3), true},
		{"Tag[Handle[Enemy]]", tagUnused, true},
		{"[0]u8", NewArrayType(TypeU8, 0), true},
		{"soa [0]Enemy", NewSoaArrayType(enemy, 0), true},
		{"Handle[Enemy]", handle, false},
		{"Option[Handle[Enemy]]", NewOptionType(handle), false},
		{"[0]Handle[Enemy]", NewArrayType(handle, 0), false},
		{"WithHandle", withHandle, false},
		{"Option[File]", NewOptionType(res), false},
		{"str", TypeStr, false},
		{"[]u8", NewSliceType(TypeU8), false},
		{"List[u8]", NewListType(TypeU8), false},
	}
	for _, tc := range cases {
		if got := tc.typ.IsByteType(); got != tc.want {
			t.Errorf("IsByteType(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Each type carries the one before twice, so a walk that forgets what it has
// seen would need 2^50 steps.
func TestIsByteTypeLooksOnceAtSharedTypes(t *testing.T) {
	t.Parallel()

	typ := TypeU8
	for range 50 {
		typ = NewResultType(typ, typ)
	}
	if !typ.IsByteType() {
		t.Error("a chain of results of u8 is a byte type")
	}
}

func TestBytesFrameCost(t *testing.T) {
	t.Parallel()

	// 11.3, 33.2, 33.3: append_bytes(mut out, big) borrows both arguments, so big (1024 bytes)
	// adds 16 bytes for the ref argument and does not add 1024 to the frame cost.
	// read_bytes(data, mut at) adds result Option[u16] (8) + 16 (ref data) + 16 (mut at).
	src := `fn f(out: mut List[u8], big: ref [1024]u8) {
    append_bytes(mut out, big)
}

fn g(data: ref []u8, at: mut i64) -> Option[u16] {
    return read_bytes(data, mut at)
}

fn main() {}
`
	cp := mustCheck(t, src)
	want := map[string]int64{
		"f": 256 + 16 + 16 + (16 + 16),
		"g": 256 + 16 + 16 + 8 + (8 + 16 + 16),
	}
	seen := make(map[string]bool, len(want))
	for _, fn := range cp.Program.Funcs {
		if w, ok := want[fn.Name]; ok {
			seen[fn.Name] = true
			if fn.FrameCost != w {
				t.Errorf("cost(%s) = %d, want %d", fn.Name, fn.FrameCost, w)
			}
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("function %s not found in program", name)
		}
	}
}

func TestCheckByteTypeReusesTable(t *testing.T) {
	// The checker reuses one byte-type table across all append_bytes and
	// read_bytes calls in a program check, so repeated checks on a wide struct
	// do not reallocate or re-walk its fields.
	const fields = 2000
	const calls = 400
	var sb strings.Builder
	sb.WriteString("struct Wide {\n")
	for i := range fields {
		fmt.Fprintf(&sb, "    f%d: [1]u8\n", i)
	}
	sb.WriteString("}\n\nfn main() {\n    arena a(16) {\n        var out: List[u8] = alloc_list(mut a, 16)\n        let w: Wide = zeroed()\n        var at: i64 = 0\n        var r: Option[Wide] = None\n")
	for range calls {
		sb.WriteString("        append_bytes(mut out, w)\n")
		sb.WriteString("        r = read_bytes(out, mut at)\n")
	}
	sb.WriteString("    }\n}\n")
	toks, err := Lex([]byte(sb.String()))
	if err != nil {
		t.Fatal(err)
	}
	prog, err := Parse(toks)
	if err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := Check(prog); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	// Without a per-program cache, 400 calls on 2,000 distinct array types
	// allocate >60 MB for maps alone; with the cache, the whole Check stays
	// well under 20 MB.
	const maxBytes = 20 << 20
	if got := after.TotalAlloc - before.TotalAlloc; got > maxBytes {
		t.Fatalf("Check allocated %d bytes for %d calls on %d fields, want <= %d", got, calls, fields, maxBytes)
	}

	// Direct check: repeated checker.isByteType calls on the same wide type
	// allocate nothing after the first lookup (both byte and non-byte types).
	sFields := make([]StructField, fields)
	for i := range fields {
		sFields[i] = StructField{Name: fmt.Sprintf("f%d", i), Type: NewArrayType(TypeU8, 1)}
	}
	wide := ComputeStructLayout("Wide", sFields)
	nonByte := ComputeStructLayout("WideBad", append(append([]StructField(nil), sFields...), StructField{
		Name: "h",
		Type: NewHandleType(TypeI64),
	}))
	c := &checker{}
	if !c.isByteType(wide) {
		t.Fatal("wide should be a byte type")
	}
	if c.isByteType(nonByte) {
		t.Fatal("nonByte should not be a byte type")
	}
	// A second look at a type that is no byte type must not walk its fields.
	if ok, known := c.byteTypes[nonByte]; ok || !known {
		t.Fatalf("table has %v, %v for nonByte, want false, true", ok, known)
	}
	allocs := testing.AllocsPerRun(100, func() {
		if !c.isByteType(wide) || c.isByteType(nonByte) {
			t.Fatal("cached isByteType returned wrong result")
		}
	})
	if allocs != 0 {
		t.Fatalf("cached checker.isByteType allocated %.1f allocs/run, want 0", allocs)
	}
}

func TestAppendBytesRoom(t *testing.T) {
	// When vTyp.Size <= room, appendBytes writes directly with 0 allocs;
	// when vTyp.Size > room, it still fits if the value's bytes fit, and leaves
	// the list untouched on R0504 even when earlier fields fit in room.
	pairTyp := ComputeStructLayout("Pair", []StructField{
		{Name: "a", Type: TypeI32},
		{Name: "b", Type: TypeI32},
	})
	vMem := &memObj{buf: []byte{1, 2, 3, 4, 5, 6, 7, 8}}
	pos := Pos{Line: 1, Col: 1}

	// Direct path: vTyp.Size (8) <= room (8) allocates nothing.
	lh := &listHeader{mem: &memObj{buf: make([]byte, 8)}, elemType: TypeU8, capacity: 8}
	allocs := testing.AllocsPerRun(100, func() {
		lh.length = 0
		appendBytes(lh, pairTyp, vMem, 0, pos)
	})
	if allocs != 0 {
		t.Fatalf("appendBytes direct path allocated %.1f allocs/run, want 0", allocs)
	}
	if lh.length != 8 || !bytes.Equal(lh.mem.buf, vMem.buf) {
		t.Fatalf("direct path wrote len=%d buf=%x, want len=8 buf=%x", lh.length, lh.mem.buf, vMem.buf)
	}

	// Tight-room fit path: Option[i64] has Size 16, but None writes only 4 bytes.
	optI64 := NewOptionType(TypeI64)
	noneMem := &memObj{buf: make([]byte, optI64.Size)}
	tight := &listHeader{mem: &memObj{buf: []byte{0xaa, 0xbb, 0xcc, 0xdd}}, elemType: TypeU8, capacity: 4}
	appendBytes(tight, optI64, noneMem, 0, pos)
	if tight.length != 4 || !bytes.Equal(tight.mem.buf, []byte{0, 0, 0, 0}) {
		t.Fatalf("tight fit wrote len=%d buf=%x, want len=4 buf=00000000", tight.length, tight.mem.buf)
	}

	// Tight-room R0504 path: first field (4 bytes) fits in room (5 bytes), second
	// field overflows; list length and buffer must stay untouched.
	orig := []byte{0x11, 0xaa, 0xbb, 0xcc, 0xdd, 0xee}
	failLH := &listHeader{mem: &memObj{buf: append([]byte(nil), orig...)}, elemType: TypeU8, length: 1, capacity: 6}
	got := catchStop(func() { appendBytes(failLH, pairTyp, vMem, 0, pos) })
	if got == nil || got.Code != "R0504" {
		t.Fatalf("tight R0504 got stop %+v, want R0504", got)
	}
	if failLH.length != 1 || !bytes.Equal(failLH.mem.buf, orig) {
		t.Fatalf("tight R0504 modified list: len=%d buf=%x, want len=1 buf=%x", failLH.length, failLH.mem.buf, orig)
	}
}

func BenchmarkCheckByteTypeRepeated(b *testing.B) {
	const fields = 8000
	const calls = 8000
	var sb strings.Builder
	sb.WriteString("struct Wide {\n")
	for i := range fields {
		fmt.Fprintf(&sb, "    f%d: [1]u8\n", i)
	}
	sb.WriteString("}\n\nfn main() {\n    arena a(16) {\n        var out: List[u8] = alloc_list(mut a, 16)\n        let w: Wide = zeroed()\n")
	for range calls {
		sb.WriteString("        append_bytes(mut out, w)\n")
	}
	sb.WriteString("    }\n}\n")
	src := sb.String()
	toks, err := Lex([]byte(src))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		prog, err := Parse(toks)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := Check(prog); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAppendBytesDeepStruct(b *testing.B) {
	const depth = 900
	const elems = 65536
	typ := ComputeStructLayout("S0", []StructField{{Name: "x", Type: TypeU8}})
	for i := 1; i < depth; i++ {
		typ = ComputeStructLayout(fmt.Sprintf("S%d", i), []StructField{{Name: "inner", Type: typ}})
	}
	arrTyp := NewArrayType(typ, elems)
	vMem := &memObj{buf: make([]byte, arrTyp.Size)}
	lh := &listHeader{
		mem:      &memObj{buf: make([]byte, elems)},
		elemType: TypeU8,
		capacity: elems,
	}
	pos := Pos{Line: 1, Col: 1}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		lh.length = 0
		appendBytes(lh, arrTyp, vMem, 0, pos)
	}
}
