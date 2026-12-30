package check

import (
	"fmt"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

var laneTypes, maskTypes = func() (map[string]*checkedType, map[int64]*checkedType) {
	types := make(map[string]*checkedType)
	masks := make(map[int64]*checkedType)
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
		}
		types[name] = t
	}
	return types, masks
}()

func (t *checkedType) lanes() bool { return t != nil && t.kind == laneKind }
func (t *checkedType) mask() bool  { return t.lanes() && t.elem.kind == boolKind }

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
	return fmt.Sprintf("Write `let v: %s = filled(x)`, or load the lanes with `load%d(xs, i)`.", t.declaredName, t.length)
}

func (c *checker) laneTransfer(n *ast.Call, b builtin.Function) expression {
	// A load has a fixed result type. An operator on an unknown argument
	// can return invalid() without reporting an error (13.3).
	before := c.diagnostic.errorCount
	c.builtinArgument(n, b, 0, nil, false)
	c.indexArgument(n.Args[1])
	t := laneTypes[b.LaneType]
	c.registerLane(t)
	c.function.body.checks[n.Callee.Position] = boundsCheck
	if b.Op == builtin.LaneStore {
		c.builtinArgument(n, b, 2, t, false)
	} else if c.diagnostic.errorCount == before {
		return expression{typ: t}
	}
	return invalid()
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
	switch op {
	case "+", "-", "*", "/", "==", "!=", "<", "<=", ">", ">=":
		if scalar.lanes() {
			scalar, lanes = lanes, scalar
		}
		if lanes.lanes() && !lanes.mask() && (literal || scalar == lanes.elem) {
			c.replaceLaneHelp(anchor(at), "E4001", fmt.Sprintf(
				"Spread the number first: `let all: %s = filled(x)`, with the type of the other operand (`f32x4` or `f32x8`). An integer literal needs a fraction there: `2.0` for `2`.",
				lanes.declaredName))
		}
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

func laneConstant(t *checkedType, op lexer.Kind, args []expression, values []*value) *value {
	lane := func(operand, index int) *value {
		v := values[operand]
		if v.repeated != nil {
			return v.repeated
		}
		if len(v.elements) != 0 {
			return v.elements[index]
		}
		return &value{}
	}
	out := &value{elements: make([]*value, t.length)}
	allZero := true
	elem := args[0].typ.elem
	if elem.kind == floatKind && elem.bits != 32 {
		panic("unexpected floating-point lane element")
	}
	for i := range out.elements {
		a := lane(0, i)
		var result value
		// exhaustiveness: omit unknownKind integerKind structKind arrayKind stringKind sliceKind listKind poolKind mapKind savesKind handleKind arenaKind unionKind resourceKind distinctKind optionKind resultKind parameterKind laneKind
		switch elem.kind {
		case boolKind:
			switch op {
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
				result.boolean = compare(op, a.float, lane(1, i).float)
			case len(args) == 1:
				result.float = -a.float
			default:
				result.float = float64(floatOp(op, float32(a.float), float32(lane(1, i).float)))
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
