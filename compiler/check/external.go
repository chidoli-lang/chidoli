package check

import (
	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

// external returns the resolved type for visibility checks. The type stored
// for use by callers also reflects the checks for the C signature.
func (c *checker) external(node ast.Type, mode lexer.Kind, result bool) *checkedType {
	fn, export := c.current.(*ast.Function)
	facts := c.typeFacts(node)
	t := c.resolveIn(node, externalType).valueContext()
	if t == unknown {
		if export && mode == "move" {
			// No type is allowed after move in an export (35.2).
			c.error(node.Position(), "E4020", "invalid C function type", "")
			return t
		}
		// A known declaration in this position rules out a primitive even
		// when a diagnostic in the declaration hides its type.
		if mode == "" && !(export && result) {
			var name ast.Reference
			switch n := node.(type) {
			case *ast.NamedType:
				name = n.Name
			case *ast.AppliedType:
				name = n.Name
			case *ast.ArrayType, *ast.SliceType:
				return t
			default:
				panic("unexpected external type syntax")
			}
			if decl := c.lookup(name); decl != nil && c.hidden(name) {
				c.error(node.Position(), "E4020", "invalid C function type", c.externalHelp(c.records[decl], mode, result, false, fn))
			}
		}
		return t
	}
	var allowed, badBits bool
	world := export && t.managedStruct && t.generic == nil
	switch mode {
	case "":
		allowed = t.numeric() || t.kind == boolKind || result && (world || !export && t.kind == optionKind && t.elem.kind == resourceKind)
	case "move":
		allowed = !export && t.kind == resourceKind
	case "ref", "mut":
		if export && mode == "mut" && t == arenaType {
			allowed = c.mayOpenWorld(fn)
			break
		}
		value := t
		if t.kind == sliceKind {
			value = t.elem
		}
		shape := c.externalShape(value)
		badBits = shape.badBits && (!export || shape.status == cValueValid)
		safe := !shape.badBits || !export && mode == "ref"
		allowed = world || !export && t.kind == resourceKind || mode == "ref" && t.kind == stringKind ||
			!t.columns && shape.status == cValueValid && safe
		if !allowed && shape.status == cValueUnknown && !t.columns && safe {
			facts[node] = unknown
			return t
		}
	default:
		panic("unexpected C mode")
	}
	at := node.Position()
	if !allowed {
		c.error(at, "E4020", "invalid C function type", c.externalHelp(t, mode, result, badBits, fn))
		facts[node] = unknown
		return t
	}
	resource := t
	if result && resource.kind == optionKind {
		resource = resource.elem
	}
	if (result || mode == "move") && resource.kind == resourceKind && resource.resource.Name.File != at.File {
		c.error(at, "E4035", "C must take or give a resource in its declaring module", "")
	}
	return t
}

type cValueStatus uint8

// Order by how decisively a part rules out a C value with bool.
const (
	cValueValid cValueStatus = iota
	cValueUnknown
	cValueInvalid
)

type cValueShape struct {
	status  cValueStatus
	badBits bool // C could write a representation that is not a value.
}

func (c *checker) externalShape(t *checkedType) cValueShape {
	if t == nil {
		return cValueShape{status: cValueUnknown}
	}
	t = t.underlying()
	// exhaustiveness: omit distinctKind
	switch t.kind {
	case integerKind, floatKind:
		return cValueShape{}
	case boolKind:
		return cValueShape{badBits: true}
	case unionKind, optionKind, resultKind, handleKind:
		return cValueShape{status: cValueInvalid, badBits: true}
	case laneKind:
		return cValueShape{status: cValueInvalid, badBits: t.mask()}
	case arrayKind, structKind:
		if t.kind == structKind && (c.cyclic[t.record] || len(c.fields[t.record]) == 0 ||
			t.layoutError != "" || t.generic != nil && t.size == 0) {
			return cValueShape{status: cValueUnknown}
		}
		if shape, ok := c.typeCache.externalShapes[t]; ok {
			return shape
		}
		if c.typeCache.externalShapes == nil {
			c.typeCache.externalShapes = make(map[*checkedType]cValueShape)
		}
		c.typeCache.externalShapes[t] = cValueShape{status: cValueUnknown}
		var shape cValueShape
		if t.array() {
			shape = c.externalShape(t.elem)
			switch {
			case t.columns || t.length == 0:
				shape.status = cValueInvalid
			case t.length < 0:
				shape.status = max(shape.status, cValueUnknown)
			}
		} else {
			if t.generic != nil || t == stopType {
				shape.status = cValueInvalid
			}
			for i, field := range c.fields[t.record] {
				ft := c.types[field.Type]
				if t.generic != nil {
					ft = c.fieldType(t, i)
				}
				part := c.externalShape(ft)
				shape.status = max(shape.status, part.status)
				shape.badBits = shape.badBits || part.badBits
			}
		}
		c.typeCache.externalShapes[t] = shape
		return shape
	case unknownKind, parameterKind:
		return cValueShape{status: cValueUnknown}
	case stringKind, sliceKind, listKind, savesKind, mapKind, poolKind, arenaKind, resourceKind:
		return cValueShape{status: cValueInvalid}
	default:
		panic("unexpected C value kind")
	}
}

func (c *checker) externalHelp(t *checkedType, mode lexer.Kind, result, badBits bool, fn *ast.Function) string {
	const primitive = "A C function takes and returns only numbers and `bool`."
	export := fn != nil
	switch {
	case t == nil:
		return primitive
	case t.columns:
		return "C cannot use it. Pass each column as a slice of its own, with `ref` to read it or `mut` to write it. Convert fields that C cannot take."
	case export && t.kind == arenaKind && !result:
		if c.mayOpenWorld(fn) {
			// 35.11 gives help only to functions that open no world, and 13.5 has no row for Arena.
			return ""
		}
		return "Use an `arena` statement: its memory comes from the work block."
	case export && badBits:
		return "C could have left a byte that is no `bool`. Pass numbers and compare them."
	case export && result && t.managedStruct && t.generic != nil:
		return "Return a non-generic managed struct, allocating its fields in the `mut Arena` parameter."
	case export && mode == "" && t.kind == structKind && c.externalShape(t) == (cValueShape{}):
		return "Pass it with `ref`, or let C give a place as `mut`."
	case export && t.kind == listKind:
		return "Put it into a struct, and let C open it as a world. Pass elements as a slice."
	case export && (t.kind == mapKind || t.kind == savesKind || t.kind == poolKind):
		return "Put pools into a struct, and let C open it as a world. Pass elements as a slice."
	case !export && result && t.kind == resourceKind:
		return "Opening can fail: write `Option[R]`. A null pointer of C is `None`."
	case !export && (t.kind == listKind || t.kind == mapKind || t.kind == savesKind || t.managed() || t.kind == arenaKind):
		return "C cannot use it. Let the C function take a slice, `ref []T` or `mut []T`."
	case mode == "mut" && badBits:
		return "C could write bytes that are no value. Pass numbers and convert them."
	case !export && !result && mode == "" && t.kind == structKind && c.externalShape(t).status == cValueValid:
		return "Pass it with `ref`: C gets a pointer."
	case !result && mode == "" && t.kind == stringKind:
		return "Write `ref` before the type: `p: ref str`."
	case !result && mode == "" && (t.kind == sliceKind || t.managed()):
		return "Write `ref` or `mut` before the type, for example `p: ref []T`."
	case result && t.kind == stringKind:
		return "A string cannot be returned. Let the caller pass a list of `u8` as `mut` to fill."
	case result && (t.kind == sliceKind || t.managed()):
		return "Let the caller make it, and pass it as `mut`."
	case mode == "" && !t.owns():
		return primitive
	default:
		return ""
	}
}
