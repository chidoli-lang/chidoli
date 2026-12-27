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

func (g *generator) bytesCall(n *ast.Call, op builtin.Operation, t check.Type, args []string) string {
	at := n.Callee.Position
	a, p := args[0], args[1]
	g.calls++
	switch op {
	case builtin.AppendBytes:
		fn := g.byteHelper(g.body.Expression(n.Args[1].Value).Type)
		g.emit(at, "{ chd_bytes b = {0}; %s(&b, %s, 0);", fn, p)
		g.guard(fmt.Sprintf("b.pos > %s->cap - %s->len", a, a), "R0504", at, "list is full")
		g.emit(at, "b.output = %s->p; b.pos = %s->len; %s(&b, %s, 0); %s->len = b.pos; }", a, a, fn, p, a)
		return ""
	case builtin.ReadBytes:
		fn := g.byteHelper(t.Elem())
		r := g.storage(at, t, "")
		dst := g.elementAddress(t.Elem(), cLvalue(r).member(g.taggedPayload(t, 1).access()), false)
		g.emit(at, "{ chd_bytes b = {%s.p, 0, *%s, %s.len};", a, p, a)
		g.emit(at, "%s.tag = b.pos >= 0 && b.pos <= b.len && %s(&b, 0, %s);", r, fn, dst)
		g.emit(at, "if (%s.tag) *%s = b.pos; }", r, p)
		return r
	default:
		panic("unexpected bytes builtin")
	}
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
	g.byteFrames[name] = true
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
		g.byteFrames[name+"_row"] = true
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
		if t.Length() != 0 {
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
