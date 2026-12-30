package cgen

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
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
	if scalarConstant(t) {
		fmt.Fprintf(&g.declarations, "static const %s %s = %s;\n", g.cType(t), name, g.formatScalarConstant(t, v))
		return
	}
	if data := g.staticConstant(t, v); data != "" {
		fmt.Fprintf(&g.declarations, "static const %s %s = %s;\n", g.cType(t), name, data)
		return
	}
	// Composite globals have static zero initialization. Populate nonzero
	// values before entering user code, without expanding a filled array.
	fmt.Fprintf(&g.declarations, "static %s %s;\n", g.cType(t), name)
	g.initialize(t, v, name)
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
