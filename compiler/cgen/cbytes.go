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

func (g *generator) bytesCall(n *ast.Call, op builtin.Operation, t check.Type, args []string) string {
	at := n.Callee.Position
	a, p := args[0], args[1]
	// Deferred calls share the enclosing function's cursor too. Extracted
	// column-loop functions allow only conversion calls.
	g.byteCursor = true
	b := byteCursorName
	g.calls++
	switch op {
	case builtin.AppendBytes:
		typ := g.body.Expression(n.Args[1].Value).Type
		fn := g.byteHelper(typ)
		size := g.encodingOf(typ).size
		count := fmt.Sprint(size)
		if size < 0 {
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
		g.emit(at, "%s.input = %s.p; %s.pos = *%s; %s.len = %s.len;", b, a, b, p, b, a)
		g.emit(at, "%s.tag = %s.pos >= 0 && %s.pos <= %s.len && %s(&%s, 0, %s);", r, b, b, b, fn, b, dst)
		g.emit(at, "if (%s.tag) *%s = %s.pos;", r, p, b)
		return r
	default:
		panic("unexpected bytes builtin")
	}
}

type byteEncoding struct {
	size    int64 // -1 for a length that can depend on tags.
	integer bool  // An integer or a nonempty contiguous array of integers.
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
		encoding = byteEncoding{size: t.Size(), integer: true}
	case check.FloatKind, check.BoolKind:
		encoding.size = t.Size()
	case check.LaneKind:
		encoding.size = 4 * t.Length()
		if t.Mask() {
			encoding.size = t.Length()
		}
	case check.ArrayKind:
		if t.Length() != 0 {
			elem := g.encodingOf(t.Elem())
			encoding.size = -1
			if elem.size >= 0 {
				encoding.size = t.Length() * elem.size
			}
			encoding.integer = !t.Columns() && elem.integer
		}
	case check.StructKind:
		for i := range g.program.FieldCount(t) {
			_, field := g.program.Field(t, i)
			size := g.encodingOf(field).size
			if size < 0 {
				encoding.size = -1
				break
			}
			encoding.size += size
		}
	case check.UnionKind, check.OptionKind, check.ResultKind:
		encoding.size = -1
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

// One traversal and one noinline function per storage type. A non-null
// destination reads. Otherwise count or write according to b->output.
// Child definitions precede their callers, even across buffered body passes.
func (g *generator) byteHelper(t check.Type) string {
	t = t.Underlying()
	if name := g.byteHelpers[t]; name != "" {
		return name
	}
	if g.byteHelpers == nil {
		g.byteHelpers = make(map[check.Type]string)
		g.pendingBytes.WriteString(cBytes)
		g.runtimeSymbols["chd_take_bytes"] = true
		g.runtimeSymbols["chd_put_bytes"] = true
	}
	name := fmt.Sprintf("chd_bytes_%d", len(g.byteHelpers))
	g.byteHelpers[t] = name
	g.helperFrames[name] = true
	var body strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&body, format+"\n", args...) }
	child := func(typ check.Type, path string) {
		line("if (!%s(b, s ? &(*s)%s : 0, d ? &(*d)%s : 0)) return false;", g.byteHelper(typ), path, path)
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
	columns := t.Kind() == check.ArrayKind && t.Length() != 0 && t.Columns()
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
	// exhaustiveness: omit UnknownKind StringKind SliceKind ListKind ArenaKind DistinctKind PoolKind SavesKind MapKind HandleKind ResourceKind parameterKind
	switch t.Kind() {
	case check.StructKind:
		fields(t, "")
	case check.ArrayKind:
		if encoding := g.encodingOf(t); encoding.integer {
			line("if (d) {")
			line("if (%d > b->len - b->pos) return false;", encoding.size)
			line("__builtin_memcpy(d, b->input + b->pos, %d);", encoding.size)
			line("} else if (b->output) __builtin_memcpy(b->output + b->pos, s, %d);", encoding.size)
			line("b->pos += %d;", encoding.size)
		} else if t.Length() != 0 {
			line("for (int64_t i = 0; i < %d; ++i) {", t.Length())
			if columns {
				line("if (!%s_row(b, s, d, i)) return false;", name)
			} else {
				child(t.Elem(), "[i]")
			}
			line("}")
		} else {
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
			if p := g.taggedPayload(t, tag); p.typ != (check.Type{}) {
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
		path, width := "", t.Size()
		if t.Kind() == check.LaneKind {
			path, width = ".e[i]", 4
			line("for (int i = 0; i < %d; ++i) {", t.Length())
		}
		if t.Kind() == check.BoolKind || t.Mask() {
			cast := ""
			if t.Mask() {
				cast = "-(int32_t)"
			}
			line("if (d) { uint64_t v; if (!chd_take_bytes(b, 1, &v) || v > 1) return false;")
			line("(*d)%s = %sv; } else chd_put_bytes(b, 1, (*s)%s != 0);", path, cast, path)
		} else {
			// Only unsigned integers participate in shifts. Bit tests also
			// recognize signaling NaNs without evaluating them as floats.
			line("uint%d_t bits;", width*8)
			line("if (d) { uint64_t v; if (!chd_take_bytes(b, %d, &v)) return false;", width)
			line("bits = (uint%d_t)v; } else __builtin_memcpy(&bits, &(*s)%s, sizeof bits);", width*8, path)
			if t.Kind() != check.IntegerKind {
				mask, inf, nan := "0x7fffffffU", "0x7f800000U", "0x7fc00000U"
				if width == 8 {
					mask, inf, nan = "0x7fffffffffffffffULL", "0x7ff0000000000000ULL", "0x7ff8000000000000ULL"
				}
				line("if ((bits & %s) > %s) { if (d && bits != %s) return false; bits = %s; }", mask, inf, nan, nan)
			}
			line("if (d) __builtin_memcpy(&(*d)%s, &bits, sizeof bits); else chd_put_bytes(b, %d, bits);", path, width)
		}
		if t.Kind() == check.LaneKind {
			line("}")
		}
	default:
		panic("unexpected byte type")
	}
	line("return true; }")
	g.pendingBytes.WriteString(body.String())
	return name
}
