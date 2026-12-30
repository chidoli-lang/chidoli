package check

import (
	"fmt"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
)

func (c *checker) byteSliceType() *checkedType {
	return c.sliceType(primitives["u8"])
}

func (c *checker) sliceType(elem *checkedType) *checkedType {
	return c.internComposite(*newSliceType(elem))
}

func (c *checker) laneSliceType(elem *checkedType) *checkedType {
	slice := c.laneSlices[elem]
	if slice == nil {
		slice = c.sliceType(elem)
		if c.laneSlices == nil {
			c.laneSlices = make(map[*checkedType]*checkedType)
		}
		c.laneSlices[elem] = slice
		c.compositeTypes = append(c.compositeTypes, slice)
	}
	return slice
}

func (c *checker) builtinArgument(n *ast.Call, b builtin.Function, i int, want *checkedType, copyValue bool) expression {
	arg, param := n.Args[i], b.Param(i)
	mode, typ := builtinParam(b, i, want, c.byteSliceType, c.laneSliceType)
	if mode != "" {
		help := defaultBorrowHelp
		if param == builtin.RefUTF8 {
			help = utf8BorrowHelp
		}
		return c.borrowArgument(arg, typ, nil, mode == "mut", help)
	}
	e := c.unmarkedArgument(arg, want, copyValue)
	if b.BorrowString && e.typ.kind == stringKind {
		c.recordBorrow(arg)
	}
	return e
}

func (c *checker) bodyCall(n *ast.Call, want *checkedType, statement bool) expression {
	return c.checkCall(n, want, statement, false)
}

func (c *checker) checkCall(n *ast.Call, want *checkedType, statement, attempted bool) expression {
	name := n.Callee.Unqualified()
	role := callName
	if attempted {
		role = attemptedName
	}
	if !c.available(n.Callee, role) {
		c.uncheckedArguments(n)
		return invalid()
	}
	decl := c.lookup(n.Callee)
	fn, userFunction := decl.(*ast.Function)
	if ext, ok := decl.(*ast.Extern); ok {
		fn, userFunction = ext.Head(), true
	}
	b := builtin.Lookup(name)
	conversion := c.conversionType(n.Callee)
	if !userFunction && b.Op == builtin.Unknown && conversion == nil {
		if t := namedBuiltinTypes[name]; t.vector() {
			c.error(n.Callee.Position, "E3005", "name used in the wrong role: "+name, vectorCallHelp(t))
		} else if t.lanes() {
			c.error(n.Callee.Position, "E3005", "name used in the wrong role: "+name, laneCallHelp(t))
		} else {
			c.wrongName(n.Callee, role)
		}
		c.uncheckedArguments(n)
		return invalid()
	}
	if attempted {
		if _, ok := decl.(*ast.Function); !ok {
			return c.badAttempt(n)
		}
	}
	body := c.function.body
	info := body.expression(n)
	// The parent checks each syntactic call once. Generic uses specialize
	// the recorded target and body facts without checking the syntax again.
	if info.index != 0 {
		panic("each call must be checked once per body")
	}
	target := CallTarget{Decl: decl, Builtin: b, Conversion: Type{conversion}}
	if b.Op == builtin.Attempt {
		body.attempts = append(body.attempts, n)
	}
	// External resource calls already have a resource argument or result (34.7).
	if callee, ok := decl.(*ast.Function); ok && c.resources != nil {
		c.resources.addCaller(callee, body.fn, n.Callee.Position, resourceRule)
	}
	if c.noAllocCalls != nil {
		c.noAllocCalls.noAllocCall(body.fn, n.Callee, target)
	}
	body.calls = append(body.calls, target)
	info.index = uint32(len(body.calls))

	noResult := userFunction && fn.Result == nil || b.NoResult
	opening := userFunction && c.opening(fn)
	unknownOpening := userFunction && c.unknownOpening(fn)
	if opening {
		c.error(n.Callee.Position, "E4038", "only C can open a world", "Write the literal in a `let` or `var` in the program: this function is for C.")
	} else if statement && !noResult && !unknownOpening {
		arity := int(b.Arity)
		if userFunction {
			arity = len(fn.Params)
		} else if conversion != nil {
			arity = 1
		}
		if len(n.Args) == arity && !c.stmt.inDefer && !b.NeedsResultType() {
			locals := c.diagnosticLocals()
			c.errorWithLazyHelp(n.Callee.Position, "E4017", "call result cannot be discarded", func() string {
				return c.bindResultHelp(n.Callee.File, locals)
			})
		} else {
			c.error(n.Callee.Position, "E4017", "call result cannot be discarded", "")
		}
		return invalid()
	}
	if !statement && noResult {
		help := ""
		if attempted {
			help = "Give the function a result, such as the number of rows that it changed."
		}
		c.error(n.Callee.Position, "E4017", "call does not return a value", help)
	}

	if conversion != nil {
		return c.conversionCall(n, conversion)
	}
	if userFunction {
		if !c.arity(n, len(fn.Params)) {
			return invalid()
		}
		if g := c.generics[fn]; g != nil {
			return c.genericCall(n, fn, g, info.index-1)
		}
		types := c.types
		if body := c.bodies[fn]; body != nil {
			types = body.types
		}
		t := unknown
		if fn.Result != nil && !opening {
			t = types[fn.Result].valueContext()
		}
		for i, node := range n.Args {
			param := fn.Params[i]
			want := types[param.Type].valueContext()
			var arg expression
			if param.Mode.Kind == "" {
				arg = c.unmarkedArgument(node, want, true)
			} else if param.Mode.Kind == "move" {
				arg = c.moveArgument(node, want)
			} else {
				arg = c.borrowArgument(node, want, want, param.Mode.Kind == "mut", defaultBorrowHelp)
			}
			if arg.bad {
				t = unknown
			}
		}
		return expression{typ: t}
	}
	if !c.arity(n, int(b.Arity)) {
		return invalid()
	}
	if b.Constant {
		return c.constantBuiltinCall(n, b, want)
	}
	return c.builtinCall(n, b, want)
}

func (c *checker) builtinCall(n *ast.Call, entry builtin.Function, want *checkedType) expression {
	switch entry.Op {
	case builtin.Attempt:
		return c.attempt(n)
	case builtin.Dot:
		a, b := c.argumentPair(n.Args[0], n.Args[1], nil, false)
		if a.known() && b.known() {
			if a.typ.vector() {
				return expression{typ: primitives["f32"]}
			}
			c.typeError(anchor(n.Args[0].Value), "Vec2, Vec3 or Vec4 operands for dot", a.typ, "")
		}
	case builtin.Cross:
		t := vectors[3]
		a := c.unmarkedArgument(n.Args[0], t, false)
		b := c.unmarkedArgument(n.Args[1], t, false)
		if a.known() && b.known() {
			return expression{typ: t}
		}
	case builtin.Sqrt:
		arg := c.unmarkedArgument(n.Args[0], want, false)
		if arg.known() {
			if arg.typ.kind == floatKind || arg.typ.floatLanes() {
				return expression{typ: arg.typ}
			}
			c.typeError(anchor(n.Args[0].Value), "a floating-point number or float lanes for sqrt", arg.typ, "")
		}
	case builtin.OptionOr:
		return c.constructor(n.Callee, n.Args, entry, want)
	case builtin.Print:
		arg := c.builtinArgument(n, entry, 0, nil, false)
		if arg.known() && !arg.typ.numeric() && arg.typ.kind != boolKind && arg.typ.kind != stringKind {
			c.typeError(anchor(n.Args[0].Value), "a primitive type or str for print", arg.typ, typeParameterHelp(arg.typ))
		}
	case builtin.Assert:
		c.builtinArgument(n, entry, 0, assertConditionType, false)
	case builtin.LaneLoad, builtin.LaneStore:
		return c.laneTransfer(n, entry)
	case builtin.MaskReduce:
		// As for loads, only an error in the argument invalidates the result.
		before := c.diagnostic.errorCount
		arg := c.builtinArgument(n, entry, 0, nil, false)
		if c.diagnostic.errorCount != before {
			return invalid()
		}
		if arg.known() && !arg.typ.mask() {
			c.typeError(anchor(n.Args[0].Value), "boolx4 or boolx8", arg.typ, "")
			return invalid()
		}
		if entry.Operator == "+" {
			return expression{typ: primitives["i64"]}
		}
		return expression{typ: primitives["bool"]}
	case builtin.Clock:
		return expression{typ: primitives["i64"]}
	case builtin.Select:
		if want != nil && !selectType.allowsValue(want) {
			c.contextTypeError(n.Callee.Position, want, "select requiring a value type")
			c.uncheckedArguments(n)
			return invalid()
		}
		before := c.diagnostic.errorCount
		cond := c.builtinArgument(n, entry, 0, selectConditionType, false)
		a, b := c.argumentPair(n.Args[1], n.Args[2], want, true)
		if want == nil && a.known() && b.known() && !selectType.allowsValue(a.typ) {
			c.typeError(anchor(n.Args[1].Value), resourcePlacements[selectType].text, a.typ, "")
			return invalid()
		}
		if a.known() && b.known() && cond.known() && cond.typ.mask() &&
			(!a.typ.lanes() || a.typ.length != cond.typ.length) {
			first := n.Args[1].Value
			if c.literalKind(first) != nonLiteral && c.literalKind(n.Args[2].Value) == nonLiteral {
				first = n.Args[2].Value
			}
			c.typeError(anchor(first), "lanes or a mask of the same width as "+typeText(cond.typ), a.typ, "")
			return invalid()
		}
		if c.diagnostic.errorCount == before && a.known() && b.known() {
			return expression{typ: a.typ}
		}
	case builtin.Saturating, builtin.Wrapping:
		return c.integerPair(n, want, entry.Op)
	case builtin.Checked:
		if want != nil && want != unknown {
			if want.kind != optionKind {
				c.contextTypeError(n.Position(), want, "an Option from "+n.Callee.Text)
				c.uncheckedArguments(n)
				return invalid()
			}
			want = want.elem
		}
		if value := c.integerPair(n, want, entry.Op); value.known() {
			return expression{typ: c.tagged(n.Position(), value.typ, nil)}
		}
	case builtin.Negate:
		arg := n.Args[0]
		if !c.argumentMode(arg, false) {
			return invalid()
		}
		node := arg.Value
		operand := c.exprType(node, want)
		e := c.recordBodyExpr(ungroup(node), c.require(node, operand, want))
		result := c.integerArgument(node, e, entry.Op)
		if operand.known() && operand.typ.integerLanes() {
			c.replaceLaneHelp(anchor(node), "E4001", fmt.Sprintf(
				"Declare `let zero: %s = zeroed()`, with the type of the lanes, and write `wrapping_sub(zero, v)`.", operand.typ.declaredName))
		}
		return result
	case builtin.Shift:
		a := c.builtinArgument(n, entry, 0, want, false)
		b := invalid()
		if c.argumentMode(n.Args[1], false) {
			b = c.shiftAmount(n.Callee.Position, a.typ, n.Args[1].Value, true)
		}
		a = c.integerArgument(n.Args[0].Value, a, entry.Op)
		if a.known() && b.known() {
			return expression{typ: a.typ}
		}
	case builtin.AllocateZeroed, builtin.AllocateFilled, builtin.AllocateList, builtin.AllocatePool, builtin.AllocateMap, builtin.AllocateSaves:
		return c.allocation(n, entry, want)
	case builtin.PoolElement, builtin.Get, builtin.PoolSet, builtin.Remove, builtin.PoolIndex, builtin.MapPut:
		return c.rowCall(n, entry)
	case builtin.Save, builtin.Restore:
		first := c.builtinArgument(n, entry, 0, nil, false)
		expected := unknown
		if entry.Op == builtin.Save {
			if first.known() {
				expected = first.typ.elem
			}
			c.indexArgument(n.Args[1])
			c.builtinArgument(n, entry, 2, expected, false)
		} else {
			if first.known() {
				expected = c.registerBodyComposite(c.internComposite(newSavesType(first.typ)))
			}
			c.builtinArgument(n, entry, 1, expected, false)
			c.indexArgument(n.Args[2])
		}
		c.function.body.checks[n.Callee.Position] = boundsCheck
	case builtin.AppendBytes:
		list := c.builtinArgument(n, entry, 0, nil, false)
		if list.known() && list.typ.elem != primitives["u8"] && list.typ.elem != unknown {
			c.typeError(anchor(n.Args[0].Value), "List[u8]", list.typ, "")
		}
		arg := n.Args[1]
		if c.argumentMode(arg, false) {
			v := c.expr(arg.Value, nil)
			c.recordBorrow(arg)
			if v.known() && c.checkByteType(n, v.typ, true) {
				c.borrowColumnElement(arg.Value, v, v.typ)
			}
		}
	case builtin.ReadBytes:
		if want == nil || want != unknown && want.kind != optionKind {
			if want == nil {
				c.error(n.Callee.Position, "E4009", "cannot determine read type", "Write the type: `let x: Option[T] = read_bytes(data, mut at)`.")
			} else {
				c.contextTypeError(n.Callee.Position, want, "an Option from read_bytes")
			}
			c.uncheckedArguments(n)
			return invalid()
		}
		data := c.builtinArgument(n, entry, 0, nil, false)
		at := c.builtinArgument(n, entry, 1, nil, false)
		if want != unknown && c.checkByteType(n, want.elem, false) && data.known() && at.known() {
			return expression{typ: want}
		}
	case builtin.Append, builtin.Clear:
		list := c.builtinArgument(n, entry, 0, nil, false)
		if entry.Op == builtin.Append {
			elem := unknown
			if list.known() {
				elem = list.typ.elem
			}
			c.builtinArgument(n, entry, 1, elem, true)
		}
	case builtin.CopyString:
		arena := c.builtinArgument(n, entry, 0, nil, false)
		bytes := c.builtinArgument(n, entry, 1, nil, false)
		if arena.known() && bytes.known() {
			return expression{typ: stringType}
		}
	case builtin.IsUTF8:
		if bytes := c.builtinArgument(n, entry, 0, nil, false); bytes.known() {
			return expression{typ: primitives["bool"]}
		}
	default:
		panic("unexpected builtin call: " + n.Callee.Text)
	}
	return invalid()
}

func (c *checker) rowCall(n *ast.Call, b builtin.Function) expression {
	p := c.builtinArgument(n, b, 0, nil, false)
	elem, key := unknown, unknown
	if p.known() {
		elem = p.typ.elem
		if p.typ.kind == mapKind {
			key = p.typ.keyType
		} else {
			key = c.handle(elem)
		}
	}
	switch b.Op {
	case builtin.PoolIndex:
		i := c.indexArgument(n.Args[1])
		if i.known() && p.known() {
			if key != unknown {
				c.function.body.checks[n.Callee.Position] = boundsCheck
			}
			return expression{typ: key}
		}
	case builtin.PoolElement:
		if c.builtinArgument(n, b, 1, elem, true).known() && p.known() {
			return expression{typ: key}
		}
	case builtin.Get, builtin.PoolSet, builtin.Remove, builtin.MapPut:
		ok := c.builtinArgument(n, b, 1, key, true).known()
		if b.Op == builtin.PoolSet || b.Op == builtin.MapPut {
			ok = c.builtinArgument(n, b, 2, elem, true).known() && ok
		}
		if ok && p.known() {
			if c.genericBody() && !c.givenLayouts(n.Position(), elem) {
				return invalid()
			}
			return expression{typ: c.tagged(n.Position(), elem, nil)}
		}
	default:
		panic("unexpected pool or map builtin")
	}
	return invalid()
}

func (c *checker) allocation(n *ast.Call, b builtin.Function, want *checkedType) expression {
	var kind typeKind
	switch b.Op {
	case builtin.AllocateZeroed, builtin.AllocateFilled:
		kind = sliceKind
	case builtin.AllocateList:
		kind = listKind
	case builtin.AllocatePool:
		kind = poolKind
	case builtin.AllocateSaves:
		kind = savesKind
	case builtin.AllocateMap:
		kind = mapKind
	default:
		panic("unexpected allocation view")
	}
	if want == nil && b.NeedsResultType() {
		c.untypedAllocation(n, b, kind)
		return invalid()
	}
	if want != nil && want != unknown && want.kind != kind {
		c.contextTypeError(n.Callee.Position, want, allocationTypeText(kind, nil)+" from "+n.Callee.Text)
		c.uncheckedArguments(n)
		return invalid()
	}
	arena := c.builtinArgument(n, b, 0, nil, false)
	valid := arena.known()
	countIndex := 1
	if b.Op == builtin.AllocateSaves {
		world := unknown
		if want != unknown {
			world = want.elem
		}
		valid = c.builtinArgument(n, b, 1, world, false).known() && valid
		countIndex = 2
	}
	valid = c.builtinArgument(n, b, countIndex, primitives["i64"], false).known() && valid
	if b.Op == builtin.AllocateZeroed && want != unknown && c.storesParameter(want.elem) {
		c.error(n.Callee.Position, "E4020", "allocation element has a type parameter", genericZeroHelp)
		valid = false
	}
	if b.Op == builtin.AllocateFilled {
		elem := want
		if want != nil && want != unknown {
			elem = want.elem
		}
		v := c.builtinArgument(n, b, 2, elem, false)
		if want == nil && v.known() {
			if !v.typ.valueOrUnknown() {
				c.error(n.Callee.Position, "E4020", "slice elements must have a value type", "")
				return invalid()
			}
			want = c.registerBodyComposite(c.sliceType(v.typ))
		}
		v = c.checkCopy(n.Args[2].Value, v, elem)
		valid = valid && v.known()
	}
	if !valid {
		return invalid()
	}
	return expression{typ: want}
}

// Keep the allocation diagnostic ahead of argument errors. The unchecked
// argument walk can still reveal the type to put in the help.
func (c *checker) untypedAllocation(n *ast.Call, b builtin.Function, kind typeKind) {
	at := n.Callee.Position
	c.error(at, "E4009", "cannot determine allocation type", "")
	d, reported := c.diagnostic.problems[c.current]
	reported = reported && d.Position == at && d.Code == "E4009"
	var elem *checkedType
	for i, arg := range n.Args {
		e := c.uncheckedArgument(arg)
		if !reported {
			continue
		}
		if b.Op == builtin.AllocateSaves && i == 1 && e.known() && e.typ.managed() {
			elem = e.typ
		}
	}
	if reported {
		d.Help = c.allocationHelp(n, kind, elem)
		c.diagnostic.problems[c.current] = d
	}
}

func (c *checker) integerPair(n *ast.Call, want *checkedType, op builtin.Operation) expression {
	a, b := c.argumentPair(n.Args[0], n.Args[1], want, false)
	if !b.known() {
		return invalid()
	}
	return c.integerArgument(n.Args[0].Value, a, op)
}

func (c *checker) integerArgument(node ast.Expr, e expression, op builtin.Operation) expression {
	if !e.known() {
		return invalid()
	}
	if e.typ.underlying().integer() || e.typ.integerLanes() && (op == builtin.Wrapping || op == builtin.Shift) {
		return expression{typ: e.typ}
	}
	c.typeError(anchor(node), "an integer type", e.typ, "")
	return invalid()
}
