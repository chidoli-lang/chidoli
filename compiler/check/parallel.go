package check

import (
	"iter"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

func (c *checker) parallelStatement(n *ast.Parallel) {
	c.parallelSource(n.Position(), "parallel")
	c.expr(n.Count, primitives["i64"])
	c.expr(n.Size, primitives["i64"])
	mark := len(c.localNames)
	c.declareLocal(&n.Part, primitives["i64"], nil)
	c.stmt.part = &n.Part
	c.block(n.Body)
	c.stmt.part = nil
	c.leaveScope(mark)
}

func (c *checker) partName(e ast.Expr) *ast.Name {
	if c.stmt.part != nil {
		if name, ok := ungroup(e).(*ast.Name); ok && name.Ref.Unqualified() == c.stmt.part.Text {
			return name
		}
	}
	return nil
}

func (c *checker) badPart(at lexer.Position, columns bool) {
	help := "Use `part.start`, `part.len` or `part.index`, or pass a piece as a whole argument: `xs[part]`."
	if columns {
		help = "Pass its columns one by one: `mut ps.x[part]`."
	}
	c.error(at, "E4042", "invalid use of the part name", help)
}

func (c *checker) partField(n *ast.Field, name *ast.Name) expression {
	if c.stmt.fixedPartBase {
		c.badPart(name.Position(), false)
		return invalid()
	}
	value := expression{typ: primitives["i64"]}
	switch n.Name.Text {
	case "start", "len", "index":
		c.recordBodyExpr(name, value)
		return value
	default:
		c.error(n.Name.Position, "E4005", "unknown part field "+n.Name.Text, "")
		return invalid()
	}
}

func (c *checker) partIn(e ast.Expr) bool {
	found := false
	ast.WalkExpr(e, func(node ast.Expr) bool {
		if name, ok := node.(*ast.Name); ok && name.Ref.Unqualified() == c.stmt.part.Text {
			found = true
		}
		return !found
	})
	return found
}

func (c *checker) parallelArgument(arg ast.Argument, param, want *checkedType, mode lexer.Kind, inferring bool) expression {
	index, _ := ungroup(arg.Value).(*ast.Index)
	var piece *ast.Name
	element := false
	if index != nil {
		piece = c.partName(index.Index)
		if field, ok := ungroup(index.Index).(*ast.Field); ok && field.Name.Text == "index" &&
			c.partName(field.Base) != nil {
			// An argument can use ordinary indices dependent on the part.
			// A split element requires a fixed base.
			element = !c.partIn(index.Base)
		}
	}
	if param != nil && !c.checkArgumentMode(arg, mode == "mut") {
		want = unknown
	}
	if piece != nil {
		return c.parallelPiece(arg, index, piece, param, want, mode)
	}
	if want == unknown {
		return c.expr(arg.Value, unknown)
	}
	if arg.Mut.Line != 0 && !element {
		c.error(arg.Mut, "E5020", "parallel mut argument must be a piece or an element",
			"All parts run at the same time. Give each its own piece, `mut xs[part]`, or its own element, `mut sums[part.index]`, and put these together afterwards.")
		return c.expr(arg.Value, unknown)
	}
	if element {
		c.stmt.splitIndex = index
		defer func() { c.stmt.splitIndex = nil }()
	}
	return c.ordinaryArgument(arg, param, want, mode, inferring)
}

func (c *checker) parallelPiece(arg ast.Argument, index *ast.Index, name *ast.Name, param, want *checkedType, mode lexer.Kind) expression {
	c.stmt.fixedPartBase = true
	base := c.recordBodyExpr(ungroup(index.Base), c.accessBase(index.Base, nil, plainSliceArgument))
	c.stmt.fixedPartBase = false
	if !base.known() {
		return invalid()
	}
	t := base.typ
	if !t.indexable() && !t.lanes() {
		c.error(index.Open, "E4006", "indexing requires a sequence and an integer index", "")
		return invalid()
	}
	if !base.place() || t.columns || t.kind == stringKind || t.lanes() {
		c.badPart(name.Position(), t.columns)
		return invalid()
	}
	view := c.sliceType(t.elem)
	e := c.recordBodyExpr(index, base.subplace(view))
	c.recordBodyExpr(name, expression{typ: primitives["i64"]})
	c.function.body.splitIndex(index)
	if want == unknown {
		return e
	}
	if mode != "ref" && mode != "mut" || param.kind != sliceKind || param.columns {
		typeExpected := want
		if typeExpected == nil {
			typeExpected = param
		}
		c.typeMismatch(anchor(index), typeExpected, view, "Pass a piece to a `ref []T` or `mut []T` parameter.")
		return invalid()
	}
	if mode == "mut" {
		if field, ok := ungroup(index.Base).(*ast.Field); ok && base.placeForm == RowsPlace && field.Name.Text == "keys" {
			c.error(arg.Value.Position(), "E5003", "map keys cannot be changed", "")
			return invalid()
		}
		if !c.mutableArgument(arg.Value, e) {
			return invalid()
		}
	}
	c.recordBorrow(arg)
	return c.require(index, e, want)
}

func (b *Body) splitIndex(n *ast.Index) {
	if b.splitIndices == nil {
		b.splitIndices = make(map[*ast.Index]bool)
	}
	b.splitIndices[n] = true
}

const PartBudget = 1 << 20

type partFrame struct {
	cost     int64
	types    []*checkedType // Sized after substitution in a generic use.
	captures []*ast.Name
}

func (b *Body) ParallelSites() []*ast.Parallel { return b.parallelSites }
func (b *Body) PartCost(n *ast.Parallel) int64 { return b.partFrames[n].cost }
func (b *Body) PartCaptures(n *ast.Parallel) []*ast.Name {
	return b.partFrames[n].captures
}
func (b *Body) IsSplitIndex(n *ast.Index) bool { return b.splitIndices[n] }

// OrdinaryCalls excludes the calls made with a separate part stack (39.10).
func (b *Body) OrdinaryCalls() iter.Seq[CallTarget] {
	return func(yield func(CallTarget) bool) {
		split := make(map[uint32]bool, len(b.parallelSites))
		for _, site := range b.parallelSites {
			call := site.Body.Stmts[0].(*ast.CallStmt).Call
			split[b.expression(call).index] = true
		}
		for i, target := range b.calls {
			if split[uint32(i+1)] {
				continue
			}
			target.use = b.concrete(target.use)
			if !yield(target) {
				return
			}
		}
	}
}

func IsPartField(n *ast.Field, part *lexer.Token) bool {
	name, ok := ungroup(n.Base).(*ast.Name)
	return ok && name.Ref.Unqualified() == part.Text
}

func (f *flowCheck) parallelFlow(n *ast.Parallel, path *flowPath) {
	f.expr(n.Count, path, true, true)
	f.expr(n.Size, path, true, true)
	f.checkBorrows()
	call := n.Body.Stmts[0].(*ast.CallStmt).Call
	f.checkParallelCallee(call)
	f.frameCost += FixedFrameCost
	frame := partFrame{cost: FixedFrameCost + 24}
	f.part, f.partFrame, f.parallel = &n.Part, &frame, true
	f.arguments(call, path)
	f.checkBorrows()
	f.part, f.partFrame, f.parallel = nil, nil, false
	if f.partFrames == nil {
		f.partFrames = make(map[*ast.Parallel]partFrame)
	}
	f.partFrames[n] = frame
	f.parallelSites = append(f.parallelSites, n)
}

func (f *flowCheck) chargePartName(n *ast.Name) {
	name, global := f.Name(n)
	if global == nil && name.Text != "" {
		f.frameCost += 8
		f.partFrame.captures = append(f.partFrame.captures, n)
	}
}

func (f *flowCheck) fixedPartBase(base ast.Expr, path *flowPath, read, receiver bool) {
	f.frameCost += 16
	// Only indices in the fixed place use the ordinary enclosing frame rules.
	for e := base; ; {
		// exhaustiveness: omit *ArrayLiteral *Binary *Call *CaseValue *Group *Literal *Propagate *StructLiteral *Unary
		switch n := ungroup(e).(type) {
		case *ast.Index:
			e = n.Base
			continue
		case *ast.Field:
			e = n.Base
			continue
		case *ast.Name:
			name, global := f.Name(n)
			if global == nil && name.Text != "" {
				f.frameCost += 8
			}
		default:
			panic("unexpected fixed parallel place")
		}
		break
	}
	frame := f.partFrame
	f.partFrame = nil
	f.walkExpr(base, path, false, read, receiver)
	f.partFrame = frame
}

func (c *checker) parallelSource(at lexer.Position, name string) {
	if c.parallelCalls != nil {
		c.parallelCalls.function(c.function.body.fn).direct(callSite{at: at, name: lexer.Token{Text: name}})
	}
}

func (g callGraph) parallelCall(fn *ast.Function, name ast.Reference, target CallTarget) {
	if callee, ok := target.Decl.(*ast.Function); ok {
		g.addCaller(callee, fn, name.Position, parallelRule)
	} else if ext, ok := target.Decl.(*ast.Extern); ok {
		g.function(fn).direct(callSite{at: name.Position, name: ext.Name, external: true})
	} else if b := target.Builtin; b.Allocation == builtin.TakesMemory || b.Op == builtin.Print || b.Op == builtin.Clock {
		g.function(fn).direct(callSite{at: name.Position, name: lexer.Token{Text: name.Text}})
	}
}

func (f *flowCheck) checkParallelCallee(call *ast.Call) {
	callee := f.Call(call).Decl.(*ast.Function)
	node := f.parallelCalls[callee]
	at := call.Callee.Position
	if node == nil || node.distance == 0 || !f.precedesError(at, "E5021") {
		return
	}
	site := callSite{callee: node}
	f.errorWithHelp(at, "E5021", "parallel part reaches a forbidden operation",
		site.route(f.program, at.File, parallelRule, nil)+" Do this before or after the statement.")
}
