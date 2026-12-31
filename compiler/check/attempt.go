package check

import (
	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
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

const attemptArenaHelp = "The first argument is the arena that keeps the copy: `attempt(mut mem, f(...))`."

func (c *checker) attempt(n *ast.Call) expression {
	arena := c.borrowArgument(n.Args[0], arenaType, nil, true, attemptArenaBorrowHelp)
	arg := n.Args[1]
	if arg.Mut.Line != 0 || moving(arg.Value) {
		c.unexpectedMode(arg)
		return invalid()
	}
	call, ok := arg.Value.(*ast.Call)
	if !ok {
		return c.badAttempt(arg.Value)
	}
	before := c.diagnostic.errorCount
	e := c.recordBodyExpr(call, c.checkCall(call, nil, false, true))
	if before != c.diagnostic.errorCount {
		return invalid()
	}
	if e.noValue && arena.known() {
		return expression{typ: c.tagged(n.Position(), nil, stopType)}
	}
	if !e.known() {
		return invalid()
	}
	if e.typ.owns() {
		c.error(call.Callee.Position, "E4020", "an attempted call cannot return a resource", "")
		return invalid()
	}
	if !arena.known() {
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

func (f *flowCheck) checkAttempts(graph callGraph, p *ast.Program) {
	const code = "E5019"
	for _, n := range f.attempts {
		call := n.Args[1].Value.(*ast.Call)
		node := graph[f.Call(call).Decl.(*ast.Function)]
		if node == nil || node.distance == 0 {
			continue
		}
		help := "A stop runs no `defer`, so a resource opened here would stay open. Open it outside and lend it with `ref`."
		at := call.Callee.Position
		if node.best.callee != nil && f.precedesError(at, code) {
			help += " " + (callSite{callee: node}).route(p, f.fn.Name.File, resourceRule, nil)
		}
		f.errorWithHelp(at, code, "attempted function uses resources", help)
	}
}
