package cgen

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

func scalarConstant(t check.Type) bool {
	// exhaustiveness: omit UnknownKind StringKind SliceKind ListKind ArenaKind DistinctKind PoolKind SavesKind MapKind ResourceKind parameterKind
	switch t.Underlying().Kind() {
	case check.BoolKind, check.IntegerKind, check.FloatKind:
		return true
	case check.StructKind, check.ArrayKind, check.UnionKind, check.OptionKind, check.ResultKind, check.HandleKind, check.LaneKind:
		return false
	default:
		panic("unexpected constant type")
	}
}

func (g *generator) emitGlobal(n *ast.Binding) {
	t, v := g.program.Global(n)
	name := g.topName(n.Name)
	ctype := g.cType(t)
	if scalarConstant(t) {
		fmt.Fprintf(&g.declarations, "static const %s %s = %s;\n", ctype, name, g.formatScalarConstant(t, v))
		return
	}
	data := g.staticConstant(t, v)
	if data == "" && !v.IsZero() {
		data = g.literalInitializer(t, n.Value, v, literalDeclarationColumn(ctype, name))
	}
	if data != "" {
		fmt.Fprintf(&g.declarations, "static const %s %s = %s;\n", ctype, name, data)
		return
	}
	// Composite globals have static zero initialization. Populate nonzero
	// values before entering user code, without expanding a filled array.
	fmt.Fprintf(&g.declarations, "static %s %s;\n", ctype, name)
	g.initialize(t, v, name)
}

// A loop reading this many elements is cheaper to optimize from constant
// data than from individual stores.
const literalTableElements = 64

func (g *generator) localLiteralTable(t check.Type, n *ast.ArrayLiteral) string {
	if len(n.Elems) < literalTableElements {
		return ""
	}
	if g.literalTables == nil {
		g.literalTables = make(map[*ast.ArrayLiteral]string)
	}
	if name, ok := g.literalTables[n]; ok {
		return name
	}
	ctype := g.cType(t)
	name := "chd_literal_table_" + strconv.Itoa(g.literalTableCount)
	if data := g.literalInitializer(t, n, check.Constant{}, literalDeclarationColumn(ctype, name)); data != "" {
		g.literalTableCount++
		fmt.Fprintf(&g.declarations, "static const %s %s = %s;\n", ctype, name, data)
	} else {
		name = ""
	}
	// The buffered function body can be generated again. Reuse the same
	// table and budget decision in its second pass.
	g.literalTables[n] = name
	return name
}

func literalDeclarationColumn(ctype, name string) int {
	return len("static const ") + len(ctype) + len(" ") + len(name) + len(" = ")
}

// Written elements can expand to hexadecimal floats or integers with C
// suffixes. Their separate allowance bounds both the static objects and
// their initializer text buffered in g.declarations.
const literalBytesPerToken = 32

func (g *generator) literalInitializer(t check.Type, e ast.Expr, v check.Constant, column int) string {
	// Each aggregate must be written out in the source. A repeated or
	// zeroed aggregate can represent arbitrarily more data than its syntax.
	if t.Size() >= int64(g.literalBytes) || t.Depth() >= 255 {
		return ""
	}
	limit := g.literalBytes - int(t.Size())
	var out strings.Builder
	emit := func(fragment string) {
		// Leave room for the declaration's final semicolon.
		if column+len(fragment) >= cLineLimit {
			out.WriteByte('\n')
			column = 0
		}
		out.WriteString(fragment)
		column += len(fragment)
	}
	hasTable := false
	var write func(check.Type, ast.Expr, check.Constant, bool) bool
	write = func(t check.Type, e ast.Expr, v check.Constant, element bool) bool {
		if out.Len() >= limit {
			return false
		}
		e = check.Ungroup(e)
		kind := t.Underlying().Kind()
		if kind == check.BoolKind || kind == check.IntegerKind || kind == check.FloatKind {
			s := g.literalTableScalar(t, e, v)
			if s == "" {
				return false
			}
			emit(s)
			return true
		}
		// Only these aggregate expressions have one source expression per
		// member and can use positional C initializers.
		// exhaustiveness: omit *Group
		switch n := e.(type) {
		case *ast.ArrayLiteral:
			if len(n.Elems) == 0 || t.Columns() {
				return false
			}
			hasTable = hasTable || len(n.Elems) >= literalTableElements
			emit("{")
			if !element {
				emit("{") // The top-level array has an e member.
			}
			for i, elem := range n.Elems {
				if !write(t.Elem(), elem, literalChild(v, i), true) {
					return false
				}
				emit(", ")
			}
			if !element {
				emit("}")
			}
		case *ast.StructLiteral:
			if len(n.Fields) == 0 {
				return false
			}
			emit("{")
			for i, field := range n.Fields {
				_, ft := g.program.Field(t, i)
				if !write(ft, field.Value, literalChild(v, i), true) {
					return false
				}
				emit(", ")
			}
		case *ast.Propagate, *ast.CaseValue, *ast.Name, *ast.Index, *ast.Field,
			*ast.Literal, *ast.Unary, *ast.Binary, *ast.Call:
			return false
		default:
			panic("unexpected literal initializer")
		}
		emit("}")
		return true
	}
	if !write(t, e, v, false) || !hasTable || out.Len() > limit {
		return ""
	}
	g.literalBytes -= int(t.Size()) + out.Len()
	return out.String()
}

func literalChild(v check.Constant, i int) check.Constant {
	// Functions use checked syntax. For a constant aggregate the checker
	// represents an all-zero subtree with a single value and no children.
	if v == (check.Constant{}) || v.IsZero() {
		return v
	}
	return v.Element(i)
}

func (g *generator) literalTableScalar(t check.Type, e ast.Expr, v check.Constant) string {
	var bits uint64
	switch {
	case v != (check.Constant{}):
		if v.IsZero() {
			return "0"
		}
		kind := t.Underlying().Kind()
		if kind == check.BoolKind {
			return strconv.FormatBool(v.Bool())
		}
		if kind == check.FloatKind {
			return g.formatScalarConstant(t, v)
		}
		if kind != check.IntegerKind {
			panic("expected scalar literal")
		}
		bits = v.IntegerBits()
	default:
		// exhaustiveness: omit *Group
		switch n := e.(type) {
		case *ast.Literal:
			if n.Token.Kind == "true" || n.Token.Kind == "false" {
				return n.Token.Text
			}
			if n.Token.Kind != lexer.Integer && n.Token.Kind != lexer.Byte && n.Token.Kind != lexer.Float {
				panic("unexpected scalar literal token")
			}
		case *ast.Unary:
			if !check.FoldedLiteral(n) {
				return ""
			}
		case *ast.Name:
			if _, global := g.body.Name(n); global != nil {
				_, value := g.program.Global(global)
				return g.literalTableScalar(t, e, value)
			}
			return ""
		case *ast.Propagate, *ast.CaseValue, *ast.Index, *ast.Field, *ast.Binary,
			*ast.Call, *ast.ArrayLiteral, *ast.StructLiteral:
			return ""
		default:
			panic("unexpected scalar initializer")
		}
		bits = g.body.Expression(e).Number
		if t.Underlying().Kind() == check.FloatKind {
			return g.scalar(t, bits)
		}
	}
	// The initializer supplies the target C type. Use compact integers so
	// repeated casts and macros do not consume the static data budget.
	if t.Unsigned() {
		s := strconv.FormatUint(bits, 10)
		if bits > math.MaxInt64 {
			s += "ULL"
		}
		return s
	}
	if int64(bits) == math.MinInt64 {
		return "INT64_MIN"
	}
	return strconv.FormatInt(int64(bits), 10)
}

const (
	staticConstantEntries  = 16
	staticInitializerBytes = 1 << 10
	staticObjectBytes      = 4 << 10
	staticZeroPayloadDepth = 16
	// Each token occupies at least one source byte, except EOF and a
	// possible final synthetic line ending. This caps the combined size of
	// composite static objects and their initializer text at 12 bytes per
	// source byte plus 24.
	staticBytesPerToken = 12
)

func (g *generator) staticConstant(t check.Type, v check.Constant) string {
	// Keep zeros in implicit storage and keep sparse objects from filling
	// the executable. C compilers can recurse through types even with flat
	// designators, so also bound type depth (14.5).
	limit := min(staticInitializerBytes, g.staticBytes-int(t.Size()))
	if v.IsZero() || t.Size() > staticObjectBytes || t.Depth() > 256 || limit < 2 {
		return ""
	}
	var data, designator [staticInitializerBytes]byte
	out := append(data[:0], '{')
	limit-- // Leave room for the closing brace.
	entries := staticConstantEntries
	const assign, separator = " = ", ", "
	const entryOverhead = len(assign) + len(separator)
	// Check before extending a path. Flat designators avoid nesting C braces
	// but can otherwise expand both deeply nested values and repeated copies.
	extend := func(path []byte, prefix, suffix string) []byte {
		if len(path)+len(prefix)+len(suffix)+entryOverhead+1 > limit-len(out) {
			return nil
		}
		return append(append(path, prefix...), suffix...)
	}
	entry := func(path []byte, literal string) bool {
		if len(path)+entryOverhead+len(literal) > limit-len(out) {
			return false
		}
		out = append(out, path...)
		out = append(out, assign...)
		out = append(out, literal...)
		out = append(out, separator...)
		entries--
		return true
	}
	var walk func(check.Type, check.Constant, []byte, bool) bool
	walk = func(t check.Type, v check.Constant, path []byte, element bool) bool {
		if path == nil || entries == 0 {
			return false
		}
		if scalarConstant(t) {
			return entry(path, g.formatScalarConstant(t, v))
		}
		if v.IsZero() {
			// Only tagged payloads need an explicit zero initializer.
			return t.Depth() <= staticZeroPayloadDepth && entry(path, "{0}")
		}
		// Each child costs at least one entry, even when a fill shares it.
		// exhaustiveness: omit UnknownKind BoolKind IntegerKind FloatKind StringKind SliceKind ListKind ArenaKind DistinctKind PoolKind SavesKind MapKind HandleKind ResourceKind parameterKind
		switch t.Kind() {
		case check.LaneKind:
			if t.Length() > int64(entries) {
				return false
			}
			for i := range int(t.Length()) {
				member := extend(path, ".e[", strconv.Itoa(i)+"]")
				if member == nil || !entry(member, g.laneLiteral(t, v, i)) {
					return false
				}
			}
		case check.StructKind:
			if v.Len() > entries {
				return false
			}
			for i := range v.Len() {
				child := v.Element(i)
				if entries == 0 {
					return false
				}
				if child.IsZero() {
					entries--
					continue
				}
				field, typ := g.program.Field(t, i)
				if !walk(typ, child, extend(path, ".", g.fieldName(t, field)), true) {
					return false
				}
			}
		case check.ArrayKind:
			if t.Columns() {
				return false // The initializer helper fills each column in a loop.
			}
			if t.Length() > int64(entries) {
				return false
			}
			index := ".e["
			if element {
				index = "["
			}
			for i := range int(t.Length()) {
				if entries == 0 {
					return false
				}
				child := v.Repeated()
				if child == (check.Constant{}) {
					child = v.Element(i)
				}
				if child.IsZero() {
					entries--
					continue
				}
				if !walk(t.Elem(), child, extend(path, index, strconv.Itoa(i)+"]"), true) {
					return false
				}
			}
		case check.UnionKind, check.OptionKind, check.ResultKind:
			tag := strconv.Itoa(v.Tag())
			tagPath := extend(path, ".tag", "")
			if tagPath == nil || !entry(tagPath, tag) {
				return false
			}
			if v.Len() != 0 {
				payload := g.taggedPayload(t, v.Tag())
				return walk(payload.typ, v.Element(0), extend(path, ".", payload.access()), false)
			}
		default:
			panic("unexpected composite constant")
		}
		return true
	}
	if !walk(t, v, designator[:0], false) {
		return ""
	}
	out = append(out, '}')
	// Only emitted objects and their initializers spend the program budget.
	g.staticBytes -= int(t.Size()) + len(out)
	return string(out)
}

// ConstantFiller records calls in the C as written, before inlining.
type ConstantFiller struct {
	Name  string
	Calls []string
}

// Large straight-line initializers can keep constants live across many
// stores and spill them all at once. Split at statement boundaries, keeping
// the calls for each part with its own stack report.
type fillerBody struct {
	strings.Builder
	name, params, arg string
	calls, parts      []string
}

// Check before each new element and each replication loop. The last
// statement can cross the threshold, but no statement spans two parts.
func (g *generator) nextFill(b *fillerBody) {
	if g.library && b.Len() >= 8<<10 {
		g.splitFiller(b)
	}
}

func (g *generator) splitFiller(b *fillerBody) {
	name := fmt.Sprintf("chd_init_part_%d", len(g.fillers))
	fmt.Fprintf(&g.initializers, "static "+noinlineAttribute+"void %s(%s) {\n%s}\n", name, b.params, b.String())
	g.recordFiller(name, b.calls)
	b.parts = append(b.parts, name)
	b.calls = nil
	b.Reset()
}

func (g *generator) finishFiller(b *fillerBody) {
	if len(b.parts) > 0 {
		if b.Len() != 0 {
			g.splitFiller(b)
		}
		for _, part := range b.parts {
			fmt.Fprintf(b, "%s(%s);\n", part, b.arg)
		}
		b.calls = b.parts
	}
	if g.library {
		g.recordFiller(b.name, b.calls)
	} else {
		g.frames[b.name] = Frame{Kind: FrameRuntime}
	}
}

func (g *generator) recordFiller(name string, calls []string) {
	g.frames[name] = Frame{Kind: FrameFiller, Limit: StartupFrameLimit}
	g.fillers = append(g.fillers, ConstantFiller{Name: name, Calls: calls})
}

// Child types have strictly smaller depth. In libraries keep shared fillers
// for the bottom eight levels. Above them write directly in chd_init_globals,
// naming each destination once so C expressions stay short too. Even if
// every body splits, start calls at most 2 * (1 + 8) functions on a path.
func (g *generator) initialize(t check.Type, v check.Constant, place string) {
	type frame struct {
		typ         check.Type
		val         check.Constant
		next        int
		body        *fillerBody
		dst, repeat string
	}
	var inline [8]frame
	stack := inline[:0]
	add := func(parent *frame, t check.Type, v check.Constant, place cPlace) {
		out := parent.body
		g.nextFill(out)
		if scalarConstant(t) {
			fmt.Fprintln(out, place.store(g.formatScalarConstant(t, v)))
			return
		}
		if v.IsZero() {
			return
		}
		if t.Kind() == check.LaneKind {
			for i := range int(t.Length()) {
				fmt.Fprintf(out, "%s.e[%d] = %s;\n", place.lvalue(), i, g.laneLiteral(t, v, i))
			}
			return
		}
		addr := g.elementAddress(t, place, false)
		name, seen := g.constants[v]
		f := frame{typ: t, val: v}
		if g.library && t.Depth() > 8 {
			if seen {
				// Constants are acyclic. The first occurrence is complete,
				// in disjoint static storage, before any subsequent copy.
				fmt.Fprintf(out, "__builtin_memcpy(%s, %s, sizeof *%s);\n", addr, name, name)
				return
			}
			g.cType(t)
			name = fmt.Sprintf("chd_dst_%d", len(g.constants))
			// Later parts can still need this address.
			fmt.Fprintf(&g.declarations, "static %s *%s;\n", g.elementType(t), name)
			fmt.Fprintf(out, "%s = %s;\n", name, addr)
			f.dst, f.body = name, out
		} else {
			if !seen {
				name = fmt.Sprintf("chd_init_%d", len(g.constants))
			}
			fmt.Fprintf(out, "%s(%s);\n", name, addr)
			if g.library {
				out.calls = append(out.calls, name)
			}
			if seen {
				return
			}
			g.cType(t)
			f.dst, f.body = "chd_out", &fillerBody{name: name, params: g.elementType(t) + " *chd_out", arg: "chd_out"}
		}
		g.constants[v] = name
		if v.Tag() != 0 {
			fmt.Fprintf(f.body, "%s->tag = %d;\n", f.dst, v.Tag())
		}
		stack = append(stack, f)
	}
	add(&frame{body: &g.globalInit}, t, v, cLvalue(place))
	for len(stack) != 0 {
		i := len(stack) - 1
		f := &stack[i]
		t, v, next := f.typ, f.val, f.next
		f.next++
		// Finish nested writes to the first element before replicating it.
		if f.repeat != "" {
			g.nextFill(f.body)
			fmt.Fprintf(f.body, "for (uint64_t chdt_0 = 1; chdt_0 < %d; ++chdt_0) %s\n", t.Length(), f.repeat)
			f.repeat = ""
		}
		count := v.Len()
		if t.Columns() {
			count = g.program.FieldCount(t.Elem())
		} else if v.Repeated() != (check.Constant{}) {
			count = 1
		}
		switch {
		case next == count:
			if f.body != &g.globalInit {
				g.finishFiller(f.body)
				attribute := ""
				if g.library {
					attribute = noinlineAttribute // Inlined, small fillers would undo the split.
				}
				fmt.Fprintf(&g.initializers, "static %svoid %s(%s) {\n%s}\n", attribute, f.body.name, f.body.params, f.body.String())
			}
			stack = stack[:i]
		case t.Columns():
			field, ft := g.program.Field(t.Elem(), next)
			column := f.dst + "->" + user(field)
			start := g.elementPlace(column+"[0]", ft)
			f.repeat = g.elementPlace(column+"[chdt_0]", ft).copyFrom(start)
			add(f, ft, v.Repeated().Element(next), start)
		case t.Kind() == check.StructKind:
			field, typ := g.program.Field(t, next)
			add(f, typ, v.Element(next), g.elementPlace(f.dst+"->"+g.fieldName(t, field), typ))
		case t.Kind() == check.ArrayKind:
			array := "(*" + f.dst + ")"
			if child := v.Repeated(); child != (check.Constant{}) {
				start := g.elementPlace(array+"[0]", t.Elem())
				f.repeat = g.elementPlace(array+"[chdt_0]", t.Elem()).copyFrom(start)
				add(f, t.Elem(), child, start)
			} else {
				add(f, t.Elem(), v.Element(next), g.elementPlace(fmt.Sprintf("%s[%d]", array, next), t.Elem()))
			}
		case t.Kind() == check.UnionKind || t.Kind() == check.OptionKind || t.Kind() == check.ResultKind:
			payload := g.taggedPayload(t, v.Tag())
			add(f, payload.typ, v.Element(0), cLvalue(f.dst+"->"+payload.access()))
		default:
			panic("unexpected composite constant")
		}
	}
}
