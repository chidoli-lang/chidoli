package parser_test

import "testing"

func TestSavesGrammar32(t *testing.T) {
	accepted(t, "fn back[E](pool: mut Pool[E], saves: ref Saves[Pool[E]]) {}")
	rejected(t, body("var saves: Saves @= x"), "E2001", "Write the type in square brackets: `Saves[World]`.")
	rejected(t, body("var s: Saves[T@, U] = x"), "E2001", "")
}
