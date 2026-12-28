package cgen

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
)

//go:embed runtime/bytes.c
var cBytes string

const byteCursorName = "chd_byte_cursor"

// Integer and floating-point bits are copied in the target's byte order (33.1).
const cByteOrder = "_Static_assert(__BYTE_ORDER__ == __ORDER_LITTLE_ENDIAN__, \"bytes require little endian\");\n"

func (g *generator) bytesCall(n *ast.Call, op builtin.Operation, t check.Type, args []string) string {
	at := n.Callee.Position
	a, p := args[0], args[1]
	b := byteCursorName
	g.calls++
	switch op {
	case builtin.AppendBytes:
		typ := g.body.Expression(n.Args[1].Value).Type
		fn := g.byteHelper(typ)
		encoding := g.encodingOf(typ)
		count := fmt.Sprint(encoding.size)
		if inline := g.inlinesParts(encoding); encoding.fixed() && !inline {
			fn = g.byteCall(typ)
		} else if inline {
			g.guard(fmt.Sprintf("%s > %s->cap - %s->len", count, a, a), "R0504", at, "list is full")
			out := "0"
			if encoding.size != 0 {
				out = fmt.Sprintf("%s->p + %s->len", a, a)
			}
			g.emit(at, "%s_write(%s, %s); %s->len += %s;", fn, out, p, a, count)
			return ""
		}
		// Deferred calls share the enclosing function's cursor.
		g.byteCursor = true
		if encoding.size < 0 {
			g.emit(at, "%s.output = 0; %s.pos = 0; %s(&%s, %s, 0);", b, b, fn, b, p)
			count = b + ".pos"
		}
		g.guard(fmt.Sprintf("%s > %s->cap - %s->len", count, a, a), "R0504", at, "list is full")
		g.emit(at, "%s.output = %s->p; %s.pos = %s->len; %s(&%s, %s, 0); %s->len = %s.pos;", b, a, b, a, fn, b, p, a, b)
		return ""
	case builtin.ReadBytes:
		fn := g.byteHelper(t.Elem())
		r := g.storage(at, t, "")
		dst := g.elementAddress(t.Elem(), cLvalue(r).member(g.taggedPayload(t, 1).access()), false)
		encoding := g.encodingOf(t.Elem())
		if inline := g.inlinesParts(encoding); encoding.fixed() && !inline {
			fn = g.byteCall(t.Elem())
		} else if inline {
			g.emit(at, "%s.tag = %s_read(%s.p, %s.len, *%s, %s);", r, fn, a, a, p, dst)
			g.emit(at, "if (%s.tag) *%s += %d;", r, p, encoding.size)
			return r
		}
		g.byteCursor = true
		g.emit(at, "%s.input = %s.p; %s.pos = *%s; %s.len = %s.len;", b, a, b, p, b, a)
		g.emit(at, "%s.tag = %s.pos >= 0 && %s.pos <= %s.len && %s(&%s, 0, %s);", r, b, b, b, fn, b, dst)
		g.emit(at, "if (%s.tag) *%s = %s.pos;", r, p, b)
		return r
	default:
		panic("unexpected bytes builtin")
	}
}

// inlinesParts says whether a call in a Chidoli function may use the functions of
// a fixed form, which the first compilation inlines, and counts its parts.
func (g *generator) inlinesParts(e byteEncoding) bool {
	if !e.fixed() || g.inlineParts+e.parts > maxInlineParts {
		return false
	}
	g.inlineParts += e.parts
	return true
}

type byteEncoding struct {
	size    int64 // -1 for a length that can depend on tags.
	parts   int64 // -1 for a forbidden kind, saturated at 17 otherwise.
	depth   int64 // Levels of structs and arrays.
	integer bool  // Storage consists entirely of contiguous integers.
}

// Limits of rule 33.6. Paths and inlined copies would otherwise make the C, or
// the time to compile it, grow faster than the source.
const (
	maxByteParts   = 16
	maxByteDepth   = 16
	maxInlineParts = 128 // In one Chidoli function, or that of a type without a fixed form.
)

func (e byteEncoding) fixed() bool {
	return e.parts >= 0 && e.parts <= maxByteParts && e.depth <= maxByteDepth
}

func (g *generator) encodingOf(t check.Type) byteEncoding {
	t = t.Underlying()
	if encoding, ok := g.byteEncodings[t]; ok {
		return encoding
	}
	var encoding byteEncoding
	// exhaustiveness: omit UnknownKind StringKind SliceKind ListKind ArenaKind DistinctKind PoolKind SavesKind MapKind HandleKind ResourceKind parameterKind
	switch t.Kind() {
	case check.IntegerKind:
		encoding = byteEncoding{size: t.Size(), parts: 1, integer: true}
	case check.FloatKind, check.BoolKind:
		encoding.size = t.Size()
		encoding.parts = 1
	case check.LaneKind:
		encoding.parts = t.Length()
		encoding.size = 4 * t.Length()
		if t.Mask() {
			encoding.size = t.Length()
		}
	case check.ArrayKind:
		elem := g.encodingOf(t.Elem())
		encoding.depth = elem.depth + 1
		encoding.parts = min(maxByteParts+1, t.Length()*elem.parts)
		if t.Length() != 0 {
			encoding.size = -1
			if elem.size >= 0 {
				encoding.size = t.Length() * elem.size
			}
			encoding.integer = !t.Columns() && elem.integer
			if t.Elem().Underlying().Kind() == check.IntegerKind && !t.Columns() {
				encoding.parts = 1
			}
		}
		if t.Columns() || elem.parts < 0 {
			encoding.parts = -1
		}
	case check.StructKind:
		for i := range g.program.FieldCount(t) {
			_, field := g.program.Field(t, i)
			child := g.encodingOf(field)
			encoding.depth = max(encoding.depth, child.depth+1)
			if child.size < 0 {
				encoding.size = -1
				encoding.parts = -1
				break
			}
			encoding.size += child.size
			if encoding.parts < 0 || child.parts < 0 {
				encoding.parts = -1
			} else {
				encoding.parts = min(maxByteParts+1, encoding.parts+child.parts)
			}
		}
	case check.UnionKind, check.OptionKind, check.ResultKind:
		encoding.size, encoding.parts = -1, -1
	default:
		panic("unexpected byte type")
	}
	if g.byteEncodings == nil {
		g.byteEncodings = make(map[check.Type]byteEncoding)
	}
	g.byteEncodings[t] = encoding
	return encoding
}

func (g *generator) emitByteHelpers() {
	if g.pendingBytes.Len() != 0 {
		fmt.Fprintln(g.code, "#line 1 \"<chidoli bytes>\"")
		g.code.WriteString(g.pendingBytes.String())
		g.pendingBytes.Reset()
		g.sourceLine = 0
	}
}

// fixedPartsIn counts the parts of all fields, payloads and elements of a fixed
// form that the function of t would hold, an element once.
func (g *generator) fixedPartsIn(t check.Type) int64 {
	var parts int64
	add := func(typ check.Type) {
		if enc := g.encodingOf(typ); enc.fixed() {
			parts += enc.parts
		}
	}
	fields := func(row check.Type) {
		for i := range g.program.FieldCount(row) {
			_, field := g.program.Field(row, i)
			add(field)
		}
	}
	// exhaustiveness: omit UnknownKind IntegerKind FloatKind BoolKind StringKind LaneKind SliceKind ListKind ArenaKind DistinctKind PoolKind SavesKind MapKind HandleKind ResourceKind parameterKind
	switch t.Kind() {
	case check.StructKind:
		fields(t)
	case check.ArrayKind:
		if t.Columns() {
			fields(t.Elem())
		} else {
			add(t.Elem())
		}
	case check.UnionKind, check.OptionKind, check.ResultKind:
		for tag := range t.CaseCount() {
			if p := g.taggedPayload(t, tag); p.typ != (check.Type{}) {
				add(p.typ)
			}
		}
	default:
		panic("unexpected byte type")
	}
	return parts
}

// byteCall gives the function that wide types call for a part of a fixed form,
// so that its C stands once and not in each of them.
func (g *generator) byteCall(t check.Type) string {
	name := g.byteHelper(t) + "_part"
	if g.helperFrames[name] {
		return name
	}
	g.needByteRuntime()
	g.helperFrames[name] = true
	storage := g.elementType(t)
	fmt.Fprintf(&g.pendingBytes, noinlinePrefix+"bool %s(chd_bytes *b, const %s *s, %s *d) {\n", name, storage, storage)
	g.pendingBytes.WriteString(g.fixedBytePart(t, ""))
	g.pendingBytes.WriteString("return true; }\n")
	return name
}

// fixedBytePart reads or writes one part of a fixed form at the cursor.
func (g *generator) fixedBytePart(t check.Type, path string) string {
	fn, size, output := g.byteHelper(t), g.encodingOf(t).size, "0"
	if size != 0 {
		output = "b->output + b->pos"
	}
	return fmt.Sprintf("if (d) { if (!%s_read(b->input, b->len, b->pos, &(*d)%s)) return false; } else if (b->output) %s_write(%s, &(*s)%s);\nb->pos += %d;\n", fn, path, fn, output, path, size)
}

// needByteRuntime declares the cursor and its functions once.
func (g *generator) needByteRuntime() {
	if !g.byteRuntime {
		g.byteRuntime = true
		g.pendingBytes.WriteString(cBytes)
		g.runtimeSymbols["chd_take_bytes"] = true
		g.runtimeSymbols["chd_put_bytes"] = true
	}
}

// Child definitions precede their callers, even across buffered body passes.
func (g *generator) byteHelper(t check.Type) string {
	t = t.Underlying()
	if name := g.byteHelpers[t]; name != "" {
		return name
	}
	if g.byteHelpers == nil {
		g.byteHelpers = make(map[check.Type]string)
		g.pendingBytes.WriteString(cByteOrder)
	}
	name := fmt.Sprintf("chd_bytes_%d", len(g.byteHelpers))
	g.byteHelpers[t] = name
	encoding := g.encodingOf(t)
	if encoding.fixed() {
		g.fixedByteHelpers(t, name, encoding.size)
		return name
	}
	g.needByteRuntime()
	g.helperFrames[name] = true
	var body strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&body, format+"\n", args...) }
	wide := g.fixedPartsIn(t) > maxInlineParts
	child := func(typ check.Type, path string) {
		enc := g.encodingOf(typ)
		if enc.size == 0 {
			return // The cursor is already in bounds and there is no value to set.
		}
		fixed := enc.fixed()
		if fixed && !wide {
			body.WriteString(g.fixedBytePart(typ, path))
			return
		}
		fn := g.byteHelper(typ)
		if fixed {
			fn = g.byteCall(typ)
		}
		line("if (!%s(b, s ? &(*s)%s : 0, d ? &(*d)%s : 0)) return false;", fn, path, path)
	}
	fields := func(row check.Type, index string) {
		for i := range g.program.FieldCount(row) {
			field, typ := g.program.Field(row, i)
			member := user(field)
			if index == "" {
				member = g.fieldName(row, field)
			}
			child(typ, "."+member+index)
		}
	}
	storage := g.elementType(t)
	columns := t.Kind() == check.ArrayKind && t.Columns() && encoding.size != 0
	if columns {
		// A loop here would let the C compiler keep an address for each
		// column, which has no limit. The row is a level of its own (5.6),
		// so the depth of the calls stays that of the type (33.6).
		g.helperFrames[name+"_row"] = true
		line(noinlinePrefix+"bool %s_row(chd_bytes *b, const %s *s, %s *d, int64_t i) {", name, storage, storage)
		fields(t.Elem(), "[i]")
		line("return true; }")
	}
	line(noinlinePrefix+"bool %s(chd_bytes *b, const %s *s, %s *d) {", name, storage, storage)
	if encoding.size == 0 {
		line("(void)b; (void)s; (void)d;")
	}
	// exhaustiveness: omit UnknownKind StringKind SliceKind ListKind ArenaKind DistinctKind PoolKind SavesKind MapKind HandleKind ResourceKind parameterKind
	switch t.Kind() {
	case check.StructKind:
		fields(t, "")
	case check.ArrayKind:
		if encoding.integer {
			line("if (d) {")
			line("if (%d > b->len - b->pos) return false;", encoding.size)
			line("__builtin_memcpy(d, b->input + b->pos, %d);", encoding.size)
			line("} else if (b->output) __builtin_memcpy(b->output + b->pos, s, %d);", encoding.size)
			line("b->pos += %d;", encoding.size)
		} else if encoding.size != 0 {
			line("for (int64_t i = 0; i < %d; ++i) {", t.Length())
			if columns {
				line("if (!%s_row(b, s, d, i)) return false;", name)
			} else {
				child(t.Elem(), "[i]")
			}
			line("}")
		} else if t.Length() == 0 {
			line("if (d) __builtin_memset(d, 0, sizeof *d);")
		}
	case check.UnionKind, check.OptionKind, check.ResultKind:
		line("uint64_t tag;")
		line("if (d) {")
		line("if (!chd_take_bytes(b, 4, &tag) || tag >= %d) return false;", t.CaseCount())
		line("d->tag = (uint32_t)tag;")
		line("} else { tag = s->tag; chd_put_bytes(b, 4, tag); }")
		line("switch (tag) {")
		for tag := range t.CaseCount() {
			if p := g.taggedPayload(t, tag); p.typ != (check.Type{}) && g.encodingOf(p.typ).size != 0 {
				path := "." + p.access()
				if arrayStorage(p.typ) {
					path += ".e"
				}
				line("case %d:", tag)
				child(p.typ, path)
				line("break;")
			}
		}
		line("default: break; }")
	case check.IntegerKind, check.FloatKind, check.BoolKind, check.LaneKind:
		panic("scalar bytes must have fixed form")
	default:
		panic("unexpected byte type")
	}
	line("return true; }")
	g.pendingBytes.WriteString(body.String())
	return name
}
