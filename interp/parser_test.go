package interp

import (
	"bytes"
	"fmt"
	"testing"
)

func TestParseBitwiseShiftAddPrecedence(t *testing.T) {
	t.Parallel()
	// Grammar (section 3): | < ^ < & < (<<, >>) < +.
	cases := []struct {
		name  string
		expr  string
		paren string
		want  string
	}{
		{"bor_bxor_band", "32 | 57 ^ 32 & 58", "32 | (57 ^ (32 & 58))", "57"},
		{"band_shl", "6 & 1 << 2", "6 & (1 << 2)", "4"},
		{"shl_band", "1 << 2 & 3", "(1 << 2) & 3", "0"},
		{"band_shr", "5 & 8 >> 1", "5 & (8 >> 1)", "4"},
		{"shl_add", "1 << 1 + 2", "1 << (1 + 2)", "8"},
		{"add_shl", "1 + 2 << 1", "(1 + 2) << 1", "6"},
		{"shr_add", "16 >> 1 + 1", "16 >> (1 + 1)", "4"},
		{"add_shr", "4 + 4 >> 1", "(4 + 4) >> 1", "4"},
		{"all_five", "1 | 2 ^ 6 & 1 << 1 + 1", "1 | (2 ^ (6 & (1 << (1 + 1))))", "7"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := fmt.Sprintf("fn main() {\n    let a: u8 = %s\n    let b: u8 = %s\n    print(a)\n    print(b)\n}\n", tc.expr, tc.paren)
			cp := mustCheck(t, src)
			var out bytes.Buffer
			stop := Run(cp, RunOptions{
				VirtualClock: true,
				WriteLine: func(line []byte) error {
					out.Write(line)
					return nil
				},
			})
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			want := tc.want + "\n" + tc.want + "\n"
			if out.String() != want {
				t.Fatalf("%s: got %q, want %q", tc.expr, out.String(), want)
			}
		})
	}
}

func TestParseAndRunExport(t *testing.T) {
	t.Parallel()
	src := `pub struct Shot {
    at: Vec2
    speed: Vec2
}

pub struct World {
    shots: Pool[Shot]
    frame: i64
}

export "game_start"

export "game_open" fn open(storage: mut Arena, shots: i64) -> World {
    return World{shots: alloc_pool(mut storage, shots), frame: 0}
}

@noalloc
pub export "game_step" fn step(world: mut World, fire: bool) -> i64 {
    world.frame += 1
    if fire {
        let h = insert(mut world.shots, Shot{at: Vec2{x: 0.0, y: 0.0}, speed: Vec2{x: 1.0, y: 0.5}})
    }
    return world.shots.rows.len
}

fn main() {
    arena mem(4096) {
        var world = World{shots: alloc_pool(mut mem, 4), frame: 0}
        print(step(mut world, true))
        print(world.frame)
    }
}
`
	cp := mustCheck(t, src)
	var out bytes.Buffer
	stop := Run(cp, RunOptions{
		VirtualClock: true,
		WriteLine: func(line []byte) error {
			out.Write(line)
			return nil
		},
	})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if out.String() != "1\n1\n" {
		t.Fatalf("got %q, want %q", out.String(), "1\n1\n")
	}
}

// 3, 35: every TokenKind must be handled by isAssignOp, with true for exactly
// the assignment operators of the grammar and false for every other token kind
// (TokExport among them), and "print(1) export" must report a syntax error
// rather than panicking.
func TestIsAssignOpAllTokensAndExportAfterStmt(t *testing.T) {
	t.Parallel()
	wantAssign := map[TokenKind]bool{
		TokEq:        true,
		TokPlusEq:    true,
		TokMinusEq:   true,
		TokStarEq:    true,
		TokSlashEq:   true,
		TokPercentEq: true,
		TokAmpEq:     true,
		TokPipeEq:    true,
		TokCaretEq:   true,
		TokShlEq:     true,
		TokShrEq:     true,
	}
	for k := TokenKind(0); k < tokKindCount; k++ {
		if got := isAssignOp(k); got != wantAssign[k] {
			t.Errorf("isAssignOp(%v) = %v, want %v", k, got, wantAssign[k])
		}
	}

	tokens, err := Lex([]byte("fn main() {\n    print(1) export\n}\n"))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	if _, err := Parse(tokens); err == nil {
		t.Fatalf("Parse succeeded for 'print(1) export', want syntax error")
	}
}
