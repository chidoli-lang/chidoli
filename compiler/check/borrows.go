package check

import (
	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

// Maps and managed places have either a local root alone or one direct managed field.
func (f *flowCheck) rowsPath(node ast.Expr) placeStep {
	node = ungroup(node)
	if field, ok := node.(*ast.Field); ok {
		return placeStep{root: f.managedRoot(field.Base), field: field.Name.Text}
	}
	return placeStep{root: f.managedRoot(node)}
}

func (f *flowCheck) managedRoot(node ast.Expr) *lexer.Token {
	name, ok := ungroup(node).(*ast.Name)
	if !ok {
		panic("expected a checked pool, managed struct or arena name")
	}
	return f.placeRoot(name)
}

func (f *flowCheck) placeRoot(name *ast.Name) *lexer.Token {
	info := f.expression(name)
	if info.binding != nil {
		return &info.binding.Name
	}
	if info.token == nil {
		panic("missing declaration for place root")
	}
	return info.token
}

// Only the arena argument of a direct field allocation can be shared.
func (b *Body) fieldAllocationArena(value ast.Expr) ast.Expr {
	call, ok := ungroup(value).(*ast.Call)
	if !ok || len(call.Args) == 0 {
		return nil
	}
	switch b.Call(call).Builtin.Op {
	case builtin.AllocatePool, builtin.AllocateList, builtin.AllocateZeroed, builtin.AllocateFilled:
		return ungroup(call.Args[0].Value)
	default:
		return nil
	}
}

// Count just the first direct allocation per arena. It still conflicts
// with every other use, including uses inside capacities (8.7).
func (f *flowCheck) shareAllocations(n *ast.StructLiteral) {
	seen := make(map[*lexer.Token]bool)
	for _, field := range n.Fields {
		arg := f.fieldAllocationArena(field.Value)
		if arg == nil {
			continue
		}
		root := f.managedRoot(arg)
		if seen[root] {
			if f.sharedArena == nil {
				f.sharedArena = make(map[ast.Expr]bool)
			}
			f.sharedArena[arg] = true
		}
		seen[root] = true
	}
}

type placeStep struct {
	root  *lexer.Token // The declaration token when the key includes a root.
	field string       // Empty for an index or a root without a field.
}

// Each trie node represents a path prefix. uses counts all places with
// that prefix, including the mut argument itself. end marks an exact use.
type placeTrie struct {
	children map[placeStep]*placeTrie
	uses     int
	end      bool
}

func (f *flowCheck) checkBorrows() {
	if len(f.muts) != 0 {
		var root placeTrie
		for _, place := range f.places {
			if !f.sharedArena[place] {
				f.borrowPath(&root, place, true)
			}
		}
		for _, arg := range f.muts {
			if !f.sharedArena[ungroup(arg.Value)] && f.borrowPath(&root, arg.Value, false) {
				if f.parallel {
					f.errorWithHelp(arg.Mut, "E5009", "parallel mut argument overlaps another place",
						"Another part may be writing there. Copy what you need before the statement, or write into a second array.")
				} else if moving(arg.Value) {
					f.errorWithHelp(arg.Position(), "E5009", "moved place used elsewhere in statement", "Nothing else in the statement may use what is given away. Do that in a statement before it.")
				} else if f.attemptConflict[arg.Mut] {
					f.errorWithHelp(arg.Mut, "E5009", "attempt arena used in its call", "The attempt keeps its copy in this arena. Use another arena for one of the two.")
				} else if arg.Mut == f.restoreMut && f.restoreIndexOverlaps(arg.Value) {
					f.errorWithHelp(arg.Mut, "E5009", "place passed as mut is used elsewhere in the statement", "Bind the index with `let` first.")
				} else {
					f.error(arg.Mut, "E5009", "place passed as mut is used elsewhere in the statement")
				}
			}
		}
	}
	f.places = f.places[:0]
	f.muts = f.muts[:0]
	f.restoreMut = lexer.Position{}
	f.restoreIndex = nil
	clear(f.sharedArena)
}

func (f *flowCheck) restoreIndexOverlaps(target ast.Expr) bool {
	var index placeTrie
	f.borrowPath(&index, target, true)
	for _, place := range f.restoreIndex {
		f.borrowPath(&index, place, true)
	}
	return f.borrowPath(&index, target, false)
}

// Insert each place use, then query only mut paths. Each step
// costs one trie lookup. Index expressions have their own places in f.expr.
func (f *flowCheck) borrowPath(t *placeTrie, node ast.Expr, insert bool) bool {
	var inline [8]placeStep
	steps := inline[:0]
collect:
	for {
		// exhaustiveness: omit *Group *Literal *Unary *Binary *Call *ArrayLiteral *StructLiteral
		// exhaustiveness: omit *CaseValue *Propagate
		switch n := ungroup(node).(type) {
		case *ast.Field:
			steps = append(steps, placeStep{field: n.Name.Text})
			// A whole-column argument has the same path as an element field (21.10).
			if f.expression(n).place == ColumnPlace {
				steps = append(steps, placeStep{})
			}
			node = n.Base
		case *ast.Index:
			// All indices match. A piece of a column has the path of the
			// column (39.4), which the path of a field of an element continues.
			if f.expression(ungroup(n.Base)).place != ColumnPlace {
				steps = append(steps, placeStep{})
			}
			node = n.Base
		case *ast.Name:
			steps = append(steps, placeStep{root: f.placeRoot(n)})
			break collect
		default:
			panic("unexpected place syntax")
		}
	}
	for i := len(steps) - 1; i >= 0; i-- {
		f.borrowSteps++
		// A recorded prefix overlaps every longer query (8.7).
		// A longer insertion already counted its use here and ignores the result.
		if t.end {
			return true
		}
		step := steps[i]
		child := t.children[step]
		if insert {
			if child == nil {
				if t.children == nil {
					t.children = make(map[placeStep]*placeTrie)
				}
				child = &placeTrie{}
				t.children[step] = child
			}
			child.uses++
		}
		t = child
	}
	if insert {
		t.end = true
		return false
	}
	return t.uses > 1 // Equal or longer path.
}
