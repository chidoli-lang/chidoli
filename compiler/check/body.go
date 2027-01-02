package check

import (
	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

type local struct {
	name       *lexer.Token
	typ        *checkedType
	binding    *ast.Binding // nil for a parameter, range counter, payload or arena
	mutable    bool
	indirect   bool // A parameter with a ref or mut mode.
	rangeProof *rangeProof
	lastMutUse int
}

func (c *checker) checkBodies(program *ast.Program) {
	for _, decl := range program.Decls {
		if _, ok := decl.(*ast.Resource); ok && c.resources == nil {
			c.resources = make(callGraph)
		}
		if fn, ok := decl.(*ast.Function); ok && fn.NoAlloc && c.noAllocCalls == nil {
			c.noAllocCalls = make(callGraph)
		}
		if fn, ok := decl.(*ast.Function); ok && fn.HasParallel && c.parallelCalls == nil {
			c.hasParallel = true
			c.parallelCalls = make(callGraph)
		}
	}
	for _, decl := range program.Decls {
		fn, ok := decl.(*ast.Function)
		if !ok {
			continue
		}
		c.current = fn
		c.function.body = c.bodies[fn]
		c.beginRanges()
		c.function.locals = make(map[string]*local)
		for i := range fn.Params {
			param := &fn.Params[i]
			c.function.locals[param.Name.Text] = &local{
				name: &param.Name,
				typ:  c.function.body.types[param.Type].valueContext(), mutable: param.Mode.Kind == "mut",
				indirect: param.Mode.Kind == "ref" || param.Mode.Kind == "mut",
			}
		}
		c.function.result = c.function.body.types[fn.Result].valueContext()
		if c.resources != nil && resourceHead(fn, c.function.body.types) {
			c.resources.function(fn).direct(callSite{at: fn.Name.Position})
		}
		firstUse := len(c.namedUses)
		c.block(fn.Body)
		for _, p := range c.function.provedLoops {
			c.function.body.addColumnLoop(p.loop, p.plan, p.values)
		}
		c.checkNamedUses(firstUse)
		c.function.body.layoutSeen = nil
		c.function.body.givenLayouts = nil
		c.function.body.bindingCount = c.function.nextBindingID
		c.function = functionContext{}
	}
}

func (c *checker) declareLocal(name *lexer.Token, typ *checkedType, binding *ast.Binding) {
	if c.function.locals[name.Text] != nil || c.names[keyFor(*name)] != nil || predeclared(name.Text) || c.typeParameter(name.Text) != nil {
		c.error(name.Position, "E3002", "redeclared name "+name.Text, "")
		if !predeclared(name.Text) {
			c.naming(*name, false)
		}
		return
	}
	c.naming(*name, false)
	if typ.owns() && c.resources != nil {
		c.resources.function(c.function.body.fn).direct(callSite{at: name.Position})
	}
	mutable := typ.kind == arenaKind
	if binding != nil {
		mutable = binding.Keyword == "var"
	}
	c.function.locals[name.Text] = &local{name: name, typ: typ, binding: binding, mutable: mutable}
	c.localNames = append(c.localNames, name.Text)
}

func (c *checker) leaveScope(mark int) {
	for _, name := range c.localNames[mark:] {
		delete(c.function.locals, name)
	}
	c.localNames = c.localNames[:mark]
}

func (c *checker) block(block *ast.Block) {
	c.finishStatement()
	mark := len(c.localNames)
	for _, stmt := range block.Stmts {
		c.statement(stmt)
		c.finishStatement()
	}
	c.leaveScope(mark)
}

func (c *checker) statement(stmt ast.Stmt) {
	switch n := stmt.(type) {
	case *ast.Match:
		c.match(n, false)
	case *ast.Defer:
		c.stmt.inDefer = true
		c.bodyCall(n.Call, nil, true)
		c.stmt.inDefer = false
	case *ast.Binding:
		t := c.resolveIn(n.Type, localType).valueContext()
		if n.Value != nil {
			c.stmt.initializer = n
			initializer := c.useValue(n.Value, t)
			c.stmt.initializer = nil
			if t == nil {
				t = initializer.typ
			}
		} else if t == nil {
			c.error(n.Name.Position, "E4009", "cannot determine type of local", "")
			t = unknown
		} else if t.owns() {
			if !uninitializedLocal.allowsResource(t) {
				c.placementError(uninitializedLocal, n.Name.Position)
			}
		} else if t.view() || t.managed() {
			var help string
			// exhaustiveness: omit unknownKind boolKind integerKind floatKind handleKind arrayKind arenaKind unionKind distinctKind optionKind resultKind resourceKind parameterKind laneKind
			switch t.kind {
			case savesKind:
				help = "Write `var saves: Saves[T] = alloc_saves(mut a, world, n)`."
			case mapKind:
				help = "Write `var m: Map[K, V] = alloc_map(mut a, n)`."
			case sliceKind, listKind, poolKind, structKind:
				help = "Write the allocation in the declaration: `var x: []T = alloc_zeroed(mut a, n)`; use `alloc_list` for a list, `alloc_pool` for a pool, its literal for a pool struct."
			case stringKind:
				help = "Write the string in the declaration: `let x = \"...\"`."
			default:
				panic("unexpected view type")
			}
			if t.managedStruct && !t.hasPools() {
				help = "Write its literal in the declaration, with an `alloc_` call for each list and slice."
			}
			c.error(n.Name.Position, "E4022", "declaration requires an initializer", help)
		}
		c.declareLocal(&n.Name, t, n)
		c.function.body.bindings[n] = bodyBinding{typ: t, id: c.function.nextBindingID}
		c.function.nextBindingID++
	case *ast.Assign:
		c.assignment(n)
	case *ast.CallStmt:
		c.callStatement(n)
	case *ast.Parallel:
		c.parallelStatement(n)
	case *ast.If:
		for branch := n; branch != nil; branch = branch.ElseIf {
			if branch.Is != nil {
				c.match(&ast.Match{At: branch.At, Value: branch.Cond, Arms: []ast.Arm{{Pattern: *branch.Is, Body: branch.Then}}}, true)
				continue
			}
			c.condition(branch.Cond)
			c.block(branch.Then)
			if branch.Else != nil {
				c.block(branch.Else)
			}
		}
	case *ast.For:
		mark := len(c.localNames)
		var proof *rangeProof
		outer := c.proofs.columnLoop
		if outer != nil {
			outer.nested = true
		}
		if n.Start != nil {
			start, end := c.pair(n.Start, n.End, nil, false)
			t := unknown
			if start.known() && end.known() {
				if start.typ.integer() {
					t = start.typ
				} else {
					c.typeError(anchor(n.Start), "integer range bounds", start.typ, "")
				}
			}
			proof = c.declareRangeCounter(n, t)
			c.function.body.counters[n] = t
		} else if n.Cond != nil {
			c.condition(n.Cond)
		}
		c.proofs.columnLoop = nil
		if n.Start != nil {
			c.proofs.columnLoop = &columnRange{loop: n, calls: len(c.function.body.calls)}
		}
		// Both proofs start after the bounds; nested loop bounds are in this body.
		beforeBody := c.proofs.listMutUse
		c.block(n.Body)
		candidate := c.proofs.columnLoop
		c.proofs.columnLoop = outer
		c.finishRange(proof, beforeBody)
		c.finishColumnRange(candidate, beforeBody)
		c.leaveScope(mark)
	case *ast.Jump:
		switch n.Keyword {
		case "return":
			result := c.function.result
			if (n.Value == nil) != (result == nil) {
				c.error(n.Position(), "E4016", "return does not match the function's result declaration", "")
				result = unknown
			}
			if n.Value != nil {
				if c.mayOpenWorld(c.function.body.fn) {
					c.stmt.worldReturn = ungroup(n.Value)
				}
				c.useValue(n.Value, result)
				c.stmt.worldReturn = nil
			}
		case "break", "continue": // Checked during flow analysis.
		default:
			panic("unexpected jump keyword")
		}
	case *ast.Arena:
		c.parallelSource(n.Position(), "arena")
		if c.noAllocCalls != nil {
			c.noAllocCalls.function(c.function.body.fn).direct(callSite{at: n.Position(), name: lexer.Token{Text: "arena"}})
		}
		c.expr(n.Capacity, primitives["i64"])
		mark := len(c.localNames)
		c.declareLocal(&n.Name, arenaType, nil)
		c.block(n.Body)
		c.leaveScope(mark)
	default:
		panic("unexpected statement syntax")
	}
}

func (c *checker) condition(node ast.Expr) {
	e := c.defaultExpr(node, primitives["bool"])
	if e.known() && e.typ.kind != boolKind {
		help := ""
		if e.typ.mask() {
			help = maskConditionHelp
		}
		c.error(anchor(node), "E4003", "condition must be bool", help)
	}
}

// Accesses on an assignment target or mut argument must form a place,
// including intermediate accesses. Index expressions are ordinary expressions.
// Target accesses bypass expr, so record their expression facts here.
func (c *checker) accessBase(node ast.Expr, target *lexer.Position, sliceArg sliceArgument) expression {
	var inline [8]ast.Expr
	stack := inline[:0]
	for {
		// exhaustiveness: omit *Group
		switch n := ungroup(node).(type) {
		case *ast.Field:
			if name := c.partName(n.Base); name != nil {
				base := c.partField(n, name)
				if len(stack) == 0 {
					return base
				}
				return c.finishAccess(stack, c.recordBodyExpr(n, base), target, sliceArg)
			}
			stack = append(stack, n)
			node = n.Base
		case *ast.Index:
			stack = append(stack, n)
			node = n.Base
		case *ast.Name, *ast.Literal, *ast.Unary, *ast.Binary, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral, *ast.CaseValue, *ast.Propagate:
			base := c.expr(node, nil)
			return c.finishAccess(stack, base, target, sliceArg)
		default:
			panic("unexpected expression syntax")
		}
	}
}

func (c *checker) finishAccess(stack []ast.Expr, base expression, target *lexer.Position, sliceArg sliceArgument) expression {
	for i := len(stack) - 1; i >= 0; i-- {
		// exhaustiveness: omit *ArrayLiteral *Binary *Call *Group *Literal *Name
		// exhaustiveness: omit *StructLiteral *Unary
		// exhaustiveness: omit *CaseValue *Propagate
		switch access := stack[i].(type) {
		case *ast.Field:
			if target != nil && !c.constantContext() && base.known() && base.typ.indexable() && access.Name.Text == "len" {
				c.error(*target, "E5008", "length cannot be used as a target", "")
				base = invalid()
				continue
			}
			if elem := base.typ.rowElement(access.Name.Text); elem != nil && !c.constantContext() {
				// Pool and map rows are slice-shaped only for these accesses.
				allowed := sliceArg == plainSliceArgument || sliceArg == unknownSliceArgument ||
					sliceArg == mutableKeysArgument && access.Name.Text == "keys"
				length := false
				if i > 0 {
					next, field := stack[i-1].(*ast.Field)
					length = field && next.Name.Text == "len"
					allowed = !field || length
				}
				if target != nil && access.Name.Text == "keys" && !length && (i > 0 || allowed) {
					c.error(*target, "E5003", "map keys cannot be changed", "")
					base = invalid()
				} else if !allowed {
					c.error(access.Name.Position, "E4029", access.Name.Text+" requires indexing, length or a slice borrow", "")
					base = invalid()
				} else {
					base.typ = c.sliceType(elem)
					base.placeForm = RowsPlace
				}
			} else if base.known() && base.typ.columns && access.Name.Text != "len" && !c.constantContext() {
				var next ast.Expr
				if i > 0 {
					next = stack[i-1]
					if idx, ok := next.(*ast.Index); ok && c.partName(idx.Index) != nil {
						next, sliceArg = nil, plainSliceArgument
					}
				}
				base = c.columnField(access, base, next, sliceArg)
			} else {
				base = c.field(access, base)
				if target != nil && base.swizzle != "" {
					c.error(*target, "E5008", "swizzle cannot be used as a target",
						"A swizzle is a value. Assign the fields one by one.")
					base = invalid()
				}
			}
		case *ast.Index:
			if target != nil && base.known() && base.typ.lanes() && !c.constantContext() {
				c.error(*target, "E5008", "lane cannot be used as a target", laneTargetHelp)
				c.expr(access.Index, unknown)
				base = invalid()
			} else {
				base = c.index(access, base)
			}
		default:
			panic("unexpected access syntax")
		}
		if i != 0 || target != nil {
			base = c.recordBodyExpr(stack[i], base)
		}
	}
	return base
}

// Keep only the fact needed for 8.3. The access is still invalid for
// call results, and must not become a place for flow analysis.
func (base expression) unknownAccess() expression {
	e := invalid()
	e.immutableRoot = base.immutableRoot || base.global != nil ||
		base.local != nil && !base.local.mutable
	return e
}

func (base expression) subplace(typ *checkedType) expression {
	return rootedExpression(typ, base.local, base.global)
}

func (c *checker) field(n *ast.Field, base expression) expression {
	if c.constantContext() {
		return c.forbidden(n.Dot)
	}
	if !base.known() {
		if n.Name.Text == "len" || vectors[4].swizzle(n.Name.Text) != "" {
			// An access that might be a length or swizzle cannot establish
			// that the chain is a place, even if its root is immutable.
			return invalid()
		}
		return base.unknownAccess()
	}
	if base.typ.indexable() && n.Name.Text == "len" {
		if base.typ.kind == listKind {
			c.proofs.columnLoop.listUse(base.local, n.Base)
		}
		return expression{typ: primitives["i64"]}
	}
	if base.typ.kind == structKind {
		if i, ok := c.fieldIndex[base.typ.record][n.Name.Text]; ok {
			if base.typ.generic != nil && !c.lookInto(base.typ, n.Name.Position) {
				return base.unknownAccess()
			}
			e := base.subplace(c.fieldType(base.typ, i))
			e.member = i
			return e
		}
		if swizzle := base.typ.swizzle(n.Name.Text); swizzle != "" {
			c.proofs.columnLoop.countValues(columnSwizzleValues)
			return expression{typ: vectors[len(swizzle)], swizzle: swizzle}
		}
	}
	help := typeParameterHelp(base.typ)
	if base.typ.kind == mapKind && n.Name.Text == "len" {
		help = "The number of entries is `m.keys.len`."
	}
	c.unknownField(n.Name, base.typ, help)
	return invalid()
}

func (c *checker) index(n *ast.Index, base expression) expression {
	if name := c.partName(n.Index); name != nil {
		if base.known() && !base.typ.indexable() && !base.typ.lanes() {
			c.error(n.Open, "E4006", "indexing requires a sequence and an integer index", "")
		} else {
			c.badPart(name.Position(), base.known() && base.typ.columns)
		}
		return invalid()
	}
	before := c.expressionTypeErrors()
	i := c.defaultExpr(n.Index, primitives["i64"])
	if c.constantContext() {
		return c.forbidden(n.Open)
	}
	if base.known() && !base.typ.indexable() && !base.typ.lanes() || i.known() && !i.typ.integer() {
		c.error(n.Open, "E4006", "indexing requires a sequence and an integer index", "")
		return invalid()
	}
	if !base.known() || c.expressionTypeErrors() != before {
		e := base.unknownAccess()
		e.stringElement = base.known() && base.typ.kind == stringKind
		return e
	}
	// The element of a part is checked once, before the parts (39.6).
	if i.known() {
		if c.stmt.splitIndex == n && base.place() {
			c.function.body.splitIndex(n)
		} else {
			c.planIndex(n, base, i)
		}
	}
	if base.typ.lanes() {
		return expression{typ: base.typ.elem}
	}
	e := base.subplace(base.typ.elem)
	if base.typ.columns {
		e.placeForm = ColumnElementPlace
	}
	e.stringElement = base.typ.kind == stringKind
	return e
}

func (c *checker) assignment(n *ast.Assign) {
	at := anchor(n.Target)
	left := c.accessBase(n.Target, &at, noSliceArgument)
	want := unknown
	if left.known() {
		want = left.typ
	}
	if left.immutableRoot || left.stringElement || !left.bad && left.place() {
		_, simple := n.Target.(*ast.Name)
		mutable := false
		if left.local != nil {
			binding := left.local.binding
			mutable = left.local.mutable || binding != nil && simple && n.Op.Kind == "=" && binding.Value == nil
		}
		if !mutable || !assignmentTarget.allowsValue(left.typ) || left.stringElement {
			c.placementError(assignmentTarget, at)
			c.expr(n.Value, unknown)
			return
		}
	}
	switch n.Op.Kind {
	case "=":
		c.useValue(n.Value, want)
	case "<<=", ">>=":
		op := n.BinaryOp()
		c.shiftAmount(op.Position, left.typ, n.Value, op.Kind == ">>")
		c.shiftLeft(op, left)
	case "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=":
		op := n.BinaryOp()
		if left.known() && left.typ.vector() && (op.Kind == "*" || op.Kind == "/") {
			c.multiplySecond(op, n.Target, n.Value, firstOperand{value: left}, nil, false, false)
		} else {
			right := c.exprType(n.Value, want)
			right = c.recordBodyExpr(ungroup(n.Value), c.requireOperand(n.Value, right, want, left.typ, op.Kind))
			c.numericOperator(op, left, right)
		}
	default:
		panic("unexpected assignment operator")
	}
	if left.known() && n.Op.Kind != "=" {
		c.countColumnAssignment(n, left.typ)
		c.planAssignment(n, left)
	}
}

func (c *checker) shiftAmount(at lexer.Position, left *checkedType, node ast.Expr, laneShift bool) expression {
	e := c.defaultExpr(node, primitives["u32"])
	laneShift = laneShift && left.integerLanes()
	if e.known() && (!e.typ.integer() || !e.typ.unsigned) {
		help := ""
		if laneShift && e.typ.integerLanes() {
			help = "One amount serves all lanes. Give a single `u32`."
		}
		c.error(at, "E4015", "shift amount must be unsigned", help)
		return invalid()
	}
	if laneShift && e.known() && !c.constantContext() {
		c.function.body.checks[at] = shiftChecks(left.elem, c.expressionRange(node))
	}
	return e
}

func (c *checker) shiftLeft(op lexer.Token, e expression) expression {
	if e.known() && !e.typ.underlying().integer() && !(op.Kind == ">>" && e.typ.integerLanes()) {
		return c.badOperator(op, e)
	}
	return e
}
