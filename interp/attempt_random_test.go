package interp

import (
	"bytes"
	"fmt"
	"math"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// Plain full-copy reference model for World{a: Pool[i64], b: Pool[i64], tick: i64}
// and Saves[World] across nested attempts (32.4, 34.4, 34.5).

type modelHandle struct {
	poolID uint32
	slot   uint32
	gen    uint32
}

type modelSlot struct {
	gen  uint32
	row  int
	live bool
}

type modelPool struct {
	id        uint32
	cap       int
	initGen   uint32
	lowGen    uint32 // NOT part of copied state; only raised on restore or discarded attempt
	rows      []int64
	rowToSlot []int
	slots     []modelSlot
	freeStack []int
}

func newModelPool(id uint32, cap int, initGen uint32) *modelPool {
	return &modelPool{id: id, cap: cap, initGen: initGen, lowGen: initGen}
}

func (p *modelPool) cloneState() modelPool {
	return modelPool{
		id:        p.id,
		cap:       p.cap,
		initGen:   p.initGen,
		rows:      append([]int64(nil), p.rows...),
		rowToSlot: append([]int(nil), p.rowToSlot...),
		slots:     append([]modelSlot(nil), p.slots...),
		freeStack: append([]int(nil), p.freeStack...),
	}
}

func (p *modelPool) raiseLowGen() {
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

func (p *modelPool) restoreFrom(st modelPool) {
	p.raiseLowGen()
	p.rows = append([]int64(nil), st.rows...)
	p.rowToSlot = append([]int(nil), st.rowToSlot...)
	p.slots = append([]modelSlot(nil), st.slots...)
	p.freeStack = append([]int(nil), st.freeStack...)
}

func (p *modelPool) insert(v int64) (modelHandle, bool) {
	if p.lowGen == math.MaxUint32 {
		return modelHandle{}, false
	}
	row := len(p.rows)
	var sIdx int
	if n := len(p.freeStack); n > 0 {
		sIdx = p.freeStack[n-1]
		p.freeStack = p.freeStack[:n-1]
		if p.slots[sIdx].gen < p.lowGen {
			p.slots[sIdx].gen = p.lowGen
		}
		p.slots[sIdx].live = true
		p.slots[sIdx].row = row
	} else if len(p.slots) < p.cap {
		sIdx = len(p.slots)
		gen := p.initGen
		if gen < p.lowGen {
			gen = p.lowGen
		}
		p.slots = append(p.slots, modelSlot{gen: gen, row: row, live: true})
	} else {
		return modelHandle{}, false
	}
	p.rows = append(p.rows, v)
	p.rowToSlot = append(p.rowToSlot, sIdx)
	return modelHandle{poolID: p.id, slot: uint32(sIdx), gen: p.slots[sIdx].gen}, true
}

func (p *modelPool) lookup(h modelHandle) (int, int, bool) {
	if h.poolID != p.id || int(h.slot) >= len(p.slots) {
		return 0, 0, false
	}
	sl := p.slots[h.slot]
	if !sl.live || sl.gen != h.gen {
		return 0, 0, false
	}
	return sl.row, int(h.slot), true
}

func (p *modelPool) get(h modelHandle) (int64, bool) {
	row, _, ok := p.lookup(h)
	if !ok {
		return 0, false
	}
	return p.rows[row], true
}

func (p *modelPool) set(h modelHandle, v int64) (int64, bool) {
	row, _, ok := p.lookup(h)
	if !ok {
		return 0, false
	}
	old := p.rows[row]
	p.rows[row] = v
	return old, true
}

func (p *modelPool) remove(h modelHandle) (int64, bool) {
	row, sIdx, ok := p.lookup(h)
	if !ok {
		return 0, false
	}
	old := p.rows[row]
	last := len(p.rows) - 1
	if row != last {
		p.rows[row] = p.rows[last]
		movedSlot := p.rowToSlot[last]
		p.rowToSlot[row] = movedSlot
		p.slots[movedSlot].row = row
	}
	p.rows = p.rows[:last]
	p.rowToSlot = p.rowToSlot[:last]
	p.slots[sIdx].live = false
	p.slots[sIdx].gen++
	if p.slots[sIdx].gen != math.MaxUint32 {
		p.freeStack = append(p.freeStack, sIdx)
	}
	return old, true
}

type modelWorldSnap struct {
	a    modelPool
	b    modelPool
	tick int64
}

type modelWorld struct {
	a    *modelPool
	b    *modelPool
	tick int64
}

func (w *modelWorld) cloneState() modelWorldSnap {
	return modelWorldSnap{a: w.a.cloneState(), b: w.b.cloneState(), tick: w.tick}
}

func (w *modelWorld) restoreFrom(st modelWorldSnap) {
	w.a.restoreFrom(st.a)
	w.b.restoreFrom(st.b)
	w.tick = st.tick
}

type modelSaves struct {
	places [2]*modelWorldSnap
}

func (s *modelSaves) clone() modelSaves {
	var cp modelSaves
	for i := range s.places {
		if s.places[i] != nil {
			v := *s.places[i]
			v.a = s.places[i].a.cloneState()
			v.b = s.places[i].b.cloneState()
			cp.places[i] = &v
		}
	}
	return cp
}

// Operation tree for a generated Chidoli program and its model execution.
type rndOpKind int

const (
	opIns rndOpKind = iota
	opRem
	opSet
	opSave
	opRestore
	opTick
	opNestedAttempt
)

type rndEndKind int

const (
	endKeep rndEndKind = iota
	endErrHandle
	endNone
	endStop
)

type rndOp struct {
	kind    rndOpKind
	poolIdx int // 0 = a, 1 = b
	bankIdx int // 0..3 handle bank slot
	val     int64
	saveIdx int // 0..1
	subOps  []rndOp
	endKind rndEndKind
	endPool int // for endErrHandle: which pool's last handle to return in Err
	endBank int // where caller stores returned Err handle
	fnName  string
}

type rndModel struct {
	w     modelWorld
	sv    modelSaves
	bankA [4]*modelHandle
	bankB [4]*modelHandle
	out   strings.Builder
}

func (m *rndModel) pool(idx int) *modelPool {
	if idx == 0 {
		return m.w.a
	}
	return m.w.b
}

func (m *rndModel) bank(idx int) *[4]*modelHandle {
	if idx == 0 {
		return &m.bankA
	}
	return &m.bankB
}

// runAttempt executes ops inside an attempt on the plain full-copy model.
// Returns (stopCode, errHandle, errPool, returnedErr).
func (m *rndModel) runAttempt(ops []rndOp, endKind rndEndKind, endPool int) (stopCode int64, errH *modelHandle) {
	wSnap := m.w.cloneState()
	svSnap := m.sv.clone()
	bankASnap := m.bankA
	bankBSnap := m.bankB

	var lastA, lastB *modelHandle
	for _, op := range ops {
		switch op.kind {
		case opIns:
			h, ok := m.pool(op.poolIdx).insert(op.val)
			if !ok {
				m.w.restoreFrom(wSnap)
				m.sv = svSnap
				m.bankA = bankASnap
				m.bankB = bankBSnap
				return 506, nil
			}
			hc := h
			m.bank(op.poolIdx)[op.bankIdx] = &hc
			if op.poolIdx == 0 {
				lastA = &hc
			} else {
				lastB = &hc
			}
		case opRem:
			bk := m.bank(op.poolIdx)
			if bk[op.bankIdx] != nil {
				m.pool(op.poolIdx).remove(*bk[op.bankIdx])
			}
		case opSet:
			bk := m.bank(op.poolIdx)
			if bk[op.bankIdx] != nil {
				m.pool(op.poolIdx).set(*bk[op.bankIdx], op.val)
			}
		case opSave:
			snap := m.w.cloneState()
			m.sv.places[op.saveIdx] = &snap
		case opRestore:
			if m.sv.places[op.saveIdx] == nil {
				m.w.restoreFrom(wSnap)
				m.sv = svSnap
				m.bankA = bankASnap
				m.bankB = bankBSnap
				return 509, nil
			}
			m.w.restoreFrom(*m.sv.places[op.saveIdx])
		case opTick:
			m.w.tick += op.val
		case opNestedAttempt:
			sc, eh := m.runAttempt(op.subOps, op.endKind, op.endPool)
			fmt.Fprintf(&m.out, "S %d\n", sc)
			if eh != nil {
				hc := *eh
				m.bank(op.endPool)[op.endBank] = &hc
				if op.endPool == 0 {
					lastA = &hc
				} else {
					lastB = &hc
				}
			}
		}
	}

	switch endKind {
	case endKeep:
		return 0, nil
	case endErrHandle:
		var ret *modelHandle
		if endPool == 0 {
			ret = lastA
		} else {
			ret = lastB
		}
		m.w.restoreFrom(wSnap)
		m.sv = svSnap
		m.bankA = bankASnap
		m.bankB = bankBSnap
		return -1, ret
	case endNone:
		m.w.restoreFrom(wSnap)
		m.sv = svSnap
		m.bankA = bankASnap
		m.bankB = bankBSnap
		return -2, nil
	case endStop:
		m.w.restoreFrom(wSnap)
		m.sv = svSnap
		m.bankA = bankASnap
		m.bankB = bankBSnap
		return 301, nil
	default:
		panic("unexpected endKind")
	}
}

func genOps(rng *rand.Rand, depth int, fnCounter *int) []rndOp {
	n := 2 + rng.Intn(4)
	ops := make([]rndOp, 0, n)
	for i := 0; i < n; i++ {
		roll := rng.Intn(100)
		switch {
		case roll < 30:
			ops = append(ops, rndOp{
				kind:    opIns,
				poolIdx: rng.Intn(2),
				bankIdx: rng.Intn(4),
				val:     int64(1 + rng.Intn(90)),
			})
		case roll < 50:
			ops = append(ops, rndOp{
				kind:    opRem,
				poolIdx: rng.Intn(2),
				bankIdx: rng.Intn(4),
			})
		case roll < 62:
			ops = append(ops, rndOp{
				kind:    opSet,
				poolIdx: rng.Intn(2),
				bankIdx: rng.Intn(4),
				val:     int64(100 + rng.Intn(90)),
			})
		case roll < 72:
			ops = append(ops, rndOp{kind: opSave, saveIdx: rng.Intn(2)})
		case roll < 82:
			ops = append(ops, rndOp{kind: opRestore, saveIdx: rng.Intn(2)})
		case roll < 88 || depth >= 2:
			ops = append(ops, rndOp{kind: opTick, val: int64(1 + rng.Intn(5))})
		default:
			*fnCounter++
			id := *fnCounter
			ek := rndEndKind(rng.Intn(4))
			ops = append(ops, rndOp{
				kind:    opNestedAttempt,
				subOps:  genOps(rng, depth+1, fnCounter),
				endKind: ek,
				endPool: rng.Intn(2),
				endBank: rng.Intn(4),
				fnName:  fmt.Sprintf("step_%d", id),
			})
		}
	}
	return ops
}

func emitAttemptFn(b *strings.Builder, name string, ops []rndOp, endKind rndEndKind, endPool int) {
	// Emit nested callee functions first.
	for _, op := range ops {
		if op.kind == opNestedAttempt {
			emitAttemptFn(b, op.fnName, op.subOps, op.endKind, op.endPool)
		}
	}

	retType := "i64"
	switch endKind {
	case endErrHandle:
		retType = "Result[i64, Option[Handle[i64]]]"
	case endNone:
		retType = "Option[i64]"
	}
	fmt.Fprintf(b, "fn %s(w: mut World, sv: mut Saves[World], ba: mut [4]Option[Handle[i64]], bb: mut [4]Option[Handle[i64]]) -> %s {\n", name, retType)
	b.WriteString("    var last_a: Option[Handle[i64]] = None\n")
	b.WriteString("    var last_b: Option[Handle[i64]] = None\n")
	for i, op := range ops {
		pName := "w.a"
		bkName := "ba"
		lastName := "last_a"
		if op.poolIdx == 1 {
			pName = "w.b"
			bkName = "bb"
			lastName = "last_b"
		}
		switch op.kind {
		case opIns:
			fmt.Fprintf(b, "    let h_%d = insert(mut %s, %d)\n", i, pName, op.val)
			fmt.Fprintf(b, "    %s[%d] = Some(h_%d)\n", bkName, op.bankIdx, i)
			fmt.Fprintf(b, "    %s = Some(h_%d)\n", lastName, i)
		case opRem:
			fmt.Fprintf(b, "    match %s[%d] {\n", bkName, op.bankIdx)
			fmt.Fprintf(b, "        Some(h) {\n")
			fmt.Fprintf(b, "            let old = remove(mut %s, h)\n", pName)
			fmt.Fprintf(b, "        }\n")
			fmt.Fprintf(b, "        None {}\n")
			fmt.Fprintf(b, "    }\n")
		case opSet:
			fmt.Fprintf(b, "    match %s[%d] {\n", bkName, op.bankIdx)
			fmt.Fprintf(b, "        Some(h) {\n")
			fmt.Fprintf(b, "            let old = set(mut %s, h, %d)\n", pName, op.val)
			fmt.Fprintf(b, "        }\n")
			fmt.Fprintf(b, "        None {}\n")
			fmt.Fprintf(b, "    }\n")
		case opSave:
			fmt.Fprintf(b, "    save(mut sv, %d, w)\n", op.saveIdx)
		case opRestore:
			fmt.Fprintf(b, "    restore(mut w, sv, %d)\n", op.saveIdx)
		case opTick:
			fmt.Fprintf(b, "    w.tick += %d\n", op.val)
		case opNestedAttempt:
			emitAttemptCall(b, "    ", op)
		}
	}
	switch endKind {
	case endKeep:
		b.WriteString("    return 0\n")
	case endErrHandle:
		if endPool == 0 {
			b.WriteString("    return Err(last_a)\n")
		} else {
			b.WriteString("    return Err(last_b)\n")
		}
	case endNone:
		b.WriteString("    return None\n")
	case endStop:
		b.WriteString("    assert(false)\n")
		b.WriteString("    return 0\n")
	}
	b.WriteString("}\n\n")
}

func emitAttemptCall(b *strings.Builder, indent string, op rndOp) {
	bkName := "ba"
	lastName := "last_a"
	if op.endPool == 1 {
		bkName = "bb"
		lastName = "last_b"
	}
	fmt.Fprintf(b, "%sarena sub_%s(2048) {\n", indent, op.fnName)
	fmt.Fprintf(b, "%s    match attempt(mut sub_%s, %s(mut w, mut sv, mut ba, mut bb)) {\n", indent, op.fnName, op.fnName)
	switch op.endKind {
	case endKeep, endStop:
		fmt.Fprintf(b, "%s        Ok(v) {\n", indent)
		fmt.Fprintf(b, "%s            print(\"S 0\")\n", indent)
		fmt.Fprintf(b, "%s        }\n", indent)
	case endNone:
		fmt.Fprintf(b, "%s        Ok(v) {\n", indent)
		fmt.Fprintf(b, "%s            match v {\n", indent)
		fmt.Fprintf(b, "%s                None {\n", indent)
		fmt.Fprintf(b, "%s                    print(\"S -2\")\n", indent)
		fmt.Fprintf(b, "%s                }\n", indent)
		fmt.Fprintf(b, "%s                Some(got) {\n", indent)
		fmt.Fprintf(b, "%s                    assert(false)\n", indent)
		fmt.Fprintf(b, "%s                }\n", indent)
		fmt.Fprintf(b, "%s            }\n", indent)
		fmt.Fprintf(b, "%s        }\n", indent)
	case endErrHandle:
		fmt.Fprintf(b, "%s        Ok(res) {\n", indent)
		fmt.Fprintf(b, "%s            match res {\n", indent)
		fmt.Fprintf(b, "%s                Ok(v) {\n", indent)
		fmt.Fprintf(b, "%s                    print(\"S 0\")\n", indent)
		fmt.Fprintf(b, "%s                }\n", indent)
		fmt.Fprintf(b, "%s                Err(oh) {\n", indent)
		fmt.Fprintf(b, "%s                    print(\"S -1\")\n", indent)
		fmt.Fprintf(b, "%s                    match oh {\n", indent)
		fmt.Fprintf(b, "%s                        Some(h) {\n", indent)
		fmt.Fprintf(b, "%s                            %s[%d] = Some(h)\n", indent, bkName, op.endBank)
		if indent == "    " {
			fmt.Fprintf(b, "%s                            %s = Some(h)\n", indent, lastName)
		}
		fmt.Fprintf(b, "%s                        }\n", indent)
		fmt.Fprintf(b, "%s                        None {}\n", indent)
		fmt.Fprintf(b, "%s                    }\n", indent)
		fmt.Fprintf(b, "%s                }\n", indent)
		fmt.Fprintf(b, "%s            }\n", indent)
		fmt.Fprintf(b, "%s        }\n", indent)
	}
	fmt.Fprintf(b, "%s        Err(stop) {\n", indent)
	fmt.Fprintf(b, "%s            print_stop(stop.code)\n", indent)
	fmt.Fprintf(b, "%s        }\n", indent)
	fmt.Fprintf(b, "%s    }\n", indent)
	fmt.Fprintf(b, "%s}\n", indent)
}

func buildRandomProgram(rng *rand.Rand) (string, []rndOp) {
	fnCounter := 0
	nTop := 6
	topOps := make([]rndOp, 0, nTop)
	for i := 0; i < nTop; i++ {
		fnCounter++
		id := fnCounter
		topOps = append(topOps, rndOp{
			kind:    opNestedAttempt,
			subOps:  genOps(rng, 0, &fnCounter),
			endKind: rndEndKind(rng.Intn(4)),
			endPool: rng.Intn(2),
			endBank: rng.Intn(4),
			fnName:  fmt.Sprintf("top_%d", id),
		})
	}

	var b strings.Builder
	b.WriteString(`struct World {
    a: Pool[i64]
    b: Pool[i64]
    tick: i64
}

fn print_stop(code: i64) {
    if code == 301 {
        print("S 301")
    } else if code == 506 {
        print("S 506")
    } else if code == 509 {
        print("S 509")
    } else {
        print(code)
    }
}

fn dump_pool(p: ref Pool[i64], bk: ref [4]Option[Handle[i64]], p_idx: i64) {
    for i in 0..4 {
        match bk[i] {
            Some(h) {
                match get(p, h) {
                    Some(v) {
                        print(p_idx * 10000 + i * 1000 + v)
                    }
                    None {
                        print(p_idx * 10000 + i * 1000 - 2)
                    }
                }
            }
            None {
                print(p_idx * 10000 + i * 1000 - 1)
            }
        }
    }
    for i in 0..4 {
        for j in (i + 1)..4 {
            match bk[i] {
                Some(hi) {
                    match bk[j] {
                        Some(hj) {
                            let eq = select(hi == hj, 1, 0)
                            print(p_idx * 100000 + i * 1000 + j * 10 + eq)
                        }
                        None {}
                    }
                }
                None {}
            }
        }
    }
}

fn dump_state(w: ref World, ba: ref [4]Option[Handle[i64]], bb: ref [4]Option[Handle[i64]]) {
    print(w.tick)
    print(w.a.rows.len)
    for i in 0..w.a.rows.len {
        print(w.a.rows[i])
    }
    print(w.b.rows.len)
    for i in 0..w.b.rows.len {
        print(w.b.rows[i])
    }
    dump_pool(w.a, ba, 0)
    dump_pool(w.b, bb, 1)
}

`)
	for _, op := range topOps {
		emitAttemptFn(&b, op.fnName, op.subOps, op.endKind, op.endPool)
	}
	b.WriteString(`fn main() {
    arena storage(4096) {
        var w = World{
            a: alloc_pool(mut storage, 3),
            b: alloc_pool(mut storage, 3),
            tick: 0,
        }
        var sv: Saves[World] = alloc_saves(mut storage, w, 2)
        var ba: [4]Option[Handle[i64]] = zeroed()
        var bb: [4]Option[Handle[i64]] = zeroed()
`)
	for _, op := range topOps {
		emitAttemptCall(&b, "        ", op)
		b.WriteString("        dump_state(w, ba, bb)\n")
	}
	b.WriteString("    }\n}\n")
	return b.String(), topOps
}

func runModelProgram(topOps []rndOp, startSlotGen uint32) string {
	m := &rndModel{
		w: modelWorld{
			a: newModelPool(1, 3, startSlotGen),
			b: newModelPool(2, 3, startSlotGen),
		},
	}
	for _, op := range topOps {
		sc, eh := m.runAttempt(op.subOps, op.endKind, op.endPool)
		fmt.Fprintf(&m.out, "S %d\n", sc)
		if eh != nil {
			hc := *eh
			m.bank(op.endPool)[op.endBank] = &hc
		}
		// Emit state in the same format as dump_state.
		fmt.Fprintf(&m.out, "%d\n%d\n", m.w.tick, len(m.w.a.rows))
		for _, v := range m.w.a.rows {
			fmt.Fprintf(&m.out, "%d\n", v)
		}
		fmt.Fprintf(&m.out, "%d\n", len(m.w.b.rows))
		for _, v := range m.w.b.rows {
			fmt.Fprintf(&m.out, "%d\n", v)
		}
		for pIdx := 0; pIdx < 2; pIdx++ {
			p := m.pool(pIdx)
			bk := m.bank(pIdx)
			for i := 0; i < 4; i++ {
				if bk[i] == nil {
					fmt.Fprintf(&m.out, "%d\n", pIdx*10000+i*1000-1)
				} else if v, ok := p.get(*bk[i]); ok {
					fmt.Fprintf(&m.out, "%d\n", pIdx*10000+i*1000+int(v))
				} else {
					fmt.Fprintf(&m.out, "%d\n", pIdx*10000+i*1000-2)
				}
			}
			for i := 0; i < 4; i++ {
				for j := i + 1; j < 4; j++ {
					if bk[i] != nil && bk[j] != nil {
						eq := 0
						if *bk[i] == *bk[j] {
							eq = 1
						}
						fmt.Fprintf(&m.out, "%d\n", pIdx*100000+i*1000+j*10+eq)
					}
				}
			}
		}
	}
	return m.out.String()
}

// TestRandomAttemptModel runs random programs with two pools, saves, and nested
// attempts up to depth 3, comparing the interpreter against a plain full-copy
// Go model. Half the runs start pool generations close to MaxUint32 (32.4, 34.5).
func TestRandomAttemptModel(t *testing.T) {
	var seed int64 = 20260340
	if env := os.Getenv("CHIDOLI_RANDOM_SEED"); env != "" {
		v, err := strconv.ParseInt(env, 10, 64)
		if err != nil {
			t.Fatalf("invalid CHIDOLI_RANDOM_SEED=%q: %v", env, err)
		}
		seed = v
	}
	t.Logf("seed=%d", seed)
	rng := rand.New(rand.NewSource(seed))

	const trials = 200
	for trial := 0; trial < trials; trial++ {
		var startGen uint32 = 1
		if trial >= trials/2 {
			startGen = math.MaxUint32 - uint32(2+rng.Intn(6))
		}
		src, topOps := buildRandomProgram(rng)
		want := runModelProgram(topOps, startGen)

		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("trial %d: Lex: %v\n%s", trial, err, src)
		}
		prog, err := Parse(toks)
		if err != nil {
			t.Fatalf("trial %d: Parse: %v\n%s", trial, err, src)
		}
		cp, err := Check(prog)
		if err != nil {
			t.Fatalf("trial %d: Check: %v\n%s", trial, err, src)
		}
		var out bytes.Buffer
		stop, _ := runWithPoolState(cp, RunOptions{
			VirtualClock: true,
			WriteLine: func(b []byte) error {
				out.Write(b)
				return nil
			},
		}, 0, startGen)
		if stop != nil {
			t.Fatalf("trial %d (seed=%d, startGen=%d): unexpected stop %+v\nsource:\n%s",
				trial, seed, startGen, stop, src)
		}
		if out.String() != want {
			t.Fatalf("trial %d (seed=%d, startGen=%d): output mismatch\ngot:\n%s\nwant:\n%s\nsource:\n%s",
				trial, seed, startGen, out.String(), want, src)
		}
	}
}
