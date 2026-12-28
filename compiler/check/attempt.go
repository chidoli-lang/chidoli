package check

import (
	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

var stopType = &checkedType{
	kind: structKind, declaredName: "Stop", copyKind: copyOrdinary,
	record: &ast.Struct{Name: lexer.Token{Text: "Stop"}, Fields: []ast.Member{{
		Name: lexer.Token{Text: "code"}, Type: &ast.NamedType{Name: ast.Reference{Text: "i64"}},
	}}},
}

// Compute the ordinary record layout once, before checkers share the type.
func init() {
	c := newChecker(&ast.Program{}, nil)
	c.layout(stopType)
}

func (c *checker) useStop() {
	if !c.stopRegistered {
		c.compositeTypes = append(c.compositeTypes, stopType)
		c.stopRegistered = true
	}
}

func (c *checker) badAttempt(e ast.Expr) expression {
	help := "Write a function that does the whole phase, and call it: `attempt(mut a, step(mut world))`."
	if _, ok := ungroup(e).(*ast.Call); ok && e != ungroup(e) {
		help = "Leave out the parentheses."
	}
	c.error(e.Position(), "E4036", "expected a call of a function of the program", help)
	return invalid()
}

func (c *checker) attempt(n *ast.Call, b builtin.Function) expression {
	c.builtinArgument(n, b, 0, nil, false)
	arg := n.Args[1]
	if arg.Mut.Line != 0 || moving(arg.Value) {
		c.error(arg.Position(), "E4021", "unexpected mode on attempted call", "")
		return invalid()
	}
	call, ok := arg.Value.(*ast.Call)
	if !ok {
		return c.badAttempt(arg.Value)
	}
	e := c.recordBodyExpr(call, c.checkCall(call, nil, false, true))
	if !e.known() {
		return invalid()
	}
	if e.typ.owns() {
		c.error(call.Callee.Position, "E4020", "an attempted call cannot return a resource", "")
		return invalid()
	}
	return expression{typ: c.tagged(n.Position(), e.typ, stopType)}
}

func (b *Body) Attempts() []*ast.Call { return b.attempts }

func resourceHead(fn *ast.Function, types map[ast.Type]*checkedType) bool {
	if types[fn.Result].owns() {
		return true
	}
	for _, p := range fn.Params {
		if p.Mode.Kind != "ref" && types[p.Type].owns() {
			return true
		}
	}
	return false
}

func (c *checker) resourceCall(call *ast.Call, target CallTarget) {
	node := c.resources.function(c.function.body.fn)
	at := call.Callee.Position
	if fn, ok := target.Decl.(*ast.Function); ok {
		c.resources.function(fn).addCaller(node, at)
	} else if ext, ok := target.Decl.(*ast.Extern); ok && resourceHead(ext.Head(), c.types) {
		node.direct(memorySite{at: at, external: true, name: ext.Name})
	}
}

func (f *flowCheck) checkAttempts(graph memoryGraph, p *ast.Program) {
	var first *memoryFunction
	var pos lexer.Position
	for _, n := range f.attempts {
		call := n.Args[1].Value.(*ast.Call)
		node := graph[f.Call(call).Decl.(*ast.Function)]
		if node == nil || node.distance == 0 {
			continue
		}
		if first == nil || call.Callee.Position.Before(pos) {
			first, pos = node, call.Callee.Position
		}
	}
	if first != nil {
		help := "A stop runs no `defer`, so a resource opened here would stay open. Open it outside and lend it with `ref`."
		if first.best.callee != nil || first.best.external {
			help += " " + (memorySite{callee: first}).route(p, f.fn.Name.File, true)
		}
		f.errorWithHelp(pos, "E5019", "attempted function uses resources", help)
	}
}
