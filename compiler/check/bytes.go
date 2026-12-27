package check

import "github.com/tkakkie/chidoli/compiler/ast"

// In increasing diagnostic priority (33.7). Follow storage, including
// zero-length arrays, but never the unused arguments of a generic type.
type byteClass uint8

const (
	byteValue byteClass = iota
	byteParameter
	byteHandle
	byteNonValue
)

func (c *checker) byteType(t *checkedType) byteClass {
	if kind, ok := c.byteTypes[t]; ok {
		return kind
	}
	if c.byteTypes == nil {
		c.byteTypes = make(map[*checkedType]byteClass)
	}
	c.byteTypes[t] = byteValue // Break cycles in already erroneous declarations.
	kind := byteValue
	if !t.valueOrUnknown() {
		kind = byteNonValue
	} else {
		// exhaustiveness: omit stringKind sliceKind listKind savesKind mapKind poolKind arenaKind resourceKind
		switch t.kind {
		case unknownKind, boolKind, integerKind, floatKind, distinctKind, laneKind:
		case parameterKind:
			kind = byteParameter
		case handleKind:
			kind = byteHandle
		case arrayKind, optionKind:
			kind = c.byteType(t.elem)
		case resultKind:
			kind = max(c.byteType(t.elem), c.byteType(t.errType))
		case structKind:
			for i := range c.fields[t.record] {
				kind = max(kind, c.byteType(c.fieldType(t, i)))
			}
		case unionKind:
			for i, item := range t.cases {
				if item.Payload != nil {
					kind = max(kind, c.byteType(c.payloadType(t, i)))
				}
			}
		default:
			panic("unexpected byte type")
		}
	}
	c.byteTypes[t] = kind
	return kind
}

func (c *checker) checkByteType(n *ast.Call, t *checkedType, writing bool) bool {
	c.usesBytes = true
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
			c.error(anchor(n.Args[1].Value), "E4001", "expected a value type", help)
			return false
		}
	default:
		panic("unexpected byte classification")
	}
	c.error(n.Callee.Position, "E4020", "expected a byte type", help)
	return false
}
