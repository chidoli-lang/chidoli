package builtin

import "testing"

func TestEveryBuiltinDeclaresWhetherItTakesMemory(t *testing.T) {
	for name, fn := range functions {
		if fn.Allocation != NoAllocation && fn.Allocation != TakesMemory {
			t.Errorf("%s has no allocation classification", name)
		}
	}
}

func TestForwardsResource(t *testing.T) {
	for _, tc := range []struct {
		name string
		fn   Function
		want bool
	}{
		{SomeCase, Lookup(SomeCase), true},
		{NoneCase, Function{Op: Tagged, Option: true}, false},
		{OkCase, Lookup(OkCase), true},
		{ErrCase, Lookup(ErrCase), false},
		{"ok_or", Lookup("ok_or"), true},
	} {
		if got := tc.fn.ForwardsResource(); got != tc.want {
			t.Errorf("%s: ForwardsResource() = %t, want %t", tc.name, got, tc.want)
		}
	}
}
func TestSection37NamesAndArity(t *testing.T) {
	for _, s := range []string{"drop", "is"} {
		if Importable(s) {
			t.Errorf("%s is a keyword", s)
		}
	}
	for i := range 4 {
		if Types["Result"].AcceptsArity(i) != (i == 1 || i == 2) || Types["Map"].AcceptsArity(i) != (i == 2) {
			t.Fatalf("arity %d", i)
		}
	}
}
