package tests

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Random program generator and independent specification model for sections 32
// (saves) and 33 (bytes from values). Each generated program exercises both
// sections in one file, predicts exact stdout and stop code/location from the
// rules without using interp/, and runs through both compiler and interpreter
// (with sanitizer coverage on a deterministic subset).

type sbCovKind int

const (
	sbCovOnePool sbCovKind = iota
	sbCovTwoPools
	sbCovInsert
	sbCovSet
	sbCovRemove
	sbCovSave
	sbCovRestore
	sbCovOldRestore
	sbCovRepeatedRestore
	sbCovOuterHandles
	sbCovExtList
	sbCovExtMap
	sbCovStopR0201Save
	sbCovStopR0201Restore
	sbCovStopR0509
	sbCovStopR0510Save
	sbCovStopR0510Restore
	sbCovStopR0504
	sbCovI8
	sbCovI16
	sbCovI32
	sbCovI64
	sbCovU8
	sbCovU16
	sbCovU32
	sbCovU64
	sbCovF32
	sbCovF64
	sbCovNaN
	sbCovPosInf
	sbCovNegInf
	sbCovNegZero
	sbCovBool
	sbCovDistinct
	sbCovDInt
	sbCovDFloat
	sbCovDBool
	sbCovStruct
	sbCovUnion
	sbCovArray
	sbCovArrayZero
	sbCovSoa
	sbCovSoaZero
	sbCovOption
	sbCovResult
	sbCovResultErrOnly
	sbCovResultErrU8
	sbCovResultErrI16
	sbCovResultErrI32
	sbCovResultErrI64
	sbCovVec2
	sbCovVec3
	sbCovVec4
	sbCovF32x4
	sbCovF32x8
	sbCovI32x4
	sbCovI32x8
	sbCovU32x4
	sbCovU32x8
	sbCovF64x4
	sbCovF64x8
	sbCovBoolx4
	sbCovBoolx8
	sbCovReadShort
	sbCovReadBadBool
	sbCovReadBadTag
	sbCovReadBadNaN
	sbCovReadBadMask
	sbCovReadBadLaneNaN
	sbCovPoolSaves
	sbCovRowHandles
	sbCovReadOOBPos
	sbCovReadChangedValid
	sbCovCount
)

var sbCovNames = [sbCovCount]string{
	"one_pool", "two_pools", "insert", "set", "remove", "save", "restore",
	"old_restore", "repeated_restore", "outer_handles", "ext_list", "ext_map",
	"stop_R0201_save", "stop_R0201_restore", "stop_R0509",
	"stop_R0510_save", "stop_R0510_restore", "stop_R0504",
	"i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64",
	"f32", "f64", "nan", "pos_inf", "neg_inf", "neg_zero",
	"bool", "distinct", "dint", "dfloat", "dbool", "struct", "union", "array", "array_zero",
	"soa", "soa_zero", "option", "result", "result_err_only", "result_err_u8", "result_err_i16", "result_err_i32", "result_err_i64", "vec2", "vec3", "vec4",
	"f32x4", "f32x8", "i32x4", "i32x8", "u32x4", "u32x8", "f64x4", "f64x8", "boolx4", "boolx8",
	"read_short", "read_bad_bool", "read_bad_tag", "read_bad_nan",
	"read_bad_mask", "read_bad_lane_nan", "pool_saves", "row_handles",
	"read_oob_pos", "read_changed_valid",
}

type sbProgram struct {
	src      string
	wantOut  string
	stopCode string
	stopLine int
	stopCol  int
	cov      [sbCovCount]int
}

const (
	sbStopPeriod = 5
)

// sbSanitizeIndex reports whether program index idx runs under UBSan and ASan
// in a default suite run. The 7 chosen indices per defaultRandomCount cover
// every vector width, distinct type, lane width and integer type, runs without
// a stop, and every stop, with those of save and of restore apart.
func sbSanitizeIndex(idx int) bool {
	switch idx % defaultRandomCount {
	case 0, 1, 2, 4, 8, 10, 15:
		return true
	}
	return false
}

// --- Independent pool / saves model (section 32) ---

type sbPoolRow struct {
	id   int
	val  int64
	tag  int32
	link int
}

type sbPoolState struct {
	cap  int
	rows []sbPoolRow
}

func (p *sbPoolState) clone() sbPoolState {
	out := sbPoolState{cap: p.cap, rows: make([]sbPoolRow, len(p.rows))}
	copy(out.rows, p.rows)
	return out
}

func (p *sbPoolState) insert(row sbPoolRow) {
	p.rows = append(p.rows, row)
}

func (p *sbPoolState) get(id int) (sbPoolRow, bool) {
	for _, r := range p.rows {
		if r.id == id {
			return r, true
		}
	}
	return sbPoolRow{}, false
}

func (p *sbPoolState) set(id int, val int64, tag int32) (sbPoolRow, bool) {
	for i, r := range p.rows {
		if r.id == id {
			p.rows[i] = sbPoolRow{id: id, val: val, tag: tag}
			return r, true
		}
	}
	return sbPoolRow{}, false
}

func (p *sbPoolState) remove(id int) (sbPoolRow, bool) {
	for i, r := range p.rows {
		if r.id == id {
			last := len(p.rows) - 1
			p.rows[i] = p.rows[last]
			p.rows = p.rows[:last]
			return r, true
		}
	}
	return sbPoolRow{}, false
}

type sbWorldState struct {
	pa    sbPoolState
	pb    sbPoolState
	frame int64
	score int32
}

func (w *sbWorldState) clone() sbWorldState {
	return sbWorldState{
		pa:    w.pa.clone(),
		pb:    w.pb.clone(),
		frame: w.frame,
		score: w.score,
	}
}

type sbHandleRef struct {
	name string
	id   int
	pool int // 0 = pa, 1 = pb
}

// --- Independent byte-type model (section 33) ---

type sbTypeKind int

const (
	sbTyInt sbTypeKind = iota
	sbTyFloat
	sbTyBool
	sbTyDistinct
	sbTyVec
	sbTyLanes
	sbTyMask
	sbTyStruct
	sbTyUnion
	sbTyArray
	sbTySoa
	sbTyOption
	sbTyResult
)

type sbType struct {
	kind       sbTypeKind
	name       string // Chidoli type spelling
	bits       int    // 8, 16, 32, 64 for int/float; 2, 3, 4 for Vec; 4, 8 for lanes/mask
	signed     bool
	arrLen     int
	elem       *sbType
	errElem    *sbType
	structIdx  int
	unionIdx   int
	distinctOf *sbType
}

type sbStructField struct {
	name string
	typ  sbType
}

type sbStructDef struct {
	name   string
	fields []sbStructField
}

type sbUnionCase struct {
	name    string
	hasPay  bool
	payload sbType
}

type sbUnionDef struct {
	name  string
	cases []sbUnionCase
}

// sbVal is a generated value together with its Chidoli expression/statements
// and its exact specification-defined byte encoding (rule 33.1).
type sbVal struct {
	typ   sbType
	setup []string // optional statements before expr (used for soa arrays)
	expr  string
	bytes []byte
}

func sbCanonicalNaN32() []byte { return []byte{0x00, 0x00, 0xc0, 0x7f} }
func sbCanonicalNaN64() []byte { return []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xf8, 0x7f} }

type sbGen struct {
	rng     *splitMix64
	index   int
	cov     [sbCovCount]int
	out     strings.Builder
	structs []sbStructDef
	unions  []sbUnionDef
	varSeq  int
}

func (g *sbGen) nextVar(prefix string) string {
	g.varSeq++
	return fmt.Sprintf("%s_%d", prefix, g.varSeq)
}

func (g *sbGen) needsCopy(t sbType) bool {
	switch t.kind {
	case sbTyArray, sbTySoa:
		return true
	case sbTyStruct:
		for _, f := range g.structs[t.structIdx].fields {
			if g.needsCopy(f.typ) {
				return true
			}
		}
		return false
	case sbTyUnion:
		for _, c := range g.unions[t.unionIdx].cases {
			if c.hasPay && g.needsCopy(c.payload) {
				return true
			}
		}
		return false
	case sbTyOption:
		return g.needsCopy(*t.elem)
	case sbTyResult:
		if t.elem == nil {
			return g.needsCopy(*t.errElem)
		}
		return g.needsCopy(*t.elem) || g.needsCopy(*t.errElem)
	default:
		return false
	}
}

func (g *sbGen) matchTarget(t sbType, name string) string {
	if g.needsCopy(t) {
		return "copy(" + name + ")"
	}
	return name
}

func (g *sbGen) emitLine(s string) {
	g.out.WriteString(s)
	g.out.WriteByte('\n')
}

func (g *sbGen) primInt(bits int, signed bool) sbType {
	switch {
	case signed && bits == 8:
		return sbType{kind: sbTyInt, name: "i8", bits: 8, signed: true}
	case signed && bits == 16:
		return sbType{kind: sbTyInt, name: "i16", bits: 16, signed: true}
	case signed && bits == 32:
		return sbType{kind: sbTyInt, name: "i32", bits: 32, signed: true}
	case signed && bits == 64:
		return sbType{kind: sbTyInt, name: "i64", bits: 64, signed: true}
	case !signed && bits == 8:
		return sbType{kind: sbTyInt, name: "u8", bits: 8, signed: false}
	case !signed && bits == 16:
		return sbType{kind: sbTyInt, name: "u16", bits: 16, signed: false}
	case !signed && bits == 32:
		return sbType{kind: sbTyInt, name: "u32", bits: 32, signed: false}
	default:
		return sbType{kind: sbTyInt, name: "u64", bits: 64, signed: false}
	}
}

func (g *sbGen) recordIntCov(bits int, signed bool) {
	switch {
	case signed && bits == 8:
		g.cov[sbCovI8]++
	case signed && bits == 16:
		g.cov[sbCovI16]++
	case signed && bits == 32:
		g.cov[sbCovI32]++
	case signed && bits == 64:
		g.cov[sbCovI64]++
	case !signed && bits == 8:
		g.cov[sbCovU8]++
	case !signed && bits == 16:
		g.cov[sbCovU16]++
	case !signed && bits == 32:
		g.cov[sbCovU32]++
	case !signed && bits == 64:
		g.cov[sbCovU64]++
	}
}

func (g *sbGen) genIntVal(t sbType) sbVal {
	g.recordIntCov(t.bits, t.signed)
	var u uint64
	var lit string
	if t.signed {
		minV := -(int64(1) << (t.bits - 1))
		maxV := (int64(1) << (t.bits - 1)) - 1
		var v int64
		switch g.rng.intn(6) {
		case 0:
			v = minV
		case 1:
			v = maxV
		case 2:
			v = 0
		case 3:
			v = -1
		case 4:
			v = 1
		default:
			if t.bits == 64 {
				v = int64(g.rng.next())
			} else {
				span := uint64(1) << t.bits
				v = int64(g.rng.next()%span) + minV
			}
		}
		u = uint64(v)
		if t.bits == 64 {
			lit = strconv.FormatInt(v, 10)
		} else {
			lit = fmt.Sprintf("%s(%d)", t.name, v)
		}
	} else {
		var maxV uint64
		if t.bits == 64 {
			maxV = math.MaxUint64
		} else {
			maxV = (uint64(1) << t.bits) - 1
		}
		switch g.rng.intn(5) {
		case 0:
			u = 0
		case 1:
			u = maxV
		case 2:
			u = 1
		case 3:
			u = maxV / 2
		default:
			if t.bits == 64 {
				u = g.rng.next()
			} else {
				u = g.rng.next() & maxV
			}
		}
		if t.bits == 64 && u > math.MaxInt64 {
			vName := g.nextVar("u64v")
			b := make([]byte, 8)
			for i := range b {
				b[i] = byte(u >> (8 * i))
			}
			return sbVal{
				typ:   t,
				setup: []string{fmt.Sprintf("let %s: u64 = %d", vName, u)},
				expr:  vName,
				bytes: b,
			}
		}
		lit = fmt.Sprintf("%s(%d)", t.name, u)
	}
	b := make([]byte, t.bits/8)
	for i := range b {
		b[i] = byte(u >> (8 * i))
	}
	return sbVal{typ: t, expr: lit, bytes: b}
}

func (g *sbGen) genFloatVal(t sbType, forceKind int) sbVal {
	// forceKind: -1 random, 0 nan, 1 +inf, 2 -inf, 3 -0.0, 4 dyadic
	k := forceKind
	if k < 0 {
		k = g.rng.intn(7)
	}
	if t.bits == 32 {
		g.cov[sbCovF32]++
		switch k {
		case 0:
			g.cov[sbCovNaN]++
			expr := "nan32"
			if g.rng.intn(2) == 0 {
				expr = "neg_nan32"
			}
			return sbVal{typ: t, expr: expr, bytes: sbCanonicalNaN32()}
		case 1:
			g.cov[sbCovPosInf]++
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], math.Float32bits(float32(math.Inf(1))))
			return sbVal{typ: t, expr: "pinf32", bytes: b[:]}
		case 2:
			g.cov[sbCovNegInf]++
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], math.Float32bits(float32(math.Inf(-1))))
			return sbVal{typ: t, expr: "ninf32", bytes: b[:]}
		case 3:
			g.cov[sbCovNegZero]++
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], math.Float32bits(float32(math.Copysign(0, -1))))
			return sbVal{typ: t, expr: "nz32", bytes: b[:]}
		default:
			num := g.rng.intn(161) - 80
			f := float32(num) / 4.0
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], math.Float32bits(f))
			lit := fmt.Sprintf("f32(%s)", formatDyadic(num, 4))
			return sbVal{typ: t, expr: lit, bytes: b[:]}
		}
	}
	g.cov[sbCovF64]++
	switch k {
	case 0:
		g.cov[sbCovNaN]++
		expr := "nan64"
		if g.rng.intn(2) == 0 {
			expr = "neg_nan64"
		}
		return sbVal{typ: t, expr: expr, bytes: sbCanonicalNaN64()}
	case 1:
		g.cov[sbCovPosInf]++
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], math.Float64bits(math.Inf(1)))
		return sbVal{typ: t, expr: "pinf64", bytes: b[:]}
	case 2:
		g.cov[sbCovNegInf]++
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], math.Float64bits(math.Inf(-1)))
		return sbVal{typ: t, expr: "ninf64", bytes: b[:]}
	case 3:
		g.cov[sbCovNegZero]++
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], math.Float64bits(math.Copysign(0, -1)))
		return sbVal{typ: t, expr: "nz64", bytes: b[:]}
	default:
		num := g.rng.intn(321) - 160
		f := float64(num) / 8.0
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], math.Float64bits(f))
		return sbVal{typ: t, expr: formatDyadic(num, 8), bytes: b[:]}
	}
}

func formatDyadic(num, den int) string {
	f := float64(num) / float64(den)
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func (g *sbGen) genVal(t sbType) sbVal {
	switch t.kind {
	case sbTyInt:
		return g.genIntVal(t)
	case sbTyFloat:
		return g.genFloatVal(t, -1)
	case sbTyBool:
		g.cov[sbCovBool]++
		if g.rng.intn(2) == 0 {
			return sbVal{typ: t, expr: "false", bytes: []byte{0}}
		}
		return sbVal{typ: t, expr: "true", bytes: []byte{1}}
	case sbTyDistinct:
		g.cov[sbCovDistinct]++
		switch t.name {
		case "DInt":
			g.cov[sbCovDInt]++
		case "DFloat":
			g.cov[sbCovDFloat]++
		case "DBool":
			g.cov[sbCovDBool]++
		}
		inner := g.genVal(*t.distinctOf)
		return sbVal{typ: t, setup: inner.setup, expr: fmt.Sprintf("%s(%s)", t.name, inner.expr), bytes: inner.bytes}
	case sbTyVec:
		switch t.bits {
		case 2:
			g.cov[sbCovVec2]++
		case 3:
			g.cov[sbCovVec3]++
		default:
			g.cov[sbCovVec4]++
		}
		f32 := sbType{kind: sbTyFloat, name: "f32", bits: 32}
		names := []string{"x", "y", "z", "w"}[:t.bits]
		parts := make([]string, t.bits)
		var bs []byte
		for i, fn := range names {
			v := g.genFloatVal(f32, -1)
			parts[i] = fmt.Sprintf("%s: %s", fn, v.expr)
			bs = append(bs, v.bytes...)
		}
		return sbVal{typ: t, expr: fmt.Sprintf("%s{%s}", t.name, strings.Join(parts, ", ")), bytes: bs}
	case sbTyLanes:
		switch t.name {
		case "f32x4":
			g.cov[sbCovF32x4]++
		case "f32x8":
			g.cov[sbCovF32x8]++
		case "i32x4":
			g.cov[sbCovI32x4]++
		case "i32x8":
			g.cov[sbCovI32x8]++
		case "u32x4":
			g.cov[sbCovU32x4]++
		case "u32x8":
			g.cov[sbCovU32x8]++
		case "f64x4":
			g.cov[sbCovF64x4]++
		case "f64x8":
			g.cov[sbCovF64x8]++
		default:
			panic(fmt.Sprintf("no values or coverage for lanes type %q", t.name))
		}
		lt := lanesTypeNamed(t.name)
		elems := make([]string, lt.lanes)
		var bs []byte
		var setup []string
		loadFn := fmt.Sprintf("load%d", lt.lanes)
		switch lt.elem {
		case "f32", "f64":
			ft := sbType{kind: sbTyFloat, name: lt.elem, bits: lt.elemBits}
			nanLane := g.rng.intn(lt.lanes)
			for i := 0; i < lt.lanes; i++ {
				kind := -1
				if i == nanLane {
					kind = 0
				}
				v := g.genFloatVal(ft, kind)
				setup = append(setup, v.setup...)
				elems[i] = v.expr
				bs = append(bs, v.bytes...)
			}
			if lt.elem == "f32" {
				return sbVal{typ: t, setup: setup, expr: fmt.Sprintf("%s([%s], 0)", loadFn, strings.Join(elems, ", ")), bytes: bs}
			}
			arrName := g.nextVar("larr")
			setup = append(setup, fmt.Sprintf("let %s: [%d]f64 = [%s]", arrName, lt.lanes, strings.Join(elems, ", ")))
			return sbVal{typ: t, setup: setup, expr: fmt.Sprintf("%s(%s, 0)", loadFn, arrName), bytes: bs}
		case "i32":
			it := g.primInt(32, true)
			edgeLane := g.rng.intn(lt.lanes)
			for i := 0; i < lt.lanes; i++ {
				if i == edgeLane {
					var val int32 = math.MinInt32
					if g.rng.intn(2) == 1 {
						val = math.MaxInt32
					}
					elems[i] = strconv.FormatInt(int64(val), 10)
					var b [4]byte
					binary.LittleEndian.PutUint32(b[:], uint32(val))
					bs = append(bs, b[:]...)
				} else {
					v := g.genIntVal(it)
					setup = append(setup, v.setup...)
					elems[i] = v.expr
					bs = append(bs, v.bytes...)
				}
			}
			arrName := g.nextVar("larr")
			setup = append(setup, fmt.Sprintf("let %s: [%d]i32 = [%s]", arrName, lt.lanes, strings.Join(elems, ", ")))
			return sbVal{typ: t, setup: setup, expr: fmt.Sprintf("%s(%s, 0)", loadFn, arrName), bytes: bs}
		case "u32":
			ut := g.primInt(32, false)
			edgeLane := g.rng.intn(lt.lanes)
			for i := 0; i < lt.lanes; i++ {
				if i == edgeLane {
					var val uint32 = math.MaxUint32
					if g.rng.intn(2) == 1 {
						val = 0
					}
					elems[i] = strconv.FormatUint(uint64(val), 10)
					var b [4]byte
					binary.LittleEndian.PutUint32(b[:], val)
					bs = append(bs, b[:]...)
				} else {
					v := g.genIntVal(ut)
					setup = append(setup, v.setup...)
					elems[i] = v.expr
					bs = append(bs, v.bytes...)
				}
			}
			arrName := g.nextVar("larr")
			setup = append(setup, fmt.Sprintf("let %s: [%d]u32 = [%s]", arrName, lt.lanes, strings.Join(elems, ", ")))
			return sbVal{typ: t, setup: setup, expr: fmt.Sprintf("%s(%s, 0)", loadFn, arrName), bytes: bs}
		default:
			panic(fmt.Sprintf("unhandled lanes element %q", lt.elem))
		}
	case sbTyMask:
		switch t.name {
		case "boolx4":
			g.cov[sbCovBoolx4]++
		case "boolx8":
			g.cov[sbCovBoolx8]++
		default:
			panic(fmt.Sprintf("no values or coverage for mask type %q", t.name))
		}
		elems := make([]string, t.bits)
		bs := make([]byte, t.bits)
		for i := 0; i < t.bits; i++ {
			if i == 0 || (i != t.bits-1 && g.rng.intn(2) == 1) {
				elems[i] = "1.0"
				bs[i] = 1
			} else {
				elems[i] = "0.0"
				bs[i] = 0
			}
		}
		loadFn := fmt.Sprintf("load%d", t.bits)
		half := fmt.Sprintf("half%d", t.bits)
		return sbVal{typ: t, expr: fmt.Sprintf("%s([%s], 0) > %s", loadFn, strings.Join(elems, ", "), half), bytes: bs}
	case sbTyStruct:
		g.cov[sbCovStruct]++
		sd := g.structs[t.structIdx]
		var setup []string
		parts := make([]string, len(sd.fields))
		var bs []byte
		for i, f := range sd.fields {
			fv := g.genVal(f.typ)
			setup = append(setup, fv.setup...)
			parts[i] = fmt.Sprintf("%s: %s", f.name, fv.expr)
			bs = append(bs, fv.bytes...)
		}
		return sbVal{typ: t, setup: setup, expr: fmt.Sprintf("%s{%s}", sd.name, strings.Join(parts, ", ")), bytes: bs}
	case sbTyUnion:
		g.cov[sbCovUnion]++
		ud := g.unions[t.unionIdx]
		ci := g.rng.intn(len(ud.cases))
		c := ud.cases[ci]
		var tag [4]byte
		binary.LittleEndian.PutUint32(tag[:], uint32(ci))
		if !c.hasPay {
			return sbVal{typ: t, expr: fmt.Sprintf("%s.%s", ud.name, c.name), bytes: tag[:]}
		}
		pv := g.genVal(c.payload)
		bs := append(tag[:], pv.bytes...)
		return sbVal{typ: t, setup: pv.setup, expr: fmt.Sprintf("%s.%s(%s)", ud.name, c.name, pv.expr), bytes: bs}
	case sbTyArray:
		if t.arrLen == 0 {
			g.cov[sbCovArrayZero]++
			vName := g.nextVar("arr0")
			return sbVal{
				typ:   t,
				setup: []string{fmt.Sprintf("let %s: %s = zeroed()", vName, t.name)},
				expr:  vName,
				bytes: nil,
			}
		}
		g.cov[sbCovArray]++
		var setup []string
		elems := make([]string, t.arrLen)
		var bs []byte
		for i := 0; i < t.arrLen; i++ {
			ev := g.genVal(*t.elem)
			setup = append(setup, ev.setup...)
			elems[i] = ev.expr
			bs = append(bs, ev.bytes...)
		}
		return sbVal{typ: t, setup: setup, expr: fmt.Sprintf("[%s]", strings.Join(elems, ", ")), bytes: bs}
	case sbTySoa:
		vName := g.nextVar("soa")
		if t.arrLen == 0 {
			g.cov[sbCovSoaZero]++
			return sbVal{
				typ:   t,
				setup: []string{fmt.Sprintf("let %s: %s = zeroed()", vName, t.name)},
				expr:  vName,
				bytes: nil,
			}
		}
		g.cov[sbCovSoa]++
		sd := g.structs[t.structIdx]
		setup := []string{fmt.Sprintf("var %s: %s = zeroed()", vName, t.name)}
		var bs []byte
		for i := 0; i < t.arrLen; i++ {
			for _, f := range sd.fields {
				fv := g.genVal(f.typ)
				setup = append(setup, fv.setup...)
				setup = append(setup, fmt.Sprintf("%s[%d].%s = %s", vName, i, f.name, fv.expr))
				bs = append(bs, fv.bytes...)
			}
		}
		return sbVal{typ: t, setup: setup, expr: vName, bytes: bs}
	case sbTyOption:
		g.cov[sbCovOption]++
		vName := g.nextVar("opt")
		if g.rng.intn(3) == 0 {
			return sbVal{
				typ:   t,
				setup: []string{fmt.Sprintf("let %s: %s = None", vName, t.name)},
				expr:  vName,
				bytes: []byte{0, 0, 0, 0},
			}
		}
		iv := g.genVal(*t.elem)
		setup := append(iv.setup, fmt.Sprintf("let %s: %s = Some(%s)", vName, t.name, iv.expr))
		bs := append([]byte{1, 0, 0, 0}, iv.bytes...)
		return sbVal{typ: t, setup: setup, expr: vName, bytes: bs}
	case sbTyResult:
		if t.elem == nil {
			panic("Result[E] values must be generated via genResultErrOnlyVal")
		}
		g.cov[sbCovResult]++
		vName := g.nextVar("res")
		if g.rng.intn(2) == 0 {
			iv := g.genVal(*t.elem)
			setup := append(iv.setup, fmt.Sprintf("let %s: %s = Ok(%s)", vName, t.name, iv.expr))
			bs := append([]byte{0, 0, 0, 0}, iv.bytes...)
			return sbVal{typ: t, setup: setup, expr: vName, bytes: bs}
		}
		ev := g.genVal(*t.errElem)
		setup := append(ev.setup, fmt.Sprintf("let %s: %s = Err(%s)", vName, t.name, ev.expr))
		bs := append([]byte{1, 0, 0, 0}, ev.bytes...)
		return sbVal{typ: t, setup: setup, expr: vName, bytes: bs}
	default:
		panic(fmt.Sprintf("unhandled sbTypeKind %d", t.kind))
	}
}

func (g *sbGen) genResultErrOnlyVal(t sbType, isErr bool) sbVal {
	g.cov[sbCovResultErrOnly]++
	vName := g.nextVar("res")
	if !isErr {
		return sbVal{
			typ:   t,
			setup: []string{fmt.Sprintf("let %s: %s = Ok", vName, t.name)},
			expr:  vName,
			bytes: []byte{0, 0, 0, 0},
		}
	}
	switch t.errElem.name {
	case "u8":
		g.cov[sbCovResultErrU8]++
	case "i16":
		g.cov[sbCovResultErrI16]++
	case "i32":
		g.cov[sbCovResultErrI32]++
	case "i64":
		g.cov[sbCovResultErrI64]++
	default:
		panic(fmt.Sprintf("unexpected Result[E] error type %q", t.errElem.name))
	}
	ev := g.genVal(*t.errElem)
	setup := append(ev.setup, fmt.Sprintf("let %s: %s = Err(%s)", vName, t.name, ev.expr))
	bs := append([]byte{1, 0, 0, 0}, ev.bytes...)
	return sbVal{typ: t, setup: setup, expr: vName, bytes: bs}
}

func (g *sbGen) buildByteDecls() (decls []string, soaStructIdx int, bStructIdx int, bUnionIdx int, dIntT, dFloatT, dBoolT sbType) {
	i32T := g.primInt(32, true)
	f32T := sbType{kind: sbTyFloat, name: "f32", bits: 32}
	boolT := sbType{kind: sbTyBool, name: "bool"}
	dIntT = sbType{kind: sbTyDistinct, name: "DInt", distinctOf: &i32T}
	dFloatT = sbType{kind: sbTyDistinct, name: "DFloat", distinctOf: &f32T}
	dBoolT = sbType{kind: sbTyDistinct, name: "DBool", distinctOf: &boolT}

	decls = append(decls,
		"type DInt = distinct i32",
		"type DFloat = distinct f32",
		"type DBool = distinct bool",
	)

	// Struct for column arrays (mixed widths so column-vs-element order differs).
	soaStruct := sbStructDef{
		name: "SoaRow",
		fields: []sbStructField{
			{name: "a", typ: g.primInt(16, true)},
			{name: "b", typ: f32T},
			{name: "c", typ: boolT},
			{name: "d", typ: g.primInt(8, false)},
		},
	}
	soaStructIdx = len(g.structs)
	g.structs = append(g.structs, soaStruct)
	decls = append(decls, formatSbStruct(soaStruct))

	// Random union with payload-less and payload cases.
	pay1Choices := []sbType{g.primInt(16, false), f32T, boolT, dIntT}
	pay2Choices := []sbType{g.primInt(64, true), {kind: sbTyVec, name: "Vec2", bits: 2}, {kind: sbTyFloat, name: "f64", bits: 64}}
	uDef := sbUnionDef{
		name: "BUnion",
		cases: []sbUnionCase{
			{name: "Empty", hasPay: false},
			{name: "One", hasPay: true, payload: pay1Choices[g.rng.intn(len(pay1Choices))]},
			{name: "Two", hasPay: true, payload: pay2Choices[g.rng.intn(len(pay2Choices))]},
		},
	}
	bUnionIdx = len(g.unions)
	g.unions = append(g.unions, uDef)
	decls = append(decls, formatSbUnion(uDef))

	// Random struct combining several byte types, including a lanes field and a mask field.
	ltField := lanesTypes[(g.index%len(lanesTypes)+4)%len(lanesTypes)]
	mtField := maskTypes[g.index%len(maskTypes)]
	fieldChoices := []sbType{
		g.primInt(8, true), g.primInt(16, false), g.primInt(32, true), g.primInt(64, false),
		f32T, {kind: sbTyFloat, name: "f64", bits: 64}, boolT, dIntT, dFloatT, dBoolT,
		{kind: sbTyVec, name: "Vec2", bits: 2}, {kind: sbTyVec, name: "Vec3", bits: 3},
		{kind: sbTyUnion, name: "BUnion", unionIdx: bUnionIdx},
	}
	nf := 2 + g.rng.intn(2)
	fields := make([]sbStructField, 0, nf+3)
	for i := 0; i < nf; i++ {
		fields = append(fields, sbStructField{name: fmt.Sprintf("f%d", i), typ: fieldChoices[g.rng.intn(len(fieldChoices))]})
	}
	fields = append(fields,
		sbStructField{name: "flanes", typ: sbType{kind: sbTyLanes, name: ltField.name, bits: ltField.lanes}},
		sbStructField{name: "fmask", typ: sbType{kind: sbTyMask, name: mtField.name, bits: mtField.lanes}},
		sbStructField{name: "ready", typ: boolT},
	)
	bStruct := sbStructDef{name: "BStruct", fields: fields}
	bStructIdx = len(g.structs)
	g.structs = append(g.structs, bStruct)
	decls = append(decls, formatSbStruct(bStruct))

	return decls, soaStructIdx, bStructIdx, bUnionIdx, dIntT, dFloatT, dBoolT
}

func formatSbStruct(sd sbStructDef) string {
	var b strings.Builder
	fmt.Fprintf(&b, "struct %s {\n", sd.name)
	for _, f := range sd.fields {
		fmt.Fprintf(&b, "    %s: %s\n", f.name, f.typ.name)
	}
	b.WriteByte('}')
	return b.String()
}

func formatSbUnion(ud sbUnionDef) string {
	var b strings.Builder
	fmt.Fprintf(&b, "union %s {\n", ud.name)
	for _, c := range ud.cases {
		if c.hasPay {
			fmt.Fprintf(&b, "    %s(%s)\n", c.name, c.payload.name)
		} else {
			fmt.Fprintf(&b, "    %s\n", c.name)
		}
	}
	b.WriteByte('}')
	return b.String()
}

type sbByteChange struct {
	offset int
	value  byte
	cov    sbCovKind
}

// Follow the layout of a valid encoding (33.1) and collect single-byte
// replacements that make it invalid (33.3), including inside payloads.
func (g *sbGen) invalidBytes(t sbType, data []byte, start int, changes *[]sbByteChange) int {
	at := start
	add := func(offset int, value byte, cov sbCovKind) {
		*changes = append(*changes, sbByteChange{offset, value, cov})
	}
	fields := func(sd sbStructDef) {
		for _, f := range sd.fields {
			at = g.invalidBytes(f.typ, data, at, changes)
		}
	}
	float := func(width int, cov sbCovKind) {
		canonical := sbCanonicalNaN32()
		if width == 8 {
			canonical = sbCanonicalNaN64()
		}
		if string(data[at:at+width]) == string(canonical) {
			// Change a fraction bit or the sign, leaving the exponent intact.
			add(at, byte(1+g.rng.intn(255)), cov)
			add(at+width-1, data[at+width-1]^0x80, cov)
		}
		at += width
	}
	switch t.kind {
	case sbTyInt:
		at += t.bits / 8
	case sbTyFloat:
		float(t.bits/8, sbCovReadBadNaN)
	case sbTyBool:
		add(at, byte(2+g.rng.intn(254)), sbCovReadBadBool)
		at++
	case sbTyDistinct:
		at = g.invalidBytes(*t.distinctOf, data, at, changes)
	case sbTyVec:
		for i := 0; i < t.bits; i++ {
			float(4, sbCovReadBadNaN)
		}
	case sbTyLanes:
		lt := lanesTypeNamed(t.name)
		if lt.isInt {
			at += (lt.elemBits / 8) * lt.lanes
		} else {
			for i := 0; i < lt.lanes; i++ {
				float(lt.elemBits/8, sbCovReadBadLaneNaN)
			}
		}
	case sbTyMask:
		for i := 0; i < t.bits; i++ {
			add(at+i, byte(2+g.rng.intn(254)), sbCovReadBadMask)
		}
		at += t.bits
	case sbTyStruct:
		fields(g.structs[t.structIdx])
	case sbTyArray:
		for i := 0; i < t.arrLen; i++ {
			at = g.invalidBytes(*t.elem, data, at, changes)
		}
	case sbTySoa:
		for i := 0; i < t.arrLen; i++ {
			fields(g.structs[t.structIdx])
		}
	case sbTyUnion, sbTyOption, sbTyResult:
		var payloads []*sbType
		switch t.kind {
		case sbTyUnion:
			for _, c := range g.unions[t.unionIdx].cases {
				var payload *sbType
				if c.hasPay {
					payload = &c.payload
				}
				payloads = append(payloads, payload)
			}
		case sbTyOption:
			payloads = []*sbType{nil, t.elem}
		case sbTyResult:
			payloads = []*sbType{t.elem, t.errElem}
		}
		add(at, byte(len(payloads)+g.rng.intn(256-len(payloads))), sbCovReadBadTag)
		for i := 1; i < 4; i++ {
			add(at+i, byte(1+g.rng.intn(255)), sbCovReadBadTag)
		}
		payload := payloads[binary.LittleEndian.Uint32(data[at:])]
		at += 4
		if payload != nil {
			at = g.invalidBytes(*payload, data, at, changes)
		}
	default:
		panic(fmt.Sprintf("unhandled sbTypeKind %d", t.kind))
	}
	return at
}

func (g *sbGen) emitBytesSection(soaStructIdx, bStructIdx, bUnionIdx int, dIntT, dFloatT, dBoolT sbType) []string {
	f32T := sbType{kind: sbTyFloat, name: "f32", bits: 32}
	f64T := sbType{kind: sbTyFloat, name: "f64", bits: 64}
	boolT := sbType{kind: sbTyBool, name: "bool"}
	u8T := g.primInt(8, false)
	i16T := g.primInt(16, true)
	i32T := g.primInt(32, true)

	allInts := []sbType{
		g.primInt(8, true), g.primInt(16, true), g.primInt(32, true), g.primInt(64, true),
		g.primInt(8, false), g.primInt(16, false), g.primInt(32, false), g.primInt(64, false),
	}
	allVecs := []sbType{
		{kind: sbTyVec, name: "Vec2", bits: 2},
		{kind: sbTyVec, name: "Vec3", bits: 3},
		{kind: sbTyVec, name: "Vec4", bits: 4},
	}
	allLanes := make([]sbType, len(lanesTypes))
	for i, lt := range lanesTypes {
		allLanes[i] = sbType{kind: sbTyLanes, name: lt.name, bits: lt.lanes}
	}
	allMasks := make([]sbType, len(maskTypes))
	for i, mt := range maskTypes {
		allMasks[i] = sbType{kind: sbTyMask, name: mt.name, bits: mt.lanes}
	}
	distincts := []sbType{dIntT, dFloatT, dBoolT}

	// Pick a rich set of values for this program, rotating across indices so
	// every integer width, float special, vector, lane, mask, array, soa,
	// option, result, struct, union and distinct type is covered quickly.
	intA := allInts[g.index%len(allInts)]
	intB := allInts[(g.index%len(allInts)+3)%len(allInts)]
	vecT := allVecs[g.index%len(allVecs)]
	lanesT := allLanes[g.index%len(allLanes)]
	maskT := allMasks[g.index%len(allMasks)]
	listLanesT := allLanes[(g.index%len(allLanes)+1)%len(allLanes)]
	listMaskT := allMasks[(g.index%len(allMasks)+1)%len(allMasks)]
	distT := distincts[g.index%len(distincts)]
	arrLen := 1 + g.rng.intn(3)
	if g.index%4 == 0 {
		arrLen = 0
	}
	soaLen := 2 + g.rng.intn(2)
	if g.index%4 == 1 {
		soaLen = 0
	}
	arrElem := allInts[(g.index%len(allInts)+5)%len(allInts)]
	if g.rng.intn(2) == 0 {
		arrElem = boolT
	}
	optElem := []sbType{u8T, i32T, vecT, {kind: sbTyStruct, name: "BStruct", structIdx: bStructIdx}}[g.rng.intn(4)]
	resOk := []sbType{i16T, f32T, boolT}[g.rng.intn(3)]
	resErr := []sbType{u8T, dIntT}[g.rng.intn(2)]
	res1Errs := []sbType{u8T, i16T, i32T, g.primInt(64, true)}
	res1Err := res1Errs[g.index%len(res1Errs)]
	res1T := sbType{kind: sbTyResult, name: fmt.Sprintf("Result[%s]", res1Err.name), errElem: &res1Err}

	types := []sbType{
		intA,
		intB,
		f32T,
		f64T,
		boolT,
		distT,
		{kind: sbTyStruct, name: "BStruct", structIdx: bStructIdx},
		{kind: sbTyUnion, name: "BUnion", unionIdx: bUnionIdx},
		{kind: sbTyArray, name: fmt.Sprintf("[%d]%s", arrLen, arrElem.name), arrLen: arrLen, elem: &arrElem},
		{kind: sbTySoa, name: fmt.Sprintf("soa [%d]SoaRow", soaLen), arrLen: soaLen, structIdx: soaStructIdx},
		{kind: sbTyOption, name: fmt.Sprintf("Option[%s]", optElem.name), elem: &optElem},
		{kind: sbTyResult, name: fmt.Sprintf("Result[%s, %s]", resOk.name, resErr.name), elem: &resOk, errElem: &resErr},
		vecT,
		lanesT,
		maskT,
		res1T,
		res1T,
	}

	res1OkIdx := len(types) - 2
	res1ErrIdx := len(types) - 1
	vals := make([]sbVal, len(types))
	for i, t := range types {
		switch i {
		case 2:
			// Force special float values in rotation so NaN, +Inf, -Inf, -0.0 are guaranteed.
			vals[i] = g.genFloatVal(f32T, g.index%5)
		case 3:
			vals[i] = g.genFloatVal(f64T, (g.index%5+2)%5)
		case res1OkIdx:
			vals[i] = g.genResultErrOnlyVal(t, false)
		case res1ErrIdx:
			vals[i] = g.genResultErrOnlyVal(t, true)
		default:
			vals[i] = g.genVal(t)
		}
	}

	var allBytes []byte
	offsets := make([][2]int, len(vals))
	for i, v := range vals {
		start := len(allBytes)
		allBytes = append(allBytes, v.bytes...)
		offsets[i] = [2]int{start, len(allBytes)}
	}

	lines := []string{
		"let z32: f32 = 0.0",
		"let pinf32: f32 = f32(1.0) / z32",
		"let ninf32: f32 = f32(-1.0) / z32",
		"let nan32: f32 = z32 / z32",
		"let neg_nan32: f32 = -(z32 / z32)",
		"let nz32: f32 = -0.0",
		"let z64: f64 = 0.0",
		"let pinf64: f64 = 1.0 / z64",
		"let ninf64: f64 = -1.0 / z64",
		"let nan64: f64 = z64 / z64",
		"let neg_nan64: f64 = -(z64 / z64)",
		"let nz64: f64 = -0.0",
	}
	for _, mt := range maskTypes {
		lt := lanesTypeForElemAndWidth("f32", mt.lanes)
		lines = append(lines, fmt.Sprintf("let half%d: %s = filled(0.5)", lt.lanes, lt.name))
	}
	listCap := len(allBytes)
	lines = append(lines,
		fmt.Sprintf("var out: List[u8] = alloc_list(mut ar, %d)", listCap),
		fmt.Sprintf("var back: List[u8] = alloc_list(mut ar, %d)", listCap),
	)

	// 1. Write every value with append_bytes.
	for _, v := range vals {
		lines = append(lines, v.setup...)
		lines = append(lines, fmt.Sprintf("append_bytes(mut out, %s)", v.expr))
	}

	// Print length and every written byte; model predicts exact output.
	lines = append(lines, "print(out.len)")
	g.emitLine(strconv.Itoa(len(allBytes)))
	lines = append(lines,
		"for bi in 0..out.len {",
		"    print(out[bi])",
		"}",
	)
	for _, b := range allBytes {
		g.emitLine(strconv.Itoa(int(b)))
	}

	// 2. Read every value back sequentially with read_bytes, re-write into back, and print new at.
	lines = append(lines, "var at: i64 = 0")
	for i, v := range vals {
		rName := fmt.Sprintf("rv_%d", i)
		lines = append(lines,
			fmt.Sprintf("let %s: Option[%s] = read_bytes(out, mut at)", rName, v.typ.name),
			fmt.Sprintf("match %s {", g.matchTarget(v.typ, rName)),
			"    Some(val) {",
			"        append_bytes(mut back, val)",
			"        print(at)",
		)
		g.emitLine(strconv.Itoa(offsets[i][1]))
		switch {
		case v.typ.name == "BStruct":
			lines = append(lines, "        print(val.ready)")
			g.emitLine(strconv.FormatBool(v.bytes[len(v.bytes)-1] == 1))
		case v.typ.kind == sbTyMask:
			lts := lanesTypesForMask(v.typ.name)
			lt := lts[(g.index/len(maskTypes))%len(lts)]
			yesLit, noLit, eqLit := "1.0", "2.0", "1.0"
			if lt.isInt {
				yesLit, noLit, eqLit = "1", "2", "1"
			}
			lines = append(lines,
				fmt.Sprintf("        let yes: %s = filled(%s)", lt.name, yesLit),
				fmt.Sprintf("        let no: %s = filled(%s)", lt.name, noLit),
				fmt.Sprintf("        var picked: [%d]%s = zeroed()", lt.lanes, lt.elem),
				fmt.Sprintf("        store%d(mut picked, 0, select(val, yes, no))", lt.lanes),
				"        for lane in 0..picked.len {",
				fmt.Sprintf("            print(picked[lane] == %s)", eqLit),
				"        }",
			)
			for _, b := range v.bytes {
				g.emitLine(strconv.FormatBool(b == 1))
			}
		}
		lines = append(lines,
			"    }",
			"    None {",
			"        print(\"read_none\")",
			"    }",
			"}",
		)
	}

	// Verify back == out byte for byte (rule 33.4).
	lines = append(lines,
		"var same_bytes: bool = back.len == out.len",
		"if same_bytes {",
		"    for bi in 0..out.len {",
		"        if back[bi] != out[bi] {",
		"            same_bytes = false",
		"        }",
		"    }",
		"}",
		"print(same_bytes)",
	)
	g.emitLine("true")

	// 2b. Lanes and masks as List elements (28.1, 33.1): append edge values to
	// List[lanes] and List[mask], serialize each element, print every byte and
	// compare with the model, read back, and compare bytes.
	lv0, lv1 := g.genVal(listLanesT), g.genVal(listLanesT)
	mv0, mv1 := g.genVal(listMaskT), g.genVal(listMaskT)
	var listAllBytes []byte
	listAllBytes = append(listAllBytes, lv0.bytes...)
	listAllBytes = append(listAllBytes, lv1.bytes...)
	listAllBytes = append(listAllBytes, mv0.bytes...)
	listAllBytes = append(listAllBytes, mv1.bytes...)
	listBytesLen := len(listAllBytes)
	lines = append(lines,
		fmt.Sprintf("var lane_list: List[%s] = alloc_list(mut ar, 2)", listLanesT.name),
		fmt.Sprintf("var mask_list: List[%s] = alloc_list(mut ar, 2)", listMaskT.name),
	)
	lines = append(lines, lv0.setup...)
	lines = append(lines, fmt.Sprintf("append(mut lane_list, %s)", lv0.expr))
	lines = append(lines, lv1.setup...)
	lines = append(lines, fmt.Sprintf("append(mut lane_list, %s)", lv1.expr))
	lines = append(lines, mv0.setup...)
	lines = append(lines, fmt.Sprintf("append(mut mask_list, %s)", mv0.expr))
	lines = append(lines, mv1.setup...)
	lines = append(lines, fmt.Sprintf("append(mut mask_list, %s)", mv1.expr))
	lines = append(lines,
		fmt.Sprintf("var lout: List[u8] = alloc_list(mut ar, %d)", listBytesLen),
		fmt.Sprintf("var lback: List[u8] = alloc_list(mut ar, %d)", listBytesLen),
		"for li in 0..lane_list.len {",
		"    append_bytes(mut lout, lane_list[li])",
		"}",
		"for mi in 0..mask_list.len {",
		"    append_bytes(mut lout, mask_list[mi])",
		"}",
		"print(lout.len)",
		"for bi in 0..lout.len {",
		"    print(lout[bi])",
		"}",
		"var lat: i64 = 0",
		"for li in 0..lane_list.len {",
		fmt.Sprintf("    let rlv: Option[%s] = read_bytes(lout, mut lat)", listLanesT.name),
		"    match rlv {",
		"        Some(val) {",
		"            append_bytes(mut lback, val)",
		"        }",
		"        None {",
		"            print(\"list_lane_none\")",
		"        }",
		"    }",
		"}",
		"for mi in 0..mask_list.len {",
		fmt.Sprintf("    let rmv: Option[%s] = read_bytes(lout, mut lat)", listMaskT.name),
		"    match rmv {",
		"        Some(val) {",
		"            append_bytes(mut lback, val)",
		"        }",
		"        None {",
		"            print(\"list_mask_none\")",
		"        }",
		"    }",
		"}",
		"var same_list: bool = lback.len == lout.len and lat == lout.len",
		"if same_list {",
		"    for bi in 0..lout.len {",
		"        if lback[bi] != lout[bi] {",
		"            same_list = false",
		"        }",
		"    }",
		"}",
		"print(same_list)",
	)
	g.emitLine(strconv.Itoa(listBytesLen))
	for _, b := range listAllBytes {
		g.emitLine(strconv.Itoa(int(b)))
	}
	g.emitLine("true")

	// 3. Shortened bytes: cut any of the bytes of a non-empty value.
	shortIdx := g.rng.intn(len(vals))
	if offsets[shortIdx][1] <= offsets[shortIdx][0] {
		shortIdx = 6 // BStruct is always non-empty
	}
	sStart, sEnd := offsets[shortIdx][0], offsets[shortIdx][1]
	sEnd = sStart + 1 + g.rng.intn(sEnd-sStart)
	g.cov[sbCovReadShort]++
	lines = append(lines,
		fmt.Sprintf("var short_buf: List[u8] = alloc_list(mut ar, %d)", sEnd),
		fmt.Sprintf("for si in 0..%d {", sEnd-1),
		"    append(mut short_buf, out[si])",
		"}",
		fmt.Sprintf("var sp: i64 = %d", sStart),
		fmt.Sprintf("let s_cut: Option[%s] = read_bytes(short_buf, mut sp)", vals[shortIdx].typ.name),
		fmt.Sprintf("match %s {", g.matchTarget(vals[shortIdx].typ, "s_cut")),
		"    Some(u) {",
		"        print(\"short_some\")",
		"    }",
		"    None {",
		"        print(\"short_none\")",
		"    }",
		"}",
		"print(sp)",
	)
	g.emitLine("short_none")
	g.emitLine(strconv.Itoa(sStart))

	// Cut-off input for Result[E] at this program's alignment (37.3, 33.1).
	r1Start, r1End := offsets[res1ErrIdx][0], offsets[res1ErrIdx][1]
	lines = append(lines,
		fmt.Sprintf("var r1_short: List[u8] = alloc_list(mut ar, %d)", r1End),
		fmt.Sprintf("for si in 0..%d {", r1End-1),
		"    append(mut r1_short, out[si])",
		"}",
		fmt.Sprintf("var r1_sp: i64 = %d", r1Start),
		fmt.Sprintf("let r1_cut: Option[%s] = read_bytes(r1_short, mut r1_sp)", res1T.name),
		fmt.Sprintf("match %s {", g.matchTarget(res1T, "r1_cut")),
		"    Some(u) {",
		"        print(\"r1_short_some\")",
		"    }",
		"    None {",
		"        print(\"r1_short_none\")",
		"    }",
		"}",
		"print(r1_sp)",
	)
	g.emitLine("r1_short_none")
	g.emitLine(strconv.Itoa(r1Start))

	// Out-of-range positions (negative and past end), plus exact end for 0-byte type.
	g.cov[sbCovReadOOBPos]++
	lines = append(lines,
		"var neg_p: i64 = -1",
		"let r_neg: Option[[0]u8] = read_bytes(out, mut neg_p)",
		"match copy(r_neg) {",
		"    Some(u) {",
		"        print(\"neg_some\")",
		"    }",
		"    None {",
		"        print(\"neg_none\")",
		"    }",
		"}",
		"print(neg_p)",
		"var end_p: i64 = out.len",
		"let r_end0: Option[[0]u8] = read_bytes(out, mut end_p)",
		"match copy(r_end0) {",
		"    Some(u) {",
		"        print(\"end0_some\")",
		"    }",
		"    None {",
		"        print(\"end0_none\")",
		"    }",
		"}",
		"print(end_p)",
		"var past_p: i64 = out.len + 1",
		"let r_past: Option[[0]u8] = read_bytes(out, mut past_p)",
		"match copy(r_past) {",
		"    Some(u) {",
		"        print(\"past_some\")",
		"    }",
		"    None {",
		"        print(\"past_none\")",
		"    }",
		"}",
		"print(past_p)",
	)
	g.emitLine("neg_none")
	g.emitLine("-1")
	g.emitLine("end0_some")
	g.emitLine(strconv.Itoa(len(allBytes)))
	g.emitLine("past_none")
	g.emitLine(strconv.Itoa(len(allBytes) + 1))
	// The same places for a value that has bytes.
	for i, at := range []int{-1, len(allBytes) + 1} {
		name := fmt.Sprintf("outside_%d", i)
		typ := vals[shortIdx].typ
		lines = append(lines,
			fmt.Sprintf("at = %d", at),
			fmt.Sprintf("let %s: Option[%s] = read_bytes(out, mut at)", name, typ.name),
			fmt.Sprintf("match %s {", g.matchTarget(typ, name)),
			"    Some(u) {",
			"        print(\"outside_some\")",
			"    }",
			"    None {",
			"        print(\"outside_none\")",
			"    }",
			"}",
			"print(at)",
		)
		g.emitLine("outside_none")
		g.emitLine(strconv.Itoa(at))
	}

	// 4. Corrupt one byte of each encoding that has an invalid replacement.
	// Restore the original byte before trying the next value.
	for i, v := range vals {
		start := offsets[i][0]
		var changes []sbByteChange
		if end := g.invalidBytes(v.typ, allBytes, start, &changes); end != offsets[i][1] {
			panic(fmt.Sprintf("wrong modeled width for %s", v.typ.name))
		}
		if len(changes) == 0 {
			continue
		}
		change := changes[g.rng.intn(len(changes))]
		g.cov[change.cov]++
		name := fmt.Sprintf("bad_%d", i)
		lines = append(lines,
			fmt.Sprintf("out[%d] = %d", change.offset, change.value),
			fmt.Sprintf("at = %d", start),
			fmt.Sprintf("let %s: Option[%s] = read_bytes(out, mut at)", name, v.typ.name),
			fmt.Sprintf("match %s {", g.matchTarget(v.typ, name)),
			"    Some(u) {",
			"        print(\"bad_some\")",
			"    }",
			"    None {",
			"        print(\"bad_none\")",
			"    }",
			"}",
			"print(at)",
			fmt.Sprintf("out[%d] = %d", change.offset, allBytes[change.offset]),
		)
		g.emitLine("bad_none")
		g.emitLine(strconv.Itoa(start))
	}

	// Valid changed byte: flip a byte of a 4-byte i32 and check read_bytes advances by 4 and yields the changed value.
	g.cov[sbCovReadChangedValid]++
	baseI32 := int32(g.rng.intn(20000) - 10000)
	var i32Bytes [4]byte
	binary.LittleEndian.PutUint32(i32Bytes[:], uint32(baseI32))
	i32Bytes[0] ^= 0x5a
	changedI32 := int32(binary.LittleEndian.Uint32(i32Bytes[:]))
	lines = append(lines,
		fmt.Sprintf("let chg_buf: [5]u8 = [9, %d, %d, %d, %d]", i32Bytes[0], i32Bytes[1], i32Bytes[2], i32Bytes[3]),
		"var chg_at: i64 = 1",
		"let r_chg: Option[i32] = read_bytes(chg_buf, mut chg_at)",
		"match r_chg {",
		"    Some(v) {",
		"        print(v)",
		"    }",
		"    None {",
		"        print(\"chg_none\")",
		"    }",
		"}",
		"print(chg_at)",
	)
	g.emitLine(strconv.Itoa(int(changedI32)))
	g.emitLine("5")

	return lines
}

func (g *sbGen) emitSavesSection(twoPools, useMap, poolSaves bool, stopKind, otherPlace int) (decls []string, lines []string, stopCode string, stopNeedle string) {
	if twoPools {
		g.cov[sbCovTwoPools]++
	} else {
		g.cov[sbCovOnePool]++
	}
	if useMap {
		g.cov[sbCovExtMap]++
	} else {
		g.cov[sbCovExtList]++
	}

	decls = append(decls,
		"struct ItemA {\n    val: i64\n    tag: i32\n    link: Option[Handle[ItemA]]\n}",
	)
	capA := 4 + g.rng.intn(3)
	capB := 3 + g.rng.intn(3)
	type worldField struct{ name, typ, init string }
	fields := []worldField{
		{"pa", "Pool[ItemA]", fmt.Sprintf("alloc_pool(mut ar, %d)", capA)},
		{"frame", "i64", "0"},
		{"score", "i32", "10"},
	}
	if twoPools {
		decls = append(decls, "struct ItemB {\n    val: i64\n    tag: i32\n}")
		fields = append(fields, worldField{"pb", "Pool[ItemB]", fmt.Sprintf("alloc_pool(mut ar, %d)", capB)})
	}
	for i := len(fields) - 1; i > 0; i-- {
		j := g.rng.intn(i + 1)
		fields[i], fields[j] = fields[j], fields[i]
	}
	var fieldDecls, initializers []string
	for _, f := range fields {
		fieldDecls = append(fieldDecls, "    "+f.name+": "+f.typ)
		initializers = append(initializers, f.name+": "+f.init)
	}
	decls = append(decls, "struct World {\n"+strings.Join(fieldDecls, "\n")+"\n}")
	worldInit := "World{" + strings.Join(initializers, ", ") + "}"

	// Helper functions to probe handles without bloating main.
	decls = append(decls, `fn show_a(p: ref Pool[ItemA], h: Handle[ItemA]) {
    match get(p, h) {
        Some(it) {
            print(it.val)
            print(it.tag)
            match it.link {
                Some(link) {
                    match get(p, link) {
                        Some(target) {
                            print(target.val)
                        }
                        None {
                            print("link_gone")
                        }
                    }
                }
                None {
                    print("no_link")
                }
            }
        }
        None {
            print("none")
        }
    }
}`)
	if twoPools {
		decls = append(decls,
			"fn show_b(p: ref Pool[ItemB], h: Handle[ItemB]) {\n    match get(p, h) {\n        Some(it) {\n            print(it.val)\n            print(it.tag)\n        }\n        None {\n            print(\"none\")\n        }\n    }\n}",
		)
	}

	nPlaces := 3 + g.rng.intn(2)
	usablePlaces := nPlaces - 1 // reserve the last place for empty-place stops

	world := sbWorldState{
		pa:    sbPoolState{cap: capA},
		pb:    sbPoolState{cap: capB},
		frame: 0,
		score: 10,
	}
	saved := make([]*sbWorldState, nPlaces)
	saveOrder := make([]int, 0, nPlaces)
	restoredCount := make([]int, nPlaces)
	var extList []int64
	extMap := map[int64]int64{}
	var extMapOrder []int64
	var handles []sbHandleRef
	nextElemID := 1
	hasRestored := false

	lines = append(lines, "var world = "+worldInit)
	lines = append(lines, fmt.Sprintf("var saves: Saves[World] = alloc_saves(mut ar, world, %d)", nPlaces))
	if poolSaves {
		g.cov[sbCovPoolSaves]++
		lines = append(lines, "var pool_saves: Saves[Pool[ItemA]] = alloc_saves(mut ar, world.pa, 1)")
	}
	if useMap {
		lines = append(lines, "var ext_map: Map[i64, i64] = alloc_map(mut ar, 32)")
	} else {
		lines = append(lines, "var ext_list: List[i64] = alloc_list(mut ar, 64)")
	}

	doInsert := func(poolIdx int) {
		g.cov[sbCovInsert]++
		id := nextElemID
		nextElemID++
		val := int64(100 + g.rng.intn(900))
		tag := int32(g.rng.intn(50) - 25)
		hName := fmt.Sprintf("h_%d", id)
		row := sbPoolRow{id: id, val: val, tag: tag}
		if poolIdx == 0 {
			link := "None"
			if len(world.pa.rows) > 0 {
				row.link = world.pa.rows[g.rng.intn(len(world.pa.rows))].id
				link = fmt.Sprintf("Some(h_%d)", row.link)
				g.cov[sbCovRowHandles]++
			}
			world.pa.insert(row)
			lines = append(lines, fmt.Sprintf("let %s = insert(mut world.pa, ItemA{val: %d, tag: %d, link: %s})", hName, val, tag, link))
		} else {
			world.pb.insert(row)
			lines = append(lines, fmt.Sprintf("let %s = insert(mut world.pb, ItemB{val: %d, tag: %d})", hName, val, tag))
		}
		if hasRestored {
			for _, earlier := range handles {
				if earlier.pool == poolIdx {
					lines = append(lines, fmt.Sprintf("print(%s == %s)", hName, earlier.name))
					g.emitLine("false")
				}
			}
		}
		handles = append(handles, sbHandleRef{name: hName, id: id, pool: poolIdx})
		world.frame++
		world.score += 3
		lines = append(lines, "world.frame += 1", "world.score += 3")
		if useMap {
			k := int64(id)
			v := val + int64(id)
			if _, ok := extMap[k]; !ok {
				extMapOrder = append(extMapOrder, k)
			}
			extMap[k] = v
			lines = append(lines, fmt.Sprintf("let mp_%d = put(mut ext_map, %d, %d)", id, k, v))
		} else {
			extList = append(extList, val)
			lines = append(lines, fmt.Sprintf("append(mut ext_list, %d)", val))
		}
	}

	doSet := func(h sbHandleRef) {
		g.cov[sbCovSet]++
		val := int64(1000 + g.rng.intn(900))
		tag := int32(g.rng.intn(40) - 20)
		var old sbPoolRow
		var ok bool
		if h.pool == 0 {
			old, ok = world.pa.set(h.id, val, tag)
			lines = append(lines, fmt.Sprintf("let set_%d = set(mut world.pa, %s, ItemA{val: %d, tag: %d, link: None})", g.varSeq+1, h.name, val, tag))
		} else {
			old, ok = world.pb.set(h.id, val, tag)
			lines = append(lines, fmt.Sprintf("let set_%d = set(mut world.pb, %s, ItemB{val: %d, tag: %d})", g.varSeq+1, h.name, val, tag))
		}
		g.varSeq++
		lines = append(lines,
			fmt.Sprintf("match set_%d {", g.varSeq),
			"    Some(prev) {",
			"        print(prev.val)",
			"    }",
			"    None {",
			"        print(\"set_none\")",
			"    }",
			"}",
		)
		if ok {
			g.emitLine(strconv.FormatInt(old.val, 10))
		} else {
			g.emitLine("set_none")
		}
	}

	doRemove := func(h sbHandleRef) {
		g.cov[sbCovRemove]++
		var old sbPoolRow
		var ok bool
		if h.pool == 0 {
			old, ok = world.pa.remove(h.id)
			lines = append(lines, fmt.Sprintf("let rem_%d = remove(mut world.pa, %s)", g.varSeq+1, h.name))
		} else {
			old, ok = world.pb.remove(h.id)
			lines = append(lines, fmt.Sprintf("let rem_%d = remove(mut world.pb, %s)", g.varSeq+1, h.name))
		}
		g.varSeq++
		lines = append(lines,
			fmt.Sprintf("match rem_%d {", g.varSeq),
			"    Some(prev) {",
			"        print(prev.val)",
			"    }",
			"    None {",
			"        print(\"rem_none\")",
			"    }",
			"}",
		)
		if ok {
			g.emitLine(strconv.FormatInt(old.val, 10))
		} else {
			g.emitLine("rem_none")
		}
	}

	doSave := func(place int) {
		g.cov[sbCovSave]++
		cp := world.clone()
		saved[place] = &cp
		saveOrder = append(saveOrder, place)
		lines = append(lines, fmt.Sprintf("save(mut saves, %d, world)", place))
	}

	probeWorld := func() {
		lines = append(lines, "print(world.frame)", "print(world.score)", "print(world.pa.rows.len)")
		g.emitLine(strconv.FormatInt(world.frame, 10))
		g.emitLine(strconv.Itoa(int(world.score)))
		g.emitLine(strconv.Itoa(len(world.pa.rows)))
		for _, r := range world.pa.rows {
			g.emitLine(strconv.FormatInt(r.val, 10))
		}
		lines = append(lines,
			"for pi in 0..world.pa.rows.len {",
			"    print(world.pa.rows[pi].val)",
			"}",
		)
		if twoPools {
			lines = append(lines, "print(world.pb.rows.len)")
			g.emitLine(strconv.Itoa(len(world.pb.rows)))
			for _, r := range world.pb.rows {
				g.emitLine(strconv.FormatInt(r.val, 10))
			}
			lines = append(lines,
				"for qi in 0..world.pb.rows.len {",
				"    print(world.pb.rows[qi].val)",
				"}",
			)
		}
		// Probe external handles (both alive and dead).
		if len(handles) > 0 {
			g.cov[sbCovOuterHandles]++
			for _, h := range handles {
				if h.pool == 0 {
					lines = append(lines, fmt.Sprintf("show_a(world.pa, %s)", h.name))
					if r, ok := world.pa.get(h.id); ok {
						g.emitLine(strconv.FormatInt(r.val, 10))
						g.emitLine(strconv.Itoa(int(r.tag)))
						if r.link == 0 {
							g.emitLine("no_link")
						} else if target, ok := world.pa.get(r.link); ok {
							g.emitLine(strconv.FormatInt(target.val, 10))
						} else {
							g.emitLine("link_gone")
						}
					} else {
						g.emitLine("none")
					}
				} else {
					lines = append(lines, fmt.Sprintf("show_b(world.pb, %s)", h.name))
					if r, ok := world.pb.get(h.id); ok {
						g.emitLine(strconv.FormatInt(r.val, 10))
						g.emitLine(strconv.Itoa(int(r.tag)))
					} else {
						g.emitLine("none")
					}
				}
			}
		}
		// Verify external list or map was left alone by restore.
		if useMap {
			lines = append(lines, "print(ext_map.keys.len)")
			g.emitLine(strconv.Itoa(len(extMapOrder)))
			if len(extMapOrder) > 0 {
				lastK := extMapOrder[len(extMapOrder)-1]
				vName := g.nextVar("mg")
				lines = append(lines,
					fmt.Sprintf("let %s = get(ext_map, %d)", vName, lastK),
					fmt.Sprintf("match %s {", vName),
					"    Some(mv) {",
					"        print(mv)",
					"    }",
					"    None {",
					"        print(\"map_none\")",
					"    }",
					"}",
				)
				g.emitLine(strconv.FormatInt(extMap[lastK], 10))
			}
		} else {
			lines = append(lines, "print(ext_list.len)")
			g.emitLine(strconv.Itoa(len(extList)))
			if len(extList) > 0 {
				lines = append(lines, "print(ext_list[ext_list.len - 1])")
				g.emitLine(strconv.FormatInt(extList[len(extList)-1], 10))
			}
		}
	}

	doRestore := func(place int) {
		g.cov[sbCovRestore]++
		if len(saveOrder) >= 2 && saveOrder[len(saveOrder)-1] != place {
			g.cov[sbCovOldRestore]++
		}
		if restoredCount[place] > 0 {
			g.cov[sbCovRepeatedRestore]++
		}
		restoredCount[place]++
		world = saved[place].clone()
		lines = append(lines, fmt.Sprintf("restore(mut world, saves, %d)", place))
		hasRestored = true
		probeWorld()
	}

	// Deterministic scripted + random sequence that guarantees:
	// - initial inserts, save into place 0, mutations (set/remove/insert),
	// - save into place 1, more mutations,
	// - old restore from place 0, new inserts (checking handles don't collide with old ones),
	// - repeated restore from place 0,
	// - restore from place 1 (bringing back elements inserted after place 0!),
	// - plus random additional operations.
	doInsert(0)
	if twoPools {
		doInsert(1)
	}
	doInsert(0)
	doSave(0)

	if poolSaves {
		lines = append(lines, "save(mut pool_saves, 0, world.pa)")
		savedPool := world.pa.clone()
		doSet(handles[0])
		doRemove(handles[0])
		doInsert(0)
		lines = append(lines, "restore(mut world.pa, pool_saves, 0)")
		world.pa = savedPool
		hasRestored = true
		probeWorld()
	}

	// Mutate after save 0.
	doSet(handles[0])
	doRemove(handles[0])
	doInsert(0)
	if twoPools && len(world.pb.rows) < world.pb.cap {
		doInsert(1)
	}
	doSave(1)

	// Random middle operations.
	extraOps := 6 + g.rng.intn(6)
	for step := 0; step < extraOps; step++ {
		op := g.rng.intn(5)
		switch op {
		case 0:
			poolIdx := 0
			if twoPools && g.rng.intn(2) == 1 {
				poolIdx = 1
			}
			if poolIdx == 0 && len(world.pa.rows) < world.pa.cap {
				doInsert(0)
			} else if poolIdx == 1 && len(world.pb.rows) < world.pb.cap {
				doInsert(1)
			}
		case 1:
			if len(handles) > 0 {
				doSet(handles[g.rng.intn(len(handles))])
			}
		case 2:
			if len(handles) > 0 {
				doRemove(handles[g.rng.intn(len(handles))])
			}
		case 3:
			pl := 1 + g.rng.intn(usablePlaces-1)
			doSave(pl)
		case 4:
			var filled []int
			for p := 0; p < usablePlaces; p++ {
				if saved[p] != nil {
					filled = append(filled, p)
				}
			}
			if len(filled) > 0 {
				doRestore(filled[g.rng.intn(len(filled))])
			}
		}
	}

	// Ensure old restore (place 0 after place 1 was saved), new insert, repeated restore (place 0 again), and restore of place 1.
	doRestore(0)
	doInsert(0)
	// Reuse the same slot again after restoring the same state.
	doRestore(0)
	doInsert(0)
	// Restore from place 1 (brings back elements inserted after place 0).
	doRestore(1)

	// Final stop (if any).
	switch stopKind {
	case 1: // R0201 on save (negative)
		g.cov[sbCovStopR0201Save]++
		stopCode = "R0201"
		stopNeedle = "save(mut saves, -1, world)"
		lines = append(lines, stopNeedle)
	case 2: // R0201 on save (>= nPlaces)
		g.cov[sbCovStopR0201Save]++
		stopCode = "R0201"
		stopNeedle = fmt.Sprintf("save(mut saves, %d, world)", nPlaces)
		lines = append(lines, stopNeedle)
	case 3: // R0201 on restore (negative)
		g.cov[sbCovStopR0201Restore]++
		stopCode = "R0201"
		stopNeedle = "restore(mut world, saves, -1)"
		lines = append(lines, stopNeedle)
	case 4: // R0201 on restore (>= nPlaces)
		g.cov[sbCovStopR0201Restore]++
		stopCode = "R0201"
		stopNeedle = fmt.Sprintf("restore(mut world, saves, %d)", nPlaces)
		lines = append(lines, stopNeedle)
	case 5: // R0509 on restore from empty place
		g.cov[sbCovStopR0509]++
		stopCode = "R0509"
		stopNeedle = fmt.Sprintf("restore(mut world, saves, %d)", nPlaces-1)
		lines = append(lines, stopNeedle)
	case 6, 7: // Another world (32.2): check bounds, identity, then emptiness.
		place := [...]int{0, nPlaces - 1, -1, nPlaces}[otherPlace]
		stopCode = "R0510"
		saveCov, restoreCov := sbCovStopR0510Save, sbCovStopR0510Restore
		if place < 0 || place >= nPlaces {
			stopCode = "R0201"
			saveCov, restoreCov = sbCovStopR0201Save, sbCovStopR0201Restore
		}
		if stopKind == 6 {
			g.cov[saveCov]++
			stopNeedle = fmt.Sprintf("save(mut saves, %d, other)", place)
		} else {
			g.cov[restoreCov]++
			stopNeedle = fmt.Sprintf("restore(mut other, saves, %d)", place)
		}
		lines = append(lines, "var other = "+worldInit, stopNeedle)
	}

	return decls, lines, stopCode, stopNeedle
}

func generateSavesBytesProgram(seed uint64, index int) sbProgram {
	g := &sbGen{rng: newRNG(seed^0x5a7eb17e, index), index: index}
	twoPools := g.rng.intn(2) == 1
	useMap := g.rng.intn(2) == 1
	poolSaves := g.rng.intn(2) == 1
	// Each group also tests save and restore with the wrong world at one of
	// four places. sbSanitizeIndex picks the programs for the sanitizers.
	stops := [...][sbStopPeriod]int{
		{5, 6, 7, 1, 0},
		{7, 6, 7, 2, 0},
		{3, 6, 7, 4, 0},
		{8, 6, 7, 0, 0},
	}
	group := (index / sbStopPeriod) % len(stops)
	stopKind := stops[group][index%sbStopPeriod]

	byteDecls, soaIdx, bStructIdx, bUnionIdx, dIntT, dFloatT, dBoolT := g.buildByteDecls()
	byteLines := g.emitBytesSection(soaIdx, bStructIdx, bUnionIdx, dIntT, dFloatT, dBoolT)

	savesStopKind := stopKind
	if stopKind == 8 {
		savesStopKind = 0
	}
	savesDecls, savesLines, stopCode, stopNeedle := g.emitSavesSection(twoPools, useMap, poolSaves, savesStopKind, group)

	body := append(byteLines, savesLines...)
	if stopKind == 8 {
		g.cov[sbCovStopR0504]++
		stopCode = "R0504"
		// Capacity 3 is 1 byte too short for an i32 (33.2).
		stopNeedle = "append_bytes(mut tight_buf, i32(7))"
		body = append(body, "var tight_buf: List[u8] = alloc_list(mut ar, 3)", stopNeedle)
	}

	var allDecls []string
	allDecls = append(allDecls, byteDecls...)
	allDecls = append(allDecls, savesDecls...)

	const arenaSize = 16384
	var mainBuf strings.Builder
	mainBuf.WriteString("fn main() {\n")
	if stopKind == 5 {
		// Give the allocator a recently freed arena with nonzero markers
		// before testing an empty place (32.3).
		allDecls = append(allDecls, fmt.Sprintf(`fn fill_arena() {
    arena dirty(%d) {
        var bytes: List[u8] = alloc_list(mut dirty, %d)
        for i in 0..%d {
            append(mut bytes, u8(255))
        }
    }
}`, arenaSize, arenaSize, arenaSize))
		mainBuf.WriteString("    fill_arena()\n")
	}
	fmt.Fprintf(&mainBuf, "    arena ar(%d) {\n", arenaSize)
	for _, ln := range body {
		mainBuf.WriteString("        ")
		mainBuf.WriteString(ln)
		mainBuf.WriteByte('\n')
	}
	mainBuf.WriteString("    }\n}")
	allDecls = append(allDecls, mainBuf.String())

	src := strings.Join(allDecls, "\n\n") + "\n"
	var stopLine, stopCol int
	if stopCode != "" {
		off := strings.LastIndex(src, stopNeedle)
		if off < 0 {
			panic(fmt.Sprintf("stop needle %q not found in generated program", stopNeedle))
		}
		stopLine, stopCol = lineColAt([]byte(src), off)
	}
	return sbProgram{
		src:      src,
		wantOut:  g.out.String(),
		stopCode: stopCode,
		stopLine: stopLine,
		stopCol:  stopCol,
		cov:      g.cov,
	}
}

func checkSavesBytesRun(impl string, res execResult, fn string, p sbProgram) error {
	code, err := validateRandomRun(impl, res, false, fn)
	if err != nil {
		return err
	}
	if code != p.stopCode {
		return fmt.Errorf("%s: stop code %q, model wants %q (stderr=%q)", impl, code, p.stopCode, firstLine(res.stderr))
	}
	if p.stopCode != "" {
		wantPrefix := fmt.Sprintf("stop[%s] %s:%d:%d:", p.stopCode, fn, p.stopLine, p.stopCol)
		if got := firstLine(res.stderr); !strings.HasPrefix(got, wantPrefix) {
			return fmt.Errorf("%s: stop line %q does not start with %q", impl, got, wantPrefix)
		}
	}
	if res.stdout != p.wantOut {
		return fmt.Errorf("%s: stdout mismatch vs model:\n%s", impl, diffOutput(p.wantOut, res.stdout))
	}
	return nil
}

// TestRandomSavesBytesGenerator checks determinism and verifies that a sample
// of generated programs covers every saves and bytes construct and stop code.
func TestRandomSavesBytesGenerator(t *testing.T) {
	t.Parallel()
	const sampleN = 64
	var tot [sbCovCount]int
	var sanCov [sbCovCount]int
	sanitizedStops := make(map[string]bool)
	for i := 0; i < sampleN; i++ {
		p := generateSavesBytesProgram(defaultRandomSeed, i)
		if i < defaultRandomCount && sbSanitizeIndex(i) {
			sanitizedStops[p.stopCode] = true
			for k := sbCovKind(0); k < sbCovCount; k++ {
				sanCov[k] += p.cov[k]
			}
		}
		if i < 8 {
			p2 := generateSavesBytesProgram(1, i)
			if p.src != p2.src || p.wantOut != p2.wantOut || p.stopCode != p2.stopCode {
				t.Fatalf("non-deterministic program for seed=1 index=%d", i)
			}
		}
		for k := sbCovKind(0); k < sbCovCount; k++ {
			tot[k] += p.cov[k]
		}
	}
	for _, code := range []string{"", "R0509", "R0510", "R0201", "R0504"} {
		if !sanitizedStops[code] {
			t.Errorf("default sanitizer sample never covered %q", code)
		}
	}
	for _, k := range []sbCovKind{
		sbCovVec2, sbCovVec3, sbCovVec4,
		sbCovResultErrU8, sbCovResultErrI16, sbCovResultErrI32, sbCovResultErrI64,
		sbCovDInt, sbCovDFloat, sbCovDBool,
		sbCovF32x4, sbCovF32x8, sbCovI32x4, sbCovI32x8, sbCovU32x4, sbCovU32x8, sbCovF64x4, sbCovF64x8, sbCovBoolx4, sbCovBoolx8,
		sbCovI8, sbCovI16, sbCovI32, sbCovI64,
		sbCovU8, sbCovU16, sbCovU32, sbCovU64,
		sbCovStopR0201Save, sbCovStopR0201Restore, sbCovStopR0509,
		sbCovStopR0510Save, sbCovStopR0510Restore, sbCovStopR0504,
	} {
		if sanCov[k] == 0 {
			t.Errorf("default sanitizer sample never covered %s", sbCovNames[k])
		}
	}
	p0 := generateSavesBytesProgram(1, 0)
	p1 := generateSavesBytesProgram(1, 1)
	p2 := generateSavesBytesProgram(2, 0)
	if p0.src == p1.src || p0.src == p2.src {
		t.Fatal("expected distinct saves/bytes programs for different indices/seeds")
	}
	if pMax := generateSavesBytesProgram(1, math.MaxInt); pMax.src == "" {
		t.Fatal("expected non-empty saves/bytes program for math.MaxInt")
	}
	if generateRandomProgram(1, math.MaxInt) == "" {
		t.Fatal("expected non-empty random program for math.MaxInt")
	}
	if generateChecksProgram(1, math.MaxInt) == "" {
		t.Fatal("expected non-empty checks program for math.MaxInt")
	}
	if generateRandomModuleProgram(1, math.MaxInt).mainSrc == "" {
		t.Fatal("expected non-empty module program for math.MaxInt")
	}
	if generateRandomResourceProgram(1, math.MaxInt).src == "" {
		t.Fatal("expected non-empty resource program for math.MaxInt")
	}
	var summary []string
	for k := sbCovKind(0); k < sbCovCount; k++ {
		summary = append(summary, fmt.Sprintf("%s=%d", sbCovNames[k], tot[k]))
		if tot[k] == 0 {
			t.Errorf("saves/bytes generator never covered %s in %d programs", sbCovNames[k], sampleN)
		}
	}
	t.Logf("saves/bytes coverage over %d programs: %s", sampleN, strings.Join(summary, ", "))
}

// savesBytesProgramCount is at most 20 for counts up to 400 and count/20 above
// that, since each program runs several processes (fmt, check, compiler,
// interpreter, and sanitizers on a subset) and the suite has a time limit.
func savesBytesProgramCount(count int) int {
	return max(min(count, defaultRandomCount), count/20)
}

func TestSavesBytesProgramCount(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in, want int
	}{
		{1, 1},
		{19, 19},
		{20, 20},
		{21, 20},
		{200, 20},
		{400, 20},
		{420, 21},
		{1000, 50},
	}
	for _, tc := range cases {
		if got := savesBytesProgramCount(tc.in); got != tc.want {
			t.Errorf("savesBytesProgramCount(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

// TestRandomSavesBytes runs random programs covering sections 32 (saves) and 33
// (bytes) through both the compiler and the interpreter, checking both against
// the independent model, check --checks, fmt --check, and sanitizers on a subset.
func TestRandomSavesBytes(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping random saves/bytes tests in -short mode")
	}
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.count = savesBytesProgramCount(cfg.count)
	const (
		compilerDir = "../compiler/cmd/chidoli"
		interpDir   = "../interp/cmd/interp"
	)
	requireImplDir(t, "compiler", compilerDir)
	requireImplDir(t, "interpreter", interpDir)

	compBin := buildImpl(t, compilerDir, "chidoli")
	interpBin := buildImpl(t, interpDir, "interp")
	compRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout, sanitize: cfg.sanitize}
	interpRunner := testRunner{kind: implInterp, bin: interpBin, timeout: processTimeout}
	ubsanRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout, sanitize: sanitizeUBSan}
	asanRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout, sanitize: sanitizeAddress}

	indices := []int{cfg.only}
	if !cfg.hasOnly {
		indices = make([]int, cfg.count)
		for i := range indices {
			indices[i] = i
		}
	}
	for _, idx := range indices {
		idx := idx
		t.Run(fmt.Sprintf("seed_%d/idx_%d", cfg.seed, idx), func(t *testing.T) {
			t.Parallel()
			p := generateSavesBytesProgram(cfg.seed, idx)
			fn := fmt.Sprintf("sb_%d.chi", idx)
			workDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(workDir, fn), []byte(p.src), 0o644); err != nil {
				t.Fatalf("writing %s: %v", fn, err)
			}
			repro := fmt.Sprintf("CC=%q CHIDOLI_SANITIZE=%q CHIDOLI_RANDOM_SEED=%d CHIDOLI_RANDOM_ONLY=%d go test -v -run %q ./tests/",
				os.Getenv("CC"), os.Getenv("CHIDOLI_SANITIZE"), cfg.seed, idx, t.Name())

			if err := checkFmtCheckClean(compRunner, workDir, fn, []byte(p.src)); err != nil {
				t.Fatalf("non-canonical layout\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}
			wantChecks, err := predictChecks(p.src, fn)
			if err != nil {
				t.Fatalf("predictChecks\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}
			chkRes := compRunner.execCmd(workDir, compRunner.bin, "check", "--checks", fn)
			if err := compRunner.checkExecOK(chkRes, 0, "check --checks", nil); err != nil {
				t.Fatalf("check --checks\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}
			if chkRes.stderr != "" {
				t.Fatalf("check --checks stderr\nreproduce: %s\n%q\nprogram:\n%s", repro, chkRes.stderr, p.src)
			}
			if err := compareChecksOutput(chkRes.stdout, wantChecks); err != nil {
				t.Fatalf("check --checks mismatch\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}

			exePath, err := compRunner.buildCompiledExe(workDir, fn)
			if err != nil {
				t.Fatalf("compiler build failed\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}
			cRes := compRunner.runCompiledExe(workDir, exePath)
			iRes := interpRunner.execCmd(workDir, interpRunner.bin, fn, "--virtual-clock")
			if err := checkSavesBytesRun("compiler", cRes, fn, p); err != nil {
				t.Fatalf("compiler vs model\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}
			if err := checkSavesBytesRun("interp", iRes, fn, p); err != nil {
				t.Fatalf("interp vs model\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}
			if err := compareRandomRuns(cRes, iRes, map[string]string{fn: p.src}, fn); err != nil {
				t.Fatalf("compiler vs interp\nreproduce: %s\n%v", repro, err)
			}

			// Run a deterministic subset under both UBSan (--sanitize) and ASan
			// (-fsanitize=address) even on a default suite run.
			if cfg.sanitize == sanitizeNone && sbSanitizeIndex(idx) {
				for _, sr := range []struct {
					name   string
					runner testRunner
				}{
					{"ubsan", ubsanRunner},
					{"asan", asanRunner},
				} {
					sDir := t.TempDir()
					if err := os.WriteFile(filepath.Join(sDir, fn), []byte(p.src), 0o644); err != nil {
						t.Fatalf("%s writing %s: %v", sr.name, fn, err)
					}
					sExe, err := sr.runner.buildCompiledExe(sDir, fn)
					if err != nil {
						t.Fatalf("%s build failed\nreproduce: %s\n%v\nprogram:\n%s", sr.name, repro, err, p.src)
					}
					sRes := sr.runner.runCompiledExe(sDir, sExe)
					if err := checkSavesBytesRun("compiler/"+sr.name, sRes, fn, p); err != nil {
						t.Fatalf("%s vs model\nreproduce: %s\n%v\nprogram:\n%s", sr.name, repro, err, p.src)
					}
					if sRes.stderr != cRes.stderr {
						t.Fatalf("%s vs compiler stderr mismatch (14.11)\nreproduce: %s\ncompiler: %q\n%s: %q",
							sr.name, repro, cRes.stderr, sr.name, sRes.stderr)
					}
				}
			}
		})
	}
}
