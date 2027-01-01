package tests

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/interp"
)

// Type rules shared by the random program generators (random_gen_test.go and
// random_views_test.go): one Go type for a generated type, how two of them
// compare (5.8), how one is written in Chidoli, and whether using a place of
// it as a value needs `copy` (9.1, 9.3, 9.6). A kind that a rule does not
// handle panics with its name instead of producing a wrong program.

// lanesTypeInfo describes one predeclared lanes type (section 28.1): its name,
// element type, number of lanes, matching mask type, and interpreter type kinds.
type lanesTypeInfo struct {
	name     string
	elem     string
	lanes    int
	mask     string
	isInt    bool
	signed   bool
	elemBits int
	size     int64
	align    int64
	kind     interp.TypeKind
	maskKind interp.TypeKind
}

var lanesTypes = []lanesTypeInfo{
	{name: "f32x4", elem: "f32", lanes: 4, mask: "boolx4", elemBits: 32, size: 16, align: 4, kind: interp.TyF32x4, maskKind: interp.TyBoolx4},
	{name: "f32x8", elem: "f32", lanes: 8, mask: "boolx8", elemBits: 32, size: 32, align: 4, kind: interp.TyF32x8, maskKind: interp.TyBoolx8},
	{name: "i32x4", elem: "i32", lanes: 4, mask: "boolx4", isInt: true, signed: true, elemBits: 32, size: 16, align: 4, kind: interp.TyI32x4, maskKind: interp.TyBoolx4},
	{name: "i32x8", elem: "i32", lanes: 8, mask: "boolx8", isInt: true, signed: true, elemBits: 32, size: 32, align: 4, kind: interp.TyI32x8, maskKind: interp.TyBoolx8},
	{name: "u32x4", elem: "u32", lanes: 4, mask: "boolx4", isInt: true, signed: false, elemBits: 32, size: 16, align: 4, kind: interp.TyU32x4, maskKind: interp.TyBoolx4},
	{name: "u32x8", elem: "u32", lanes: 8, mask: "boolx8", isInt: true, signed: false, elemBits: 32, size: 32, align: 4, kind: interp.TyU32x8, maskKind: interp.TyBoolx8},
	{name: "f64x4", elem: "f64", lanes: 4, mask: "boolx4", elemBits: 64, size: 32, align: 8, kind: interp.TyF64x4, maskKind: interp.TyBoolx4},
	{name: "f64x8", elem: "f64", lanes: 8, mask: "boolx8", elemBits: 64, size: 64, align: 8, kind: interp.TyF64x8, maskKind: interp.TyBoolx8},
}

type maskTypeInfo struct {
	name  string
	lanes int
	size  int64
	align int64
	kind  interp.TypeKind
}

var maskTypes = []maskTypeInfo{
	{name: "boolx4", lanes: 4, size: 16, align: 4, kind: interp.TyBoolx4},
	{name: "boolx8", lanes: 8, size: 32, align: 4, kind: interp.TyBoolx8},
}

func lanesTypeNamed(name string) lanesTypeInfo {
	for _, lt := range lanesTypes {
		if lt.name == name {
			return lt
		}
	}
	panic(fmt.Sprintf("unknown lanes type %q", name))
}

func lanesTypeForElemAndWidth(elem string, lanes int) lanesTypeInfo {
	for _, lt := range lanesTypes {
		if lt.elem == elem && lt.lanes == lanes {
			return lt
		}
	}
	panic(fmt.Sprintf("unknown lanes type for elem %q width %d", elem, lanes))
}

func lanesTypesForMask(maskName string) []lanesTypeInfo {
	var out []lanesTypeInfo
	for _, lt := range lanesTypes {
		if lt.mask == maskName {
			out = append(out, lt)
		}
	}
	if len(out) == 0 {
		panic(fmt.Sprintf("unknown mask type %q", maskName))
	}
	return out
}

func lanesTypeForKind(k interp.TypeKind) (lanesTypeInfo, bool) {
	for _, lt := range lanesTypes {
		if k == lt.kind {
			return lt, true
		}
	}
	return lanesTypeInfo{}, false
}

func lanesOrMaskTypeName(k interp.TypeKind) (string, bool) {
	for _, lt := range lanesTypes {
		if k == lt.kind {
			return lt.name, true
		}
	}
	for _, mt := range maskTypes {
		if k == mt.kind {
			return mt.name, true
		}
	}
	return "", false
}

func isMaskTypeKind(k interp.TypeKind) bool {
	for _, mt := range maskTypes {
		if k == mt.kind {
			return true
		}
	}
	return false
}

func isIntLanesTypeKind(k interp.TypeKind) bool {
	lt, ok := lanesTypeForKind(k)
	return ok && lt.isInt
}

func isFloatLanesTypeKind(k interp.TypeKind) bool {
	lt, ok := lanesTypeForKind(k)
	return ok && !lt.isInt
}

func lanesCountForKind(k interp.TypeKind) (int, bool) {
	for _, lt := range lanesTypes {
		if k == lt.kind {
			return lt.lanes, true
		}
	}
	for _, mt := range maskTypes {
		if k == mt.kind {
			return mt.lanes, true
		}
	}
	return 0, false
}

type genKind int

const (
	gkPrim genKind = iota
	gkArray
	gkStruct
	gkSlice
	gkList
	gkStr
	gkArena
	gkUnion
	gkOption
	gkResult
	gkVec
	gkSoaArray
	gkSoaSlice
	gkLanes
	gkMask
	gkResource // no generator builds gkResource; it is here for the table of 37.1
)

var genKindNames = [...]string{
	"prim", "array", "struct", "slice", "list", "str", "Arena",
	"union", "Option", "Result", "vec", "soa_array", "soa_slice",
	"lanes", "mask", "resource",
}

func (k genKind) String() string {
	if k >= 0 && int(k) < len(genKindNames) {
		return genKindNames[k]
	}
	return fmt.Sprintf("genKind(%d)", int(k))
}

// unhandledKind stops the generator on a kind that a rule does not handle.
func unhandledKind(rule string, k genKind) {
	panic(fmt.Sprintf("random generator: %s does not handle type kind %v", rule, k))
}

type (
	genType struct {
		kind              genKind
		prim              primInfo
		elem, errTyp      *genType
		arrLen, structIdx int
		unionIdx          int
		vecLen            int
		lanesIdx, maskIdx int
		arrLenStr         string
	}
	genField struct {
		name string
		typ  genType
	}
	genStruct struct {
		name   string
		fields []genField
	}
	genCase struct {
		name       string
		hasPayload bool
		payload    genType
	}
	genUnion struct {
		name  string
		cases []genCase
	}
)

func (t genType) isValue() bool {
	return t.kind == gkPrim || t.kind == gkArray || t.kind == gkStruct || t.kind == gkVec || t.kind == gkLanes || t.kind == gkMask || t.kind == gkSoaArray || t.isTagged()
}
func (t genType) isTagged() bool {
	return t.kind == gkUnion || t.kind == gkOption || t.kind == gkResult
}
func (t genType) isView() bool {
	return t.kind == gkSlice || t.kind == gkList || t.kind == gkStr || t.kind == gkSoaSlice
}
func (t genType) isErrOnlyResult() bool { return t.kind == gkResult && t.elem == nil }
func (t genType) isKept() bool {
	switch t.kind {
	case gkResult, gkResource:
		return true
	case gkOption:
		return t.elem.isKept()
	case gkPrim, gkArray, gkStruct, gkSlice, gkList, gkStr, gkArena, gkUnion, gkVec, gkSoaArray, gkSoaSlice, gkLanes, gkMask:
		return false
	default:
		unhandledKind("isKept", t.kind)
		return false
	}
}
func (t genType) isVec() bool       { return t.kind == gkVec }
func (t genType) isBool() bool      { return t.kind == gkPrim && t.prim.name == "bool" }
func (t genType) isFloat() bool     { return t.kind == gkPrim && t.prim.isFloat }
func (t genType) isInt() bool       { return t.kind == gkPrim && !t.prim.isFloat && t.prim.name != "bool" }
func (t genType) isSignedInt() bool { return t.isInt() && t.prim.signed }
func (t genType) isNumeric() bool   { return t.isInt() || t.isFloat() }

// equal reports whether t and o are the same type (5.8).
func (t genType) equal(o genType) bool {
	for _, k := range []genKind{t.kind, o.kind} {
		if k < gkPrim || k > gkResource {
			unhandledKind("equal", k)
		}
	}
	if t.kind != o.kind {
		return false
	}
	switch t.kind {
	case gkPrim:
		return t.prim.name == o.prim.name
	case gkArray, gkSoaArray:
		return t.arrLen == o.arrLen && t.elem.equal(*o.elem)
	case gkStruct:
		return t.structIdx == o.structIdx
	case gkSlice, gkList, gkOption, gkSoaSlice:
		return t.elem.equal(*o.elem)
	case gkStr, gkArena, gkResource:
		return true
	case gkUnion:
		return t.unionIdx == o.unionIdx
	case gkResult:
		if (t.elem == nil) != (o.elem == nil) {
			return false
		}
		if t.elem != nil && !t.elem.equal(*o.elem) {
			return false
		}
		return t.errTyp.equal(*o.errTyp)
	case gkVec:
		return t.vecLen == o.vecLen
	case gkLanes:
		return t.lanesIdx == o.lanesIdx
	case gkMask:
		return t.maskIdx == o.maskIdx
	}
	unhandledKind("equal", t.kind)
	return false
}

// name writes t in Chidoli syntax.
func (t genType) name(structs []genStruct, unions ...genUnion) string {
	switch t.kind {
	case gkPrim:
		return t.prim.name
	case gkArray:
		return fmt.Sprintf("[%s]%s", t.arrLenStr, t.elem.name(structs, unions...))
	case gkStruct:
		return structs[t.structIdx].name
	case gkSlice:
		return "[]" + t.elem.name(structs, unions...)
	case gkList:
		return "List[" + t.elem.name(structs, unions...) + "]"
	case gkStr:
		return "str"
	case gkArena:
		return "Arena"
	case gkUnion:
		return unions[t.unionIdx].name
	case gkOption:
		return "Option[" + t.elem.name(structs, unions...) + "]"
	case gkResult:
		if t.elem == nil {
			return "Result[" + t.errTyp.name(structs, unions...) + "]"
		}
		return fmt.Sprintf("Result[%s, %s]", t.elem.name(structs, unions...), t.errTyp.name(structs, unions...))
	case gkVec:
		return fmt.Sprintf("Vec%d", t.vecLen)
	case gkSoaArray:
		return fmt.Sprintf("soa [%s]%s", t.arrLenStr, t.elem.name(structs, unions...))
	case gkSoaSlice:
		return "soa []" + t.elem.name(structs, unions...)
	case gkLanes:
		return lanesTypes[t.lanesIdx].name
	case gkMask:
		return maskTypes[t.maskIdx].name
	case gkResource:
		return "resource"
	}
	unhandledKind("name", t.kind)
	return ""
}

// explicitCopy reports whether t is an explicit-copy type (5.7, 21.1, 28.1):
// an array, a column array, a struct with a field of an explicit-copy type, or
// a union, Option or Result with any payload of an explicit-copy type. Lanes,
// masks, vectors, views and Arena are not (9.6, 21.4, 28.1).
func (t genType) explicitCopy(structs []genStruct, unions ...genUnion) bool {
	switch t.kind {
	case gkPrim, gkVec, gkLanes, gkMask, gkSlice, gkList, gkStr, gkArena, gkSoaSlice:
		return false
	case gkArray, gkSoaArray:
		return true
	case gkStruct:
		for _, f := range structs[t.structIdx].fields {
			if f.typ.explicitCopy(structs, unions...) {
				return true
			}
		}
		return false
	case gkUnion:
		for _, c := range unions[t.unionIdx].cases {
			if c.hasPayload && c.payload.explicitCopy(structs, unions...) {
				return true
			}
		}
		return false
	case gkOption:
		return t.elem.explicitCopy(structs, unions...)
	case gkResult:
		return (t.elem != nil && t.elem.explicitCopy(structs, unions...)) || t.errTyp.explicitCopy(structs, unions...)
	}
	unhandledKind("explicitCopy", t.kind)
	return false
}

// placeAsValue writes the place code, of type t, used as a value: wrapped in
// `copy` for an explicit-copy type (9.3), as it is otherwise (9.1). A view or
// Arena place is never used as a value (E6003, 9.6), so asking is a
// generator bug.
func (t genType) placeAsValue(code string, structs []genStruct, unions ...genUnion) string {
	if !t.isValue() {
		unhandledKind("placeAsValue", t.kind)
	}
	if t.explicitCopy(structs, unions...) {
		return "copy(" + code + ")"
	}
	return code
}

func alignUp(n, align int64) int64 {
	return (n + align - 1) / align * align
}

// poolArenaStep advances an arena's used byte count by one alloc_pool(mut a, capN)
// of elements of size elemSize, following 20.4.
func poolArenaStep(used, elemSize, capN int64) int64 {
	s := alignUp(used, 8)
	r := alignUp(s+capN*12, 8)
	return r + capN*elemSize
}

var vecFieldNames = [4]string{"x", "y", "z", "w"}

// elemFields returns the fields of a struct or vector element type for soa (21.1, 21.2).
func elemFields(elem genType, structs []genStruct) []genField {
	switch elem.kind {
	case gkStruct:
		return structs[elem.structIdx].fields
	case gkVec:
		f32 := genType{kind: gkPrim, prim: floatPrims[0]}
		fs := make([]genField, elem.vecLen)
		for i := range fs {
			fs[i] = genField{name: vecFieldNames[i], typ: f32}
		}
		return fs
	default:
		unhandledKind("elemFields", elem.kind)
		return nil
	}
}

// typeLayout is a size and alignment pair in bytes (5.5).
type typeLayout struct {
	size, align int64
}

// arrayLayout returns the size and alignment of [n]T (5.5).
func arrayLayout(n, elemSize, elemAlign int64) (size, align int64) {
	if n == 0 {
		return 1, 1
	}
	return n * elemSize, elemAlign
}

// structLayout returns the size and alignment of a struct from the layouts of
// its fields in declaration order (5.5).
func structLayout(fields []typeLayout) (size, align int64) {
	_, size, align = structOffsets(fields)
	return size, align
}

// structOffsets is structLayout with the offset of each field.
func structOffsets(fields []typeLayout) (offs []int64, size, align int64) {
	align = 1
	for _, f := range fields {
		align = max(align, f.align)
		off := alignUp(size, f.align)
		offs = append(offs, off)
		size = off + f.size
	}
	return offs, alignUp(size, align), align
}

// taggedLayout returns the size and alignment of a union, Option or Result
// from the layouts of its payloads (5.5).
func taggedLayout(payloads ...typeLayout) (size, align int64) {
	if len(payloads) == 0 {
		return 4, 4
	}
	var maxSize, maxAlign int64
	for _, p := range payloads {
		if p.size > maxSize {
			maxSize = p.size
		}
		if p.align > maxAlign {
			maxAlign = p.align
		}
	}
	align = max(maxAlign, 4)
	off := alignUp(4, maxAlign)
	return alignUp(off+maxSize, align), align
}

// soaArrayLayout returns the size and alignment of soa [n]elem (21.2).
func soaArrayLayout(n int64, elem genType, structs []genStruct, unions []genUnion) (size, align int64) {
	fields := elemFields(elem, structs)
	cols := make([]typeLayout, len(fields))
	for i, f := range fields {
		fs, fa := f.typ.layout(structs, unions...)
		cs, ca := arrayLayout(n, fs, fa)
		cols[i] = typeLayout{cs, ca}
	}
	return structLayout(cols)
}

// soaArenaStep advances an arena's used byte count by one alloc_zeroed or
// alloc_filled of a column slice soa []elem of n elements (21.6).
func soaArenaStep(used, n int64, elem genType, structs []genStruct, unions ...genUnion) int64 {
	if n == 0 {
		return used
	}
	_, ea := elem.layout(structs, unions...)
	sz, _ := soaArrayLayout(n, elem, structs, unions)
	return alignUp(used, ea) + sz
}

// layout returns the size and alignment of t in bytes, following 5.5 and 5.11.
func (t genType) layout(structs []genStruct, unions ...genUnion) (size, align int64) {
	switch t.kind {
	case gkPrim:
		switch t.prim.name {
		case "i8", "u8", "bool":
			return 1, 1
		case "i16", "u16":
			return 2, 2
		case "i32", "u32", "f32":
			return 4, 4
		case "i64", "u64", "f64":
			return 8, 8
		}
		panic(fmt.Sprintf("random generator: layout does not handle prim %q", t.prim.name))
	case gkArray:
		es, ea := t.elem.layout(structs, unions...)
		return arrayLayout(int64(t.arrLen), es, ea)
	case gkStruct:
		fs := structs[t.structIdx].fields
		fields := make([]typeLayout, len(fs))
		for i, f := range fs {
			s, a := f.typ.layout(structs, unions...)
			fields[i] = typeLayout{s, a}
		}
		return structLayout(fields)
	case gkUnion:
		var payloads []typeLayout
		for _, c := range unions[t.unionIdx].cases {
			if c.hasPayload {
				s, a := c.payload.layout(structs, unions...)
				payloads = append(payloads, typeLayout{s, a})
			}
		}
		return taggedLayout(payloads...)
	case gkOption:
		s, a := t.elem.layout(structs, unions...)
		return taggedLayout(typeLayout{s, a})
	case gkResult:
		s2, a2 := t.errTyp.layout(structs, unions...)
		if t.elem == nil {
			return taggedLayout(typeLayout{s2, a2})
		}
		s1, a1 := t.elem.layout(structs, unions...)
		return taggedLayout(typeLayout{s1, a1}, typeLayout{s2, a2})
	case gkSlice, gkStr, gkSoaSlice:
		return 16, 8
	case gkList:
		return 24, 8
	case gkVec:
		return int64(t.vecLen) * 4, 4
	case gkLanes:
		lt := lanesTypes[t.lanesIdx]
		return lt.size, lt.align
	case gkMask:
		mt := maskTypes[t.maskIdx]
		return mt.size, mt.align
	case gkSoaArray:
		return soaArrayLayout(int64(t.arrLen), *t.elem, structs, unions)
	}
	unhandledKind("layout", t.kind)
	return 0, 0
}

// TestRandomTypeRules checks the shared type rules on hand-made types: names
// and sameness (5.8), explicit-copy types (5.7) and `copy` on places (9.3,
// 9.6), and that an unknown kind panics with its name.
func TestRandomTypeRules(t *testing.T) {
	i32 := genType{kind: gkPrim, prim: intPrims[2]}
	arr := genType{kind: gkArray, elem: &i32, arrLen: 2, arrLenStr: "g_len"}
	structs := []genStruct{
		{name: "P", fields: []genField{{"x", i32}}},
		{name: "Q", fields: []genField{{"a", arr}, {"p", genType{kind: gkStruct}}}},
	}
	p, q := genType{kind: gkStruct, structIdx: 0}, genType{kind: gkStruct, structIdx: 1}
	unions := []genUnion{
		{name: "U0", cases: []genCase{{name: "A", hasPayload: true, payload: i32}, {name: "B"}}},
		{name: "U1", cases: []genCase{{name: "A", hasPayload: true, payload: q}, {name: "B"}}},
	}
	u0, u1 := genType{kind: gkUnion, unionIdx: 0}, genType{kind: gkUnion, unionIdx: 1}
	optP, optQ := genType{kind: gkOption, elem: &p}, genType{kind: gkOption, elem: &q}
	resP, resQ := genType{kind: gkResult, elem: &i32, errTyp: &u0}, genType{kind: gkResult, elem: &i32, errTyp: &u1}
	resErrP, resErrQ := genType{kind: gkResult, errTyp: &u0}, genType{kind: gkResult, errTyp: &u1}
	sl, ls := genType{kind: gkSlice, elem: &q}, genType{kind: gkList, elem: &i32}
	str, arena := genType{kind: gkStr}, genType{kind: gkArena}
	v2, v3, v4 := genType{kind: gkVec, vecLen: 2}, genType{kind: gkVec, vecLen: 3}, genType{kind: gkVec, vecLen: 4}
	soaArr := genType{kind: gkSoaArray, elem: &p, arrLen: 3, arrLenStr: "3"}
	soaArr0 := genType{kind: gkSoaArray, elem: &q, arrLen: 0, arrLenStr: "0"}
	soaSl := genType{kind: gkSoaSlice, elem: &p}

	for _, c := range []struct {
		typ        genType
		name, used string
	}{
		{i32, "i32", "v"},
		{arr, "[g_len]i32", "copy(v)"},
		{p, "P", "v"},
		{q, "Q", "copy(v)"},
		{u0, "U0", "v"},
		{u1, "U1", "copy(v)"},
		{optP, "Option[P]", "v"},
		{optQ, "Option[Q]", "copy(v)"},
		{resP, "Result[i32, U0]", "v"},
		{resQ, "Result[i32, U1]", "copy(v)"},
		{resErrP, "Result[U0]", "v"},
		{resErrQ, "Result[U1]", "copy(v)"},
		{v2, "Vec2", "v"},
		{v3, "Vec3", "v"},
		{v4, "Vec4", "v"},
		{soaArr, "soa [3]P", "copy(v)"},
		{soaArr0, "soa [0]Q", "copy(v)"},
		{sl, "[]Q", ""},
		{soaSl, "soa []P", ""},
		{ls, "List[i32]", ""},
		{str, "str", ""},
		{arena, "Arena", ""},
	} {
		if got := c.typ.name(structs, unions...); got != c.name {
			t.Errorf("name: got %q, want %q", got, c.name)
		}
		if !c.typ.equal(c.typ) {
			t.Errorf("5.8: %s is not the same as itself", c.name)
		}
		if c.typ.explicitCopy(structs, unions...) != (c.used == "copy(v)") {
			t.Errorf("5.7: explicitCopy(%s) = %v", c.name, !(c.used == "copy(v)"))
		}
		if c.used != "" {
			if got := c.typ.placeAsValue("v", structs, unions...); got != c.used {
				t.Errorf("9.3: place of %s used as %q, want %q", c.name, got, c.used)
			}
		} else {
			expectKindPanic(t, "placeAsValue", c.typ.kind.String(), func() { c.typ.placeAsValue("v", structs, unions...) })
		}
	}

	// 5.8: an array's length is its value, not its spelling (g_len == 2 here).
	i64 := genType{kind: gkPrim, prim: intPrims[3]}
	arr2 := genType{kind: gkArray, elem: &i32, arrLen: 2, arrLenStr: "2"}
	if !arr.equal(arr2) || !arr2.equal(arr) {
		t.Errorf("5.8: [g_len]i32 and [2]i32 with g_len == 2 do not compare as the same")
	}
	// 5.8: two lists built separately with the same element type are the same.
	if ls2 := (genType{kind: gkList, elem: &genType{kind: gkPrim, prim: intPrims[2]}}); !ls.equal(ls2) {
		t.Errorf("5.8: two List[i32] do not compare as the same")
	}
	// 5.7, 9.3: an array nested in the second field still makes an explicit-copy type.
	nested := append(structs, genStruct{name: "R", fields: []genField{{"n", i32}, {"q", q}}})
	r := genType{kind: gkStruct, structIdx: 2}
	if got := r.placeAsValue("v", nested); got != "copy(v)" {
		t.Errorf("9.3: place of R (second field Q has an array) used as %q, want %q", got, "copy(v)")
	}

	arr3 := arr
	arr3.arrLen, arr3.arrLenStr = 3, "3"
	plainP3 := genType{kind: gkArray, elem: &p, arrLen: 3, arrLenStr: "3"}
	slP := genType{kind: gkSlice, elem: &p}
	for _, d := range [][2]genType{{i32, genType{kind: gkPrim, prim: intPrims[3]}}, {arr, arr3}, {p, q}, {u0, u1}, {optP, optQ}, {resP, resQ}, {resP, resErrP}, {resErrP, resErrQ}, {sl, slP}, {ls, sl}, {str, arena},
		{arr2, genType{kind: gkArray, elem: &i64, arrLen: 2, arrLenStr: "2"}},
		{ls, genType{kind: gkList, elem: &i64}},
		{v2, v3}, {v3, v4}, {soaArr, plainP3}, {soaSl, slP}, {soaArr, soaArr0}} {
		if d[0].equal(d[1]) {
			t.Errorf("5.8: %s and %s compare as the same", d[0].name(structs, unions...), d[1].name(structs, unions...))
		}
	}

	bad := genType{kind: gkResource + 1}
	expectKindPanic(t, "name", "genKind(16)", func() { bad.name(structs, unions...) })
	expectKindPanic(t, "equal", "genKind(16)", func() { bad.equal(bad) })
	expectKindPanic(t, "equal", "genKind(16)", func() { bad.equal(i32) })
	expectKindPanic(t, "equal", "genKind(16)", func() { i32.equal(bad) })
	expectKindPanic(t, "explicitCopy", "genKind(16)", func() { bad.explicitCopy(structs, unions...) })
	expectKindPanic(t, "layout", "genKind(16)", func() { bad.layout(structs, unions...) })
	expectKindPanic(t, "isKept", "genKind(16)", func() { bad.isKept() })
	expectKindPanic(t, "layout", "Arena", func() { arena.layout(structs, unions...) })

	// 37.1: kept types.
	res1 := genType{kind: gkResult, errTyp: &i32}
	res2 := genType{kind: gkResult, elem: &i64, errTyp: &i32}
	optRes1 := genType{kind: gkOption, elem: &res1}
	optOptRes1 := genType{kind: gkOption, elem: &optRes1}
	optRes2 := genType{kind: gkOption, elem: &res2}
	arrRes1 := genType{kind: gkArray, elem: &res1, arrLen: 2, arrLenStr: "2"}
	optI64 := genType{kind: gkOption, elem: &i64}
	optOptI64 := genType{kind: gkOption, elem: &optI64}
	resrc := genType{kind: gkResource}
	optResrc := genType{kind: gkOption, elem: &resrc}
	optOptResrc := genType{kind: gkOption, elem: &optResrc}
	for _, tc := range []struct {
		name string
		typ  genType
		want bool
	}{
		{"Result[i32]", res1, true},
		{"Result[i64, i32]", res2, true},
		{"Option[Result[i32]]", optRes1, true},
		{"Option[Option[Result[i32]]]", optOptRes1, true},
		{"Option[Result[i64, i32]]", optRes2, true},
		{"resource", resrc, true},
		{"Option[resource]", optResrc, true},
		{"Option[Option[resource]]", optOptResrc, true},
		{"[2]Result[i32]", arrRes1, false},
		{"Option[i64]", optI64, false},
		{"Option[Option[i64]]", optOptI64, false},
		{"i64", i64, false},
		{"struct", p, false},
		{"union", u0, false},
		{"Arena", arena, false},
		{"[]i32", sl, false},
		{"List[i32]", ls, false},
		{"str", str, false},
		{"Vec2", v2, false},
		{"f32x4", genType{kind: gkLanes, lanesIdx: 0}, false},
		{"boolx4", genType{kind: gkMask, maskIdx: 0}, false},
	} {
		if got := tc.typ.isKept(); got != tc.want {
			t.Errorf("37.1: isKept(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
	for li, lt := range lanesTypes {
		lTyp := genType{kind: gkLanes, lanesIdx: li}
		if got := lTyp.name(structs, unions...); got != lt.name {
			t.Errorf("lanes name: got %q, want %q", got, lt.name)
		}
		if !lTyp.equal(lTyp) || lTyp.equal(genType{kind: gkLanes, lanesIdx: (li + 1) % len(lanesTypes)}) || lTyp.equal(genType{kind: gkMask, maskIdx: 0}) {
			t.Errorf("5.8: lanes equality wrong for %s", lt.name)
		}
		if lTyp.explicitCopy(structs, unions...) || lTyp.placeAsValue("v", structs, unions...) != "v" {
			t.Errorf("28.1: %s should be an implicit-copy value type", lt.name)
		}
		expectKindPanic(t, "elemFields", "lanes", func() { elemFields(lTyp, structs) })
	}
	for mi, mt := range maskTypes {
		mTyp := genType{kind: gkMask, maskIdx: mi}
		if got := mTyp.name(structs, unions...); got != mt.name {
			t.Errorf("mask name: got %q, want %q", got, mt.name)
		}
		if !mTyp.equal(mTyp) || mTyp.equal(genType{kind: gkMask, maskIdx: 1 - mi}) {
			t.Errorf("5.8: mask equality wrong for %s", mt.name)
		}
		if mTyp.explicitCopy(structs, unions...) || mTyp.placeAsValue("v", structs, unions...) != "v" {
			t.Errorf("28.1: %s should be an implicit-copy value type", mt.name)
		}
		expectKindPanic(t, "elemFields", "mask", func() { elemFields(mTyp, structs) })
	}

	// 5.5, 5.11, 21.2, 22.2: sizes and alignments.
	u8 := genType{kind: gkPrim, prim: intPrims[4]}
	u16 := genType{kind: gkPrim, prim: intPrims[5]}
	f32 := genType{kind: gkPrim, prim: floatPrims[0]}
	f64 := genType{kind: gkPrim, prim: floatPrims[1]}
	arr0 := genType{kind: gkArray, elem: &i64, arrLen: 0, arrLenStr: "0"}
	u16Arr2 := genType{kind: gkArray, elem: &u16, arrLen: 2, arrLenStr: "2"}
	padStructs := []genStruct{
		{name: "Pad", fields: []genField{{"a", u8}, {"b", i64}, {"c", u8}}},
		{name: "Tile", fields: []genField{{"kind", u8}, {"height", f32}, {"links", u16Arr2}}},
		{name: "TailPad", fields: []genField{{"a", i64}, {"b", u8}}},
		{name: "Mix", fields: []genField{{"a", u8}, {"b", v3}, {"c", i64}}},
	}
	tile := genType{kind: gkStruct, structIdx: 1}
	tailPad := genType{kind: gkStruct, structIdx: 2}
	mix := genType{kind: gkStruct, structIdx: 3}
	soaTile3 := genType{kind: gkSoaArray, elem: &tile, arrLen: 3, arrLenStr: "3"}
	soaTile0 := genType{kind: gkSoaArray, elem: &tile, arrLen: 0, arrLenStr: "0"}
	soaTailPad3 := genType{kind: gkSoaArray, elem: &tailPad, arrLen: 3, arrLenStr: "3"}
	soaMix2 := genType{kind: gkSoaArray, elem: &mix, arrLen: 2, arrLenStr: "2"}
	soaMix3 := genType{kind: gkSoaArray, elem: &mix, arrLen: 3, arrLenStr: "3"}
	emptyUnion := []genUnion{{name: "E", cases: []genCase{{name: "A"}, {name: "B"}}}}
	for _, tc := range []struct {
		typ       genType
		st        []genStruct
		un        []genUnion
		wantSize  int64
		wantAlign int64
	}{
		{u8, nil, nil, 1, 1},
		{i32, nil, nil, 4, 4},
		{i64, nil, nil, 8, 8},
		{v2, nil, nil, 8, 4},
		{v3, nil, nil, 12, 4},
		{v4, nil, nil, 16, 4},
		{arr0, nil, nil, 1, 1},
		{arr2, nil, nil, 8, 4},
		{genType{kind: gkStruct, structIdx: 0}, padStructs, nil, 24, 8},
		{soaTile3, padStructs, nil, 28, 4},
		{soaTile0, padStructs, nil, 3, 1},
		{soaTailPad3, padStructs, nil, 32, 8},
		{soaMix2, padStructs, nil, 48, 8},
		{soaMix3, padStructs, nil, 64, 8},
		{soaSl, structs, unions, 16, 8},
		{genType{kind: gkOption, elem: &u8}, nil, nil, 8, 4},
		{genType{kind: gkOption, elem: &f64}, nil, nil, 16, 8},
		{genType{kind: gkUnion, unionIdx: 0}, nil, emptyUnion, 4, 4},
		{genType{kind: gkResult, elem: &f64, errTyp: &u8}, nil, nil, 16, 8},
		{genType{kind: gkResult, errTyp: &u8}, nil, nil, 8, 4},
		{genType{kind: gkResult, errTyp: &f64}, nil, nil, 16, 8},
		{sl, structs, unions, 16, 8},
		{str, structs, unions, 16, 8},
		{ls, structs, unions, 24, 8},
	} {
		gotS, gotA := tc.typ.layout(tc.st, tc.un...)
		if gotS != tc.wantSize || gotA != tc.wantAlign {
			t.Errorf("5.5/5.11/21.2/22.2: layout(%s) = (%d, %d), want (%d, %d)",
				tc.typ.name(tc.st, tc.un...), gotS, gotA, tc.wantSize, tc.wantAlign)
		}
	}
	// 21.6: column slice arena usage (exact size, alignment rounding, and 0 takes no byte).
	if got := soaArenaStep(0, 3, tile, padStructs); got != 28 {
		t.Errorf("21.6: soaArenaStep(0, 3, Tile) = %d, want 28", got)
	}
	if got := soaArenaStep(5, 3, tile, padStructs); got != 36 {
		t.Errorf("21.6: soaArenaStep(5, 3, Tile) = %d, want 36", got)
	}
	if got := soaArenaStep(5, 0, tile, padStructs); got != 5 {
		t.Errorf("21.6: soaArenaStep(5, 0, Tile) = %d, want 5", got)
	}
	// 20.4: pool arena usage.
	if got := poolArenaStep(0, 8, 4); got != 80 {
		t.Errorf("20.4: poolArenaStep(0, 8, 4) = %d, want 80", got)
	}
	if got := poolArenaStep(poolArenaStep(0, 1, 3), 8, 2); got != 88 {
		// first: s=0, r=alignUp(36,8)=40, used=43; second: s=48, r=alignUp(72,8)=72, used=88
		t.Errorf("20.4: sequential poolArenaStep = %d, want 88", got)
	}
}

func expectKindPanic(t *testing.T, rule, kind string, f func()) {
	t.Helper()
	defer func() {
		msg, _ := recover().(string)
		if !strings.Contains(msg, rule) || !strings.Contains(msg, kind) {
			t.Errorf("%s on kind %s: want a panic naming both, got %q", rule, kind, msg)
		}
	}()
	f()
}

// TestLayoutModel checks the shared 5.5 layout functions (arrayLayout,
// structLayout, taggedLayout) and mType.layout on values worked out by hand
// from rule 5.5, including length-0 arrays.
func TestLayoutModel(t *testing.T) {
	t.Parallel()

	arr0i64S, arr0i64A := arrayLayout(0, 8, 8)
	arr0i64 := typeLayout{arr0i64S, arr0i64A}

	for _, tc := range []struct {
		name               string
		n, elemS, elemA    int64
		wantSize, wantAlgn int64
	}{
		{"[0]i64", 0, 8, 8, 1, 1},
		{"[0]u8", 0, 1, 1, 1, 1},
		{"[1]u8", 1, 1, 1, 1, 1},
		{"[3]i32", 3, 4, 4, 12, 4},
		{"[2]Handle[T]", 2, 12, 4, 24, 4},
	} {
		gotS, gotA := arrayLayout(tc.n, tc.elemS, tc.elemA)
		if gotS != tc.wantSize || gotA != tc.wantAlgn {
			t.Errorf("5.5: arrayLayout(%s) = (%d, %d), want (%d, %d)",
				tc.name, gotS, gotA, tc.wantSize, tc.wantAlgn)
		}
	}

	for _, tc := range []struct {
		name               string
		fields             []typeLayout
		wantSize, wantAlgn int64
	}{
		{"{u8}", []typeLayout{{1, 1}}, 1, 1},
		{"{u8, i64, u8}", []typeLayout{{1, 1}, {8, 8}, {1, 1}}, 24, 8},
		{"{u8, [0]i64, u16}", []typeLayout{{1, 1}, arr0i64, {2, 2}}, 4, 2},
		{"{u8, [0]i64, u8}", []typeLayout{{1, 1}, arr0i64, {1, 1}}, 3, 1},
		{"{i64, [0]i64, u8}", []typeLayout{{8, 8}, arr0i64, {1, 1}}, 16, 8},
	} {
		gotS, gotA := structLayout(tc.fields)
		if gotS != tc.wantSize || gotA != tc.wantAlgn {
			t.Errorf("5.5: structLayout(%s) = (%d, %d), want (%d, %d)",
				tc.name, gotS, gotA, tc.wantSize, tc.wantAlgn)
		}
	}

	for _, tc := range []struct {
		name               string
		payloads           []typeLayout
		wantSize, wantAlgn int64
	}{
		{"empty_union", nil, 4, 4},
		{"Option[u8]", []typeLayout{{1, 1}}, 8, 4},
		{"Option[f64]", []typeLayout{{8, 8}}, 16, 8},
		{"Option[[0]i64]", []typeLayout{arr0i64}, 8, 4},
		{"Result[u8, f64]", []typeLayout{{1, 1}, {8, 8}}, 16, 8},
		{"union(12/4, 8/8)", []typeLayout{{12, 4}, {8, 8}}, 24, 8},
		{"union(5/1, 2/2)", []typeLayout{{5, 1}, {2, 2}}, 12, 4},
	} {
		gotS, gotA := taggedLayout(tc.payloads...)
		if gotS != tc.wantSize || gotA != tc.wantAlgn {
			t.Errorf("5.5: taggedLayout(%s) = (%d, %d), want (%d, %d)",
				tc.name, gotS, gotA, tc.wantSize, tc.wantAlgn)
		}
	}

	// Length-0 arrays in random_modules_test.go types (mType.layout).
	mU8 := mType{kind: mkPrim, prim: intPrims[4]}
	mU16 := mType{kind: mkPrim, prim: intPrims[5]}
	mI64 := mType{kind: mkPrim, prim: intPrims[3]}
	mArr0 := mType{kind: mkArray, arrLen: 0, elem: mPtr(mI64)}
	g := &modGen{
		structs: []mStructDecl{
			{name: "Mid", fields: []mField{{"a", mU8}, {"z", mArr0}, {"b", mU16}}},
		},
		genStructs: []mStructDecl{
			{name: "Wrap", typeParams: []string{"A"}, fields: []mField{
				{"a", mU8},
				{"z", mType{kind: mkTypeParam, tpName: "A"}},
				{"b", mU16},
			}},
		},
	}
	for _, tc := range []struct {
		name               string
		typ                mType
		wantSize, wantAlgn int64
	}{
		{"[0]i64", mArr0, 1, 1},
		{"Mid{u8, [0]i64, u16}", mType{kind: mkStruct, declIdx: 0}, 4, 2},
		{"Wrap[[0]i64]", mType{kind: mkGenStruct, declIdx: 0, typeArgs: []mType{mArr0}}, 4, 2},
		{"Option[[0]i64]", mType{kind: mkOption, elem: mPtr(mArr0)}, 8, 4},
		{"Result[[0]i64, u8]", mType{kind: mkResult, elem: mPtr(mArr0), errTyp: mPtr(mU8)}, 8, 4},
	} {
		gotS, gotA := tc.typ.layout(g)
		if gotS != tc.wantSize || gotA != tc.wantAlgn {
			t.Errorf("5.5: mType.layout(%s) = (%d, %d), want (%d, %d)",
				tc.name, gotS, gotA, tc.wantSize, tc.wantAlgn)
		}
	}

	// Rule 28.1, 36.2: sizes, alignments and places (struct field offsets,
	// array element offsets, union/Option/Result payload offsets, and
	// soa column offsets) for all eight lanes types and both masks.
	u8T := genType{kind: gkPrim, prim: intPrims[4]}
	var allLanesAndMasks []struct {
		typ                 genType
		name                string
		wantSize, wantAlign int64
	}
	for li, lt := range lanesTypes {
		step := int64(4)
		if lt.elem == "f64" {
			step = 8
		}
		wS := int64(lt.lanes) * step
		wA := step
		allLanesAndMasks = append(allLanesAndMasks, struct {
			typ                 genType
			name                string
			wantSize, wantAlign int64
		}{genType{kind: gkLanes, lanesIdx: li}, lt.name, wS, wA})
	}
	for mi, mt := range maskTypes {
		allLanesAndMasks = append(allLanesAndMasks, struct {
			typ                 genType
			name                string
			wantSize, wantAlign int64
		}{genType{kind: gkMask, maskIdx: mi}, mt.name, int64(mt.lanes) * 4, 4})
	}
	var allFields []genField
	for idx, item := range allLanesAndMasks {
		// Alone: size and alignment.
		gotS, gotA := item.typ.layout(nil)
		if gotS != item.wantSize || gotA != item.wantAlign {
			t.Errorf("36.2: layout(%s) = (%d, %d), want (%d, %d)",
				item.name, gotS, gotA, item.wantSize, item.wantAlign)
		}
		// In arrays: [0]T and [3]T.
		elemCopy := item.typ
		arr0T := genType{kind: gkArray, elem: &elemCopy, arrLen: 0, arrLenStr: "0"}
		if s0, a0 := arr0T.layout(nil); s0 != 1 || a0 != 1 {
			t.Errorf("36.2: layout([0]%s) = (%d, %d), want (1, 1)", item.name, s0, a0)
		}
		arr3T := genType{kind: gkArray, elem: &elemCopy, arrLen: 3, arrLenStr: "3"}
		if s3, a3 := arr3T.layout(nil); s3 != 3*item.wantSize || a3 != item.wantAlign {
			t.Errorf("36.2: layout([3]%s) = (%d, %d), want (%d, %d)", item.name, s3, a3, 3*item.wantSize, item.wantAlign)
		}
		// In structs (after a 1-byte u8 and followed by a 1-byte u8).
		st := []genStruct{{name: "Wrap", fields: []genField{{"head", u8T}, {"mid", item.typ}, {"tail", u8T}}}}
		offs, stS, stA := structOffsets([]typeLayout{{1, 1}, {item.wantSize, item.wantAlign}, {1, 1}})
		gotStS, gotStA := (genType{kind: gkStruct, structIdx: 0}).layout(st)
		wantMidOff := item.wantAlign // 4 for alignment-4 types, 8 for f64x4/f64x8
		wantStS := alignUp(wantMidOff+item.wantSize+1, item.wantAlign)
		if gotStS != wantStS || gotStA != item.wantAlign || stS != wantStS || stA != item.wantAlign || offs[1] != wantMidOff {
			t.Errorf("36.2: struct{u8, %s, u8} = (size=%d, align=%d, offs=%v), want (size=%d, align=%d, midOff=%d)",
				item.name, gotStS, gotStA, offs, wantStS, item.wantAlign, wantMidOff)
		}
		// In Option, Result, and union.
		optT := genType{kind: gkOption, elem: &elemCopy}
		wantPayOff := alignUp(4, item.wantAlign)
		wantTagS := alignUp(wantPayOff+item.wantSize, item.wantAlign)
		if os, oa := optT.layout(nil); os != wantTagS || oa != item.wantAlign {
			t.Errorf("36.2: layout(Option[%s]) = (%d, %d), want (%d, %d)", item.name, os, oa, wantTagS, item.wantAlign)
		}
		resT := genType{kind: gkResult, elem: &u8T, errTyp: &elemCopy}
		if rs, ra := resT.layout(nil); rs != wantTagS || ra != item.wantAlign {
			t.Errorf("36.2: layout(Result[u8, %s]) = (%d, %d), want (%d, %d)", item.name, rs, ra, wantTagS, item.wantAlign)
		}
		un := []genUnion{{name: "U", cases: []genCase{{name: "Empty"}, {name: "Val", hasPayload: true, payload: item.typ}}}}
		if us, ua := (genType{kind: gkUnion, unionIdx: 0}).layout(nil, un...); us != wantTagS || ua != item.wantAlign {
			t.Errorf("36.2: layout(union(%s)) = (%d, %d), want (%d, %d)", item.name, us, ua, wantTagS, item.wantAlign)
		}
		allFields = append(allFields, genField{name: fmt.Sprintf("f%d", idx), typ: item.typ})
	}
	// In soa: soa [3]AllLanes with all 8 lanes types and both masks as columns.
	allSt := []genStruct{{name: "AllLanes", fields: allFields}}
	allElem := genType{kind: gkStruct, structIdx: 0}
	soaAll3 := genType{kind: gkSoaArray, elem: &allElem, arrLen: 3, arrLenStr: "3"}
	// Column sizes for N=3: f32x4=48, f32x8=96, i32x4=48, i32x8=96, u32x4=48, u32x8=96 (sum 432, multiple of 8!),
	// f64x4=96 (off 432), f64x8=192 (off 528), boolx4=48 (off 720), boolx8=96 (off 768..864), align 8 -> total 864.
	if ss, sa := soaAll3.layout(allSt); ss != 864 || sa != 8 {
		t.Errorf("36.2: layout(soa [3]AllLanes) = (%d, %d), want (864, 8)", ss, sa)
	}
	soaAll0 := genType{kind: gkSoaArray, elem: &allElem, arrLen: 0, arrLenStr: "0"}
	if ss0, sa0 := soaAll0.layout(allSt); ss0 != 10 || sa0 != 1 {
		t.Errorf("36.2: layout(soa [0]AllLanes) = (%d, %d), want (10, 1)", ss0, sa0)
	}
}
