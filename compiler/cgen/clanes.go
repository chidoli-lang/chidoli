package cgen

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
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
	case ">>":
		return g.shiftCode(t, op.Position, a, b, true, "")
	case "==", "!=", "<", "<=", ">", ">=":
		result = check.MaskType(t.Length())
	case "+", "-", "*", "/", "&", "|", "^", "~":
	default:
		panic("unexpected lane operator")
	}
	return g.laneGroups(op.Position, t, result, string(op.Kind), a, b, "", g.checkedLaneArithmetic(op, t))
}

func (g *generator) checkedLaneArithmetic(op lexer.Token, t check.Type) bool {
	return t.Kind() == check.LaneKind && t.Elem().Kind() == check.IntegerKind &&
		(op.Kind == "+" || op.Kind == "-") && g.body.Checks(op.Position)&check.OverflowCheck != 0
}

func (g *generator) laneCompound(op lexer.Token, t check.Type, place cPlace, rhs ast.Expr) {
	// A column field is already an ordinary place by this point. Only a
	// whole row requires transferColumnElement, and a row is a struct.
	target := place.lvalue()
	// operand materializes lane values and indexed reads (such as v[0]).
	// Only a stable scalar name can be used directly as the shift amount.
	b := g.operand(rhs, false)
	switch op.Kind {
	case ">>":
		g.guardLaneShift(op.Position, t, b)
	case "+", "-", "*", "/", "&", "|", "^":
	default:
		panic("unexpected compound lane operator")
	}
	g.laneGroupsInto(op.Position, t, t, string(op.Kind), target, b, "", g.checkedLaneArithmetic(op, t), target)
}

func (g *generator) guardLaneShift(at lexer.Position, t check.Type, amount string) {
	if g.body.Checks(at)&check.ShiftCheck != 0 {
		g.guard(fmt.Sprintf("(uint64_t)%s >= %d", amount, t.Elem().Bits()), "R0103", at, "shift amount out of range")
	}
}

const laneVectorBytes = 16

const (
	floatLaneForm = iota
	maskLaneForm  // Both masks and i32 lanes use this form.
	unsignedLaneForm
	doubleLaneForm
	wideMaskLaneForm
)

// How the C writes each kind of lane: its type in storage and in the scratch
// vectors, the names of these, and the function for sqrt.
var laneForms = [...]struct {
	cType string
	names []string
	sqrt  string
}{
	floatLaneForm:    {"float", []string{"chd_fx", "chd_fy"}, "__builtin_sqrtf"},
	maskLaneForm:     {"int32_t", []string{"chd_ix", "chd_iy", "chd_im"}, ""},
	unsignedLaneForm: {"uint32_t", []string{"chd_ux", "chd_uy"}, ""},
	doubleLaneForm:   {"double", []string{"chd_dx", "chd_dy"}, "__builtin_sqrt"},
	wideMaskLaneForm: {"int64_t", []string{"chd_lx"}, ""},
}

func laneFormFor(t check.Type) int {
	switch t.Elem().PrimitiveName() {
	case "f32":
		return floatLaneForm
	case "bool":
		return maskLaneForm
	case "i32":
		return maskLaneForm
	case "u32":
		return unsignedLaneForm
	case "f64":
		return doubleLaneForm
	default:
		panic("no C representation for lane element " + t.Elem().PrimitiveName())
	}
}

func laneMaskCast() string { return "-(" + laneForms[maskLaneForm].cType + ")" }

// 28.6. Only the scratch vectors have vector alignment. All operands are
// materialized before the first load and each result is copied out before
// another operator can run. A 21.9 loop function has no source of lanes
// among plain elements (1), conversions (2), or outside reads (4).
func (g *generator) laneGroups(at lexer.Position, operand, t check.Type, op, a, b, mask string, checked bool) string {
	if mask != "" && laneFormFor(t) == doubleLaneForm {
		return g.laneResult(at, t, func(i string) string {
			return lane(mask, i) + " != 0 ? " + lane(a, i) + " : " + lane(b, i)
		})
	}
	result := g.storage(at, t, "")
	g.laneGroupsInto(at, operand, t, op, a, b, mask, checked, result)
	return result
}

// The result may reuse the left operand. Each group reads its own input
// before writing, and a checked operation writes only after the guard.
func (g *generator) laneGroupsInto(at lexer.Position, operand, t check.Type, op, a, b, mask string, checked bool, result string) {
	scratch := laneFormFor(operand)
	integer := operand.Elem().Kind() == check.IntegerKind
	switch {
	case mask != "":
		scratch = maskLaneForm // Select combines the bits of both operands.
	case integer && !t.Mask() && op != ">>":
		scratch = unsignedLaneForm
	}
	names, used := laneForms[scratch].names, &g.laneScratchUsed[scratch]
	x, y := names[0], names[1]
	dst, expr := x, op+x
	*used = max(*used, 1)
	shift := op == ">>" || op == "<<"
	if shift {
		expr = x + " " + op + " (int)" + b
	} else if b != "" {
		*used = max(*used, 2)
		expr = x + " " + op + " " + y
	}
	maskNames := laneForms[maskLaneForm].names
	m := maskNames[2]
	if mask != "" {
		g.laneScratchUsed[maskLaneForm] = 3
		expr = "(" + m + " & " + x + ") | (~" + m + " & " + y + ")"
	} else if scratch != maskLaneForm && t.Mask() {
		maskForm := maskLaneForm
		if scratch == doubleLaneForm {
			maskForm = wideMaskLaneForm
		}
		g.laneScratchUsed[maskForm] = max(g.laneScratchUsed[maskForm], 1)
		dst = laneForms[maskForm].names[0]
	}
	size := operand.Size() / operand.Length()
	step := laneVectorBytes / size
	var pending []string
	overflow := ""
	join := "="
	if checked {
		// The first group initializes this vector without a braced initializer.
		overflow = g.temp()
		g.emit(at, "uint32_t %s __attribute__((vector_size(16)));", overflow)
		if b == "" {
			expr = "0u - " + x
		}
	}
	for offset := int64(0); offset < t.Length(); offset += step {
		g.emit(at, "__builtin_memcpy(&%s, &%s.e[%d], %d);", x, a, offset, laneVectorBytes)
		if b != "" && !shift {
			g.emit(at, "__builtin_memcpy(&%s, &%s.e[%d], %d);", y, b, offset, laneVectorBytes)
		}
		if mask != "" {
			g.emit(at, "__builtin_memcpy(&%s, &%s.e[%d], %d);", m, mask, offset, laneVectorBytes)
		}
		switch {
		case checked:
			r := g.temp()
			g.emit(at, "uint32_t %s __attribute__((vector_size(16))) = %s;", r, expr)
			g.emit(at, "%s %s %s;", overflow, join, laneOverflowBits(operand.Elem().Unsigned(), op, x, y, r, b == ""))
			join = "|="
			pending = append(pending, r)
		case scratch == doubleLaneForm && t.Mask():
			g.emit(at, "%s = %s;", dst, expr)
			for i := range step {
				g.emit(at, "%s.e[%d] = (int32_t)%s[%d];", result, offset+i, dst, i)
			}
		default:
			g.emit(at, "%s = %s;", dst, expr)
			g.emit(at, "__builtin_memcpy(&%s.e[%d], &%s, %d);", result, offset, dst, laneVectorBytes)
		}
	}
	if checked {
		// Unsigned comparisons also put their answer in the high bit.
		g.guardOverflow(fmt.Sprintf("((%[1]s[0] | %[1]s[1] | %[1]s[2] | %[1]s[3]) & UINT32_C(0x80000000)) != 0", overflow), at)
		for i, r := range pending {
			g.emit(at, "__builtin_memcpy(&%s.e[%d], &%s, %d);", result, int64(i)*step, r, laneVectorBytes)
		}
	}
}

func laneOverflowBits(unsigned bool, op, a, b, result string, unary bool) string {
	switch {
	case unary && !unsigned && op == "-":
		return a + " & " + result
	case unsigned && op == "+":
		return "(__typeof__(" + result + "))(" + result + " < " + a + ")"
	case unsigned && op == "-":
		return "(__typeof__(" + result + "))(" + a + " < " + b + ")"
	case op == "+":
		return "(" + a + " ^ " + result + ") & (" + b + " ^ " + result + ")"
	case op == "-":
		return "(" + a + " ^ " + b + ") & (" + a + " ^ " + result + ")"
	default:
		panic("unexpected checked lane operator")
	}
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

func (g *generator) maskFromDoubleComparison(arg ast.Expr) bool {
	source := check.Ungroup(arg)
	if name, ok := source.(*ast.Name); ok {
		binding := g.body.LocalBinding(name)
		if binding == nil || binding.Keyword != "let" || binding.Value == nil {
			return false
		}
		source = check.Ungroup(binding.Value)
	}
	comparison, ok := source.(*ast.Binary)
	if !ok {
		return false
	}
	// A binary operation on f64 lanes producing a mask is a comparison.
	left := g.body.Expression(comparison.Left).Type
	return left.Kind() == check.LaneKind && laneFormFor(left) == doubleLaneForm
}

func (g *generator) maskReduce(at lexer.Position, t check.Type, arg ast.Expr, op, mask string) string {
	width := g.body.Expression(arg).Type.Length()
	if op == "+" && g.maskFromDoubleComparison(arg) {
		// Summing the 0/-1 lanes avoids re-testing them after narrowing.
		// The sum is in [-8, 0], so negation fits in 32 bits.
		lanes := make([]string, width)
		for i := range lanes {
			lanes[i] = lane(mask, strconv.Itoa(i))
		}
		return g.storage(at, t, "-("+strings.Join(lanes, " + ")+")")
	}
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
	if t.Mask() {
		if elem.Bool() {
			return "-1"
		}
		return "0"
	}
	return g.formatScalarConstant(t.Elem(), elem)
}
