package interp

import (
	"encoding/binary"
	"fmt"
)

const (
	canonNaN32 uint32 = 0x7fc00000
	canonNaN64 uint64 = 0x7ff8000000000000
)

func isNaN32Bits(b uint32) bool {
	return (b&0x7f800000) == 0x7f800000 && (b&0x007fffff) != 0
}

func isNaN64Bits(b uint64) bool {
	return (b&0x7ff0000000000000) == 0x7ff0000000000000 && (b&0x000fffffffffffff) != 0
}

type byteWriter struct {
	dst   []byte
	limit int64
}

func (w *byteWriter) canFit(n int64) bool {
	return n <= w.limit-int64(len(w.dst))
}

// writeType walks a byte type once, appending the canonical byte representation
// of the value at src[off:] to w.dst without exceeding w.limit (33.1).
func (w *byteWriter) writeType(typ *Type, src []byte, off int64) bool {
	switch typ.Kind {
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64:
		if !w.canFit(typ.Size) {
			return false
		}
		w.dst = append(w.dst, src[off:off+typ.Size]...)
		return true

	case TyF32:
		if !w.canFit(4) {
			return false
		}
		bits := binary.LittleEndian.Uint32(src[off : off+4])
		if isNaN32Bits(bits) {
			bits = canonNaN32
		}
		w.dst = binary.LittleEndian.AppendUint32(w.dst, bits)
		return true

	case TyF64:
		if !w.canFit(8) {
			return false
		}
		bits := binary.LittleEndian.Uint64(src[off : off+8])
		if isNaN64Bits(bits) {
			bits = canonNaN64
		}
		w.dst = binary.LittleEndian.AppendUint64(w.dst, bits)
		return true

	case TyBool:
		if !w.canFit(1) {
			return false
		}
		if src[off] != 0 {
			w.dst = append(w.dst, 1)
		} else {
			w.dst = append(w.dst, 0)
		}
		return true

	case TyDistinct:
		return w.writeType(typ.Base, src, off)

	case TyStruct:
		for _, f := range typ.Fields {
			if !w.writeType(f.Type, src, off+f.Offset) {
				return false
			}
		}
		return true

	case TyArray:
		if typ.Len == 0 {
			return true
		}
		if p := typ.Elem.Prim(); p.Kind == TyU8 || p.Kind == TyI8 {
			if !w.canFit(typ.Len) {
				return false
			}
			w.dst = append(w.dst, src[off:off+typ.Len]...)
			return true
		}
		elemSize := typ.Elem.Size
		for i := int64(0); i < typ.Len; i++ {
			if !w.writeType(typ.Elem, src, off+i*elemSize) {
				return false
			}
		}
		return true

	case TySoaArray:
		if typ.Len == 0 {
			return true
		}
		elem := typ.Elem
		l := elem.getSoaLayout()
		pad := elem.soaPadFor(l, alignRem(typ.Len))
		for i := int64(0); i < typ.Len; i++ {
			for fi, f := range elem.Fields {
				fOff := off + l.colOffset(pad, typ.Len, fi) + i*f.Type.Size
				if !w.writeType(f.Type, src, fOff) {
					return false
				}
			}
		}
		return true

	case TyUnion, TyOption, TyResult:
		if !w.canFit(4) {
			return false
		}
		tag := caseTag(typ, src[off:off+4])
		w.dst = binary.LittleEndian.AppendUint32(w.dst, uint32(tag))
		if pt := typ.Cases[tag].Payload; pt != nil {
			return w.writeType(pt, src, off+typ.PayloadOff)
		}
		return true

	case TyF32x4, TyF32x8:
		need := typ.Len * 4
		if !w.canFit(need) {
			return false
		}
		for i := int64(0); i < typ.Len; i++ {
			bits := binary.LittleEndian.Uint32(src[off+i*4 : off+i*4+4])
			if isNaN32Bits(bits) {
				bits = canonNaN32
			}
			w.dst = binary.LittleEndian.AppendUint32(w.dst, bits)
		}
		return true

	case TyI32x4, TyI32x8, TyU32x4, TyU32x8:
		if !w.canFit(typ.Size) {
			return false
		}
		w.dst = append(w.dst, src[off:off+typ.Size]...)
		return true

	case TyF64x4, TyF64x8:
		need := typ.Len * 8
		if !w.canFit(need) {
			return false
		}
		for i := int64(0); i < typ.Len; i++ {
			bits := binary.LittleEndian.Uint64(src[off+i*8 : off+i*8+8])
			if isNaN64Bits(bits) {
				bits = canonNaN64
			}
			w.dst = binary.LittleEndian.AppendUint64(w.dst, bits)
		}
		return true

	case TyBoolx4, TyBoolx8:
		if !w.canFit(typ.Len) {
			return false
		}
		for i := int64(0); i < typ.Len; i++ {
			if binary.LittleEndian.Uint32(src[off+i*4:off+i*4+4]) != 0 {
				w.dst = append(w.dst, 1)
			} else {
				w.dst = append(w.dst, 0)
			}
		}
		return true

	default:
		panic(fmt.Sprintf("unexpected byte type kind %d", typ.Kind))
	}
}

// readTypeBytes walks a byte type to decode a value from src[pos:] into
// dst[dstOff:] (33.1, 33.3). It never stops and never allocates.
func readTypeBytes(typ *Type, src []byte, pos int64, dst []byte, dstOff int64) (int64, bool) {
	switch typ.Kind {
	case TyI8, TyI16, TyI32, TyI64, TyU8, TyU16, TyU32, TyU64:
		if int64(len(src))-pos < typ.Size {
			return 0, false
		}
		copy(dst[dstOff:dstOff+typ.Size], src[pos:pos+typ.Size])
		return pos + typ.Size, true

	case TyF32:
		if int64(len(src))-pos < 4 {
			return 0, false
		}
		bits := binary.LittleEndian.Uint32(src[pos : pos+4])
		if isNaN32Bits(bits) && bits != canonNaN32 {
			return 0, false
		}
		binary.LittleEndian.PutUint32(dst[dstOff:dstOff+4], bits)
		return pos + 4, true

	case TyF64:
		if int64(len(src))-pos < 8 {
			return 0, false
		}
		bits := binary.LittleEndian.Uint64(src[pos : pos+8])
		if isNaN64Bits(bits) && bits != canonNaN64 {
			return 0, false
		}
		binary.LittleEndian.PutUint64(dst[dstOff:dstOff+8], bits)
		return pos + 8, true

	case TyBool:
		if int64(len(src))-pos < 1 {
			return 0, false
		}
		b := src[pos]
		if b != 0 && b != 1 {
			return 0, false
		}
		dst[dstOff] = b
		return pos + 1, true

	case TyDistinct:
		return readTypeBytes(typ.Base, src, pos, dst, dstOff)

	case TyStruct:
		for _, f := range typ.Fields {
			var ok bool
			pos, ok = readTypeBytes(f.Type, src, pos, dst, dstOff+f.Offset)
			if !ok {
				return 0, false
			}
		}
		return pos, true

	case TyArray:
		if typ.Len == 0 {
			return pos, true
		}
		if p := typ.Elem.Prim(); p.Kind == TyU8 || p.Kind == TyI8 {
			if int64(len(src))-pos < typ.Len {
				return 0, false
			}
			copy(dst[dstOff:dstOff+typ.Len], src[pos:pos+typ.Len])
			return pos + typ.Len, true
		}
		elemSize := typ.Elem.Size
		for i := int64(0); i < typ.Len; i++ {
			var ok bool
			pos, ok = readTypeBytes(typ.Elem, src, pos, dst, dstOff+i*elemSize)
			if !ok {
				return 0, false
			}
		}
		return pos, true

	case TySoaArray:
		if typ.Len == 0 {
			return pos, true
		}
		elem := typ.Elem
		l := elem.getSoaLayout()
		pad := elem.soaPadFor(l, alignRem(typ.Len))
		for i := int64(0); i < typ.Len; i++ {
			for fi, f := range elem.Fields {
				fOff := dstOff + l.colOffset(pad, typ.Len, fi) + i*f.Type.Size
				var ok bool
				pos, ok = readTypeBytes(f.Type, src, pos, dst, fOff)
				if !ok {
					return 0, false
				}
			}
		}
		return pos, true

	case TyUnion, TyOption, TyResult:
		if int64(len(src))-pos < 4 {
			return 0, false
		}
		tag := binary.LittleEndian.Uint32(src[pos : pos+4])
		if uint64(tag) >= uint64(len(typ.Cases)) {
			return 0, false
		}
		pos += 4
		binary.LittleEndian.PutUint32(dst[dstOff:dstOff+4], tag)
		if pt := typ.Cases[tag].Payload; pt != nil {
			var ok bool
			pos, ok = readTypeBytes(pt, src, pos, dst, dstOff+typ.PayloadOff)
			if !ok {
				return 0, false
			}
		}
		return pos, true

	case TyF32x4, TyF32x8:
		need := typ.Len * 4
		if int64(len(src))-pos < need {
			return 0, false
		}
		for i := int64(0); i < typ.Len; i++ {
			bits := binary.LittleEndian.Uint32(src[pos+i*4 : pos+i*4+4])
			if isNaN32Bits(bits) && bits != canonNaN32 {
				return 0, false
			}
			binary.LittleEndian.PutUint32(dst[dstOff+i*4:dstOff+i*4+4], bits)
		}
		return pos + need, true

	case TyI32x4, TyI32x8, TyU32x4, TyU32x8:
		if int64(len(src))-pos < typ.Size {
			return 0, false
		}
		copy(dst[dstOff:dstOff+typ.Size], src[pos:pos+typ.Size])
		return pos + typ.Size, true

	case TyF64x4, TyF64x8:
		need := typ.Len * 8
		if int64(len(src))-pos < need {
			return 0, false
		}
		for i := int64(0); i < typ.Len; i++ {
			bits := binary.LittleEndian.Uint64(src[pos+i*8 : pos+i*8+8])
			if isNaN64Bits(bits) && bits != canonNaN64 {
				return 0, false
			}
			binary.LittleEndian.PutUint64(dst[dstOff+i*8:dstOff+i*8+8], bits)
		}
		return pos + need, true

	case TyBoolx4, TyBoolx8:
		if int64(len(src))-pos < typ.Len {
			return 0, false
		}
		for i := int64(0); i < typ.Len; i++ {
			b := src[pos+i]
			if b != 0 && b != 1 {
				return 0, false
			}
			if b == 1 {
				binary.LittleEndian.PutUint32(dst[dstOff+i*4:dstOff+i*4+4], 0xffffffff)
			} else {
				binary.LittleEndian.PutUint32(dst[dstOff+i*4:dstOff+i*4+4], 0)
			}
		}
		return pos + typ.Len, true

	default:
		panic(fmt.Sprintf("unexpected byte type kind %d", typ.Kind))
	}
}

func appendBytes(lh *listHeader, vTyp *Type, vMem *memObj, vOff int64, pos Pos) {
	checkArena(lh.mem)
	checkArena(vMem)
	room := lh.capacity - lh.length
	if vTyp.Size <= room {
		// 33.1: a value never has more bytes than its type's size, so it is
		// guaranteed to fit; write directly in a single walk.
		start := lh.off + lh.length
		w := byteWriter{
			dst:   lh.mem.buf[start : start : start+room],
			limit: room,
		}
		if !w.writeType(vTyp, vMem.buf, vOff) {
			internalf("a value has more bytes than the size of its type")
		}
		lh.length += int64(len(w.dst))
		return
	}
	w := byteWriter{limit: room}
	if !w.writeType(vTyp, vMem.buf, vOff) {
		stopf("R0504", pos, "append_bytes to list without enough room")
	}
	if len(w.dst) > 0 {
		start := lh.off + lh.length
		copy(lh.mem.buf[start:start+int64(len(w.dst))], w.dst)
		lh.length += int64(len(w.dst))
	}
}

func readBytes(optTyp *Type, sv *sliceView, atMem *memObj, atOff int64) Value {
	checkArena(sv.mem)
	checkArena(atMem)
	p := int64(readVal(atMem.buf, atOff, TypeI64).u)
	if p < 0 || p > sv.length {
		return makeCase(optTyp, 0, Value{})
	}
	src := sv.mem.buf[sv.off : sv.off+sv.length]
	optBuf := make([]byte, optTyp.Size)
	endPos, ok := readTypeBytes(optTyp.Elem, src, p, optBuf, optTyp.PayloadOff)
	if !ok {
		clear(optBuf)
		return Value{ref: optBuf}
	}
	binary.LittleEndian.PutUint32(optBuf[:4], 1)
	writeVal(atMem.buf, atOff, TypeI64, Value{u: uint64(endPos)})
	return Value{ref: optBuf}
}
