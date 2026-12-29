package check

import (
	"maps"
	"slices"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

// ColumnLoop is the rule 21.9 plan. Indices identifies the accesses
// covered by the range guard. Body.Checks supplies the checked copy.
type ColumnLoop struct {
	Slices   []*ast.Name
	Lists    []*ast.Name // Stable list headers, in first access order.
	Indices  map[lexer.Position]bool
	Function *LoopFunction
}

// LoopFunction lists the inputs beyond the two range bounds.
type LoopFunction struct {
	Names   []*ast.Name
	Length  bool
	Columns []int
}

func (b *Body) ColumnLoop(loop *ast.For) ColumnLoop { return b.columnLoops[loop] }

type columnRange struct {
	loop      *ast.For
	calls     int // Length of Body.calls before the loop body.
	values    int // Counted parts of the loop body other than calls.
	nested    bool
	slices    []*ast.Name
	seen      map[*local]bool
	indices   []*ast.Index
	lists     []*local
	listNames map[*local]*ast.Name
}

// A nil entry excludes the list even if its first read follows the borrow.
// Only the innermost range matters since an enclosing loop cannot be doubled.
func (r *columnRange) listUse(x *local, node ast.Expr, mutable bool) {
	if r == nil || r.nested || x == nil || !x.name.Position.Before(r.loop.Position()) {
		return
	}
	name, ok := ungroup(node).(*ast.Name)
	if !ok {
		return
	}
	if r.listNames == nil {
		r.listNames = make(map[*local]*ast.Name)
	}
	if mutable {
		r.listNames[x] = nil
	} else if _, seen := r.listNames[x]; !seen {
		r.lists = append(r.lists, x)
		r.listNames[x] = name
	}
}

func (r *columnRange) countValues(n int) {
	if r != nil {
		r.values += n
	}
}

func (c *checker) countColumnAssignment(n *ast.Assign, t *checkedType) {
	if t.lanes() {
		c.proofs.columnLoop.countValues(3)
	}
	if !c.wideIndex(n.Target) {
		c.proofs.columnLoop.countValues(1)
	}
}

// wideIndex reports whether the place has an index of 64 bits.
func (c *checker) wideIndex(e ast.Expr) bool {
	for {
		if index, ok := e.(*ast.Index); ok {
			if t := c.runtimeType(index.Index).underlying(); t.integer() && t.bits == 64 {
				return true
			}
			e = index.Base
		} else if field, ok := e.(*ast.Field); ok {
			e = field.Base
		} else if group, ok := e.(*ast.Group); ok {
			e = group.Value
		} else {
			return false
		}
	}
}

func (c *checker) recordColumnIndex(n *ast.Index, base, index expression) {
	r := c.proofs.columnLoop
	if r == nil || r.nested || base.typ.kind != sliceKind || !base.typ.columns ||
		base.local == nil || !base.local.name.Position.Before(r.loop.Position()) ||
		index.local == nil || index.local.name != &r.loop.Counter {
		return
	}
	name, named := ungroup(n.Base).(*ast.Name)
	if !named {
		return
	}
	// A column slice cannot be assigned as a whole (21.4).
	if !r.seen[base.local] {
		if r.seen == nil {
			r.seen = make(map[*local]bool)
		}
		r.seen[base.local] = true
		r.slices = append(r.slices, name)
	}
	r.indices = append(r.indices, n)
}

// Without optimization each copy of a body has its own storage for temporary
// values, while the cost of 11.3 counts the source once. The last build of 11.8
// therefore has each loop only once in a function that does not pass. This budget,
// which all doubled loops of a function share, keeps most frames small, so that
// few programs need that build; it need not count everything.
// A user or external call counts once plus once per parameter, and a swizzle
// counts once. A compound assignment counts three times for a lanes or mask
// value and once more if its target has no 64-bit index. A 64-bit index
// contributes more to the frame cost of 11.3. Select loops with remaining
// bounds checks first, then proved loops, in source order within each group.
const (
	maxColumnLoopValues = 16
	columnSwizzleValues = 1
)

type provedColumnLoop struct {
	loop   *ast.For
	plan   ColumnLoop
	values int
}

func (c *checker) finishColumnRange(r *columnRange) {
	if r == nil || r.nested || len(r.indices) == 0 {
		return
	}
	body := c.function.body
	values := r.values
	for _, call := range body.calls[r.calls:] {
		if fn, ok := call.Decl.(*ast.Function); ok {
			values += 1 + len(fn.Params)
		} else if ext, ok := call.Decl.(*ast.Extern); ok {
			values += 1 + len(ext.Params)
		}
	}
	if body.columnValues+values > maxColumnLoopValues {
		return
	}
	plan := ColumnLoop{Slices: r.slices, Indices: make(map[lexer.Position]bool, len(r.indices))}
	for _, x := range r.lists {
		if name := r.listNames[x]; name != nil {
			plan.Lists = append(plan.Lists, name)
		}
	}
	checked := false
	for _, n := range r.indices {
		plan.Indices[n.Open] = true
		checked = checked || body.checks[n.Open]&boundsCheck != 0
	}
	if len(plan.Slices) == 1 && c.plainColumnType(c.runtimeType(plan.Slices[0]).elem) {
		plan.Function = c.planLoopFunction(r.loop, plan.Slices[0], plan.Indices)
	}
	if !checked {
		if plan.Function == nil {
			return
		}
		// Plan while the enclosing locals are in scope, but wait until
		// all checked loops have had their share of the budget.
		c.function.provedLoops = append(c.function.provedLoops, provedColumnLoop{r.loop, plan, values})
		return
	}
	body.addColumnLoop(r.loop, plan, values)
}

func (b *Body) addColumnLoop(loop *ast.For, plan ColumnLoop, values int) {
	if b.columnValues+values > maxColumnLoopValues {
		return
	}
	b.columnValues += values
	if b.columnLoops == nil {
		b.columnLoops = make(map[*ast.For]ColumnLoop)
	}
	b.columnLoops[loop] = plan
}

func (c *checker) plainColumnType(t *checkedType) bool {
	return t != nil && !t.open && c.plainColumnShape(t)
}

// In a declaration, a parameter can be plain if its argument is plain.
// Only stored arguments matter once the declaration's shape is plain.
func (c *checker) plainColumnShape(t *checkedType) bool {
	if c.testCounts.columnTypeStep != nil {
		c.testCounts.columnTypeStep()
	}
	if t == nil {
		return false
	}
	switch t.kind {
	case integerKind, floatKind, boolKind, parameterKind:
		return true
	case distinctKind:
		return c.plainColumnShape(t.base)
	case structKind:
		if t.vectorWidth != 0 {
			return true
		}
		if plain, visited := c.typeCache.plainColumns[t]; visited {
			return plain
		}
		if c.typeCache.plainColumns == nil {
			c.typeCache.plainColumns = make(map[*checkedType]bool)
		}
		// A rejected recursive record may still reach body checking.
		c.typeCache.plainColumns[t] = false
		if t.generic != nil {
			g := t.generic.decl
			if g.column == nil {
				g.column = new(bool)
				plain := true
				c.recordTypes(g.decl, func(node ast.Type) {
					plain = plain && c.plainColumnShape(c.types[node])
				})
				*g.column = plain
			}
			if !*g.column {
				return false
			}
			for _, i := range g.stored {
				if !c.plainColumnShape(t.generic.args[i]) {
					return false
				}
			}
		} else {
			for i := range c.fields[t.record] {
				if !c.plainColumnShape(c.fieldType(t, i)) {
					return false
				}
			}
		}
		c.typeCache.plainColumns[t] = true
		return true
	case unknownKind, arrayKind, stringKind, sliceKind, listKind, savesKind, mapKind, poolKind, handleKind, arenaKind, unionKind, resourceKind, optionKind, resultKind, laneKind:
		return false
	default:
		panic("unexpected column element type")
	}
}

type loopInputs struct {
	LoopFunction
	loop    *ast.For
	slice   lexer.Token
	indices map[lexer.Position]bool
	seen    map[lexer.Position]bool
	columns map[int]bool
	whole   bool
}

func (c *checker) planLoopFunction(loop *ast.For, slice *ast.Name, indices map[lexer.Position]bool) *LoopFunction {
	name, _ := c.function.body.Name(slice)
	in := loopInputs{
		loop: loop, slice: name, indices: indices,
		seen: make(map[lexer.Position]bool), columns: make(map[int]bool),
	}
	if !c.independentBlock(loop.Body, &in) {
		return nil
	}
	count := len(in.columns)
	if in.whole {
		count = len(c.fields[c.runtimeType(slice).elem.record])
	}
	parameters := 2 + len(in.Names) + count
	if in.Length {
		parameters++
	}
	if parameters > 32 {
		return nil
	}
	if in.whole {
		in.Columns = make([]int, count)
		for i := range in.Columns {
			in.Columns[i] = i
		}
	} else {
		in.Columns = slices.Sorted(maps.Keys(in.columns))
	}
	return &in.LoopFunction
}

func (c *checker) independentBlock(block *ast.Block, in *loopInputs) bool {
	read := func(e ast.Expr) bool { return c.independentExpression(e, in, false) }
	for _, stmt := range block.Stmts {
		switch n := stmt.(type) {
		case *ast.Binding:
			if n.Value != nil && !read(n.Value) {
				return false
			}
		case *ast.Assign:
			if c.function.body.checks[n.Op.Position] != 0 ||
				!c.independentExpression(n.Target, in, true) || !read(n.Value) {
				return false
			}
		case *ast.If:
			// Every branch must satisfy the loop function's access restrictions.
			for branch := n; branch != nil; branch = branch.ElseIf {
				if !read(branch.Cond) || !c.independentBlock(branch.Then, in) ||
					branch.Else != nil && !c.independentBlock(branch.Else, in) {
					return false
				}
			}
		case *ast.CallStmt, *ast.For, *ast.Arena, *ast.Match, *ast.Defer, *ast.Jump:
			return false
		default:
			panic("unexpected statement syntax")
		}
	}
	return true
}

func (c *checker) independentExpression(e ast.Expr, in *loopInputs, write bool) bool {
	type operand struct {
		expr  ast.Expr
		write bool
	}
	var inline [8]operand
	pending := append(inline[:0], operand{e, write})
	for len(pending) != 0 {
		last := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		e, write := last.expr, last.write
		switch n := e.(type) {
		case *ast.Name:
			name, global := c.function.body.Name(n)
			// Body checking can reach a move from a local of a resource
			// type even if its declaration was rejected. Unresolved or
			// unrecorded names and None have no declaration token.
			if n.Move.Line != 0 || name.Text == "" {
				return false
			}
			if global == nil && in.loop.Position().Before(name.Position) {
				continue
			}
			t := c.runtimeType(n)
			if write || !(t.numeric() || t.kind == boolKind || global == nil && t.vectorWidth != 0) {
				return false
			}
			if local := c.function.locals[name.Text]; global == nil && local != nil && local.indirect {
				return false
			}
			if global == nil && !in.seen[name.Position] {
				in.seen[name.Position] = true
				in.Names = append(in.Names, n)
			}
		case *ast.Field:
			// Capture the length only for a read of this loop's slice.
			// A rejected assignment to its length also reaches planning.
			if !write && n.Name.Text == "len" {
				if base, ok := ungroup(n.Base).(*ast.Name); ok {
					if name, _ := c.function.body.Name(base); name.Position == in.slice.Position {
						in.Length = true
						continue
					}
				}
			}
			// Only the indices covered by the guard may use column parameters.
			if base, ok := ungroup(n.Base).(*ast.Index); ok && in.indices[base.Open] {
				info := c.function.body.expression(n)
				// A swizzle reads each named component's column.
				if info.token != nil {
					for _, component := range info.token.Text {
						in.columns[strings.IndexRune("xyzw", component)] = true
					}
				} else {
					in.columns[int(info.index)] = true
				}
				continue
			}
			pending = append(pending, operand{n.Base, write})
		case *ast.Index:
			// Only guarded column indices can read an array or slice here.
			// A lane or mask index can be check-free, but the body cannot
			// capture a lanes or mask value or call a function to make one.
			if !in.indices[n.Open] {
				return false
			}
			in.whole = true
		case *ast.Group:
			pending = append(pending, operand{n.Value, write})
		case *ast.Unary:
			if c.function.body.checks[n.Op.Position] != 0 {
				return false
			}
			pending = append(pending, operand{n.Value, false})
		case *ast.Binary:
			if c.function.body.checks[n.Op.Position] != 0 {
				return false
			}
			pending = append(pending, operand{n.Right, false}, operand{n.Left, false})
		case *ast.Call:
			if len(n.Args) != 1 || c.function.body.Call(n).Conversion.t == nil || c.function.body.checks[n.Callee.Position] != 0 {
				return false
			}
			pending = append(pending, operand{n.Args[0].Value, false})
		case *ast.Literal:
			if n.Token.Kind == lexer.String {
				return false
			}
		case *ast.StructLiteral:
			for _, field := range n.Fields {
				pending = append(pending, operand{field.Value, false})
			}
		case *ast.ArrayLiteral, *ast.CaseValue, *ast.Propagate:
			return false
		default:
			panic("unexpected expression syntax")
		}
	}
	return true
}
