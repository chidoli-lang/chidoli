package check

import (
	"fmt"
	"math/big"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

type laneShape struct {
	elem  *checkedType
	width int64
}

var laneTypes, maskTypes, lanesByShape = func() (map[string]*checkedType, map[int64]*checkedType, map[laneShape]*checkedType) {
	types := make(map[string]*checkedType)
	masks := make(map[int64]*checkedType)
	shapes := make(map[laneShape]*checkedType)
	for name, info := range builtin.Types {
		if info.Lanes == 0 {
			continue
		}
		t := &checkedType{kind: laneKind, length: info.Lanes, declaredName: name, interned: true}
		if info.Mask {
			// Mask lanes use four bytes in storage, even though each is a bool.
			t.elem, t.size, t.align = primitives["bool"], 4*info.Lanes, 4
			masks[t.length] = t
		} else {
			elem := primitives[info.LaneElement]
			t.elem, t.size, t.align = elem, elem.size*info.Lanes, elem.align
			shapes[laneShape{elem, t.length}] = t
		}
		types[name] = t
	}
	return types, masks, shapes
}()

func (t *checkedType) lanes() bool        { return t != nil && t.kind == laneKind }
func (t *checkedType) mask() bool         { return t.lanes() && t.elem.kind == boolKind }
func (t *checkedType) integerLanes() bool { return t.lanes() && t.elem.integer() }
func (t *checkedType) floatLanes() bool   { return t.lanes() && t.elem.kind == floatKind }

func (t *checkedType) allowsLaneOperator(op lexer.Kind, unary bool) bool {
	switch op {
	case "-":
		return !t.mask() && (!unary || !t.elem.unsigned)
	case "+", "==", "!=", "<", "<=", ">", ">=":
		return !t.mask()
	case "*", "/":
		return t.floatLanes()
	case "&", "|", "~":
		return t.mask() || t.integerLanes()
	case "^", ">>":
		return t.integerLanes()
	case "%", "<<", "and", "or", "not":
		return false
	default:
		panic("unexpected lane operator")
	}
}

func (c *checker) registerLane(t *checkedType) {
	if c.usedLanes[t] {
		return
	}
	if c.usedLanes == nil {
		c.usedLanes = make(map[*checkedType]bool)
	}
	c.usedLanes[t] = true
	c.compositeTypes = append(c.compositeTypes, t)
}

const laneTargetHelp = "A lane is a value. Write the numbers into an array and load it, or choose lanes with `select`."
const maskConditionHelp = "A mask has a `bool` for each lane. Ask `any_of(m)` or `all_of(m)`; join masks with `&`, `|` and `~`."

func laneCallHelp(t *checkedType) string {
	if t.mask() {
		return fmt.Sprintf("Write `let m: %s = filled(x)`, or compare lanes.", t.declaredName)
	}
	return fmt.Sprintf("Write `let v: %s = filled(x)`, with the type that was written, or load the lanes with `load%d(xs, i)`.", t.declaredName, t.length)
}

func (c *checker) laneTransfer(n *ast.Call, b builtin.Function) expression {
	before := c.diagnostic.errorCount
	t := c.laneSliceArgument(n.Args[0], b.LaneWidth, b.Op == builtin.LaneStore)
	c.indexArgument(n.Args[1])
	if t != unknown {
		c.registerLane(t)
	}
	c.function.body.checks[n.Callee.Position] = boundsCheck
	if b.Op == builtin.LaneStore {
		c.builtinArgument(n, b, 2, t, false)
	} else if t != unknown && c.diagnostic.errorCount == before {
		return expression{typ: t}
	}
	return invalid()
}

// 28.4. A borrowable place chooses E. Other expressions use the ordinary
// f32 slice expectation, including context-dependent slice and array literals.
func (c *checker) laneSliceArgument(arg ast.Argument, width int64, mutable bool) *checkedType {
	node := arg.Value
	modeOK := c.checkArgumentMode(arg, mutable)
	before := c.diagnostic.errorCount
	want := c.laneSliceType(primitives["f32"])
	var e expression
	_, field := ungroup(node).(*ast.Field)
	_, literal := ungroup(node).(*ast.ArrayLiteral)
	switch {
	case moving(node):
		return unknown
	case !modeOK && field:
		e = c.accessBase(node, nil, plainSliceArgument)
	case !modeOK:
		e = c.expr(node, unknown)
	case mutable:
		e = c.mutArgumentPlace(node, want, plainSliceArgument)
	case literal:
		e = c.checkBorrow(arg, want, nil, false, defaultBorrowHelp)
	case field:
		e = c.accessBase(node, nil, plainSliceArgument)
	default:
		e = c.exprType(node, want)
	}
	place := e
	if !e.known() || c.diagnostic.errorCount != before {
		if modeOK && mutable {
			c.mutableArgument(node, place) // Independent of the type (17.2).
		}
		return unknown
	}
	elem := c.sliceBorrowElement(node, e, want, false)
	if e.place() && e.typ.kind == sliceKind && !e.typ.columns {
		elem = e.typ.elem
	}
	if elem == unknown {
		if modeOK && mutable {
			c.mutableArgument(node, place)
		}
		return unknown // A column whose field has an error (13.3).
	}
	t := lanesByShape[laneShape{elem, width}]
	unsized := false
	if !modeOK {
		if t == nil {
			return unknown
		}
		return t
	}
	switch {
	case elem == nil:
		elem = want.elem
		t = lanesByShape[laneShape{elem, width}]
		if !literal {
			if !mutable && e.typ.kind == sliceKind && e.typ.columns {
				c.typeMismatch(anchor(node), want, e.typ, "Pass a numeric column, such as `ps.x`.")
				e = invalid()
			} else {
				e = c.borrowType(node, e, want, defaultBorrowHelp)
			}
		}
	case t == nil:
		c.typeError(anchor(node), "a slice of f32, i32, u32 or f64", e.typ, "")
		return unknown
	default:
		want = c.laneSliceType(elem)
		unsized = e.typ.array() && e.typ.length < 0
		e = c.requireSliceElement(node, e, elem, want)
	}
	if mutable && !c.mutableArgument(node, place) {
		return unknown
	}
	if unsized {
		return t // The element type is known where the length is not (13.3).
	}
	if !e.known() {
		return unknown
	}
	c.recordBodyExpr(ungroup(node), e)
	c.recordBorrow(arg)
	return t
}

func (c *checker) indexArgument(arg ast.Argument) expression {
	if !c.argumentMode(arg, false) {
		return invalid()
	}
	i := c.defaultExpr(arg.Value, primitives["i64"])
	if i.known() && !i.typ.integer() {
		c.typeError(anchor(arg.Value), "an integer index", i.typ, "")
		return invalid()
	}
	return i
}

// These expectations supply bool to context-dependent expressions. They are
// distinguished by address, so pass an expected type through require before
// comparing it with bool. A mask passes for select and gets help for assert.
var selectConditionType = &checkedType{kind: boolKind, declaredName: "bool", size: 1, align: 1}
var assertConditionType = &checkedType{kind: boolKind, declaredName: "bool", size: 1, align: 1}

func (c *checker) requireOperand(node ast.Expr, e expression, want, partner *checkedType, op lexer.Kind) expression {
	result := c.require(node, e, want)
	if !e.known() || !result.bad || !e.typ.lanes() && !partner.lanes() {
		return result
	}
	c.laneSpreadHelp(node, e.typ, partner, c.literalKind(node) != nonLiteral, op)
	return result
}

func (c *checker) laneSpreadHelp(at ast.Expr, scalar, lanes *checkedType, literal bool, op lexer.Kind) {
	if op == "" {
		return
	}
	if scalar.lanes() {
		scalar, lanes = lanes, scalar
	}
	if lanes.lanes() && !lanes.mask() && op != ">>" && lanes.allowsLaneOperator(op, false) && (literal || scalar == lanes.elem) {
		c.replaceLaneHelp(anchor(at), "E4001", fmt.Sprintf(
			"Spread the number first: `let all: %s = filled(x)`, with the type of the other operand. With float lanes, an integer literal needs a fraction there: `2.0` for `2`.",
			lanes.declaredName))
		return
	}
	if help := integerLaneOperatorHelp(op, lanes); help != "" {
		c.replaceLaneHelp(anchor(at), "E4001", help)
	} else if help := integerLaneOperatorHelp(op, scalar); help != "" {
		c.replaceLaneHelp(anchor(at), "E4001", help)
	}
}

func integerLaneOperatorHelp(op lexer.Kind, t *checkedType) string {
	if !t.integerLanes() {
		return ""
	}
	switch op {
	case "*":
		return fmt.Sprintf("Integer lanes have no `*` that is checked. Write `wrapping_mul(a, b)` if it may wrap, or multiply single numbers in a loop. Spread a single number first: `let b: %s = filled(x)`, with the type of the lanes.", t.declaredName)
	case "/", "%":
		return "Integer lanes have no division. Divide single numbers in a loop. `v >> n` divides by 2 to the power `n`, but rounds down: -7 gives -4 for `n` = 1."
	case "<<":
		return "Integer lanes have no `<<` that is checked. Write `wrapping_shl(v, n)` if bits may be lost, or shift single numbers in a loop."
	default:
		return ""
	}
}

func (c *checker) laneComparisonHelp(node ast.Expr, partner *checkedType) {
	call, ok := ungroup(node).(*ast.Call)
	if !ok || call.Callee.Qualifier != "" || call.Callee.Text != "filled" && call.Callee.Text != "zeroed" {
		return
	}
	c.replaceLaneHelp(call.Callee.Position, "E4009", fmt.Sprintf(
		"A comparison does not give its operands a type. Bind the value first: `let limit: %s = filled(x)`.", partner.declaredName))
}

func (c *checker) replaceLaneHelp(at lexer.Position, code, help string) {
	if diagnostic := c.diagnostic.problems[c.current]; diagnostic.Code == code && diagnostic.Position == at {
		diagnostic.Help = help
		c.diagnostic.problems[c.current] = diagnostic
	}
}

func laneConstant(t *checkedType, op lexer.Token, args []expression, values []*value) *value {
	elem := args[0].typ.elem
	zeroLane := zero(elem)
	lane := func(operand, index int) *value {
		v := values[operand]
		if v.repeated != nil {
			return v.repeated
		}
		if len(v.elements) != 0 {
			return v.elements[index]
		}
		return zeroLane
	}
	out := &value{elements: make([]*value, t.length)}
	allZero := true
	for i := range out.elements {
		a := lane(0, i)
		var result value
		// exhaustiveness: omit unknownKind structKind arrayKind stringKind sliceKind listKind poolKind mapKind savesKind handleKind arenaKind unionKind resourceKind distinctKind optionKind resultKind parameterKind laneKind
		switch elem.kind {
		case boolKind:
			switch op.Kind {
			case "~":
				result.boolean = !a.boolean
			case "&":
				result.boolean = a.boolean && lane(1, i).boolean
			case "|":
				result.boolean = a.boolean || lane(1, i).boolean
			default:
				panic("unexpected mask operator")
			}
		case floatKind:
			switch {
			case t.mask():
				result.boolean = compare(op.Kind, a.float, lane(1, i).float)
			case len(args) == 1:
				result.float = -a.float
			case elem.bits == 32:
				result.float = float64(floatOp(op.Kind, float32(a.float), float32(lane(1, i).float)))
			default:
				result.float = floatOp(op.Kind, a.float, lane(1, i).float)
			}
		case integerKind:
			var b *big.Int
			if op.Kind == ">>" {
				b = values[1].integer
			} else if len(args) == 2 {
				b = lane(1, i).integer
			}
			if t.mask() {
				result.boolean = compare(op.Kind, a.integer.Cmp(b), 0)
			} else {
				result.integer = integerOp(op, elem, a.integer, b)
			}
		default:
			panic("unexpected lane element kind")
		}
		out.elements[i] = &result
		allZero = allZero && result.isZero()
	}
	if allZero {
		return &value{}
	}
	return out
}
