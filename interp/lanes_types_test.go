package interp

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func TestNewLanesLayouts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		typ   *Type
		size  int64
		align int64
		len   int64
		elem  *Type
		mask  *Type
		isInt bool
	}{
		{TypeI32x4, 16, 4, 4, TypeI32, TypeBoolx4, true},
		{TypeI32x8, 32, 4, 8, TypeI32, TypeBoolx8, true},
		{TypeU32x4, 16, 4, 4, TypeU32, TypeBoolx4, true},
		{TypeU32x8, 32, 4, 8, TypeU32, TypeBoolx8, true},
		{TypeF64x4, 32, 8, 4, TypeF64, TypeBoolx4, false},
		{TypeF64x8, 64, 8, 8, TypeF64, TypeBoolx8, false},
	}
	for _, c := range cases {
		if c.typ.Size != c.size || c.typ.Align != c.align || c.typ.Len != c.len || c.typ.Elem != c.elem {
			t.Errorf("%s: got %d/%d/%d/%v, want %d/%d/%d/%v",
				c.typ.Name, c.typ.Size, c.typ.Align, c.typ.Len, c.typ.Elem, c.size, c.align, c.len, c.elem)
		}
		if got := LanesOrMaskType(c.typ.Name); got != c.typ {
			t.Errorf("LanesOrMaskType(%q) = %v, want %v", c.typ.Name, got, c.typ)
		}
		if c.typ.MaskType() != c.mask {
			t.Errorf("%s.MaskType() = %v, want %v", c.typ.Name, c.typ.MaskType(), c.mask)
		}
		if !c.typ.IsLanes() || c.typ.IsIntLanes() != c.isInt || c.typ.IsFloatLanes() == c.isInt || !c.typ.IsByteType() {
			t.Errorf("%s: predicates wrong", c.typ.Name)
		}
	}

	// 36.2 table layouts.
	cell := ComputeStructLayout("Cell", []StructField{
		{Name: "hit", Type: TypeBoolx4},
		{Name: "at", Type: TypeF64x4},
		{Name: "n", Type: TypeI32x4},
	})
	if cell.Size != 64 || cell.Align != 8 || cell.Fields[0].Offset != 0 || cell.Fields[1].Offset != 16 || cell.Fields[2].Offset != 48 {
		t.Errorf("Cell: size=%d align=%d offs=%d,%d,%d", cell.Size, cell.Align, cell.Fields[0].Offset, cell.Fields[1].Offset, cell.Fields[2].Offset)
	}
	mark := ComputeStructLayout("Mark", []StructField{
		{Name: "on", Type: TypeBool},
		{Name: "at", Type: TypeF64x4},
	})
	if mark.Size != 40 || mark.Align != 8 || mark.Fields[0].Offset != 0 || mark.Fields[1].Offset != 8 {
		t.Errorf("Mark: size=%d align=%d offs=%d,%d", mark.Size, mark.Align, mark.Fields[0].Offset, mark.Fields[1].Offset)
	}
	both := ComputeStructLayout("Both", []StructField{
		{Name: "n", Type: TypeI32},
		{Name: "at", Type: TypeF64x8},
		{Name: "hit", Type: TypeBoolx8},
	})
	if both.Size != 104 || both.Align != 8 || both.Fields[0].Offset != 0 || both.Fields[1].Offset != 8 || both.Fields[2].Offset != 72 {
		t.Errorf("Both: size=%d align=%d offs=%d,%d,%d", both.Size, both.Align, both.Fields[0].Offset, both.Fields[1].Offset, both.Fields[2].Offset)
	}
	optF64x4 := NewOptionType(TypeF64x4)
	if optF64x4.Size != 40 || optF64x4.Align != 8 || optF64x4.PayloadOff != 8 {
		t.Errorf("Option[f64x4]: size=%d align=%d off=%d", optF64x4.Size, optF64x4.Align, optF64x4.PayloadOff)
	}
	optBoolx4 := NewOptionType(TypeBoolx4)
	if optBoolx4.Size != 20 || optBoolx4.Align != 4 || optBoolx4.PayloadOff != 4 {
		t.Errorf("Option[boolx4]: size=%d align=%d off=%d", optBoolx4.Size, optBoolx4.Align, optBoolx4.PayloadOff)
	}
	arr3 := NewArrayType(TypeF64x8, 3)
	if arr3.Size != 192 || arr3.Align != 8 {
		t.Errorf("[3]f64x8: size=%d align=%d", arr3.Size, arr3.Align)
	}
	soaRow := ComputeStructLayout("Row64", []StructField{
		{Name: "tag", Type: TypeU8},
		{Name: "v", Type: TypeF64x4},
	})
	soaArr := NewSoaArrayType(soaRow, 3)
	if soaArr.Size != 104 || soaArr.Align != 8 || soaRow.SoaColOffset(3, 1) != 8 {
		t.Errorf("soa [3]Row64: size=%d align=%d col1=%d", soaArr.Size, soaArr.Align, soaRow.SoaColOffset(3, 1))
	}
}

func evalCatchStop(fn func() Value) (val Value, code string) {
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*StopError)
			if !ok {
				panic(r)
			}
			code = se.Code
		}
	}()
	return fn(), ""
}

func packLanes(typ *Type, vals []Value) Value {
	buf := make([]byte, typ.Size)
	for i := range int(typ.Len) {
		writeVal(buf, int64(i)*typ.Elem.Size, typ.Elem, vals[i%len(vals)])
	}
	return Value{ref: buf}
}

func sameScalar(typ *Type, a, b Value) bool {
	if typ.Kind == TyF32 {
		fa, fb := math.Float32frombits(uint32(a.u)), math.Float32frombits(uint32(b.u))
		if math.IsNaN(float64(fa)) && math.IsNaN(float64(fb)) {
			return true
		}
		return uint32(a.u) == uint32(b.u)
	}
	if typ.Kind == TyF64 {
		fa, fb := math.Float64frombits(a.u), math.Float64frombits(b.u)
		if math.IsNaN(fa) && math.IsNaN(fb) {
			return true
		}
		return a.u == b.u
	}
	return a.u == b.u
}

func i32Val(x int32) Value {
	return Value{u: uint64(int64(x))}
}

func TestLanesOpsMatchScalarEdges(t *testing.T) {
	t.Parallel()
	pos := Pos{Line: 1, Col: 1}
	cmpOps := []TokenKind{TokEqEq, TokNotEq, TokLt, TokLtEq, TokGt, TokGtEq}

	checkMask := func(t *testing.T, op TokenKind, typ *Type, la, lb []Value) {
		t.Helper()
		got := evalBinaryOp(op, pos, typ, typ, packLanes(typ, la), packLanes(typ, lb)).bytes()
		for i := range int(typ.Len) {
			want := evalBinaryOp(op, pos, typ.Elem, typ.Elem, la[i], lb[i])
			gotLane := binary.LittleEndian.Uint32(got[i*4:])
			wantLane := uint32(0)
			if want.u != 0 {
				wantLane = 0xffffffff
			}
			if gotLane != wantLane {
				t.Fatalf("%s op %d lane %d: got 0x%x, want 0x%x", typ.Name, op, i, gotLane, wantLane)
			}
		}
	}

	// i32x4 and i32x8
	i32Edges := []Value{
		i32Val(math.MinInt32),
		i32Val(math.MinInt32 + 1),
		i32Val(-7),
		i32Val(-1),
		i32Val(0),
		i32Val(1),
		i32Val(7),
		i32Val(math.MaxInt32),
	}
	// Bounded inputs whose lane-wise unary -, +, and - never overflow, so
	// non-stopping result comparisons run for i32x8 as well as i32x4.
	i32SafeA := []Value{
		i32Val(-1073741824),
		i32Val(-1000000),
		i32Val(-7),
		i32Val(-1),
		i32Val(0),
		i32Val(1),
		i32Val(7),
		i32Val(1073741823),
	}
	i32SafeB := []Value{
		i32Val(500),
		i32Val(-1073741824),
		i32Val(1073741823),
		i32Val(-1),
		i32Val(42),
		i32Val(-99),
		i32Val(1000000),
		i32Val(-1073741824),
	}
	for _, typ := range []*Type{TypeI32x4, TypeI32x8} {
		n := int(typ.Len)
		var i32NegClean, i32AddClean, i32SubClean int
		for shift := range len(i32Edges) + 1 {
			la := make([]Value, n)
			lb := make([]Value, n)
			if shift < len(i32Edges) {
				for i := range n {
					la[i] = i32Edges[(i+shift)%len(i32Edges)]
					lb[i] = i32Edges[(i*3+shift)%len(i32Edges)]
				}
			} else {
				copy(la, i32SafeA[:n])
				copy(lb, i32SafeB[:n])
			}
			va, vb := packLanes(typ, la), packLanes(typ, lb)

			// Unary ~ and -
			gotTilde := evalUnaryOp(TokTilde, pos, typ, va).bytes()
			for i := range n {
				w := evalUnaryOp(TokTilde, pos, TypeI32, la[i])
				if g := readVal(gotTilde, int64(i)*4, TypeI32); g.u != w.u {
					t.Fatalf("%s ~ lane %d: got %d, want %d", typ.Name, i, int64(g.u), int64(w.u))
				}
			}
			gotNeg, negStop := evalCatchStop(func() Value { return evalUnaryOp(TokMinus, pos, typ, va) })
			wantNegStop := ""
			wantNeg := make([]Value, n)
			for i := range n {
				v, s := evalCatchStop(func() Value { return evalUnaryOp(TokMinus, pos, TypeI32, la[i]) })
				if s != "" && wantNegStop == "" {
					wantNegStop = s
				}
				wantNeg[i] = v
			}
			if negStop != wantNegStop {
				t.Fatalf("%s unary -: stop=%q, want %q", typ.Name, negStop, wantNegStop)
			}
			if negStop == "" {
				i32NegClean++
				for i := range n {
					if g := readVal(gotNeg.bytes(), int64(i)*4, TypeI32); g.u != wantNeg[i].u {
						t.Fatalf("%s unary - lane %d: got %d, want %d", typ.Name, i, int64(g.u), int64(wantNeg[i].u))
					}
				}
			}

			// Binary +, -, &, |, ^
			for _, op := range []TokenKind{TokPlus, TokMinus, TokAmp, TokPipe, TokCaret} {
				gotV, gotStop := evalCatchStop(func() Value { return evalBinaryOp(op, pos, typ, typ, va, vb) })
				wantStop := ""
				wantVals := make([]Value, n)
				for i := range n {
					v, s := evalCatchStop(func() Value { return evalBinaryOp(op, pos, TypeI32, TypeI32, la[i], lb[i]) })
					if s != "" && wantStop == "" {
						wantStop = s
					}
					wantVals[i] = v
				}
				if gotStop != wantStop {
					t.Fatalf("%s op %d: stop=%q, want %q", typ.Name, op, gotStop, wantStop)
				}
				if gotStop == "" {
					switch op {
					case TokPlus:
						i32AddClean++
					case TokMinus:
						i32SubClean++
					}
					for i := range n {
						if g := readVal(gotV.bytes(), int64(i)*4, TypeI32); g.u != wantVals[i].u {
							t.Fatalf("%s op %d lane %d: got %d, want %d", typ.Name, op, i, int64(g.u), int64(wantVals[i].u))
						}
					}
				}
			}

			// >> and wrapping_shl
			for _, amt := range []uint64{0, 1, 15, 31, 32, math.MaxUint64} {
				gotShr, shrStop := evalCatchStop(func() Value { return evalBinaryOp(TokShr, pos, typ, TypeU64, va, Value{u: amt}) })
				_, wantShrStop := evalCatchStop(func() Value { return evalBinaryOp(TokShr, pos, TypeI32, TypeU64, la[0], Value{u: amt}) })
				if shrStop != wantShrStop {
					t.Fatalf("%s >> %d: stop=%q, want %q", typ.Name, amt, shrStop, wantShrStop)
				}
				if shrStop == "" {
					for i := range n {
						w := evalBinaryOp(TokShr, pos, TypeI32, TypeU64, la[i], Value{u: amt})
						if g := readVal(gotShr.bytes(), int64(i)*4, TypeI32); g.u != w.u {
							t.Fatalf("%s >> %d lane %d: got %d, want %d", typ.Name, amt, i, int64(g.u), int64(w.u))
						}
					}
				}
				gotWshl, wshlStop := evalCatchStop(func() Value { return evalLanesWrapping(CallWrappingShl, pos, typ, va, Value{u: amt}) })
				if (amt >= 32 && wshlStop != "R0103") || (amt < 32 && wshlStop != "") {
					t.Fatalf("%s wrapping_shl %d: stop=%q", typ.Name, amt, wshlStop)
				}
				if wshlStop == "" {
					for i := range n {
						w := truncateInt(TypeI32, la[i].u<<amt)
						if g := readVal(gotWshl.bytes(), int64(i)*4, TypeI32); g.u != w.u {
							t.Fatalf("%s wrapping_shl %d lane %d: got %d, want %d", typ.Name, amt, i, int64(g.u), int64(w.u))
						}
					}
				}
			}

			// wrapping_add, wrapping_sub, wrapping_mul
			for _, ck := range []CallKind{CallWrappingAdd, CallWrappingSub, CallWrappingMul} {
				gotW := evalLanesWrapping(ck, pos, typ, va, vb).bytes()
				for i := range n {
					var raw uint64
					switch ck {
					case CallWrappingAdd:
						raw = la[i].u + lb[i].u
					case CallWrappingSub:
						raw = la[i].u - lb[i].u
					case CallWrappingMul:
						raw = la[i].u * lb[i].u
					}
					w := truncateInt(TypeI32, raw)
					if g := readVal(gotW, int64(i)*4, TypeI32); g.u != w.u {
						t.Fatalf("%s wrapping %d lane %d: got %d, want %d", typ.Name, ck, i, int64(g.u), int64(w.u))
					}
				}
			}

			for _, op := range cmpOps {
				checkMask(t, op, typ, la, lb)
			}
		}
		if i32NegClean == 0 || i32AddClean == 0 || i32SubClean == 0 {
			t.Fatalf("%s clean runs: neg=%d add=%d sub=%d, want all > 0", typ.Name, i32NegClean, i32AddClean, i32SubClean)
		}
	}

	// u32x4 and u32x8
	u32Edges := []Value{
		{u: 0}, {u: 1}, {u: 7}, {u: 0x7fffffff}, {u: 0x80000000}, {u: 0xfffffffe}, {u: 0xffffffff}, {u: 0x12345678},
	}
	u32SafeA := []Value{
		{u: 15}, {u: 240}, {u: 0x7fffffff}, {u: 0x80000000}, {u: 1000}, {u: 0x7ffffffe}, {u: 0x12345678}, {u: 0xffffff00},
	}
	u32SafeB := []Value{
		{u: 0}, {u: 15}, {u: 0x7fffffff}, {u: 0x7fffffff}, {u: 999}, {u: 1}, {u: 0x12345000}, {u: 0xff},
	}
	for _, typ := range []*Type{TypeU32x4, TypeU32x8} {
		n := int(typ.Len)
		var u32AddClean, u32SubClean int
		for shift := range len(u32Edges) + 1 {
			la := make([]Value, n)
			lb := make([]Value, n)
			if shift < len(u32Edges) {
				for i := range n {
					la[i] = u32Edges[(i+shift)%len(u32Edges)]
					lb[i] = u32Edges[(i*3+shift)%len(u32Edges)]
				}
			} else {
				copy(la, u32SafeA[:n])
				copy(lb, u32SafeB[:n])
			}
			va, vb := packLanes(typ, la), packLanes(typ, lb)

			gotTilde := evalUnaryOp(TokTilde, pos, typ, va).bytes()
			for i := range n {
				w := evalUnaryOp(TokTilde, pos, TypeU32, la[i])
				if g := readVal(gotTilde, int64(i)*4, TypeU32); g.u != w.u {
					t.Fatalf("%s ~ lane %d: got %d, want %d", typ.Name, i, g.u, w.u)
				}
			}
			for _, op := range []TokenKind{TokPlus, TokMinus, TokAmp, TokPipe, TokCaret} {
				gotV, gotStop := evalCatchStop(func() Value { return evalBinaryOp(op, pos, typ, typ, va, vb) })
				wantStop := ""
				wantVals := make([]Value, n)
				for i := range n {
					v, s := evalCatchStop(func() Value { return evalBinaryOp(op, pos, TypeU32, TypeU32, la[i], lb[i]) })
					if s != "" && wantStop == "" {
						wantStop = s
					}
					wantVals[i] = v
				}
				if gotStop != wantStop {
					t.Fatalf("%s op %d: stop=%q, want %q", typ.Name, op, gotStop, wantStop)
				}
				if gotStop == "" {
					switch op {
					case TokPlus:
						u32AddClean++
					case TokMinus:
						u32SubClean++
					}
					for i := range n {
						if g := readVal(gotV.bytes(), int64(i)*4, TypeU32); g.u != wantVals[i].u {
							t.Fatalf("%s op %d lane %d: got %d, want %d", typ.Name, op, i, g.u, wantVals[i].u)
						}
					}
				}
			}
			for _, amt := range []uint64{0, 1, 15, 31, 32, math.MaxUint64} {
				gotShr, shrStop := evalCatchStop(func() Value { return evalBinaryOp(TokShr, pos, typ, TypeU64, va, Value{u: amt}) })
				_, wantShrStop := evalCatchStop(func() Value { return evalBinaryOp(TokShr, pos, TypeU32, TypeU64, la[0], Value{u: amt}) })
				if shrStop != wantShrStop {
					t.Fatalf("%s >> %d: stop=%q, want %q", typ.Name, amt, shrStop, wantShrStop)
				}
				if shrStop == "" {
					for i := range n {
						w := evalBinaryOp(TokShr, pos, TypeU32, TypeU64, la[i], Value{u: amt})
						if g := readVal(gotShr.bytes(), int64(i)*4, TypeU32); g.u != w.u {
							t.Fatalf("%s >> %d lane %d: got %d, want %d", typ.Name, amt, i, g.u, w.u)
						}
					}
				}
				gotWshl, wshlStop := evalCatchStop(func() Value { return evalLanesWrapping(CallWrappingShl, pos, typ, va, Value{u: amt}) })
				if (amt >= 32 && wshlStop != "R0103") || (amt < 32 && wshlStop != "") {
					t.Fatalf("%s wrapping_shl %d: stop=%q", typ.Name, amt, wshlStop)
				}
				if wshlStop == "" {
					for i := range n {
						w := truncateInt(TypeU32, la[i].u<<amt)
						if g := readVal(gotWshl.bytes(), int64(i)*4, TypeU32); g.u != w.u {
							t.Fatalf("%s wrapping_shl %d lane %d: got %d, want %d", typ.Name, amt, i, g.u, w.u)
						}
					}
				}
			}
			for _, ck := range []CallKind{CallWrappingAdd, CallWrappingSub, CallWrappingMul} {
				gotW := evalLanesWrapping(ck, pos, typ, va, vb).bytes()
				for i := range n {
					var raw uint64
					switch ck {
					case CallWrappingAdd:
						raw = la[i].u + lb[i].u
					case CallWrappingSub:
						raw = la[i].u - lb[i].u
					case CallWrappingMul:
						raw = la[i].u * lb[i].u
					}
					w := truncateInt(TypeU32, raw)
					if g := readVal(gotW, int64(i)*4, TypeU32); g.u != w.u {
						t.Fatalf("%s wrapping %d lane %d: got %d, want %d", typ.Name, ck, i, g.u, w.u)
					}
				}
			}
			for _, op := range cmpOps {
				checkMask(t, op, typ, la, lb)
			}
		}
		if u32AddClean == 0 || u32SubClean == 0 {
			t.Fatalf("%s clean runs: add=%d sub=%d, want all > 0", typ.Name, u32AddClean, u32SubClean)
		}
	}

	// f64x4 and f64x8
	f64Edges := []Value{
		{u: math.Float64bits(0.0)},
		{u: math.Float64bits(math.Copysign(0, -1))},
		{u: math.Float64bits(1.0)},
		{u: math.Float64bits(-1.0)},
		{u: math.Float64bits(math.SmallestNonzeroFloat64)},
		{u: math.Float64bits(math.MaxFloat64)},
		{u: math.Float64bits(math.Inf(1))},
		{u: math.Float64bits(math.Inf(-1))},
		{u: math.Float64bits(math.NaN())},
	}
	for _, typ := range []*Type{TypeF64x4, TypeF64x8} {
		n := int(typ.Len)
		for shift := range len(f64Edges) {
			la := make([]Value, n)
			lb := make([]Value, n)
			for i := range n {
				la[i] = f64Edges[(i+shift)%len(f64Edges)]
				lb[i] = f64Edges[(i*2+shift)%len(f64Edges)]
			}
			va, vb := packLanes(typ, la), packLanes(typ, lb)

			gotNeg := evalUnaryOp(TokMinus, pos, typ, va).bytes()
			gotSqrt := evalSqrt(typ, va).bytes()
			for i := range n {
				wn := evalUnaryOp(TokMinus, pos, TypeF64, la[i])
				if g := readVal(gotNeg, int64(i)*8, TypeF64); !sameScalar(TypeF64, g, wn) {
					t.Fatalf("%s unary - lane %d: got 0x%x, want 0x%x", typ.Name, i, g.u, wn.u)
				}
				ws := evalSqrt(TypeF64, la[i])
				if g := readVal(gotSqrt, int64(i)*8, TypeF64); !sameScalar(TypeF64, g, ws) {
					t.Fatalf("%s sqrt lane %d: got 0x%x, want 0x%x", typ.Name, i, g.u, ws.u)
				}
			}
			for _, op := range []TokenKind{TokPlus, TokMinus, TokStar, TokSlash} {
				gotV := evalBinaryOp(op, pos, typ, typ, va, vb).bytes()
				for i := range n {
					w := evalBinaryOp(op, pos, TypeF64, TypeF64, la[i], lb[i])
					if g := readVal(gotV, int64(i)*8, TypeF64); !sameScalar(TypeF64, g, w) {
						t.Fatalf("%s op %d lane %d: got 0x%x, want 0x%x", typ.Name, op, i, g.u, w.u)
					}
				}
			}
			for _, op := range cmpOps {
				checkMask(t, op, typ, la, lb)
			}
		}
	}
}

func TestLanesOpAssignStopLeavesPlaceUnchanged(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		typ      *Type
		op       TokenKind
		rhsTyp   *Type
		initVals []Value
		rhs      Value
		wantCode string
	}{
		{
			name:   "i32x4_plus_eq_last_lane",
			typ:    TypeI32x4,
			op:     TokPlus,
			rhsTyp: TypeI32x4,
			initVals: []Value{
				i32Val(10), i32Val(-20),
				i32Val(30), i32Val(math.MaxInt32),
			},
			rhs: packLanes(TypeI32x4, []Value{
				i32Val(1), i32Val(2),
				i32Val(3), i32Val(1),
			}),
			wantCode: "R0101",
		},
		{
			name:   "i32x8_minus_eq_mid_lane",
			typ:    TypeI32x8,
			op:     TokMinus,
			rhsTyp: TypeI32x8,
			initVals: []Value{
				i32Val(1), i32Val(2),
				i32Val(3), i32Val(4),
				i32Val(math.MinInt32), i32Val(6),
				i32Val(7), i32Val(8),
			},
			rhs:      packLanes(TypeI32x8, []Value{i32Val(1)}),
			wantCode: "R0101",
		},
		{
			name:     "u32x4_plus_eq_last_lane",
			typ:      TypeU32x4,
			op:       TokPlus,
			rhsTyp:   TypeU32x4,
			initVals: []Value{{u: 5}, {u: 6}, {u: 7}, {u: math.MaxUint32}},
			rhs:      packLanes(TypeU32x4, []Value{{u: 1}}),
			wantCode: "R0101",
		},
		{
			name:     "u32x8_minus_eq_last_lane",
			typ:      TypeU32x8,
			op:       TokMinus,
			rhsTyp:   TypeU32x8,
			initVals: []Value{{u: 10}, {u: 20}, {u: 30}, {u: 40}, {u: 50}, {u: 60}, {u: 70}, {u: 0}},
			rhs:      packLanes(TypeU32x8, []Value{{u: 1}}),
			wantCode: "R0101",
		},
		{
			name:     "i32x4_shr_eq_32",
			typ:      TypeI32x4,
			op:       TokShr,
			rhsTyp:   TypeU32,
			initVals: []Value{i32Val(-8), i32Val(16), i32Val(-1), i32Val(42)},
			rhs:      Value{u: 32},
			wantCode: "R0103",
		},
		{
			name:     "u32x8_shr_eq_64",
			typ:      TypeU32x8,
			op:       TokShr,
			rhsTyp:   TypeU64,
			initVals: []Value{{u: 1}, {u: 2}, {u: 3}, {u: 4}, {u: 5}, {u: 6}, {u: 7}, {u: 8}},
			rhs:      Value{u: 64},
			wantCode: "R0103",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			initVal := packLanes(c.typ, c.initVals)
			orig := append([]byte(nil), initVal.bytes()...)
			mem := &memObj{buf: append([]byte(nil), orig...)}
			ev := &evaluator{}
			ev.places = append(ev.places, placeRef{typ: c.typ, mem: mem, off: 0})
			ev.operands = append(ev.operands, c.rhs)
			ev.pushFrame(nil, []instr{
				{op: opAssign, tok: c.op, extra: &instrExtra{pos: Pos{Line: 1, Col: 1}, typ2: c.rhsTyp}},
				{op: opReturnVoid},
			})
			_, code := evalCatchStop(func() Value {
				ev.exec()
				return Value{}
			})
			if code != c.wantCode {
				t.Fatalf("stop code = %q, want %q", code, c.wantCode)
			}
			if !bytes.Equal(mem.buf, orig) {
				t.Fatalf("place modified after stop:\ngot  %x\nwant %x", mem.buf, orig)
			}
		})
	}
}
