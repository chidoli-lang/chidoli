package cgen

import (
	"fmt"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/check"
)

func (g *generator) fixedByteHelpers(t check.Type, name string, size int64) {
	for _, symbol := range []string{name + "_read", name + "_write"} {
		g.frames[symbol] = byteFrame()
		g.inlineBytes[symbol] = true
	}
	var read, write strings.Builder
	g.fixedByteParts(t, "", 0, &read, &write)

	storage := g.elementType(t)
	out := &g.pendingBytes
	fmt.Fprintf(out, noinlinePrefix+"void %s_write(uint8_t *o, const %s *s) {\n", name, storage)
	out.WriteString(write.String())
	fmt.Fprintln(out, "}")
	fmt.Fprintf(out, noinlinePrefix+"bool %s_read(const uint8_t *in, int64_t len, int64_t at, %s *d) {\n", name, storage)
	fmt.Fprintf(out, "if (at < 0 || at > len || %d > len - at) return false;\n", size)
	if size != 0 {
		fmt.Fprintln(out, "in += at;")
	}
	out.WriteString(read.String())
	fmt.Fprintln(out, "return true; }")
}

// Walk the wire layout in declaration order, independently of C padding.
func (g *generator) fixedByteParts(t check.Type, path string, offset int64, read, write *strings.Builder) {
	t = t.Underlying()
	enc := g.encodingOf(t)
	if enc.size == 0 {
		return // No value of its own, and no C for each such field (33.6).
	}
	if enc.integer {
		fmt.Fprintf(read, "__builtin_memcpy(&(*d)%s, in + %d, %d);\n", path, offset, enc.size)
		fmt.Fprintf(write, "__builtin_memcpy(o + %d, &(*s)%s, %d);\n", offset, path, enc.size)
		return
	}
	// exhaustiveness: omit UnknownKind IntegerKind StringKind SliceKind ListKind ArenaKind DistinctKind PoolKind SavesKind MapKind HandleKind ResourceKind UnionKind OptionKind ResultKind parameterKind
	switch t.Kind() {
	case check.StructKind:
		for i := range g.program.FieldCount(t) {
			field, typ := g.program.Field(t, i)
			g.fixedByteParts(typ, path+"."+g.fieldName(t, field), offset, read, write)
			offset += g.encodingOf(typ).size
		}
	case check.ArrayKind:
		stride := g.encodingOf(t.Elem()).size
		for i := range t.Length() {
			g.fixedByteParts(t.Elem(), fmt.Sprintf("%s[%d]", path, i), offset+i*stride, read, write)
		}
	case check.LaneKind:
		elem := t.Elem()
		stride := g.encodingOf(elem).size
		for i := range t.Length() {
			lane := fmt.Sprintf("%s.e[%d]", path, i)
			if t.Mask() {
				fixedByteBool(lane, offset+i*stride, laneMaskCast(), read, write)
			} else {
				g.fixedByteParts(elem, lane, offset+i*stride, read, write)
			}
		}
	case check.BoolKind:
		fixedByteBool(path, offset, "", read, write)
	case check.FloatKind:
		fixedByteFloat(path, offset, t.Size(), read, write)
	default:
		panic("unexpected fixed byte type")
	}
}

func fixedByteBool(path string, offset int64, cast string, read, write *strings.Builder) {
	fmt.Fprintf(read, "{ uint8_t v = in[%d]; if (v > 1) return false; (*d)%s = %sv; }\n", offset, path, cast)
	fmt.Fprintf(write, "o[%d] = (*s)%s != 0;\n", offset, path)
}

func fixedByteFloat(path string, offset, width int64, read, write *strings.Builder) {
	// Test the bits so even signaling NaNs need not be evaluated as floats.
	mask, inf, nan := "0x7fffffffU", "0x7f800000U", "0x7fc00000U"
	if width == 8 {
		mask, inf, nan = "0x7fffffffffffffffULL", "0x7ff0000000000000ULL", "0x7ff8000000000000ULL"
	}
	fmt.Fprintf(read, "{ uint%d_t b; __builtin_memcpy(&b, in + %d, %d); if ((b & %s) > %s && b != %s) return false; __builtin_memcpy(&(*d)%s, &b, %d); }\n",
		width*8, offset, width, mask, inf, nan, path, width)
	fmt.Fprintf(write, "{ uint%d_t b; __builtin_memcpy(&b, &(*s)%s, %d); if ((b & %s) > %s) b = %s; __builtin_memcpy(o + %d, &b, %d); }\n",
		width*8, path, width, mask, inf, nan, offset, width)
}
