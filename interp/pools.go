package interp

import (
	"encoding/binary"
	"math"
)

type poolSlot struct {
	gen  uint32
	row  uint32
	live bool
}

type poolObj struct {
	id        uint32
	mem       *memObj
	rowsOff   int64
	elemSize  int64
	elemType  *Type
	capacity  int64
	length    int64
	initGen   uint32
	lowGen    uint32
	freeStack []uint32
	slots     []poolSlot
	rowToSlot []uint32
}

type managedStructObj struct {
	typ    *Type
	mem    *memObj
	pools  []*poolObj    // indexed by field index; nil for non-pool fields
	lists  []*listHeader // indexed by field index; nil for non-list fields
	slices []*sliceView  // indexed by field index; nil for non-slice fields
}

func checkPool(p *poolObj) {
	if p == nil {
		internalf("access through uninitialized pool")
	}
	checkArena(p.mem)
}

func (ms *managedStructObj) poolCount() int {
	return len(ms.typ.poolFieldIdx)
}

func (ms *managedStructObj) poolAt(i int) *poolObj {
	return ms.pools[ms.typ.poolFieldIdx[i]]
}

func (ms *managedStructObj) listCount() int {
	return len(ms.typ.listFieldIdx)
}

func (ms *managedStructObj) listAt(i int) *listHeader {
	return ms.lists[ms.typ.listFieldIdx[i]]
}

func (ms *managedStructObj) sliceCount() int {
	return len(ms.typ.sliceFieldIdx)
}

func (ms *managedStructObj) sliceAt(i int) *sliceView {
	return ms.slices[ms.typ.sliceFieldIdx[i]]
}

func checkManagedStruct(ms *managedStructObj, visits *uint64) {
	if ms == nil {
		internalf("access through uninitialized managed struct")
	}
	for i := range ms.poolCount() {
		if visits != nil {
			*visits++
		}
		if p := ms.poolAt(i); p != nil {
			checkArena(p.mem)
		}
	}
	for i := range ms.listCount() {
		if visits != nil {
			*visits++
		}
		if lh := ms.listAt(i); lh != nil {
			checkArena(lh.mem)
		}
	}
	for i := range ms.sliceCount() {
		if visits != nil {
			*visits++
		}
		if sv := ms.sliceAt(i); sv != nil {
			checkArena(sv.mem)
		}
	}
}

func makeHandle(poolID, slot, gen uint32) Value {
	b := make([]byte, 12)
	binary.LittleEndian.PutUint32(b[0:4], poolID)
	binary.LittleEndian.PutUint32(b[4:8], slot)
	binary.LittleEndian.PutUint32(b[8:12], gen)
	return Value{ref: b}
}

func unpackHandle(v Value) (poolID, slot, gen uint32) {
	b := v.bytes()
	return binary.LittleEndian.Uint32(b[0:4]),
		binary.LittleEndian.Uint32(b[4:8]),
		binary.LittleEndian.Uint32(b[8:12])
}

func (ev *evaluator) allocPool(ar *arenaObj, n int64, elem *Type, pos Pos) *poolObj {
	starts, newUsed := ev.planArena(ar, n, "negative pool capacity", pos,
		arenaRange{align: 8, elem: 12},
		arenaRange{align: 8, elem: elem.Size},
	)
	if ev.poolsMade == math.MaxUint32 {
		stopf("R0507", pos, "no pool id left")
	}
	ar.used = newUsed
	ev.poolsMade++
	initGen := ev.initialSlotGen
	if initGen == 0 {
		initGen = 1
	}
	p := &poolObj{
		id:       ev.poolsMade,
		mem:      ar.mem,
		rowsOff:  starts[1],
		elemSize: elem.Size,
		elemType: elem,
		capacity: n,
		initGen:  initGen,
		lowGen:   initGen,
	}
	if n > 0 {
		ar.pools = appendWeak(ar.pools, p)
	}
	return p
}

// raiseLowGen updates p.lowGen to one more than the highest generation ever
// given by insert in this run (32.4, 32.7, 34.5).
func (p *poolObj) raiseLowGen() {
	low := p.lowGen
	for _, sl := range p.slots {
		g := sl.gen
		if sl.live && g < math.MaxUint32 {
			g++
		}
		if g > low {
			low = g
		}
	}
	p.lowGen = low
}

func copySliceReuse[T any](dst, src []T) []T {
	if len(src) == 0 {
		return dst[:0]
	}
	if cap(dst) < len(src) {
		dst = make([]T, len(src))
	} else {
		dst = dst[:len(src)]
	}
	copy(dst, src)
	return dst
}

// savedPoolMeta holds the saved state of one pool (32.4, 34.5). For Saves, row
// bytes live in the Saves arena buffer (rows is nil); for attempts, rows holds
// a copy of the live row bytes.
type savedPoolMeta struct {
	length    int64
	slots     []poolSlot
	rowToSlot []uint32
	freeStack []uint32
	rows      []byte
}

// save copies p's state into m (32.4, 34.5). If rowsDst is non-nil, live row
// bytes are written into rowsDst; otherwise they are copied into m.rows.
func (m *savedPoolMeta) save(p *poolObj, rowsDst []byte) {
	rowBytes := p.length * p.elemSize
	if rowsDst != nil {
		if rowBytes > 0 {
			copy(rowsDst[:rowBytes], p.mem.buf[p.rowsOff:p.rowsOff+rowBytes])
		}
	} else if rowBytes > 0 {
		m.rows = copyBytes(p.mem.buf[p.rowsOff : p.rowsOff+rowBytes])
	} else {
		m.rows = nil
	}
	m.length = p.length
	m.slots = copySliceReuse(m.slots, p.slots)
	m.rowToSlot = copySliceReuse(m.rowToSlot, p.rowToSlot)
	m.freeStack = copySliceReuse(m.freeStack, p.freeStack)
}

// restore updates p's lowest generation and restores p's state from m (32.4,
// 32.7, 34.5). If rowsSrc is non-nil, row bytes are read from rowsSrc;
// otherwise they are read from m.rows.
func (m *savedPoolMeta) restore(p *poolObj, rowsSrc []byte) {
	p.raiseLowGen()
	rowBytes := m.length * p.elemSize
	if rowBytes > 0 {
		if rowsSrc == nil {
			rowsSrc = m.rows
		}
		copy(p.mem.buf[p.rowsOff:p.rowsOff+rowBytes], rowsSrc[:rowBytes])
	}
	p.length = m.length
	p.slots = copySliceReuse(p.slots, m.slots)
	p.rowToSlot = copySliceReuse(p.rowToSlot, m.rowToSlot)
	p.freeStack = copySliceReuse(p.freeStack, m.freeStack)
}

// clone copies the tables for a place of a `Saves`. It leaves out rows, which
// such a place keeps in its arena; an attempt's own copy has them here.
func (m *savedPoolMeta) clone() savedPoolMeta {
	return savedPoolMeta{
		length:    m.length,
		slots:     append([]poolSlot(nil), m.slots...),
		rowToSlot: append([]uint32(nil), m.rowToSlot...),
		freeStack: append([]uint32(nil), m.freeStack...),
	}
}

func (p *poolObj) rowOff(row int64) int64 {
	return p.rowsOff + row*p.elemSize
}

func (p *poolObj) readRow(row int64) Value {
	return readVal(p.mem.buf, p.rowOff(row), p.elemType)
}

func (p *poolObj) writeRow(row int64, v Value) {
	writeVal(p.mem.buf, p.rowOff(row), p.elemType, v)
}

func (p *poolObj) moveRow(dst, src int64) {
	dstOff := p.rowOff(dst)
	srcOff := p.rowOff(src)
	copy(p.mem.buf[dstOff:dstOff+p.elemSize], p.mem.buf[srcOff:srcOff+p.elemSize])
}

func (p *poolObj) rowsSpan() (int64, int64) {
	return p.rowsOff, p.rowsOff + p.capacity*p.elemSize
}

func (p *poolObj) rowsSlice() *sliceView {
	return &sliceView{
		mem:      p.mem,
		off:      p.rowsOff,
		elemType: p.elemType,
		length:   p.length,
		owner:    p,
	}
}

func (p *poolObj) insert(v Value, pos Pos) Value {
	checkPool(p)
	if p.lowGen == math.MaxUint32 {
		stopf("R0506", pos, "pool generations exhausted")
	}
	row := p.length
	var sIdx uint32
	if n := len(p.freeStack); n > 0 {
		sIdx = p.freeStack[n-1]
		p.freeStack = p.freeStack[:n-1]
		if p.slots[sIdx].gen < p.lowGen {
			p.slots[sIdx].gen = p.lowGen
		}
		p.slots[sIdx].live = true
		p.slots[sIdx].row = uint32(row)
	} else if int64(len(p.slots)) < p.capacity {
		sIdx = uint32(len(p.slots))
		gen := p.initGen
		if gen < p.lowGen {
			gen = p.lowGen
		}
		p.slots = append(p.slots, poolSlot{
			gen:  gen,
			row:  uint32(row),
			live: true,
		})
	} else {
		stopf("R0506", pos, "insert into full pool")
	}
	p.writeRow(row, v)
	p.rowToSlot = append(p.rowToSlot, sIdx)
	p.length++
	return makeHandle(p.id, sIdx, p.slots[sIdx].gen)
}

// lookupHandle checks whether hv finds a live element in p (5.17, 10.10).
func (p *poolObj) lookupHandle(hv Value) (row int64, slot uint32, ok bool) {
	hid, hslot, hgen := unpackHandle(hv)
	if hid != p.id || uint64(hslot) >= uint64(len(p.slots)) || !p.slots[hslot].live || p.slots[hslot].gen != hgen {
		return 0, 0, false
	}
	return int64(p.slots[hslot].row), hslot, true
}

func (p *poolObj) remove(hv Value, optTyp *Type) Value {
	checkPool(p)
	row, hslot, ok := p.lookupHandle(hv)
	if !ok {
		return makeCase(optTyp, 0, Value{})
	}
	s := &p.slots[hslot]
	old := p.readRow(row)
	lastRow := p.length - 1
	if row != lastRow {
		p.moveRow(row, lastRow)
		movedSlot := p.rowToSlot[lastRow]
		p.rowToSlot[row] = movedSlot
		p.slots[movedSlot].row = uint32(row)
	}
	p.rowToSlot = p.rowToSlot[:lastRow]
	p.length--
	s.live = false
	s.gen++
	if s.gen != math.MaxUint32 {
		p.freeStack = append(p.freeStack, hslot)
	}
	return makeCase(optTyp, 1, old)
}
