package tests

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/interp"
)

// stmtChildBlocks returns the child blocks directly inside s in source order.
// For an IfStmt with a non-nil Else, Else must be *interp.Block, *interp.IfStmt,
// or *interp.IfIsStmt and is wrapped in a single-statement block so callers
// visit it as a statement before descending into its body. For a *interp.Block,
// the block itself is returned so callers looping over a parent block's Stmts
// descend into it. Every Stmt kind has an explicit case; unknown kinds panic.
func stmtChildBlocks(s interp.Stmt) []*interp.Block {
	if s == nil {
		return nil
	}
	switch st := s.(type) {
	case *interp.Block:
		return []*interp.Block{st}
	case *interp.IfStmt:
		out := make([]*interp.Block, 0, 2)
		if st.Then != nil {
			out = append(out, st.Then)
		}
		if st.Else != nil {
			switch st.Else.(type) {
			case *interp.Block, *interp.IfStmt, *interp.IfIsStmt:
				out = append(out, &interp.Block{Stmts: []interp.Stmt{st.Else}})
			default:
				panic(fmt.Sprintf("stmtChildBlocks: unexpected IfStmt.Else type %T", st.Else))
			}
		}
		return out
	case *interp.IfIsStmt:
		if st.Body != nil {
			return []*interp.Block{st.Body}
		}
		return nil
	case *interp.ForRangeStmt:
		if st.Body != nil {
			return []*interp.Block{st.Body}
		}
		return nil
	case *interp.ForCondStmt:
		if st.Body != nil {
			return []*interp.Block{st.Body}
		}
		return nil
	case *interp.ArenaStmt:
		if st.Body != nil {
			return []*interp.Block{st.Body}
		}
		return nil
	case *interp.MatchStmt:
		out := make([]*interp.Block, 0, len(st.Arms))
		for _, a := range st.Arms {
			if a != nil && a.Body != nil {
				out = append(out, a.Body)
			}
		}
		return out
	case *interp.LetDecl, *interp.AssignStmt, *interp.CallStmt, *interp.DropStmt,
		*interp.QuestionStmt, *interp.BreakStmt, *interp.ContinueStmt, *interp.ReturnStmt,
		*interp.DeferStmt, *interp.ParallelStmt:
		return nil
	default:
		panic(fmt.Sprintf("stmtChildBlocks: unknown Stmt type %T", s))
	}
}

// walkStmt visits s and every statement nested inside it in source order,
// including every form of IfStmt.Else (*interp.Block, *interp.IfStmt,
// *interp.IfIsStmt). Unknown Stmt kinds panic.
func walkStmt(s interp.Stmt, visit func(interp.Stmt)) {
	if s == nil {
		return
	}
	visit(s)
	if b, ok := s.(*interp.Block); ok {
		for _, bs := range b.Stmts {
			walkStmt(bs, visit)
		}
		return
	}
	for _, b := range stmtChildBlocks(s) {
		for _, bs := range b.Stmts {
			walkStmt(bs, visit)
		}
	}
}

// forEachStmtExpr calls visit for every non-nil expression standing directly
// in s, in source order. Every Stmt kind has an explicit case; unknown kinds
// panic.
func forEachStmtExpr(s interp.Stmt, visit func(interp.Expr)) {
	if s == nil {
		return
	}
	call := func(e interp.Expr) {
		if e != nil {
			visit(e)
		}
	}
	switch st := s.(type) {
	case *interp.Block, *interp.BreakStmt, *interp.ContinueStmt:
	case *interp.LetDecl:
		call(st.Init)
	case *interp.AssignStmt:
		call(st.Target)
		call(st.Value)
	case *interp.CallStmt:
		if st.Call != nil {
			visit(st.Call)
		}
	case *interp.DropStmt:
		call(st.Expr)
	case *interp.QuestionStmt:
		if st.Expr != nil {
			visit(st.Expr)
		}
	case *interp.IfIsStmt:
		call(st.Subject)
	case *interp.IfStmt:
		call(st.Cond)
	case *interp.ParallelStmt:
		call(st.N)
		call(st.Size)
		if st.Call != nil {
			visit(st.Call)
		}
	case *interp.ForRangeStmt:
		call(st.Start)
		call(st.End)
	case *interp.ForCondStmt:
		call(st.Cond)
	case *interp.ArenaStmt:
		call(st.Capacity)
	case *interp.ReturnStmt:
		call(st.Value)
	case *interp.MatchStmt:
		call(st.Subject)
	case *interp.DeferStmt:
		if st.Call != nil {
			visit(st.Call)
		}
	default:
		panic(fmt.Sprintf("forEachStmtExpr: unknown Stmt type %T", s))
	}
}

// forEachExprChild calls visit for every non-nil direct child expression of e,
// in source order. Every Expr kind has an explicit case; unknown kinds panic.
func forEachExprChild(e interp.Expr, visit func(interp.Expr)) {
	if e == nil {
		return
	}
	call := func(ch interp.Expr) {
		if ch != nil {
			visit(ch)
		}
	}
	switch x := e.(type) {
	case *interp.IntLitExpr, *interp.FloatLitExpr, *interp.BoolLitExpr,
		*interp.StringLitExpr, *interp.ByteLitExpr, *interp.IdentExpr,
		*interp.MoveExpr:
	case *interp.ParenExpr:
		call(x.Inner)
	case *interp.UnaryExpr:
		call(x.Operand)
	case *interp.BinaryExpr:
		call(x.Left)
		call(x.Right)
	case *interp.FieldExpr:
		call(x.Base)
	case *interp.IndexExpr:
		call(x.Base)
		call(x.Index)
	case *interp.CallExpr:
		for _, a := range x.Args {
			call(a)
		}
	case *interp.StructLitExpr:
		for _, f := range x.Fields {
			call(f.Value)
		}
	case *interp.ArrayLitExpr:
		for _, el := range x.Elems {
			call(el)
		}
	case *interp.CaseValueExpr:
		for _, a := range x.Args {
			call(a)
		}
	case *interp.QuestionExpr:
		call(x.Operand)
	default:
		panic(fmt.Sprintf("forEachExprChild: unknown Expr type %T", e))
	}
}

// TestWalkCoversAllASTNodes checks that every Stmt and Expr concrete type
// declared in ../interp is handled by stmtChildBlocks, forEachStmtExpr, and
// forEachExprChild, that each helper visits every direct child field exactly
// once in source order, and that unknown node kinds panic naming their type.
func TestWalkCoversAllASTNodes(t *testing.T) {
	type unknownStmt struct{ interp.Stmt }
	type unknownExpr struct{ interp.Expr }

	allStmts := []interp.Stmt{
		&interp.Block{}, &interp.LetDecl{}, &interp.AssignStmt{}, &interp.CallStmt{},
		&interp.DropStmt{}, &interp.QuestionStmt{}, &interp.IfIsStmt{}, &interp.IfStmt{},
		&interp.ForRangeStmt{}, &interp.ForCondStmt{}, &interp.ArenaStmt{}, &interp.BreakStmt{},
		&interp.ContinueStmt{}, &interp.ReturnStmt{}, &interp.MatchStmt{}, &interp.DeferStmt{},
		&interp.ParallelStmt{},
	}
	allExprs := []interp.Expr{
		&interp.IntLitExpr{}, &interp.FloatLitExpr{}, &interp.BoolLitExpr{}, &interp.StringLitExpr{},
		&interp.ByteLitExpr{}, &interp.IdentExpr{}, &interp.ParenExpr{}, &interp.UnaryExpr{},
		&interp.BinaryExpr{}, &interp.FieldExpr{}, &interp.IndexExpr{}, &interp.CallExpr{},
		&interp.StructLitExpr{}, &interp.ArrayLitExpr{}, &interp.CaseValueExpr{}, &interp.QuestionExpr{},
		&interp.MoveExpr{},
	}

	fset := token.NewFileSet()
	entries, err := filepath.Glob(filepath.Join("..", "interp", "*.go"))
	if err != nil {
		t.Fatalf("Glob ../interp: %v", err)
	}
	collectMarkerTypes := func(marker string) []string {
		var names []string
		for _, path := range entries {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatalf("ParseFile %s: %v", path, err)
			}
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Recv == nil || len(fd.Recv.List) != 1 || fd.Name.Name != marker {
					continue
				}
				if star, ok := fd.Recv.List[0].Type.(*ast.StarExpr); ok {
					if id, ok := star.X.(*ast.Ident); ok {
						names = append(names, "*interp."+id.Name)
					}
				}
			}
		}
		slices.Sort(names)
		return slices.Compact(names)
	}
	checkTypeList := func(label string, want []string, nodes []string) {
		t.Helper()
		slices.Sort(nodes)
		nodes = slices.Compact(nodes)
		if !slices.Equal(want, nodes) {
			t.Fatalf("%s list mismatch:\n got: %v\nwant: %v", label, nodes, want)
		}
	}
	stmtNames := make([]string, len(allStmts))
	for i, s := range allStmts {
		stmtNames[i] = reflect.TypeOf(s).String()
	}
	exprNames := make([]string, len(allExprs))
	for i, e := range allExprs {
		exprNames[i] = reflect.TypeOf(e).String()
	}
	checkTypeList("Stmt", collectMarkerTypes("stmtNode"), stmtNames)
	checkTypeList("Expr", collectMarkerTypes("exprNode"), exprNames)

	exprType := reflect.TypeFor[interp.Expr]()
	stmtType := reflect.TypeFor[interp.Stmt]()
	blockType := reflect.TypeFor[*interp.Block]()
	callExprType := reflect.TypeFor[*interp.CallExpr]()
	questionExprType := reflect.TypeFor[*interp.QuestionExpr]()
	fieldInitType := reflect.TypeFor[interp.FieldInit]()
	matchArmPtrType := reflect.TypeFor[*interp.MatchArm]()
	blockStructType := reflect.TypeFor[interp.Block]()
	letDeclStructType := reflect.TypeFor[interp.LetDecl]()
	parallelStructType := reflect.TypeFor[interp.ParallelStmt]()

	// Field types that hold no child Stmt or Expr visited by the walks.
	nonChildFieldTypes := map[reflect.Type]bool{
		reflect.TypeFor[string]():             true,
		reflect.TypeFor[bool]():               true,
		reflect.TypeFor[int]():                true,
		reflect.TypeFor[int64]():              true,
		reflect.TypeFor[byte]():               true,
		reflect.TypeFor[[]byte]():             true,
		reflect.TypeFor[[]bool]():             true,
		reflect.TypeFor[[4]uint8]():           true,
		reflect.TypeFor[interp.Pos]():         true,
		reflect.TypeFor[[]interp.Pos]():       true,
		reflect.TypeFor[interp.TokenKind]():   true,
		reflect.TypeFor[interp.CallKind]():    true,
		reflect.TypeFor[*interp.Type]():       true,
		reflect.TypeFor[*interp.Module]():     true,
		reflect.TypeFor[*interp.FnDecl]():     true,
		reflect.TypeFor[*interp.ExternDecl](): true,
	}

	var fillFields func(v reflect.Value, exprs *[]interp.Expr, blocks *[]interp.Stmt)
	fillFields = func(v reflect.Value, exprs *[]interp.Expr, blocks *[]interp.Stmt) {
		vt := v.Type()
		for i := range vt.NumField() {
			ft := vt.Field(i)
			if !ft.IsExported() {
				continue
			}
			if vt == parallelStructType && (ft.Name == "ArgKinds" || ft.Name == "ArgBases") {
				// The checker takes these from the arguments of Call, which
				// the walks visit.
				continue
			}
			f := v.Field(i)
			switch ft.Type {
			case exprType:
				n := &interp.IdentExpr{Name: fmt.Sprintf("e%d", len(*exprs))}
				f.Set(reflect.ValueOf(n))
				*exprs = append(*exprs, n)
			case callExprType:
				n := &interp.CallExpr{Name: fmt.Sprintf("e%d", len(*exprs))}
				f.Set(reflect.ValueOf(n))
				*exprs = append(*exprs, n)
			case questionExprType:
				n := &interp.QuestionExpr{}
				f.Set(reflect.ValueOf(n))
				*exprs = append(*exprs, n)
			case blockType:
				b := &interp.Block{}
				f.Set(reflect.ValueOf(b))
				*blocks = append(*blocks, b)
			case stmtType:
				b := &interp.Block{}
				f.Set(reflect.ValueOf(b))
				*blocks = append(*blocks, b)
			case reflect.SliceOf(exprType):
				sl := reflect.MakeSlice(ft.Type, 2, 2)
				for j := range 2 {
					n := &interp.IdentExpr{Name: fmt.Sprintf("e%d", len(*exprs))}
					sl.Index(j).Set(reflect.ValueOf(n))
					*exprs = append(*exprs, n)
				}
				f.Set(sl)
			case reflect.SliceOf(fieldInitType):
				sl := reflect.MakeSlice(ft.Type, 2, 2)
				for j := range 2 {
					fillFields(sl.Index(j), exprs, blocks)
				}
				f.Set(sl)
			case reflect.SliceOf(matchArmPtrType):
				sl := reflect.MakeSlice(ft.Type, 2, 2)
				for j := range 2 {
					arm := reflect.New(matchArmPtrType.Elem())
					fillFields(arm.Elem(), exprs, blocks)
					sl.Index(j).Set(arm)
				}
				f.Set(sl)
			default:
				if nonChildFieldTypes[ft.Type] {
					continue
				}
				if vt == blockStructType && ft.Name == "Stmts" {
					// Block.Stmts is not returned by stmtChildBlocks: stmtChildBlocks
					// returns the *Block itself, and walkStmt / callers iterate b.Stmts.
					continue
				}
				if vt == letDeclStructType && ft.Name == "Type" {
					// LetDecl.Type is a TypeExpr; ArrayTypeExpr.Len and SoaArrayTypeExpr.Len
					// hold a constant length Expr inside a type annotation, which the
					// statement and expression walks intentionally do not visit.
					continue
				}
				t.Fatalf("fillFields: unhandled field %s.%s of type %s", vt, ft.Name, ft.Type)
			}
		}
	}

	for _, proto := range allStmts {
		st := reflect.New(reflect.TypeOf(proto).Elem()).Interface().(interp.Stmt)
		var wantExprs []interp.Expr
		var wantBlocks []interp.Stmt
		fillFields(reflect.ValueOf(st).Elem(), &wantExprs, &wantBlocks)
		if _, isBlock := st.(*interp.Block); isBlock {
			wantBlocks = []interp.Stmt{st}
		}

		var gotExprs []interp.Expr
		forEachStmtExpr(st, func(e interp.Expr) { gotExprs = append(gotExprs, e) })
		if !slices.Equal(wantExprs, gotExprs) {
			t.Errorf("forEachStmtExpr(%T): got %d exprs, want %d (order/identity mismatch)", st, len(gotExprs), len(wantExprs))
		}

		gotBlocks := stmtChildBlocks(st)
		if len(gotBlocks) != len(wantBlocks) {
			t.Errorf("stmtChildBlocks(%T): got %d blocks, want %d", st, len(gotBlocks), len(wantBlocks))
			continue
		}
		for i, gb := range gotBlocks {
			wb := wantBlocks[i]
			if gb != wb && !(len(gb.Stmts) == 1 && gb.Stmts[0] == wb) {
				t.Errorf("stmtChildBlocks(%T)[%d]: got %p, want %p", st, i, gb, wb)
			}
		}
	}

	for _, proto := range allExprs {
		ex := reflect.New(reflect.TypeOf(proto).Elem()).Interface().(interp.Expr)
		var wantExprs []interp.Expr
		var wantBlocks []interp.Stmt
		fillFields(reflect.ValueOf(ex).Elem(), &wantExprs, &wantBlocks)

		var gotExprs []interp.Expr
		forEachExprChild(ex, func(c interp.Expr) { gotExprs = append(gotExprs, c) })
		if !slices.Equal(wantExprs, gotExprs) {
			t.Errorf("forEachExprChild(%T): got %d exprs, want %d (order/identity mismatch)", ex, len(gotExprs), len(wantExprs))
		}
	}

	expectPanic := func(name, wantSub string, fn func()) {
		t.Helper()
		defer func() {
			r := recover()
			if r == nil {
				t.Errorf("%s: expected panic containing %q, got none", name, wantSub)
				return
			}
			if !strings.Contains(fmt.Sprint(r), wantSub) {
				t.Errorf("%s: panic %q does not contain %q", name, r, wantSub)
			}
		}()
		fn()
	}
	expectPanic("stmtChildBlocks unknown", "*tests.unknownStmt", func() {
		_ = stmtChildBlocks(&unknownStmt{})
	})
	expectPanic("forEachStmtExpr unknown", "*tests.unknownStmt", func() {
		forEachStmtExpr(&unknownStmt{}, func(interp.Expr) {})
	})
	expectPanic("forEachExprChild unknown", "*tests.unknownExpr", func() {
		forEachExprChild(&unknownExpr{}, func(interp.Expr) {})
	})
	expectPanic("stmtChildBlocks else", "unexpected IfStmt.Else type *interp.AssignStmt", func() {
		_ = stmtChildBlocks(&interp.IfStmt{Else: &interp.AssignStmt{}})
	})
	// Check nil nodes are safely ignored by all helpers.
	if got := stmtChildBlocks(nil); len(got) != 0 {
		t.Errorf("stmtChildBlocks(nil) returned %d blocks", len(got))
	}
	walkStmt(nil, func(interp.Stmt) { t.Error("walkStmt(nil) called visit") })
	forEachStmtExpr(nil, func(interp.Expr) { t.Error("forEachStmtExpr(nil) called visit") })
	forEachExprChild(nil, func(interp.Expr) { t.Error("forEachExprChild(nil) called visit") })
}

func TestWalkStmtOrder(t *testing.T) {
	inBlockLeaf := &interp.BreakStmt{Pos: interp.Pos{Line: 1}}
	innerBlock := &interp.Block{Stmts: []interp.Stmt{inBlockLeaf}}

	ifThenLeaf := &interp.ContinueStmt{Pos: interp.Pos{Line: 2}}
	elseIfThenLeaf := &interp.ContinueStmt{Pos: interp.Pos{Line: 3}}
	elseLeaf := &interp.BreakStmt{Pos: interp.Pos{Line: 4}}
	elseBlock := &interp.Block{Stmts: []interp.Stmt{elseLeaf}}
	elseIfStmt := &interp.IfStmt{
		Then: &interp.Block{Stmts: []interp.Stmt{elseIfThenLeaf}},
		Else: elseBlock,
	}
	ifChain := &interp.IfStmt{
		Then: &interp.Block{Stmts: []interp.Stmt{ifThenLeaf}},
		Else: elseIfStmt,
	}

	ifIsChainThenLeaf := &interp.ContinueStmt{Pos: interp.Pos{Line: 5}}
	elseIfIsLeaf := &interp.BreakStmt{Pos: interp.Pos{Line: 6}}
	elseIfIs := &interp.IfIsStmt{
		Body: &interp.Block{Stmts: []interp.Stmt{elseIfIsLeaf}},
	}
	ifIsChain := &interp.IfStmt{
		Then: &interp.Block{Stmts: []interp.Stmt{ifIsChainThenLeaf}},
		Else: elseIfIs,
	}

	arm0Leaf := &interp.ReturnStmt{Pos: interp.Pos{Line: 7}}
	arm1Leaf := &interp.ReturnStmt{Pos: interp.Pos{Line: 8}}
	matchStmt := &interp.MatchStmt{
		Arms: []*interp.MatchArm{
			{Body: &interp.Block{Stmts: []interp.Stmt{arm0Leaf}}},
			{Body: &interp.Block{Stmts: []interp.Stmt{arm1Leaf}}},
		},
	}

	loopLeaf := &interp.BreakStmt{Pos: interp.Pos{Line: 9}}
	loopStmt := &interp.ForRangeStmt{
		Body: &interp.Block{Stmts: []interp.Stmt{loopLeaf}},
	}

	root := &interp.Block{
		Stmts: []interp.Stmt{
			innerBlock,
			ifChain,
			ifIsChain,
			matchStmt,
			loopStmt,
		},
	}

	want := []interp.Stmt{
		root,
		innerBlock,
		inBlockLeaf,
		ifChain,
		ifThenLeaf,
		elseIfStmt,
		elseIfThenLeaf,
		elseBlock,
		elseLeaf,
		ifIsChain,
		ifIsChainThenLeaf,
		elseIfIs,
		elseIfIsLeaf,
		matchStmt,
		arm0Leaf,
		arm1Leaf,
		loopStmt,
		loopLeaf,
	}

	var got []interp.Stmt
	walkStmt(root, func(s interp.Stmt) {
		got = append(got, s)
	})
	if !slices.Equal(want, got) {
		t.Fatalf("walkStmt visit order mismatch:\n got (%d): %v\nwant (%d): %v", len(got), got, len(want), want)
	}
}
