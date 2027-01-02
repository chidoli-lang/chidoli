package interp

import (
	"encoding/binary"
	"fmt"
	"os"
)

// PartStackBudget is the per-part stack budget (1 MiB, 39.6, 39.7).
const PartStackBudget int64 = 1024 * 1024

var getenvParts = func() string { return os.Getenv("CHIDOLI_PARTS") }

// parallelPlan holds the lowered execution plan for one parallel statement.
type parallelPlan struct {
	pos           Pos
	partFrameCost int64
	indexSlot     int
	startSlot     int
	lenSlot       int
	numFixed      int
	partCode      []instr
}

func findIdentPos(e Expr, name string) (Pos, bool) {
	if e == nil {
		return Pos{}, false
	}
	switch x := e.(type) {
	case *IdentExpr:
		if x.Module == "" && x.Name == name {
			return x.Pos, true
		}
		return Pos{}, false
	case *ParenExpr:
		return findIdentPos(x.Inner, name)
	case *UnaryExpr:
		return findIdentPos(x.Operand, name)
	case *BinaryExpr:
		if pos, ok := findIdentPos(x.Left, name); ok {
			return pos, true
		}
		return findIdentPos(x.Right, name)
	case *FieldExpr:
		return findIdentPos(x.Base, name)
	case *IndexExpr:
		if pos, ok := findIdentPos(x.Base, name); ok {
			return pos, true
		}
		return findIdentPos(x.Index, name)
	case *StructLitExpr:
		for _, f := range x.Fields {
			if pos, ok := findIdentPos(f.Value, name); ok {
				return pos, true
			}
		}
		return Pos{}, false
	case *ArrayLitExpr:
		for _, el := range x.Elems {
			if pos, ok := findIdentPos(el, name); ok {
				return pos, true
			}
		}
		return Pos{}, false
	case *CaseValueExpr:
		for _, a := range x.Args {
			if pos, ok := findIdentPos(a, name); ok {
				return pos, true
			}
		}
		return Pos{}, false
	case *CallExpr:
		for _, a := range x.Args {
			if pos, ok := findIdentPos(a, name); ok {
				return pos, true
			}
		}
		return Pos{}, false
	case *QuestionExpr:
		return findIdentPos(x.Operand, name)
	case *MoveExpr:
		if x.Name == name {
			return x.NamePos, true
		}
		return Pos{}, false
	case *IntLitExpr, *FloatLitExpr, *BoolLitExpr, *StringLitExpr, *ByteLitExpr:
		return Pos{}, false
	default:
		panic(fmt.Sprintf("unexpected Expr: %T", e))
	}
}

// partNameExpr reports whether e is the name of the part alone, possibly in
// parentheses.
func (c *checker) partNameExpr(e Expr) (*IdentExpr, bool) {
	id, ok := unparen(e).(*IdentExpr)
	if !ok || id.Module != "" {
		return nil, false
	}
	lv, ok := c.lookupLocal(id.Name)
	return id, ok && lv.typ.Kind == TyPart
}

// isPieceExpr reports whether e is a piece x[part] as a whole argument (39.3).
func isPieceExpr(e Expr) bool {
	x, ok := unparen(e).(*IndexExpr)
	return ok && x.IsPartPiece
}

func (c *checker) checkParallelStmt(s *ParallelStmt) {
	for _, e := range []Expr{s.N, s.Size} {
		if t := c.checkExpr(e, TypeI64); t != nil && !t.Equal(TypeI64) || c.isLiteralExpr(e) && hasFloatLit(e) {
			pos := exprPos(e)
			failf("E4001: parts needs i64 at %d:%d", pos.Line, pos.Col)
		}
	}

	// 39.2: the name of the part is no function.
	if s.Call.Module == "" && s.Call.Name == s.PartName {
		failf("E4042: invalid use of part name at %d:%d", s.Call.NamePos.Line, s.Call.NamePos.Col)
	}
	// 39.2: the function must be a user function of the program.
	if s.Call.Module == "" && PrimitiveType(s.Call.Name) != nil {
		failf("E4041: parallel cannot call conversion %q at %d:%d", s.Call.Name, s.Call.NamePos.Line, s.Call.NamePos.Col)
	}
	m := c.lookupMod(s.Call.Module, s.Call.NamePos)
	if _, ok := m.distincts[s.Call.Name]; ok {
		failf("E4041: parallel cannot call conversion %q at %d:%d", s.Call.Name, s.Call.NamePos.Line, s.Call.NamePos.Col)
	}
	if _, ok := m.externs[s.Call.Name]; ok {
		failf("E4041: parallel cannot call external function %q at %d:%d", s.Call.Name, s.Call.NamePos.Line, s.Call.NamePos.Col)
	}
	if _, ok := m.funcs[s.Call.Name]; !ok {
		if s.Call.Module == "" {
			if _, isBuiltin := builtinByName[s.Call.Name]; isBuiltin {
				failf("E4041: parallel cannot call built-in %q at %d:%d", s.Call.Name, s.Call.NamePos.Line, s.Call.NamePos.Col)
			}
		}
		failf("E3001: undefined function %q at %d:%d", s.Call.Name, s.Call.NamePos.Line, s.Call.NamePos.Col)
	}

	// 39.2: the part name is a local name visible in the block only.
	c.pushScope()
	s.PartIndexSlot = c.curFn.NumScalars
	s.PartStartSlot = c.curFn.NumScalars + 1
	s.PartLenSlot = c.curFn.NumScalars + 2
	c.curFn.NumScalars += 3
	c.scopes[len(c.scopes)-1][s.PartName] = localVar{
		slot:     s.PartIndexSlot,
		isScalar: true,
		typ:      TypePart,
	}

	// 39.3: classify whole-argument pieces x[part] and elements x[part.index].
	s.ArgKinds = make([]parallelArgKind, len(s.Call.Args))
	s.ArgBases = make([]Expr, len(s.Call.Args))
	s.ArgLBrackets = make([]Pos, len(s.Call.Args))
	for i, arg := range s.Call.Args {
		inner := unparen(arg)
		idx, ok := inner.(*IndexExpr)
		if !ok {
			continue
		}
		idxInner := unparen(idx.Index)
		if id, ok := idxInner.(*IdentExpr); ok && id.Module == "" && id.Name == s.PartName {
			if badPos, found := findIdentPos(idx.Base, s.PartName); found {
				failf("E4042: part name cannot stand in piece base at %d:%d", badPos.Line, badPos.Col)
			}
			if !isSyntacticPlace(idx.Base) {
				failf("E4042: piece base must be a place at %d:%d", id.Pos.Line, id.Pos.Col)
			}
			idx.IsPartPiece = true
			s.ArgKinds[i] = pArgPiece
			s.ArgBases[i] = idx.Base
			s.ArgLBrackets[i] = idx.LBracket
			continue
		}
		if fe, ok := idxInner.(*FieldExpr); ok && fe.Field == "index" {
			if id, ok := unparen(fe.Base).(*IdentExpr); ok && id.Module == "" && id.Name == s.PartName {
				if isSyntacticPlace(idx.Base) {
					if _, found := findIdentPos(idx.Base, s.PartName); !found {
						s.ArgKinds[i] = pArgElement
						s.ArgBases[i] = idx.Base
						s.ArgLBrackets[i] = idx.LBracket
					}
				}
			}
		}
	}

	prevParallel := c.curParallel
	c.curParallel = s
	retTyp := c.checkCall(s.Call, nil)
	c.curParallel = prevParallel
	c.popScope()

	if retTyp != nil {
		failf("E4017: parallel function must not have a result at %d:%d", s.Call.NamePos.Line, s.Call.NamePos.Col)
	}
	for i := range s.Call.Args {
		mode := s.Call.Fn.Params[i].Mode
		pt := s.Call.Fn.ParamTypes[i]
		if s.Call.ArgMut[i] && s.ArgKinds[i] == pArgNormal {
			failf("E5020: mut argument in parallel must be a piece or element at %d:%d", s.Call.ArgMutPos[i].Line, s.Call.ArgMutPos[i].Col)
		}
		if s.ArgKinds[i] == pArgPiece {
			if (mode != ModeRef && mode != ModeMut) || pt.Kind != TySlice {
				pos := exprPos(s.Call.Args[i])
				failf("E4001: piece argument requires ref or mut slice parameter at %d:%d", pos.Line, pos.Col)
			}
			if !s.Call.Args[i].GetType().Elem.Equal(pt.Elem) {
				pos := exprPos(s.Call.Args[i])
				failf("E4001: piece element type mismatch at %d:%d", pos.Line, pos.Col)
			}
			if s.ArgBases[i].GetType().Kind == TyMapKeys && mode == ModeMut {
				pos := exprPos(s.Call.Args[i])
				failf("E5003: map keys cannot be mutated at %d:%d", pos.Line, pos.Col)
			}
		}
		if s.ArgKinds[i] == pArgElement {
			bt := s.ArgBases[i].GetType()
			// 21.4: an element of a soa array or slice is no single piece of memory.
			if mode != ModeNone && (bt.Kind == TySoaArray || bt.Kind == TySoaSlice) {
				pos := exprPos(s.Call.Args[i])
				failf("E5012: element of a soa array cannot be borrowed at %d:%d", pos.Line, pos.Col)
			}
		}
		if s.ArgKinds[i] == pArgElement && mode == ModeMut {
			bt := s.ArgBases[i].GetType()
			pos := exprPos(s.Call.Args[i])
			if bt.IsLanesOrMask() {
				failf("E5008: lane is not a place at %d:%d", pos.Line, pos.Col)
			}
			if bt.Kind == TyMapKeys || bt.Kind == TyStr {
				failf("E5003: cannot mutate read-only element at %d:%d", pos.Line, pos.Col)
			}
		}
	}
	s.PartFrameCost = computeParallelPartCost(s, &c.stats.placeVisits)
}

// parallelOuterCost computes what a parallel statement adds to the cost of the
// function around it (39.7).
func parallelOuterCost(s *ParallelStmt, placeVisits *uint64) int64 {
	cost := int64(256) + exprCost(s.N, false, placeVisits) + exprCost(s.Size, false, placeVisits)
	for i, arg := range s.Call.Args {
		switch s.ArgKinds[i] {
		case pArgPiece, pArgElement:
			cost += 16 + parallelBaseCost(s.ArgBases[i], placeVisits)
		case pArgNormal:
			cost += countParallelLocals(arg, s.PartName) * 8
		}
	}
	return cost
}

// parallelBaseCost counts the indices in the x of a piece or element, plus 8
// for its root local name outside of those indices (39.7).
func parallelBaseCost(e Expr, placeVisits *uint64) int64 {
	var cost int64
	cur := e
	for {
		switch x := cur.(type) {
		case *ParenExpr:
			cur = x.Inner
		case *FieldExpr:
			cur = x.Base
		case *IndexExpr:
			cost += exprCost(x.Index, false, placeVisits)
			cur = x.Base
		case *IdentExpr:
			if !x.IsGlobal {
				cost += 8
			}
			return cost
		default:
			panic(fmt.Sprintf("unexpected piece/element base Expr: %T", cur))
		}
	}
}

func countParallelLocals(e Expr, partName string) int64 {
	if e == nil {
		return 0
	}
	switch x := e.(type) {
	case *IdentExpr:
		if !x.IsGlobal && x.Name != partName {
			return 1
		}
		return 0
	case *ParenExpr:
		return countParallelLocals(x.Inner, partName)
	case *UnaryExpr:
		return countParallelLocals(x.Operand, partName)
	case *BinaryExpr:
		return countParallelLocals(x.Left, partName) + countParallelLocals(x.Right, partName)
	case *FieldExpr:
		return countParallelLocals(x.Base, partName)
	case *IndexExpr:
		return countParallelLocals(x.Base, partName) + countParallelLocals(x.Index, partName)
	case *StructLitExpr:
		var n int64
		for _, f := range x.Fields {
			n += countParallelLocals(f.Value, partName)
		}
		return n
	case *ArrayLitExpr:
		var n int64
		for _, el := range x.Elems {
			n += countParallelLocals(el, partName)
		}
		return n
	case *CaseValueExpr:
		var n int64
		for _, a := range x.Args {
			n += countParallelLocals(a, partName)
		}
		return n
	case *IntLitExpr, *FloatLitExpr, *BoolLitExpr, *StringLitExpr, *ByteLitExpr:
		return 0
	default:
		panic(fmt.Sprintf("unexpected parallel arg Expr: %T", e))
	}
}

// computeParallelPartCost computes the cost of the frame of a part (39.7).
func computeParallelPartCost(s *ParallelStmt, placeVisits *uint64) int64 {
	cost := int64(256 + 24)
	for i, arg := range s.Call.Args {
		m := callArgMode(s.Call, i)
		switch s.ArgKinds[i] {
		case pArgPiece:
			cost += 16
		case pArgElement:
			switch m {
			case argValue:
				if arg.GetType() != nil {
					cost += arg.GetType().Size
				}
			case argMut, argRef:
				cost += 16
				if !isPlace(arg, placeVisits) && arg.GetType() != nil {
					cost += arg.GetType().Size
				}
			default:
				panic(fmt.Sprintf("unexpected argMode: %d", m))
			}
		case pArgNormal:
			switch m {
			case argValue:
				cost += exprCost(arg, false, placeVisits)
			case argPlaceRead:
				cost += exprCost(arg, true, placeVisits)
			case argMut, argRef:
				cost += 16 + exprCost(arg, isPlace(arg, placeVisits), placeVisits)
			default:
				panic(fmt.Sprintf("unexpected argMode: %d", m))
			}
		}
	}
	return cost
}

func (l *lowerer) lowerParallelStmt(s *ParallelStmt) {
	// Step 1 (39.6): evaluate n, then size, then check range.
	l.lowerExpr(s.N)
	l.lowerExpr(s.Size)
	l.emit(instr{op: opParallelRange, extra: &instrExtra{pos: s.PartsPos}})

	// Step 2 (39.6): evaluate and check each piece and element base from left to right.
	fixedIdxByArg := make([]int, len(s.Call.Args))
	numFixed := 0
	for i, kind := range s.ArgKinds {
		if kind == pArgPiece || kind == pArgElement {
			fixedIdxByArg[i] = numFixed
			numFixed++
			l.lowerPlace(s.ArgBases[i])
			l.emit(instr{
				op:    opParallelCheckBase,
				flag:  kind == pArgPiece,
				extra: &instrExtra{pos: s.ArgLBrackets[i]},
			})
		}
	}

	// Build the mini-bytecode executed for each part: evaluate args left-to-right, then call.
	pl := lowerer{
		fn:          l.fn,
		item:        noItem,
		placeVisits: l.placeVisits,
		floatParses: l.floatParses,
		floatCache:  l.floatCache,
	}
	params, paramTypes := callSignature(s.Call)
	borrows := 0
	for i, arg := range s.Call.Args {
		mode := params[i].Mode
		pt := paramTypes[i]
		switch s.ArgKinds[i] {
		case pArgPiece:
			pl.emit(instr{
				op:    opPushParallelPiece,
				arg:   fixedIdxByArg[i],
				flag:  mode == ModeMut,
				typ:   pt,
				extra: &instrExtra{name: s.Call.Name},
			})
			borrows++
		case pArgElement:
			am := paramArgMode(mode)
			pl.emit(instr{
				op:    opPushParallelElem,
				arg:   fixedIdxByArg[i],
				arg2:  int(am),
				flag:  mode == ModeMut,
				typ:   pt,
				extra: &instrExtra{name: s.Call.Name},
			})
			if am != argValue && !s.ArgBases[i].GetType().IsLanesOrMask() {
				borrows++
			}
		case pArgNormal:
			if paramArgMode(mode) == argValue {
				pl.lowerExpr(arg)
				if pt.storage() != storeScalar {
					pl.emit(instr{op: opPushArgVal, typ: pt})
				}
			} else if isPlace(arg, pl.placeVisits) {
				pl.lowerPlace(arg)
				pl.emit(instr{op: opPushArgBorrow, typ: pt, flag: mode == ModeMut, extra: &instrExtra{name: s.Call.Name}})
				borrows++
			} else {
				pl.lowerExpr(arg)
				pl.emit(instr{op: opPushArgRefVal, typ: pt, extra: &instrExtra{typ2: arg.GetType()}})
			}
		}
	}
	pl.emit(instr{op: opCallUser, arg: borrows, extra: &instrExtra{fn: s.Call.Fn, pos: s.Call.NamePos}})
	pl.emit(instr{op: opParallelPartDone})

	l.emit(instr{
		op: opParallelRun,
		extra: &instrExtra{
			parallel: &parallelPlan{
				pos:           s.Pos,
				partFrameCost: s.PartFrameCost,
				indexSlot:     s.PartIndexSlot,
				startSlot:     s.PartStartSlot,
				lenSlot:       s.PartLenSlot,
				numFixed:      numFixed,
				partCode:      pl.code,
			},
		},
	})
}

func (ev *evaluator) checkParallelBasePlace(p placeRef, isPiece bool, n, numParts int64, lbr Pos) {
	var length int64
	switch p.typ.Kind {
	case TyArray, TySoaArray:
		p.checkBytePlace("access to", true)
		length = p.typ.Len
	case TySlice:
		checkRef(TySlice, p.ref)
		length = p.ref.(*sliceView).length
	case TySoaSlice:
		checkRef(TySoaSlice, p.ref)
		length = p.ref.(*soaSliceView).length
	case TyList:
		checkRef(TyList, p.ref)
		length = p.ref.(*listHeader).length
	case TyPoolRows:
		checkRef(TyPoolRows, p.ref)
		length = p.ref.(*poolObj).length
	case TyMapKeys, TyMapValues:
		checkRef(p.typ.Kind, p.ref)
		length = p.ref.(*mapObj).length
	case TyStr:
		checkRef(TyStr, p.ref)
		length = p.ref.(*strView).length
	case TySoaColumn:
		if soaSV, ok := p.ref.(*soaSliceView); ok {
			checkRef(TySoaSlice, soaSV)
		} else {
			p.checkBytePlace("access to", true)
		}
		length = p.soaLen
	case TyF32x4, TyF32x8, TyI32x4, TyI32x8, TyU32x4, TyU32x8, TyF64x4, TyF64x8, TyBoolx4, TyBoolx8:
		p.checkBytePlace("access to", true)
		length = p.typ.Len
	default:
		internalf("unexpected parallel base type kind %d", p.typ.Kind)
	}
	if isPiece {
		if length != n {
			stopf("R0511", lbr, "piece length does not match parallel range")
		}
	} else {
		if length < numParts {
			stopf("R0511", lbr, "element base is shorter than number of parts")
		}
	}
}

// pushParallelPiece passes the piece of a fixed place (39.3). The borrow is that
// of the whole place: another part may be writing anywhere in it (39.4).
func (ev *evaluator) pushParallelPiece(ins instr) {
	whole, rec := ev.makeBorrow(ev.parallelFixed[ins.arg], ins.typ, ins.flag)
	sv := *whole.ref.(*sliceView)
	sv.off += ev.parallelStart * sv.elemType.Size
	sv.length = ev.parallelLen
	sv.owner = nil
	ev.pushPendingBorrow(rec, ins.extra.name)
	ev.pushArg(localSlot{ref: &sv, readOnly: whole.readOnly})
}

func (ev *evaluator) pushParallelElem(ins instr) {
	base := ev.parallelFixed[ins.arg]
	k := ev.parallelIndex
	am := argMode(ins.arg2)
	isMut := ins.flag

	if base.typ.IsLanesOrMask() {
		var v Value
		if base.typ.IsMask() {
			v = boolVal(binary.LittleEndian.Uint32(base.mem.buf[base.off+k*4:]) != 0)
		} else {
			v = readVal(base.mem.buf, base.off+k*base.typ.Elem.Size, base.typ.Elem)
		}
		if am == argValue {
			ev.pushOp(v)
		} else if am == argRef {
			ev.pushArg(ev.newValueSlot(ins.typ, v))
		} else {
			internalf("cannot borrow lane element as mut")
		}
		return
	}

	var elem placeRef
	switch base.typ.Kind {
	case TyArray:
		elem = placeRef{mem: base.mem, off: base.off + k*base.typ.Elem.Size, typ: base.typ.Elem, bound: base.bound, readOnly: base.readOnly}
	case TySlice:
		sv := base.ref.(*sliceView)
		elem = placeRef{mem: sv.mem, off: sv.off + k*sv.elemType.Size, typ: base.typ.Elem, readOnly: base.readOnly || sv.readOnly}
	case TySoaArray:
		elem = placeRef{mem: base.mem, off: base.off, typ: base.typ.Elem, bound: base.bound, soaLen: base.typ.Len, soaIndex: k}
	case TySoaSlice:
		sv := base.ref.(*soaSliceView)
		elem = placeRef{mem: sv.mem, off: sv.off, typ: base.typ.Elem, soaLen: sv.length, soaIndex: k}
	case TyList:
		lh := base.ref.(*listHeader)
		elem = placeRef{mem: lh.mem, off: lh.off + k*lh.elemType.Size, typ: base.typ.Elem, bound: placeBound{owner: lh, index: k}}
	case TyPoolRows:
		pool := base.ref.(*poolObj)
		elem = placeRef{mem: pool.mem, off: pool.rowOff(k), typ: base.typ.Elem, bound: placeBound{owner: pool, index: k}}
	case TyMapKeys:
		m := base.ref.(*mapObj)
		elem = placeRef{mem: m.mem, off: m.keyOff(k), typ: m.keyType, bound: placeBound{owner: m, index: k, version: m.version}, readOnly: true}
	case TyMapValues:
		m := base.ref.(*mapObj)
		elem = placeRef{mem: m.mem, off: m.valOff(k), typ: m.valType, bound: placeBound{owner: m, index: k, version: m.version}, readOnly: base.readOnly}
	case TyStr:
		sv := base.ref.(*strView)
		elem = placeRef{mem: sv.mem, off: sv.off + k, typ: TypeU8, readOnly: true}
	default:
		internalf("unexpected parallel element base type kind %d", base.typ.Kind)
	}

	if am == argValue {
		ev.checkPlace(elem, "access to", true)
		var v Value
		if elem.soaLen > 0 {
			v = readSoaElem(elem.mem.buf, elem.off, elem.typ, elem.soaLen, elem.soaIndex)
		} else {
			v = readVal(elem.mem.buf, elem.off, elem.typ)
		}
		if ins.typ.storage() == storeScalar {
			ev.pushOp(v)
		} else {
			ev.pushArg(ev.newValueSlot(ins.typ, v))
		}
		return
	}

	if !elem.readOnly && elem.typ.Kind == TyStruct && elem.typ.IsManagedStruct && ins.typ.Kind == TyStruct && ev.sameType(elem.typ, ins.typ) {
		ms, _ := elem.ref.(*managedStructObj)
		if ms == nil {
			internalf("access through uninitialized managed struct")
		}
		ev.checkRefType(ins.typ, elem.ref)
		ev.pushManagedStructBorrow(managedStructBorrowRec(ms, isMut), ins.extra.name)
		ev.pushArg(localSlot{ref: ms})
		return
	}
	slot, rec := ev.makeBorrow(elem, ins.typ, isMut)
	if isMut {
		// Another part may be writing to any other element (39.4).
		_, rec = ev.makeBorrow(base, NewSliceType(base.typ.Elem), true)
	}
	ev.pushPendingBorrow(rec, ins.extra.name)
	ev.pushArg(slot)
}

func isFatalParallelStop(se *StopError) bool {
	return se.IsMemErr || se.IsWriteErr || se.IsReadErr || se.IsExtern || se.IsInternal ||
		se.Code == "R0601" || se.Code == "R0602"
}

func (ev *evaluator) runParallel(plan *parallelPlan) {
	numParts := int64(ev.popOp().u)
	size := int64(ev.popOp().u)
	n := int64(ev.popOp().u)

	var fixed []placeRef
	if plan.numFixed > 0 {
		fixed = make([]placeRef, plan.numFixed)
		for i := plan.numFixed - 1; i >= 0; i-- {
			fixed[i] = ev.popPlace()
		}
	}

	// Step 3 (39.6): check stack budget of surrounding function even if numParts == 0.
	if ev.stackUsed+PartStackBudget > ev.effectiveStackBudget() {
		stopf("R0401", plan.pos, "stack budget exceeded")
	}
	if numParts == 0 {
		return
	}

	// 39.8: CHIDOLI_PARTS=reverse runs parts from last to first; any other value is ignored.
	reverse := getenvParts() == "reverse"

	baseDepth := len(ev.frames)
	savedCode := ev.frames[baseDepth-1].code
	savedPC := ev.frames[baseDepth-1].pc
	savedStackUsed := ev.stackUsed
	savedStackBudget := ev.stackBudget
	savedFixed := ev.parallelFixed
	savedIndex := ev.parallelIndex
	savedStart := ev.parallelStart
	savedLen := ev.parallelLen

	ev.parallelFixed = fixed
	defer func() {
		ev.parallelFixed = savedFixed
		ev.parallelIndex = savedIndex
		ev.parallelStart = savedStart
		ev.parallelLen = savedLen
		ev.stackUsed = savedStackUsed
		ev.stackBudget = savedStackBudget
		if len(ev.frames) >= baseDepth {
			ev.frames[baseDepth-1].code = savedCode
			ev.frames[baseDepth-1].pc = savedPC
		}
	}()

	var winStop *StopError
	winPart := int64(-1)
	curFile := ""
	if ev.frames[baseDepth-1].fn != nil {
		curFile = ev.frames[baseDepth-1].fn.File
	}

	runOne := func(k int64) {
		// 39.7: if the part's frame alone exceeds 1 MiB, stop R0401 at parallel before any argument.
		if plan.partFrameCost > PartStackBudget {
			se := &StopError{Code: "R0401", File: curFile, Pos: plan.pos, Msg: "stack budget exceeded"}
			if winStop == nil || k < winPart {
				winStop, winPart = se, k
			}
			return
		}
		start := k * size
		partLen := size
		if rem := n - start; rem < partLen {
			partLen = rem
		}
		if se := ev.runParallelPart(plan, baseDepth, k, start, partLen); se != nil {
			if winStop == nil || k < winPart {
				winStop, winPart = se, k
			}
		}
	}

	if reverse {
		for k := numParts - 1; k >= 0; k-- {
			runOne(k)
		}
	} else {
		for k := int64(0); k < numParts; k++ {
			runOne(k)
		}
	}

	if winStop != nil {
		panic(winStop)
	}
}

func (ev *evaluator) runParallelPart(plan *parallelPlan, baseDepth int, k, start, partLen int64) (partStop *StopError) {
	savedOpBase := len(ev.operands)
	savedPlaceBase := len(ev.places)
	savedArgBase := len(ev.callArgs)
	savedBorrowBase := len(ev.pendingBorrows)
	savedOpenArenas := len(ev.openArenas)
	savedMinAttempts := ev.minAttempts

	ev.minAttempts = len(ev.attempts)
	ev.stackBudget = PartStackBudget
	ev.stackUsed = plan.partFrameCost
	ev.parallelIndex = k
	ev.parallelStart = start
	ev.parallelLen = partLen

	fr := &ev.frames[baseDepth-1]
	fr.scalars.setScalar(plan.indexSlot, TypeI64, Value{u: uint64(k)})
	fr.scalars.setScalar(plan.startSlot, TypeI64, Value{u: uint64(start)})
	fr.scalars.setScalar(plan.lenSlot, TypeI64, Value{u: uint64(partLen)})
	fr.code = plan.partCode
	fr.pc = 0

	defer func() {
		ev.minAttempts = savedMinAttempts
		if r := recover(); r != nil {
			se, ok := r.(*StopError)
			if !ok {
				panic(r)
			}
			if se.File == "" && len(ev.frames) > 0 && ev.frames[len(ev.frames)-1].fn != nil {
				se.File = ev.frames[len(ev.frames)-1].fn.File
			}
			if isFatalParallelStop(se) {
				panic(se)
			}
			ev.frames = truncate(ev.frames, baseDepth)
			ev.operands = truncate(ev.operands, savedOpBase)
			ev.places = truncate(ev.places, savedPlaceBase)
			ev.callArgs = truncate(ev.callArgs, savedArgBase)
			ev.popBorrows(len(ev.pendingBorrows) - savedBorrowBase)
			for len(ev.openArenas) > savedOpenArenas {
				ev.closeLastArena()
			}
			partStop = se
		}
	}()

	for {
		caught := ev.execLoop()
		if caught == nil {
			return nil
		}
		ev.abortAttempt(caught)
	}
}
