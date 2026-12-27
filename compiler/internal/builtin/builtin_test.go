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
