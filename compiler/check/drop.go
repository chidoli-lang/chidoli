package check

import (
	"fmt"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

// Only Option passes the obligation through to its element (37.1).
func (t *checkedType) keptBase() *checkedType {
	for t.kind == optionKind {
		t = t.elem
	}
	return t
}

func (t *checkedType) droppable() bool {
	k := t.keptBase().kind
	return k != resultKind && k != resourceKind && k != parameterKind
}

type pendingLoss struct {
	at        lexer.Position
	parameter int
}

const endResourceHelp = "Give it a name with `let`, and end it."
const nothingToDrop = "There is nothing to drop. Leave out `drop`."

func (c *checker) loss(t *checkedType, at lexer.Position, none, propagated bool) {
	base := t.keptBase()
	if base.kind == parameterKind {
		b := c.function.body
		b.losses = append(b.losses, pendingLoss{at, base.parameter})
		return
	}
	if t.droppable() {
		return
	}
	help := "It would be lost. Write `match`, and end the resource or look at the result."
	switch {
	case none:
		help = "In the other case the value would be lost. Write `match`, with an arm for each case."
	case t.kind == resourceKind:
		help = endResourceHelp
	case !propagated && t.kind == resultKind && t.elem == nil:
		help = "An error would be lost. If the function can pass it on, write `f(x)?` without `drop`. Otherwise write `match`."
	case !propagated && t.kind == resultKind && t.elem.droppable():
		help = "An error would be lost. If the function can pass it on, write `?` after the call. Otherwise write `match`."
	}
	c.error(at, "E4039", "a Result or resource would be lost", help)
}

func (c *checker) firstLoss(uses []*checkedType, origin lexer.Position) *Diagnostics {
	var first lexer.Position
	var fn *ast.Function
	for _, use := range uses {
		if !use.functionUse() {
			continue
		}
		g := use.generic
		for _, site := range c.bodies[g.decl.fn].losses {
			if !g.args[site.parameter].droppable() && (fn == nil || site.at.Before(first)) {
				first, fn = site.at, g.decl.fn
			}
		}
	}
	if fn == nil {
		return nil
	}
	name := fn.Name.Text
	if first.File != origin.File {
		name = c.syntax.QualifiedName(fn.Name, ".")
	}
	return &Diagnostics{Diagnostic: lexer.Diagnostic{
		Position: origin, Code: "E4039", Message: "a Result would be lost",
		Help: fmt.Sprintf("With these type arguments, a Result is lost in `%s` on line %d. This is the first such place in program order.", name, first.Line),
	}}
}

func (c *checker) discardHelp(fn *ast.Function, b builtin.Function) string {
	if c.stmt.inDefer {
		return "Write a function without a result that makes the call, and put `defer` before a call of that one."
	}
	const match = "Write `match f(x) {`, so that nothing is lost."
	if fn != nil && fn.Result != nil {
		types := c.types
		if body := c.bodies[fn]; body != nil {
			types = body.types
		}
		if t := types[fn.Result]; t != nil {
			switch {
			case t.kind == resultKind && t.elem == nil:
				return "It can fail. Write `f(x)?` to pass the error on, or `match f(x) {`."
			case t.kind == resultKind && t.elem.droppable():
				return "It can fail. Write `drop f(x)?` to pass the error on and drop the value, or `match f(x) {`."
			case t.kind == resourceKind:
				return endResourceHelp
			case t.keptBase().kind == parameterKind:
				return "Give it a name with `let`. If no `Result` is lost by it, `drop f(x)` drops it."
			case !t.droppable():
				return match
			}
		}
	}
	switch {
	case b.Op == builtin.Attempt || b.Op == builtin.OptionOr:
		return match
	case b.NeedsResultType():
		return "Give the value a name and a type: `let x: T = zeroed()`."
	}
	return "Write `drop f(x)` if the value is not needed, or give it a name with `let`."
}

func (c *checker) callStatement(n *ast.CallStmt) {
	if !n.Drop && n.Try == nil {
		c.bodyCall(n.Call, nil, true)
		return
	}
	var node ast.Expr = n.Call
	if n.Try != nil {
		node = n.Try
	}
	c.stmt.callStmt = n
	e := c.useValue(node, nil)
	c.stmt.callStmt = nil
	if !e.known() {
		return
	}
	at := n.Call.Callee.Position
	if n.Drop {
		c.loss(e.typ, at, false, n.Try != nil)
		return
	}
	help := "Write `drop f(x)?` if the value is not needed, or give it a name with `let`."
	if e.typ.keptBase().kind == parameterKind {
		help = "Give the value a name with `let`. If no `Result` is lost by it, `drop f(x)?` drops it."
	} else if !e.typ.droppable() {
		help = "Give the value a name with `let`. Then look at it with `match`, or, for a resource, end it."
	}
	c.error(at, "E4017", "propagation leaves an unused value", help)
}
