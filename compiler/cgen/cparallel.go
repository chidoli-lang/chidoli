package cgen

import (
	"bufio"
	"bytes"
	"fmt"
	"strconv"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

func partCall(n *ast.Parallel) *ast.Call {
	return n.Body.Stmts[0].(*ast.CallStmt).Call
}

func (g *generator) prepareParallel() {
	g.parallelNoinline = make(map[string]bool)
	add := func(fn *ast.Function, body *check.Body) {
		for _, n := range body.ParallelSites() {
			g.parallelNoinline[g.functionNames(fn.Name, body.UseNumber()).symbol] = true
			target := body.Call(partCall(n))
			callee := target.Decl.(*ast.Function)
			var use int
			if b := target.SpecializedBody(); b != nil {
				use = b.UseNumber()
			}
			g.parallelNoinline[g.functionNames(callee.Name, use).symbol] = true
		}
	}
	for _, d := range g.tree.Decls {
		if fn, ok := d.(*ast.Function); ok && len(fn.TypeParams) == 0 {
			add(fn, g.program.Body(fn))
		}
	}
	for fn, body := range g.program.FunctionUses() {
		add(fn, body)
	}
}

func (g *generator) partSymbol(n *ast.Parallel) string {
	at := n.Position()
	return fmt.Sprintf("chd_part_%s_%d_%d", g.owner, at.Line, at.Column)
}

type partCapture struct {
	member string
	typ    string
	name   *ast.Name
	split  *ast.Index
	mode   lexer.Kind
}

func (g *generator) partCaptures(n *ast.Parallel) []partCapture {
	var captures []partCapture
	for i, arg := range partCall(n).Args {
		index, ok := check.Ungroup(arg.Value).(*ast.Index)
		if !ok || !g.body.IsSplitIndex(index) {
			continue
		}
		base := g.body.Expression(index.Base).Type
		mode, prefix := lexer.Kind("ref"), "const "
		if arg.Mut.Line != 0 {
			mode, prefix = "mut", ""
		}
		var typ string
		switch {
		case base.Columns() && base.Kind() == check.ArrayKind:
			typ = prefix + g.cType(base) + " *"
		case base.Columns():
			typ = g.cType(base)
		case base.Kind() == check.LaneKind:
			typ = prefix + laneForms[laneFormFor(base)].cType + " *"
		default:
			typ = prefix + g.elementType(base.Elem()) + " *"
		}
		captures = append(captures, partCapture{member: fmt.Sprintf("fixed%d", i), typ: typ, split: index, mode: mode})
	}
	seen := make(map[lexer.Position]bool)
	for _, name := range g.body.PartCaptures(n) {
		token, _ := g.body.Name(name)
		if seen[token.Position] {
			continue
		}
		seen[token.Position] = true
		t := g.body.Expression(name).Type
		member := fmt.Sprintf("local%d", len(seen))
		captures = append(captures, partCapture{member: member, typ: "const " + g.elementType(t) + " *", name: name})
	}
	return captures
}

func (g *generator) emitPart(n *ast.Parallel) {
	at, symbol := n.Position(), g.partSymbol(n)
	cost := g.body.PartCost(n)
	captures := g.partCaptures(n)
	var code bytes.Buffer
	parent := g.bodyState
	g.bodyState = bodyState{
		code: bufio.NewWriter(&code), next: g.tempBase, part: n,
		paramAccess: make(map[lexer.Position]string), fixedPartElements: make(map[*ast.Index]cPlace),
		fixedPartPieces: make(map[*ast.Index]string),
	}
	for _, capture := range captures {
		value := "chd_capture->" + capture.member
		if capture.name != nil {
			name, _ := g.body.Name(capture.name)
			g.paramAccess[name.Position] = "(*" + value + ")"
		} else if _, piece := check.Ungroup(capture.split.Index).(*ast.Name); piece {
			g.fixedPartPieces[capture.split] = value
		} else {
			g.fixedPartElements[capture.split] = g.partElement(capture.split, value)
		}
	}
	g.callCode(partCall(n), check.Type{})
	g.endLine()
	g.code.Flush()
	pass := g.bodyState
	g.bodyState = parent
	g.tempBase = pass.next
	g.endLine()
	g.code.WriteString(g.declarations.String())
	g.declarations.Reset()
	g.emitColumnHelpers()
	g.emitByteHelpers()
	g.sourceLine = 0
	if len(captures) != 0 {
		g.code.WriteString("typedef struct {\n")
		for _, c := range captures {
			fmt.Fprintf(g.code, "%s %s;\n", c.typ, c.member)
		}
		fmt.Fprintf(g.code, "} %s_captures;\n", symbol)
	}
	g.emit(at, noinlinePrefix+"void %s(const chd_part_args *chd_part) {", symbol)
	g.endLine()
	if len(captures) != 0 {
		g.emit(at, "const %s_captures *chd_capture = chd_part->captures;", symbol)
		g.emit(at, "(void)chd_capture;")
	}
	g.emit(at, "(void)chd_part;")
	g.emitBodyStorage(at, pass)
	// Retain the checks in the emitted source even if the frame guard makes
	// the body unreachable. The C compiler need not reserve its storage.
	if cost > check.PartBudget {
		g.code.WriteString("if (0) {\n")
	}
	g.code.Write(code.Bytes())
	if cost > check.PartBudget {
		g.code.WriteString("}\n")
	}
	g.code.WriteString("}\n")
	fmt.Fprintf(g.code, "static const chd_parallel_site %s_site = {%s, UINT64_C(%d), %d, %d};\n",
		symbol, symbol, cost, g.stopLine(at), at.Column)
	g.frames[symbol] = Frame{Kind: FrameUser, Limit: 4 * cost, Report: ExactReport}
	g.sourceLine = 0
}

func (g *generator) partElement(n *ast.Index, value string) cPlace {
	base := g.body.Expression(n.Base).Type
	const index = "chd_part->index"
	if base.Columns() {
		if base.Kind() == check.ArrayKind {
			value = "(*" + value + ")"
		}
		return cPlace{kind: check.ColumnElementPlace, designator: value, sequence: base, index: index}
	}
	element := value + "[" + index + "]"
	if base.Mask() {
		element = "(" + element + " != 0)"
	}
	return g.elementPlace(element, g.body.Expression(n).Type)
}

func (g *generator) parallelCode(n *ast.Parallel) {
	count, size := g.expression(n.Count), g.expression(n.Size)
	parts, at := g.temp(), n.Position()
	g.emit(n.Parts, "int64_t %s = chd_part_count(%s, %s, %d, %d);",
		parts, count, size, g.stopLine(n.Parts), n.Parts.Column)
	symbol, args := g.partSymbol(n), "0"
	if captures := g.partCaptures(n); len(captures) != 0 {
		context := cLvalue(g.temp())
		g.emit(at, "%s_captures %s;", symbol, context.lvalue())
		for _, capture := range captures {
			dst := context.member(capture.member)
			if capture.name != nil {
				t := g.body.Expression(capture.name).Type
				p := g.elementAddress(t, g.nameAccess(capture.name), true)
				g.emit(at, "%s", dst.store(p))
				continue
			}
			index := capture.split
			live := g.live
			data, length := g.fixedPartView(index.Base, capture.mode)
			base := g.body.Expression(index.Base).Type
			if capture.mode == "ref" && !base.Columns() && arrayStorage(base.Elem()) {
				// The pointed-to native array has the ref parameter's qualifiers.
				data = "(" + capture.typ + ")(" + data + ")"
			}
			op, want, message := "<", parts, "sequence is too short for the parts"
			if _, piece := check.Ungroup(index.Index).(*ast.Name); piece {
				op, want, message = "!=", count, "piece length differs from the range"
			}
			g.emit(index.Open, "if (%s %s %s) chd_stop(\"R0511\", %d, %d, %q);",
				length, op, want, g.stopLine(index.Open), index.Open.Column, message)
			g.emit(index.Open, "%s", dst.store(data))
			g.live = live
		}
		args = context.address()
	}
	g.emit(at, "chd_parallel(&%s_site, %s, %s, %s, %s);", symbol, args, count, size, parts)
}

func (g *generator) fixedPartView(e ast.Expr, mode lexer.Kind) (string, string) {
	info := g.body.Expression(e)
	t := info.Type
	if info.Place == check.ColumnPlace {
		return g.columnView(check.Ungroup(e).(*ast.Field), info.Member, mode, t.Elem())
	}
	base := g.access(e, mode)
	if info.Place == check.RowsPlace {
		return base.rowsView()
	}
	// exhaustiveness: omit UnknownKind BoolKind IntegerKind FloatKind StructKind ArenaKind UnionKind DistinctKind OptionKind ResultKind PoolKind SavesKind MapKind HandleKind ResourceKind parameterKind
	switch t.Kind() {
	case check.ArrayKind, check.LaneKind:
		length := strconv.FormatInt(t.Length(), 10)
		if t.Columns() {
			return base.address(), length
		}
		if t.Length() == 0 {
			return "0", length
		}
		return base.array().load(), length
	case check.SliceKind, check.ListKind, check.StringKind:
		length := base.member("len").load()
		if t.Columns() {
			return base.load(), length
		}
		return base.member("p").load(), length
	default:
		panic("unexpected fixed parallel sequence")
	}
}
