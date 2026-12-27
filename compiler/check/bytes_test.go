package check

import (
	"strings"
	"testing"
)

// Rules 33.1–33.5 and 33.7. @ marks the diagnostic anchor.
func TestBytes(t *testing.T) {
	const head = `struct Enemy {
    health: i64
}

struct Dot {
    x: u8
}

struct Tag[T] {
    number: i64
}

struct Bad {
    handle: Handle[Enemy]
}

resource File

fn probe[T](out: mut List[u8], numbers: mut List[i32], xs: ref []u8, at: mut i64, h: Handle[Enemy], ps: ref soa [2]Dot, x: ref T, arr: ref [4]T) {
    let data: [6]u8 = [2, 1, 0, 0, 0, 1]
    `
	const read = "let b: Option[bool] = "
	for _, tc := range []struct{ stmt, code string }{
		{"append_bytes(@out, 1)", "E4021"},
		{"append_bytes(mut out, @None)", "E4009"},
		{"append_bytes(mut @numbers, 1)", "E4001"},
		{"append_bytes(mut out, @\"x\")", "E4001"},
		{"append_bytes(mut out, @xs)", "E4001"},
		{"append_bytes(mut out, @numbers)", "E4001"},
		{"append_bytes(mut out, @file)", "E4001"},
		{"@append_bytes(mut out, h)", "E4020"},
		{"@append_bytes(mut out, Some(h))", "E4020"},
		{"@append_bytes(mut out, Bad{handle: h})", "E4020"},
		{"let a: [0]Handle[Enemy] = []\n    @append_bytes(mut out, a)", "E4020"},
		{"@append_bytes(mut out, x)", "E4020"},
		{"@append_bytes(mut out, arr)", "E4020"},
		{"append_bytes(@mut out, out[0])", "E5009"},
		{"append_bytes(mut out, @ps[0])", "E5012"},
		{"let z = @append_bytes(mut out, 1)", "E4017"},
		{"let b = @read_bytes(data, mut at)", "E4009"},
		{"let b: bool = @read_bytes(data, mut at)", "E4001"},
		{"let b: bool = @read_bytes(\"ab\", at)", "E4001"},
		{"let b = @filled(read_bytes(data, mut at))", "E4009"},
		{read + "read_bytes(data, @at)", "E4021"},
		{read + "read_bytes(@\"ab\", mut at)", "E4001"},
		{read + "read_bytes(data, mut @numbers[0])", "E4001"},
		{"let b: Option[Handle[Enemy]] = @read_bytes(data, mut at)", "E4020"},
		{"let b: Option[T] = @read_bytes(data, mut at)", "E4020"},
		{"let b: Option[File] = @read_bytes(data, mut at)", "E4020"},
		{"@read_bytes(data, mut at)", "E4017"},
		{"for i in 0..6 {\n        " + read + "read_bytes(data, mut @i)\n    }", "E5003"},
		{"let b: @Option[[16777216]u8] = read_bytes(data, mut at)", "E4012"},
		{"let tag: Tag[Handle[Enemy]] = Tag{number: 1}\n    append_bytes(mut out, tag)", ""},
		{"append_bytes(mut out, ps)\n    append_bytes(mut out, ps[0].x)", ""},
		{"let a: [16777216]u8 = zeroed()\n    append_bytes(mut out, a)", ""},
		{"let v: Option[Vec3] = None\n    append_bytes(mut out, v)", ""},
		{"let b: Option[u8] = read_bytes(ps.x, mut at)", ""},
	} {
		t.Run(tc.stmt, func(t *testing.T) {
			src := head + tc.stmt + "\n}\n\nfn main() {}\n"
			if strings.Contains(tc.stmt, "file") || strings.Contains(tc.stmt, "File") {
				src = strings.NewReplacer("probe[T]", "probe", "x: ref T, arr: ref [4]T", "file: ref File").Replace(src)
			}
			if tc.code == "" {
				if d := Check(parse(t, src)); d != nil {
					t.Fatal(d)
				}
				return
			}
			src, at := marked(t, src)
			d := Check(parse(t, src))
			if d == nil || d.Code != tc.code || d.Position != at {
				t.Fatalf("got %+v, want %s at %v", d, tc.code, at)
			}
			if (strings.Contains(tc.stmt, "@append_bytes") && tc.code == "E4020" || strings.Contains(tc.stmt, " = @read_bytes") && tc.code == "E4009" || strings.Contains(tc.stmt, "out, @xs")) && d.Help == "" {
				t.Fatal("missing help")
			}
		})
	}
}
