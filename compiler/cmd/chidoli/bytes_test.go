package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Rules 33.2 and 33.3.
func TestBytesExample(t *testing.T) {
	const best = `struct Best {
    score: i64
    seconds: f32
}

fn show(data: ref []u8, at: mut i64) {
    let loaded: Option[Best] = read_bytes(data, mut at)
    match loaded {
        Some(best) {
            print(best.score)
        }
        None {
            print("none")
        }
    }
}

fn main() {
    arena a(16) {
        var data: List[u8] = alloc_list(mut a, 16)
        append_bytes(mut data, Best{score: 250, seconds: 1.5})
        print(data.len)
        var at: i64 = 0
        show(data, mut at)
        print(at)
        show(data, mut at)
        print(at)
        at = -1
        show(data, mut at)
        print(at)
        at = 9223372036854775807
        show(data, mut at)
    }
}
`
	runProgram(t, best, "12\n250\n12\nnone\n12\nnone\n-1\nnone\n", "", "--sanitize")
	for _, capacity := range []string{"16", "23"} {
		src := strings.ReplaceAll(best, "16", capacity)
		src = strings.Replace(src, "        print(data.len)", "        append_bytes(mut data, Best{score: 1, seconds: 1.5})", 1)
		exe, path := buildProgram(t, src)
		out, err := exec.Command(exe).CombinedOutput()
		want := "stop[R0504] " + path + ":22:9:"
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 101 || !strings.HasPrefix(string(out), want) {
			t.Fatalf("got %s (%v), want %s", out, err, want)
		}
	}
}

// Rules 33.1–33.6. Check the encoding independently, try every strict
// prefix, then re-encode the value returned by the successful read.
func TestBytesRoundTrip(t *testing.T) {
	var src strings.Builder
	src.WriteString(`type Flag = distinct bool

struct Dot {
    x: u8
    y: u16
}

struct Empty {
    a: [0]u8
    b: [0]bool
}

union Item {
    Empty
    Pair([2]u8)
    Other([2]u8)
    Zero([0]u8)
}

struct Tag[T] {
    number: i64
}

@noalloc
fn later(out: mut List[u8]) {
    defer append_bytes(mut out, 1)
}

fn main() {
`)
	for _, tc := range []struct{ typ, value, encoding string }{
		{"i8", "-128", "80"}, {"u8", "255", "ff"}, {"i16", "-32768", "0080"}, {"u16", "258", "0201"},
		{"i32", "-2147483648", "00000080"}, {"u32", "4294967295", "ffffffff"},
		{"i64", "-9223372036854775808", "0000000000000080"}, {"u64", "18446744073709551615", "ffffffffffffffff"},
		{"Flag", "Flag(true)", "01"}, {"bool", "false", "00"},
		{"f32", "-0.0", "00000080"}, {"f64", "-0.0", "0000000000000080"},
		{"f32", "0.0 / 0.0", "0000c07f"}, {"f64", "0.0 / 0.0", "000000000000f87f"},
		{"f32", "1.0 / 0.0", "0000807f"}, {"f64", "-1.0 / 0.0", "000000000000f0ff"},
		{"[3][2]f32", "filled([1.0, 2.0])", strings.Repeat("0000803f00000040", 3)},
		{"[0]u8", "[]", ""}, {"soa [0]Dot", "zeroed()", ""},
		{"soa [2]Dot", "filled(Dot{x: 7, y: 258})", "070201070201"},
		{"soa [2]Empty", "zeroed()", ""},
		{"[2]Empty", "zeroed()", ""},
		{"[2]Option[[0]u8]", "filled(Some([]))", "0100000001000000"},
		{"[2]Result[[0]u8, [0]bool]", "[Ok([]), Err([])]", "0000000001000000"},
		{"[2]Item", "filled(Item.Zero([]))", "0300000003000000"},
		{"Item", "Item.Empty", "00000000"}, {"Item", "Item.Other([2, 3])", "020000000203"},
		{"Option[u8]", "None", "00000000"}, {"Option[u8]", "Some(7)", "0100000007"},
		{"Option[Vec3]", "Some(Vec3{x: 1.0, y: 2.0, z: 3.0})", "010000000000803f0000004000004040"},
		{"Vec2", "zeroed()", strings.Repeat("00", 8)}, {"Vec4", "zeroed()", strings.Repeat("00", 16)},
		{"Result[bool, u8]", "Err(9)", "0100000009"}, {"Result[bool, u8]", "Ok(true)", "0000000001"},
		{"Tag[Handle[Dot]]", "Tag{number: 2}", "0200000000000000"},
		{"f32x4", "filled(1.0)", strings.Repeat("0000803f", 4)}, {"f32x8", "filled(-0.0)", strings.Repeat("00000080", 8)},
		{"i32x4", "filled(-2)", strings.Repeat("feffffff", 4)}, {"i32x8", "filled(258)", strings.Repeat("02010000", 8)},
		{"u32x4", "filled(0x80000001)", strings.Repeat("01000080", 4)}, {"u32x8", "filled(0xffffffff)", strings.Repeat("ffffffff", 8)},
		{"f64x4", "filled(1.5)", strings.Repeat("000000000000f83f", 4)}, {"f64x8", "filled(-0.0)", strings.Repeat("0000000000000080", 8)},
		{"boolx4", "filled(false)", "00000000"}, {"boolx8", "filled(true)", "0101010101010101"},
	} {
		raw, err := hex.DecodeString(tc.encoding)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&src, `    arena a(256) {
        var out: List[u8] = alloc_list(mut a, %d)
        let value: %s = %s
        append_bytes(mut out, value)
        assert(out.len == %d)
`, len(raw), tc.typ, tc.value, len(raw))
		for i, b := range raw {
			fmt.Fprintf(&src, "        assert(out[%d] == %d)\n", i, b)
		}
		short, read := "short", "read"
		if strings.HasPrefix(tc.typ, "[") || strings.HasPrefix(tc.typ, "soa") || tc.typ == "Item" {
			short, read = "copy(short)", "copy(read)"
		}
		fmt.Fprintf(&src, `        var data: List[u8] = alloc_list(mut a, %d)
        append_bytes(mut data, 'x')
        var at = 1
        for i in 0..out.len {
            let short: Option[%s] = read_bytes(data, mut at)
            match %s {
                None {}
                Some(unexpected) {
                    assert(false)
                }
            }
            assert(at == 1)
            append(mut data, out[i])
        }
        let read: Option[%s] = read_bytes(data, mut at)
        assert(at == data.len)
        match %s {
            None {
                assert(false)
            }
            Some(decoded) {
                clear(mut data)
                append_bytes(mut data, decoded)
                assert(data.len == out.len)
                for i in 0..out.len {
                    assert(data[i] == out[i])
                }
            }
        }
    }
`, max(64, 1+len(raw)), tc.typ, short, tc.typ, read)
	}
	src.WriteString(`    arena a(25) {
        var out: List[u8] = alloc_list(mut a, 25)
        let table: [4]i32 = zeroed()
        append_bytes(mut out, table)
        append_bytes(mut out, true)
        later(mut out)
        assert(out.len == 25)
    }
}
`)
	runProgram(t, src.String(), "", "", "--sanitize")
}

// Rules 33.3 and 33.4. Failed reads leave the starting index intact.
func TestBytesInvalid(t *testing.T) {
	var src strings.Builder
	src.WriteString(`fn main() {
    let data: [6]u8 = [2, 1, 0, 0, 0, 1]
    var at = 0
    let b: Option[bool] = read_bytes(data, mut at)
    assert(at == 0)
    let n: Option[u16] = read_bytes(data, mut at)
    assert(at == 2)
    match n {
        Some(value) {
            assert(value == 258)
        }
        None {
            assert(false)
        }
    }
    at = 1
    let o: Option[Option[bool]] = read_bytes(data, mut at)
    assert(at == 6)
    match o {
        Some(inner) {
            match inner {
                Some(value) {
                    assert(value)
                }
                None {
                    assert(false)
                }
            }
        }
        None {
            assert(false)
        }
    }
    let positions: [7]i64 = [-9223372036854775808, -1, 0, 5, 6, 7, 9223372036854775807]
    for i in 0..positions.len {
        at = positions[i]
        let empty: Option[[0]u8] = read_bytes(data, mut at)
        assert(at == positions[i])
        match copy(empty) {
            Some(value) {
                assert(at >= 0 and at <= 6)
            }
            None {
                assert(at < 0 or at > 6)
            }
        }
        let byte: Option[u8] = read_bytes(data, mut at)
        match byte {
            Some(value) {
                assert(at == positions[i] + 1)
                assert(value == data[positions[i]])
            }
            None {
                assert(at == positions[i])
                assert(at < 0 or at >= 6)
            }
        }
    }
    at = 0
    let nothing: Option[i32] = read_bytes([], mut at)
    let empty: Option[[0]bool] = read_bytes([], mut at)
    match copy(empty) {
        Some(value) {}
        None {
            assert(false)
        }
    }
    for i in 2..256 {
        let bad: Option[bool] = read_bytes([u8(i)], mut at)
        match bad {
            Some(value) {
                assert(false)
            }
            None {}
        }
        assert(at == 0)
    }
    arena a(16) {
        var raw: List[u8] = alloc_list(mut a, 16)
`)
	for _, tc := range []struct {
		typ, bits string
		values    []uint64
	}{
		{"Option[u8]", "u32", []uint64{2, 255, 256, 257, 65535, 65536, 65537, 16777215, 16777216, 16777217, 4294967295}},
		{"f32", "u32", []uint64{0x7f800001, 0xff800001, 0x7fc00001, 0xffc00000, 0xffffffff}},
		{"f64", "u64", []uint64{0x7ff0000000000001, 0xfff0000000000001, 0x7ff8000000000001, 0xfff8000000000000, 0xffffffffffffffff}},
		{"boolx4", "u32", []uint64{0x02010101}},
	} {
		for i, v := range tc.values {
			id := strings.ReplaceAll(tc.typ, "Option[u8]", "tag")
			fmt.Fprintf(&src, `        clear(mut raw)
        let bits%s%d: %s = %d
        append_bytes(mut raw, bits%s%d)
        let bad%s%d: Option[%s] = read_bytes(raw, mut at)
        assert(at == 0)
        match bad%s%d {
            None {}
            Some(value) {
                assert(false)
            }
        }
`, id, i, tc.bits, v, id, i, id, i, tc.typ, id, i)
		}
	}
	src.WriteString("    }\n}\n")
	runProgram(t, src.String(), "", "", "--sanitize")
}

// Rules 33.1–33.6. Validate each constrained part and every short prefix
// of a fixed record, both directly and as the payload of an option.
func TestBytesFixedRecord(t *testing.T) {
	var src strings.Builder
	src.WriteString(`struct Record {
    count: u16
    active: bool
    speed: f32
    mask: boolx4
    lanes: f32x4
    weight: f64
    tag: [2]u16
    empty: [2][0]bool
}

fn main() {
    let nan32: f32 = 0.0 / 0.0
    let nan64: f64 = 0.0 / 0.0
    let rec = Record{
        count: 258,
        active: true,
        speed: nan32,
        mask: filled(true),
        lanes: filled(nan32),
        weight: nan64,
        tag: [772, 1286],
        empty: zeroed(),
    }
    let tagged: Option[Record] = Some(copy(rec))
`)
	raw, err := hex.DecodeString("0201010000c07f01010101" + strings.Repeat("0000c07f", 4) + "000000000000f87f04030605")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		typ, value string
		tag        []byte
	}{
		{"Record", "rec", nil},
		{"Option[Record]", "tagged", []byte{1, 0, 0, 0}},
	} {
		wire := append(tc.tag, raw...)
		fmt.Fprintf(&src, `    arena mem(256) {
        var encoded: List[u8] = alloc_list(mut mem, 64)
        append_bytes(mut encoded, %s)
        assert(encoded.len == %d)
`, tc.value, len(wire))
		for i, value := range wire {
			fmt.Fprintf(&src, "        assert(encoded[%d] == %d)\n", i, value)
		}
		fmt.Fprintf(&src, `        var data: List[u8] = alloc_list(mut mem, 64)
        append(mut data, 'x')
        var at = 1
        for i in 0..encoded.len {
            let short: Option[%[1]s] = read_bytes(data, mut at)
            match copy(short) {
                None {}
                Some(unexpected) {
                    assert(false)
                }
            }
            assert(at == 1)
            append(mut data, encoded[i])
        }
        let exact: Option[%[1]s] = read_bytes(data, mut at)
        assert(at == data.len)
        match copy(exact) {
            None {
                assert(false)
            }
            Some(value) {}
        }
        at = 1
        append(mut data, 'y')
        let result: Option[%[1]s] = read_bytes(data, mut at)
        assert(at == data.len - 1)
        match copy(result) {
            None {
                assert(false)
            }
            Some(value) {
                var round_trip: List[u8] = alloc_list(mut mem, 64)
                append_bytes(mut round_trip, value)
                assert(round_trip.len == encoded.len)
                for i in 0..encoded.len {
                    assert(round_trip[i] == encoded[i])
                }
            }
        }
`, tc.typ)
		invalid := []int{2, 3, 7, 8, 9, 10, 11, 15, 19, 23, 27}
		if len(tc.tag) != 0 {
			invalid = append(invalid, -len(tc.tag))
		}
		for _, offset := range invalid {
			byteIndex := offset + len(tc.tag)
			fmt.Fprintf(&src, `        if true {
            at = 1
            data[%[1]d] = 2
            let bad: Option[%[2]s] = read_bytes(data, mut at)
            match copy(bad) {
                None {}
                Some(unexpected) {
                    assert(false)
                }
            }
            assert(at == 1)
            data[%[1]d] = %[3]d
        }
`, byteIndex+1, tc.typ, wire[byteIndex])
		}
		src.WriteString("    }\n")
	}
	src.WriteString("}\n")
	runProgram(t, src.String(), "", "", "--sanitize")
}

// Rules 5.6, 11.8 and 33.6. One frame for each of 1,000 levels.
func TestBytesDeep(t *testing.T) {
	var src strings.Builder
	prev := "u8"
	for i := 1; i <= 1000; i++ {
		fmt.Fprintf(&src, "struct S%d {\n    v: %s\n}\n\n", i, prev)
		prev = fmt.Sprintf("S%d", i)
	}
	src.WriteString(`fn main() {
    arena a(1) {
        var data: List[u8] = alloc_list(mut a, 1)
        var at = 0
        let x: S1000 = zeroed()
        append_bytes(mut data, x)
        let y: Option[S999] = read_bytes(data, mut at)
        assert(at == 1)
    }
}
`)
	runProgram(t, src.String(), "", "", "--sanitize")
}

// Rules 11.8 and 33.6. With every part inlined, the C compiler would need
// minutes for these fields. The values pass through the shared functions.
func TestBytesWide(t *testing.T) {
	const fields = 3000
	var src strings.Builder
	src.WriteString("struct Wide {\n    tag: Option[u8]\n")
	for i := range fields {
		fmt.Fprintf(&src, "    x%d: [16]bool\n", i)
	}
	fmt.Fprintf(&src, `}

fn main() {
    arena a(262144) {
        var data: List[u8] = alloc_list(mut a, 60000)
        var value: Wide = zeroed()
        value.x0[0] = true
        value.x%[1]d[15] = true
        append_bytes(mut data, value)
        assert(data.len == %[2]d)
        assert(data[4] == 1)
        assert(data[data.len - 1] == 1)
        var at = 0
        let back: Option[Wide] = read_bytes(data, mut at)
        assert(at == data.len)
        match copy(back) {
            None {
                assert(false)
            }
            Some(wide) {
                assert(wide.x0[0] and wide.x%[1]d[15] and not wide.x1[0])
            }
        }
        data[data.len - 2] = 2
        at = 0
        let bad: Option[Wide] = read_bytes(data, mut at)
        assert(at == 0)
    }
}
`, fields-1, 4+16*fields)
	began := time.Now()
	runProgram(t, src.String(), "", "")
	if took := time.Since(began); took > 20*time.Second {
		t.Errorf("the build took %v", took)
	}
}

// Rule 33.6. Empty fields count no parts, so the limit of 128 does not stop
// thousands of them: there must be no C for them.
func TestBytesManyEmptyFields(t *testing.T) {
	var src strings.Builder
	src.WriteString("struct Many {\n    tag: Option[u8]\n")
	for i := range 10000 {
		fmt.Fprintf(&src, "    x%d: [0]u8\n", i)
	}
	src.WriteString(`    last: u8
}

fn main() {
    arena a(16) {
        var data: List[u8] = alloc_list(mut a, 16)
        var value: Many = zeroed()
        value.last = 42
        append_bytes(mut data, value)
        var at = 0
        let back: Option[Many] = read_bytes(data, mut at)
        assert(at == 5)
        match copy(back) {
            None {
                assert(false)
            }
            Some(v) {
                assert(v.last == 42)
            }
        }
    }
}
`)
	began := time.Now()
	runProgram(t, src.String(), "", "")
	if took := time.Since(began); took > 20*time.Second {
		t.Errorf("the build took %v", took)
	}
}

// The same for many calls in one function: 1,000 took 78 seconds.
func TestBytesManyCalls(t *testing.T) {
	const calls = 1000
	var src strings.Builder
	fmt.Fprintf(&src, `fn main() {
    arena a(32000) {
        var data: List[u8] = alloc_list(mut a, %d)
        var at = 0
        var v: [16]bool = zeroed()
        v[15] = true
`, 16*calls)
	src.WriteString(strings.Repeat("        append_bytes(mut data, v)\n", calls))
	for i := range calls {
		fmt.Fprintf(&src, "        let r%d: Option[[16]bool] = read_bytes(data, mut at)\n", i)
	}
	fmt.Fprintf(&src, `        assert(data.len == %[1]d and at == %[1]d)
        assert(data[data.len - 1] == 1 and data[data.len - 2] == 0)
        match copy(r%[2]d) {
            Some(last) {
                assert(last[15] and not last[14])
            }
            None {
                assert(false)
            }
        }
        data[3] = 2
        at = 0
        let bad: Option[[16]bool] = read_bytes(data, mut at)
        assert(at == 0)
    }
}
`, 16*calls, calls-1)
	began := time.Now()
	runProgram(t, src.String(), "", "")
	if took := time.Since(began); took > 20*time.Second {
		t.Errorf("the build took %v", took)
	}
}

// Rules 14.9 and 33.1–33.4. GCC devirtualization can take exponential time to
// compile the byte helpers when both cases carry the same nested union.
func TestBytesNestedTaggedPayloads(t *testing.T) {
	const levels = 60
	const leaf = 173
	var source strings.Builder
	source.WriteString("union U0 {\n    Leaf(u8)\n}\n\n")
	for level := 1; level <= levels; level++ {
		fmt.Fprintf(&source, "union U%d {\n    A(U%d)\n    B(U%[2]d)\n}\n\n", level, level-1)
	}
	source.WriteString(`fn main() {
    arena a(1024) {
        var data: List[u8] = alloc_list(mut a, 256)
        let value = `)
	// Each tag occupies four little-endian bytes, from U60 down to U0.
	var encoding [245]byte
	for level := levels; level >= 1; level-- {
		variant := "A"
		if level == levels || level == 20 || level == 1 {
			variant = "B"
			encoding[(levels-level)*4] = 1
		}
		fmt.Fprintf(&source, "U%d.%s(", level, variant)
	}
	encoding[len(encoding)-1] = leaf
	fmt.Fprintf(&source, "U0.Leaf(%d)%s\n", leaf, strings.Repeat(")", levels))
	fmt.Fprintf(&source, `        append_bytes(mut data, value)
        assert(data.len == %d)
`, len(encoding))
	for i, b := range encoding {
		fmt.Fprintf(&source, "        assert(data[%d] == %d)\n", i, b)
	}
	fmt.Fprintf(&source, `        var at = 0
        let read: Option[U%d] = read_bytes(data, mut at)
        assert(at == data.len)
        match read {
            None {
                assert(false)
            }
            Some(decoded) {
                var encoded: List[u8] = alloc_list(mut a, 256)
                append_bytes(mut encoded, decoded)
                assert(encoded.len == data.len)
                for i in 0..data.len {
                    assert(encoded[i] == data[i])
                }
            }
        }
    }
}
`, levels)
	bin := testCLI(t)
	dir := t.TempDir()
	path := testFile(t, filepath.Join(dir, "nested.chi"), source.String(), 0600)
	for _, name := range []string{"clang", "gcc"} {
		t.Run(name, func(t *testing.T) {
			cc, err := exec.LookPath(name)
			if err != nil {
				t.Skipf("%s is unavailable: %v", name, err)
			}
			dir := t.TempDir()
			exe := filepath.Join(dir, "nested")
			ctx := testCommandContext(t)
			cmd := exec.CommandContext(ctx, bin, "build", path, "-o", exe, "--no-cache")
			// The last value for each key in cmd.Env takes precedence.
			cmd.Env = append(os.Environ(), "CC="+cc, "TMPDIR="+dir)
			// The C driver and its children inherit the Chidoli command's group.
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			cmd.Cancel = func() error {
				err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				if errors.Is(err, syscall.ESRCH) {
					return os.ErrProcessDone
				}
				return err
			}
			cmd.WaitDelay = 2 * time.Second
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("build nested tagged types with %s: %v (context: %v)\n%s", cc, err, ctx.Err(), out)
			}
			if out, err := testCommand(t, exe).CombinedOutput(); err != nil || len(out) != 0 {
				t.Fatalf("nested tagged round trip: %v, output %q", err, out)
			}
		})
	}
}

// Rules 5.6 and 33.4. Keep the two largest temporaries in separate frames.
func TestBytesSizeLimit(t *testing.T) {
	runProgram(t, `fn write(data: mut List[u8], x: ref [16777216]u8) {
    append_bytes(mut data, x)
}

fn read(data: ref []u8) {
    var at = 0
    let value: Option[[16777212]u8] = read_bytes(data, mut at)
    print(at)
}

fn fill(out: mut List[u8]) {
    let x: [16777216]u8 = zeroed()
    write(mut out, x)
}

fn main() {
    arena a(16777216) {
        var out: List[u8] = alloc_list(mut a, 16777216)
        fill(mut out)
        print(out.len)
        read(out)
    }
}
`, "16777216\n16777212\n", "", "--sanitize")
}

// Rules 11.8, 12.6 and 33.6. The frame must not grow with the columns.
func TestBytesWideColumns(t *testing.T) {
	var src strings.Builder
	src.WriteString("struct Wide {\n")
	const columns = 1000
	for i := range columns {
		fmt.Fprintf(&src, "    f%d: %s\n", i, []string{"f32", "u8", "[3]u8", "i64"}[i%4])
	}
	src.WriteString(`}

fn main() {
    arena a(16000) {
        var out: List[u8] = alloc_list(mut a, 8000)
        var x: soa [2]Wide = zeroed()
        x[1].f0 = 1.5
        x[0].f999 = -2
        x[1].f999 = 7
        append_bytes(mut out, x)
        assert(out.len == 8000)
        assert(out[3992] == 254)
        var at = 0
        let read: Option[soa [2]Wide] = read_bytes(out, mut at)
        assert(at == 8000)
        match copy(read) {
            Some(v) {
                assert(v[1].f0 == 1.5)
                assert(v[0].f999 == -2)
                assert(v[1].f999 == 7)
            }
            None {
                assert(false)
            }
        }
        at = 1
        let short: Option[soa [2]Wide] = read_bytes(out, mut at)
        assert(at == 1)
    }
}
`)
	runProgram(t, src.String(), "", "", "--sanitize")
}

// Rules 11.8 and 33.6. Each writer and reader has 128 parts on its own.
// Give main enough frame space to inline them all under the need test.
func TestBytesManyFunctions(t *testing.T) {
	const pairs = 120
	var src strings.Builder
	for i := range pairs {
		fmt.Fprintf(&src, "fn write%d(data: mut List[u8], v: ref [16]bool) {\n", i)
		src.WriteString(strings.Repeat("    append_bytes(mut data, v)\n", 8))
		fmt.Fprintf(&src, "}\n\nfn read%d(data: ref []u8, at: mut i64) {\n", i)
		for j := range 8 {
			fmt.Fprintf(&src, "    let r%d: Option[[16]bool] = read_bytes(data, mut at)\n", j)
		}
		src.WriteString("}\n\n")
	}
	fmt.Fprintf(&src, `fn main() {
    var room: [1048576]u8 = zeroed()
    arena a(32000) {
        var data: List[u8] = alloc_list(mut a, %d)
        var v: [16]bool = zeroed()
        v[15] = true
        var at = 0
`, 128*pairs)
	for i := range pairs {
		fmt.Fprintf(&src, "        write%d(mut data, v)\n", i)
	}
	for i := range pairs {
		fmt.Fprintf(&src, "        read%d(data, mut at)\n", i)
	}
	fmt.Fprintf(&src, `        assert(data.len == %d and at == data.len)
        assert(data[15] == 1 and data[14] == 0)
    }
}
`, 128*pairs)
	began := time.Now()
	runProgram(t, src.String(), "", "", "--no-cache")
	if took := time.Since(began); took > 20*time.Second {
		t.Errorf("the build took %v", took)
	}
}
