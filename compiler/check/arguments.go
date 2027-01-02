package check

import (
	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

var anyList = &checkedType{kind: listKind}
var anyPool = &checkedType{kind: poolKind}
var anyWithPools = &checkedType{kind: poolKind}
var anySaves = &checkedType{kind: savesKind}
var anyMap = &checkedType{kind: mapKind}
var anyPoolOrMap = &checkedType{kind: poolKind}
var anyListOrMap = &checkedType{kind: listKind}

type sliceArgument uint8

const (
	noSliceArgument sliceArgument = iota
	plainSliceArgument
	unknownSliceArgument
	mutableKeysArgument
)

func sliceArgumentFor(want *checkedType) sliceArgument {
	if want == unknown {
		return unknownSliceArgument
	}
	if want != nil && want.kind == sliceKind && !want.columns {
		return plainSliceArgument
	}
	return noSliceArgument
}

func (c *checker) uncheckedArguments(n *ast.Call) {
	for _, arg := range n.Args {
		c.uncheckedArgument(arg)
	}
}

func (c *checker) uncheckedArgument(arg ast.Argument) expression {
	if c.stmt.part != nil {
		return c.parallelArgument(arg, nil, unknown, "", false)
	}
	if arg.Mut.Line != 0 {
		return c.mutArgumentPlace(arg.Value, unknown, unknownSliceArgument)
	}
	return c.expr(arg.Value, unknown)
}

func (c *checker) functionArgument(arg ast.Argument, param, want *checkedType, mode lexer.Kind, inferring bool) expression {
	if c.stmt.part != nil {
		return c.parallelArgument(arg, param, want, mode, inferring)
	}
	return c.ordinaryArgument(arg, param, want, mode, inferring)
}

func (c *checker) ordinaryArgument(arg ast.Argument, param, want *checkedType, mode lexer.Kind, inferring bool) expression {
	switch {
	case mode == "":
		return c.unmarkedArgument(arg, want, !inferring)
	case mode == "move" && !inferring:
		return c.moveArgument(arg, want)
	case want == nil:
		return c.inferBorrow(arg, param, mode == "mut")
	default:
		return c.borrowArgument(arg, want, want, mode == "mut", defaultBorrowHelp)
	}
}

func (c *checker) unexpectedMode(arg ast.Argument) {
	if moving(arg.Value) {
		c.error(arg.Position(), "E4021", "unexpected move", "The function does not take this over. Write `x`, or `mut x` for a `mut` parameter.")
	} else {
		c.error(arg.Mut, "E4021", "unexpected mut", "The function does not change this argument. Write it without `mut`.")
	}
}

func (c *checker) argumentMode(arg ast.Argument, mutable bool) bool {
	if c.checkArgumentMode(arg, mutable) {
		return true
	}
	if moving(arg.Value) {
		return false
	}
	// The wrong marker supplies no expected type or mutable target (6.20).
	// Still check the expression, allowing rows as with an unknown borrow type.
	if _, field := ungroup(arg.Value).(*ast.Field); field {
		c.accessBase(arg.Value, nil, unknownSliceArgument)
	} else {
		c.expr(arg.Value, unknown)
	}
	return false
}

func (c *checker) checkArgumentMode(arg ast.Argument, mutable bool) bool {
	if moving(arg.Value) {
		c.unexpectedMode(arg)
		return false
	}
	marked := arg.Mut.Line != 0
	if marked == mutable {
		return true
	}
	if mutable {
		c.error(anchor(arg.Value), "E4021", "missing mut", "The function changes this argument. Write `mut x`.")
	} else {
		c.unexpectedMode(arg)
	}
	return false
}

func moving(node ast.Expr) bool {
	n, ok := node.(*ast.Name)
	return ok && n.Move.Line != 0
}

func (c *checker) moveArgument(a ast.Argument, want *checkedType) expression {
	if moving(a.Value) {
		return c.expr(a.Value, want)
	}
	if a.Mut.Line == 0 {
		e := c.exprType(a.Value, want)
		if !e.place() {
			return c.recordBodyExpr(ungroup(a.Value), c.require(a.Value, e, want))
		}
	}
	c.error(a.Position(), "E4021", "expected move", "The function takes this over. Write `move x`.")
	return invalid()
}

func (c *checker) unmarkedArgument(arg ast.Argument, want *checkedType, copyValue bool) expression {
	if !c.argumentMode(arg, false) {
		return invalid()
	}
	if copyValue {
		return c.useValue(arg.Value, want)
	}
	return c.expr(arg.Value, want)
}

type borrowHelp uint8

const (
	defaultBorrowHelp borrowHelp = iota
	utf8BorrowHelp
	attemptArenaBorrowHelp
)

func (c *checker) borrowArgument(arg ast.Argument, want, mutExpected *checkedType, mutable bool, help borrowHelp) expression {
	e := c.checkBorrow(arg, want, mutExpected, mutable, help)
	c.recordBorrow(arg)
	return e
}

func (c *checker) recordBorrow(arg ast.Argument) {
	c.function.body.expression(ungroup(arg.Value)).borrowed = true
}

func (c *checker) mutArgumentPlace(node ast.Expr, want *checkedType, sliceArg sliceArgument) expression {
	// None and Ok look like places, but their types come from the parameter.
	if name, ok := ungroup(node).(*ast.Name); ok && (name.Ref.Text == builtin.NoneCase || name.Ref.Text == builtin.OkCase) {
		// Leave comparison to borrowType. An unknown length can make
		// even a comparison with the same type undetermined.
		return c.recordBodyExpr(name, c.exprType(node, want))
	}
	at := node.Position()
	// For a whole map keys argument, check the read-only rule (25.2)
	// even without a slice parameter. A column named keys still
	// requires a slice parameter.
	if field, ok := ungroup(node).(*ast.Field); ok && field.Name.Text == "keys" && sliceArg == noSliceArgument {
		sliceArg = mutableKeysArgument
	}
	place := c.accessBase(node, &at, sliceArg)
	// A mutable borrow of the entire list invalidates each enclosing proof
	// that captured its length, even if it is borrowed as a slice.
	if _, named := ungroup(node).(*ast.Name); named && place.local != nil && place.typ.kind == listKind {
		c.proofs.listMutUse++
		place.local.lastMutUse = c.proofs.listMutUse
	}
	return place
}

func (c *checker) checkBorrow(arg ast.Argument, want, mutExpected *checkedType, mutable bool, help borrowHelp) expression {
	if !c.argumentMode(arg, mutable) {
		return invalid()
	}
	node := arg.Value
	if mutable {
		place := c.mutArgumentPlace(node, mutExpected, sliceArgumentFor(want))
		result := c.borrowType(node, place, want, help)
		if !c.mutableArgument(node, place) {
			return invalid()
		}
		return c.borrowColumnElement(node, result, want)
	}
	if literal, ok := ungroup(node).(*ast.ArrayLiteral); ok && want.kind == sliceKind && !want.columns {
		array := c.array(literal.Position(), int64(len(literal.Elems)), want.elem)
		if array.layoutError != "" {
			return c.expr(node, unknown)
		}
		return c.expr(node, array)
	}
	var e expression
	if _, field := ungroup(node).(*ast.Field); field && want.kind == sliceKind && !want.columns {
		e = c.accessBase(node, nil, plainSliceArgument)
	} else if want == anyPool || want == anyPoolOrMap {
		e = c.exprType(node, nil)
	} else {
		e = c.exprType(node, want)
	}
	if help == utf8BorrowHelp && e.known() && e.typ.kind == stringKind {
		c.typeMismatch(anchor(node), want, e.typ, "A string is always valid UTF-8. These take what fits `ref []u8`.")
		e = invalid()
	} else {
		e = c.borrowType(node, e, want, help)
		if e.known() && e.typ.kind == resourceKind && !e.place() && want == e.typ {
			c.error(anchor(node), "E6006", "cannot lend a temporary resource", "Give it a name first, so that it can be ended.")
			return invalid()
		}
	}
	return c.recordBodyExpr(ungroup(node), c.borrowColumnElement(node, e, want))
}

func (c *checker) mutableArgument(node ast.Expr, place expression) bool {
	// A binding's mutability is independent of its type (17.2).
	checkMutable := place.immutableRoot || place.stringElement || !place.bad && (place.place() || place.typ != unknown)
	if checkMutable && (place.local == nil || !place.local.mutable || place.stringElement) {
		c.error(node.Position(), "E5003", "cannot pass an immutable place as mut", "")
		return false
	}
	return true
}

func (c *checker) borrowColumnElement(node ast.Expr, e expression, want *checkedType) expression {
	if want != unknown && e.known() && e.placeKind() == ColumnElementPlace {
		c.error(anchor(node), "E5012", "cannot borrow a column element",
			"An element of a column array or column slice is no single piece of memory. Pass the fields that are needed, `f(mut a[i].x)`, or read the element with `let` or `var`, with `copy` if its type needs it, pass that and write it back.")
		return invalid()
	}
	return e
}

func (c *checker) borrowType(node ast.Expr, e expression, want *checkedType, help borrowHelp) expression {
	if !e.known() {
		return e
	}
	if help == attemptArenaBorrowHelp && e.place() && e.typ.kind != arenaKind {
		c.typeMismatch(anchor(node), want, e.typ, attemptArenaHelp)
		return invalid()
	}
	if want == anyPool || want == anyPoolOrMap {
		if e.typ.kind != poolKind && !(want == anyPoolOrMap && e.typ.kind == mapKind) {
			message := "Pool[T]"
			if want == anyPoolOrMap {
				message = "Pool[T] or Map[K, V]"
			}
			c.typeError(anchor(node), message, e.typ, "")
			return invalid()
		}
		return e
	}
	if want == anyList || want == anyListOrMap {
		if e.typ.kind == listKind || want == anyListOrMap && e.typ.kind == mapKind {
			return e
		}
		needed := "List[T]"
		if want == anyListOrMap {
			needed += " or Map[K, V]"
		}
		c.typeError(anchor(node), needed, e.typ, "")
		return invalid()
	}
	if want == anyWithPools || want == anySaves {
		if want == anyWithPools && e.typ.hasPools() || want == anySaves && e.typ.kind == savesKind {
			return e
		}
		message := "Pool[T] or a pool struct"
		if want == anySaves {
			message = "Saves[T]"
		}
		c.typeError(anchor(node), message, e.typ, "")
		return invalid()
	}
	if want == anyMap {
		if e.typ.kind == mapKind {
			return e
		}
		c.typeError(anchor(node), "Map[K, V]", e.typ, "")
		return invalid()
	}
	if elem := c.sliceBorrowElement(node, e, want, false); elem != nil {
		return c.requireSliceElement(node, e, elem, want)
	}
	if help := c.columnLengthHelp(node, e.typ, want); help != "" {
		c.typeMismatch(anchor(node), want, e.typ, help)
		return invalid()
	}
	return c.require(node, e, want)
}

func (c *checker) requireSliceElement(node ast.Expr, e expression, elem *checkedType, want *checkedType) expression {
	match := c.matchTypes(elem, want.elem)
	if match == matching && e.typ.array() && e.typ.length < 0 {
		match = undetermined
	}
	return c.requireMatch(node, e, match, want)
}

// Arrays normally need a place; inference can also use a plain array literal.
func (c *checker) sliceBorrowElement(node ast.Expr, e expression, want *checkedType, arrayLiteral bool) *checkedType {
	if want.kind != sliceKind {
		return nil
	}
	if e.typ.array() && e.typ.columns == want.columns && (e.place() || arrayLiteral && !want.columns) {
		return e.typ.elem
	}
	if e.typ.kind == listKind && e.place() && !want.columns {
		// Forming a slice reads the list's length and element pointer.
		c.proofs.columnLoop.listUse(e.local, node)
		return e.typ.elem
	}
	return nil
}

// A column only has a slice type while checking a whole slice argument.
func (c *checker) columnField(n *ast.Field, base expression, next ast.Expr, sliceArg sliceArgument) expression {
	elem := base.typ.elem
	member, found := c.fieldIndex[elem.record][n.Name.Text]
	if !found || !base.place() {
		if !found && base.place() {
			c.unknownField(n.Name, elem, "")
		} else {
			c.error(n.Name.Position, "E4005", "unknown field "+n.Name.Text, "")
		}
		return invalid()
	}
	if next == nil {
		if sliceArg == unknownSliceArgument {
			return invalid()
		}
		if sliceArg == plainSliceArgument {
			if elem.generic != nil && !c.lookInto(elem, n.Name.Position) {
				return invalid()
			}
			e := base.subplace(c.sliceType(c.fieldType(elem, member)))
			e.placeForm, e.member = ColumnPlace, member
			return e
		}
	}
	help := "A column can only be passed: `total(ps.f)`, or `fill(mut ps.f)`. Write `ps[i].f` for one element."
	field, followedByField := next.(*ast.Field)
	if _, indexed := next.(*ast.Index); indexed || followedByField && field.Name.Text == "len" {
		help = "A column is only an argument for a slice. Write `ps.len` for the length and `ps[i].f` for an element."
	}
	c.error(n.Name.Position, "E4005", "column must be passed as a slice", help)
	return invalid()
}

func (c *checker) columnLengthHelp(node ast.Expr, actual, want *checkedType) string {
	if want.kind != sliceKind || want.columns || actual != primitives["i64"] || c.constantContext() {
		return ""
	}
	field, ok := ungroup(node).(*ast.Field)
	if !ok || field.Name.Text != "len" {
		return ""
	}
	base := c.function.body.expression(ungroup(field.Base))
	if base.typ.columns {
		if _, found := c.fieldIndex[base.typ.elem.record]["len"]; found {
			return "`ps.len` is the number of elements. Rename the field `len` to pass its column."
		}
	}
	return ""
}
