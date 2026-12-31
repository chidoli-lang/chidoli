package check

import "github.com/chidoli-lang/chidoli/compiler/ast"

// In increasing diagnostic priority (33.7). Follow storage, including
// zero-length arrays, but never the unused arguments of a generic type.
type byteClass uint8

const (
	byteValue byteClass = iota
	byteParameter
	byteHandle
	byteNonValue
)

// A declaration contributes its fixed class and the parameters that survive
// type resolution in storage. In a rejected declaration these can be a subset
// of the syntactically stored parameters.
type byteShape struct {
	class  byteClass
	params uint64 // One bit per type parameter (at most 64).
}

func (s *byteShape) add(other byteShape) {
	s.class = max(s.class, other.class)
	s.params |= other.params
}

func (c *checker) byteType(t *checkedType) byteClass {
	s := c.byteShape(t)
	if s.params != 0 {
		return max(s.class, byteParameter)
	}
	return s.class
}

func (c *checker) byteShape(t *checkedType) byteShape {
	if c.testCounts.byteTypeStep != nil {
		c.testCounts.byteTypeStep()
	}
	if s, ok := c.byteTypes[t]; ok {
		return s
	}
	if c.byteTypes == nil {
		c.byteTypes = make(map[*checkedType]byteShape)
	}
	c.byteTypes[t] = byteShape{} // Break cycles in already erroneous declarations.
	var s byteShape
	if !t.valueOrUnknown() {
		s.class = byteNonValue
	} else if t.generic != nil {
		g := t.generic.decl
		if g.bytes == nil {
			g.bytes = new(byteShape)
			c.recordTypes(g.decl, func(node ast.Type) {
				g.bytes.add(c.byteShape(c.types[node]))
			})
		}
		s.class = g.bytes.class
		for _, i := range g.stored {
			if g.bytes.params&(1<<i) != 0 {
				s.add(c.byteShape(t.generic.args[i]))
			}
		}
	} else {
		// exhaustiveness: omit stringKind sliceKind listKind savesKind mapKind poolKind arenaKind resourceKind
		switch t.kind {
		case unknownKind, boolKind, integerKind, floatKind, distinctKind, laneKind:
		case parameterKind:
			s.params = 1 << t.parameter
		case handleKind:
			s.class = byteHandle
		case arrayKind, optionKind:
			s = c.byteShape(t.elem)
		case resultKind:
			if t.elem != nil {
				s = c.byteShape(t.elem)
			}
			s.add(c.byteShape(t.errType))
		case structKind:
			for i := range c.fields[t.record] {
				s.add(c.byteShape(c.fieldType(t, i)))
			}
		case unionKind:
			for i, item := range t.cases {
				if item.Payload != nil {
					s.add(c.byteShape(c.payloadType(t, i)))
				}
			}
		default:
			panic("unexpected byte type")
		}
	}
	c.byteTypes[t] = s
	return s
}

func (c *checker) checkByteType(n *ast.Call, t *checkedType, writing bool) bool {
	help := ""
	switch c.byteType(t) {
	case byteValue:
		return true
	case byteParameter:
		help = "Bytes need a type that is known. Write a function for each type."
	case byteHandle:
		help = "A handle means something in this run only. Write the number of its row, and look the handle up again after reading."
	case byteNonValue:
		if writing {
			if t.kind == stringKind || t.kind == sliceKind || t.kind == listKind {
				help = "Write its length first, then its elements in a loop."
			}
			c.typeError(anchor(n.Args[1].Value), "a value type", t, help)
			return false
		}
	default:
		panic("unexpected byte classification")
	}
	c.error(n.Callee.Position, "E4020", "expected a byte type", help)
	return false
}
