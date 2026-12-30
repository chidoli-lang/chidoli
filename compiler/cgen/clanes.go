package cgen

import (
	"strconv"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/check"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

func lane(value, index string) string { return value + ".e[" + index + "]" }

func (g *generator) laneResult(at lexer.Position, t check.Type, expr func(string) string) string {
	// At this depth a condition loop can already have opened brace 256
	// before its condition is evaluated.
	if len(g.blocks) >= 255 {
		result := g.storage(at, t, "")
		for i := range t.Length() {
			index := strconv.FormatInt(i, 10)
			g.emit(at, "%s = %s;", lane(result, index), expr(index))
		}
		return result
	}
	// Designate each lane in one initializer to stay within 14.5 and
	// avoid extra subscript checks from sanitizers.
	lanes := make([]string, t.Length())
	for i := range lanes {
		index := strconv.Itoa(i)
		lanes[i] = lane("", index) + " = " + expr(index)
	}
	return g.storage(at, t, "{"+strings.Join(lanes, ", ")+"}")
}

func (g *generator) laneOperator(op lexer.Token, t check.Type, a, b string) string {
	result := t
	switch op.Kind {
	case "==", "!=", "<", "<=", ">", ">=":
		result = check.MaskType(t.Length())
	}
	return g.laneGroups(op.Position, t, result, string(op.Kind), a, b, "")
}

const laneVectorBytes = 16

const (
	floatLaneForm = iota
	maskLaneForm
)

// How the C writes each kind of lane: its type in storage and in the scratch
// vectors, the names of these, and the function for sqrt.
var laneForms = [...]struct {
	cType string
	names []string
	sqrt  string
}{
	floatLaneForm: {"float", []string{"chd_fx", "chd_fy"}, "__builtin_sqrtf"},
	maskLaneForm:  {"int32_t", []string{"chd_ix", "chd_iy", "chd_im"}, ""},
}

func laneFormFor(t check.Type) int {
	switch t.Elem().PrimitiveName() {
	case "f32":
		return floatLaneForm
	case "bool":
		return maskLaneForm
	default:
		panic("no C representation for lane element " + t.Elem().PrimitiveName())
	}
}

func laneMaskCast() string { return "-(" + laneForms[maskLaneForm].cType + ")" }

// 28.6. Only the scratch vectors have vector alignment. All operands are
// materialized before the first load and each result is copied out before
// another operator can run. A 21.9 loop function has no source of lanes
// among plain elements (1), conversions (2), or outside reads (4).
func (g *generator) laneGroups(at lexer.Position, operand, t check.Type, op, a, b, mask string) string {
	result := g.storage(at, t, "")
	scratch := laneFormFor(operand)
	if mask != "" {
		scratch = maskLaneForm // Select combines the bits of both operands.
	}
	names, used := laneForms[scratch].names, &g.laneScratchUsed[scratch]
	x, y := names[0], names[1]
	dst, expr := x, op+x
	*used = max(*used, 1)
	if b != "" {
		*used = max(*used, 2)
		expr = x + " " + op + " " + y
	}
	maskNames := laneForms[maskLaneForm].names
	m := maskNames[2]
	if mask != "" {
		g.laneScratchUsed[maskLaneForm] = 3
		expr = "(" + m + " & " + x + ") | (~" + m + " & " + y + ")"
	} else if scratch != maskLaneForm && t.Mask() {
		g.laneScratchUsed[maskLaneForm] = max(g.laneScratchUsed[maskLaneForm], 1)
		dst = maskNames[0]
	}
	// The checked storage is packed, including the four-byte mask lanes. One
	// step serves operand, mask and result, so their lanes have one size.
	size := operand.Size() / operand.Length()
	if t.Size()/t.Length() != size || mask != "" && check.MaskType(t.Length()).Size()/t.Length() != size {
		panic("lanes of different sizes in one operation")
	}
	step := laneVectorBytes / size
	for offset := int64(0); offset < t.Length(); offset += step {
		g.emit(at, "__builtin_memcpy(&%s, &%s.e[%d], %d);", x, a, offset, laneVectorBytes)
		if b != "" {
			g.emit(at, "__builtin_memcpy(&%s, &%s.e[%d], %d);", y, b, offset, laneVectorBytes)
		}
		if mask != "" {
			g.emit(at, "__builtin_memcpy(&%s, &%s.e[%d], %d);", m, mask, offset, laneVectorBytes)
		}
		g.emit(at, "%s = %s;", dst, expr)
		g.emit(at, "__builtin_memcpy(&%s.e[%d], &%s, %d);", result, offset, dst, laneVectorBytes)
	}
	return result
}

func (g *generator) laneTransfer(at lexer.Position, b builtin.Function, unsigned bool, t check.Type, args []string) string {
	xs, i := args[0], args[1]
	negative := ""
	// Preserve the separate sign check required by 28.6 for signed indices.
	if !unsigned {
		negative = i + " < 0 || "
	}
	g.emit(at, "if (%s(uint64_t)%s.len < %d || (uint64_t)%s > (uint64_t)%s.len - %d) chd_stop(\"R0201\", %d, %d, chd_oob);",
		negative, xs, t.Length(), i, xs, t.Length(), g.stopLine(at), at.Column)
	data := xs + ".p + (uint64_t)" + i
	if b.Op == builtin.LaneStore {
		g.emit(at, "__builtin_memcpy(%s, %s.e, sizeof(%s.e));", data, args[2], args[2])
		return ""
	}
	result := g.storage(at, t, "")
	g.emit(at, "__builtin_memcpy(%s.e, %s, sizeof(%s.e));", result, data, result)
	return result
}

func (g *generator) maskReduce(at lexer.Position, t check.Type, width int64, op, mask string) string {
	initial := "0"
	if op == "&" {
		initial = "true"
	}
	result, i := g.storage(at, t, initial), g.temp()
	g.emit(at, "for (int %s = 0; %s < %d; ++%s) %s %s= (%s != 0);",
		i, i, width, i, result, op, lane(mask, i))
	return result
}

func (g *generator) laneLiteral(t check.Type, v check.Constant, i int) string {
	elem := v.Repeated()
	if elem == (check.Constant{}) {
		elem = v.Element(i)
	}
	if laneFormFor(t) == maskLaneForm {
		if elem.Bool() {
			return "-1"
		}
		return "0"
	}
	return g.formatScalarConstant(t.Elem(), elem)
}
