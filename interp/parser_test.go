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

// 5.14, 37.2, 37.4: drop Some(1), drop Some(2)?, and drop inside a generic
// function instantiated twice. Also check that bare Ok, None and union cases
// remain rejected by the parser after drop and as call? statements, while
// parenthesized Ok(x)/Err(x)/Some(x) reach the checker.
func TestDropBuiltinsAndGenericDrop(t *testing.T) {
	t.Parallel()

	t.Run("drop_some_and_drop_some_question", func(t *testing.T) {
		t.Parallel()
		src := `fn step(n: i64) -> Option[i64] {
    drop Some(1)
    drop Some(2)?
    return Some(n + 3)
}

fn main() {
    if step(4) is Some(v) {
        print(v)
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
		if out.String() != "7\n" {
			t.Fatalf("got %q, want %q", out.String(), "7\n")
		}
	})

	t.Run("drop_in_generic_used_twice", func(t *testing.T) {
		t.Parallel()
		src := `fn keep[T](v: T) -> T {
    return copy(v)
}

fn waste[T](v: T) {
    drop keep(copy(v))
}

fn main() {
    waste(10)
    waste(true)
    print(1)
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
		if out.String() != "1\n" {
			t.Fatalf("got %q, want %q", out.String(), "1\n")
		}
	})

	t.Run("parser_rejects_non_call_case_values", func(t *testing.T) {
		t.Parallel()
		bad := []struct {
			name string
			src  string
		}{
			{"drop_bare_ok", "fn main() {\n    drop Ok\n}\n"},
			{"drop_none", "fn main() {\n    drop None\n}\n"},
			{"drop_union_case", "union U {\n    A(i64)\n}\nfn main() {\n    drop U.A(1)\n}\n"},
			{"bare_ok_question_stmt", "fn f() -> Result[bool] {\n    Ok?\n    return Ok\n}\nfn main() {}\n"},
			{"none_question_stmt", "fn f() -> Option[i64] {\n    None?\n    return None\n}\nfn main() {}\n"},
			{"union_case_question_stmt", "union U {\n    A(i64)\n}\nfn main() {\n    U.A(1)?\n}\n"},
		}
		for _, tc := range bad {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				toks, err := Lex([]byte(tc.src))
				if err != nil {
					t.Fatalf("Lex: %v", err)
				}
				if _, err := Parse(toks); err == nil {
					t.Fatalf("Parse succeeded for %s, want error", tc.name)
				}
			})
		}
	})

	t.Run("parser_accepts_paren_builtins_and_checker_reports", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			src  string
		}{
			{"drop_ok_paren", "fn main() {\n    drop Ok(1)\n}\n"},
			{"drop_err_paren", "fn main() {\n    drop Err(1)\n}\n"},
			{"some_question_stmt", "fn f() -> Option[i64] {\n    Some(1)?\n    return None\n}\nfn main() {}\n"},
			{"ok_question_stmt", "fn f() -> Result[bool] {\n    Ok(1)?\n    return Ok\n}\nfn main() {}\n"},
			{"err_question_stmt", "fn f() -> Result[bool] {\n    Err(true)?\n    return Ok\n}\nfn main() {}\n"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				toks, err := Lex([]byte(tc.src))
				if err != nil {
					t.Fatalf("Lex: %v", err)
				}
				prog, err := Parse(toks)
				if err != nil {
					t.Fatalf("Parse failed for %s: %v", tc.name, err)
				}
				if _, err := Check(prog); err == nil {
					t.Fatalf("Check succeeded for %s, want error", tc.name)
				}
			})
		}
	})
}
