package check

import (
	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

// Inference can visit operands out of order. A call produces its result
// at its closing parenthesis. A question can exempt only one transfer,
// so the two earliest positions suffice regardless of visitation order.
type transfers struct {
	first, second, move lexer.Position
	questions           []*ast.Propagate
}

func (s *transfers) transfer(at lexer.Position, move bool) {
	if move && (s.move.Line == 0 || at.Before(s.move)) {
		s.move = at
	}
	// Keep two distinct positions so exempting the origin exempts every
	// record of that same transfer.
	if s.first.Line == 0 || at.Before(s.first) {
		s.second, s.first = s.first, at
	} else if at != s.first && (s.second.Line == 0 || at.Before(s.second)) {
		s.second = at
	}
}

func (c *checker) finishStatement() {
	s := &c.stmt.transfers
	if s.first.Line != 0 {
		for _, q := range s.questions {
			at := s.first
			if at == origin(q.Value) {
				at = s.second
			}
			if at.Line != 0 && at.Before(q.Question) {
				help := "Give the first resource a name in a statement of its own, with a `defer`."
				if s.move.Line != 0 && s.move.Before(q.Question) {
					help = "Write `match` on the result of the call, or put the `?` in a statement of its own."
					if t := c.function.body.expression(ungroup(q.Value)).typ; t != nil && t.kind == resultKind && t.elem == nil {
						help = "Write `match` on the value before the `?`."
					}
				}
				c.error(q.Question, "E5016", "propagation after a resource transfer", help)
			}
		}
	}
	*s = transfers{questions: s.questions[:0]}
}

func origin(e ast.Expr) lexer.Position {
	for {
		// exhaustiveness: omit *Group
		switch n := ungroup(e).(type) {
		case *ast.Name:
			return n.Move
		case *ast.Propagate:
			e = n.Value
		case *ast.Call:
			b := builtin.Lookup(n.Callee.Unqualified())
			// Statement checks also run after arity errors.
			if !b.ForwardsResource() || len(n.Args) == 0 {
				return n.Close
			}
			e = n.Args[0].Value
		case *ast.CaseValue, *ast.Literal, *ast.Field, *ast.Index, *ast.ArrayLiteral, *ast.StructLiteral, *ast.Unary, *ast.Binary:
			return lexer.Position{}
		default:
			panic("unexpected resource origin")
		}
	}
}
