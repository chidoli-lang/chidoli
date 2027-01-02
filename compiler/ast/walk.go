package ast

// WalkExpr visits an expression and its operands. Returning false stops the walk.
func WalkExpr(root Expr, visit func(Expr) bool) {
	var inline [16]Expr
	todo := append(inline[:0], root)
	for len(todo) != 0 {
		last := len(todo) - 1
		e := todo[last]
		todo = todo[:last]
		if !visit(e) {
			return
		}
		switch n := e.(type) {
		case *Name, *Literal:
		case *Group:
			todo = append(todo, n.Value)
		case *Unary:
			todo = append(todo, n.Value)
		case *Binary:
			todo = append(todo, n.Right, n.Left)
		case *Call:
			for i := len(n.Args) - 1; i >= 0; i-- {
				todo = append(todo, n.Args[i].Value)
			}
		case *ArrayLiteral:
			for i := len(n.Elems) - 1; i >= 0; i-- {
				todo = append(todo, n.Elems[i])
			}
		case *StructLiteral:
			for i := len(n.Fields) - 1; i >= 0; i-- {
				todo = append(todo, n.Fields[i].Value)
			}
		case *Field:
			todo = append(todo, n.Base)
		case *Index:
			todo = append(todo, n.Index, n.Base)
		case *CaseValue:
			for i := len(n.Args) - 1; i >= 0; i-- {
				todo = append(todo, n.Args[i])
			}
		case *Propagate:
			todo = append(todo, n.Value)
		default:
			panic("unexpected expression syntax")
		}
	}
}
