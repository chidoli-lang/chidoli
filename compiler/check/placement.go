package check

import "github.com/tkakkie/chidoli/compiler/lexer"

type resourcePosition uint8

const (
	ordinaryType resourcePosition = iota
	localOrResultType
	borrowedResourceParam
	movedResourceParam
	resourcePayloadType
	moveOperand
	uninitializedLocal
	assignmentTarget
	arrayLiteralElement
	somePayload
	okOrError
	zeroedType
	selectType
	inferredTypeArgument
)

type placementRule struct {
	bare, tagged bool // A resource R, and Option[R] or Result[R, E], respectively.
	code, text   string
}

// These diagnostics also cover invalid views and immutable assignment targets.
var resourcePlacements = [...]placementRule{
	ordinaryType:          {false, false, "E4020", "type is not allowed here"},              // 26.1, 24.2
	localOrResultType:     {true, true, "E4020", "type is not allowed here"},                // 26.1
	borrowedResourceParam: {true, false, "E4020", "type is not allowed here"},               // 26.1
	movedResourceParam:    {true, true, "E4020", "type is not allowed here"},                // 26.1–26.2
	resourcePayloadType:   {true, false, "E4020", "type is not allowed here"},               // 5.14, 26.1, 26.3
	moveOperand:           {true, true, "E4034", "move requires a resource"},                // 26.2
	uninitializedLocal:    {false, false, "E4022", "resource requires an initializer"},      // 26.3
	assignmentTarget:      {false, false, "E5003", "assignment to an immutable place"},      // 7.3, 26.3
	arrayLiteralElement:   {false, false, "E4020", "array elements must have a value type"}, // 6.16, 26.1–26.2
	somePayload:           {true, false, "E4020", "payload must have a value type"},         // 5.14, 26.2–26.3
	okOrError:             {false, false, "E4020", "payload must have a value type"},        // 5.14, 26.3
	zeroedType:            {false, false, "E4001", "zeroed requires a value type"},          // 10.1, 13.3, 26.1, 26.3
	selectType:            {false, false, "E4001", "select requires a value type"},          // 10.2, 26.2–26.3
	inferredTypeArgument:  {false, false, "E4020", "type argument must be a value type"},    // 24.4–24.5, 26.1–26.2
}

// allowsResource takes a type already known to own a resource.
func (p resourcePosition) allowsResource(t *checkedType) bool {
	if t.kind == resourceKind {
		return resourcePlacements[p].bare
	}
	return resourcePlacements[p].tagged
}

func (p resourcePosition) allowsValue(t *checkedType) bool {
	return t.valueOrUnknown() || t.owns() && p.allowsResource(t)
}

func (c *checker) placementError(p resourcePosition, at lexer.Position) {
	rule := resourcePlacements[p]
	c.error(at, rule.code, rule.text, "")
}

func (c *checker) typeResourcePosition(p typePosition) resourcePosition {
	switch p {
	case localType, resultType:
		return localOrResultType
	case payloadType:
		return resourcePayloadType
	case moveParam, refParam, mutParam:
		if c.generics[c.current] == nil {
			if p == moveParam {
				return movedResourceParam
			}
			return borrowedResourceParam
		}
		return ordinaryType
	case valueTypeOnly, fieldType, plainParam, distinctBase, columnElementType:
		return ordinaryType
	case externalType, mapKeyType:
		panic("type position has a separate placement check")
	default:
		panic("unexpected type position")
	}
}
