package format

import "testing"

func TestExportLayout(t *testing.T) {
	const input = "export\"g_start\"\n@noalloc\n\npub export\"g_f\"fn f (x:i64)->i64{\nreturn x\n}\nexport \"g_end\" fn end(){}"
	const want = `export "g_start"

@noalloc
pub export "g_f" fn f(x: i64) -> i64 {
    return x
}

export "g_end" fn end() {}
`
	for _, source := range []string{input, want} {
		got, d := Format([]byte(source))
		if d != nil || string(got) != want {
			t.Fatalf("Format = %q, %v, want %q", got, d, want)
		}
	}
}
