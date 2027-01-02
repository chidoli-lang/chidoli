package interp

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"
	"weak"
)

func runWithStops(t *testing.T, src string, startPoolsMade, startSlotGen uint32) (stdout string, caught []*StopError, finalStop *StopError) {
	t.Helper()
	cp := mustCheck(t, src)
	var out bytes.Buffer
	finalStop, _ = runWithPoolState(cp, RunOptions{
		VirtualClock: true,
		WriteLine: func(b []byte) error {
			out.Write(b)
			return nil
		},
		OnStop: func(se *StopError) {
			cpErr := *se
			caught = append(caught, &cpErr)
		},
	}, startPoolsMade, startSlotGen)
	return out.String(), caught, finalStop
}

func TestAttemptStopTypeAndFrameCost(t *testing.T) {
	t.Parallel()

	if TypeStop.Size != 8 || TypeStop.Align != 8 || !TypeStop.IsByteType() {
		t.Fatalf("TypeStop: size=%d align=%d byte=%v, want 8, 8, true",
			TypeStop.Size, TypeStop.Align, TypeStop.IsByteType())
	}

	// 11.3, 34.9: attempt adds 512 + 16 (mut a) + Result[i64, Stop].Size(16) + inner call(8) + arg x(16) = 568.
	// main has: 256 + arena(24) + cap 64(8) + var x(8) + 0(8) + let r: Result[i64, Stop](16) + attempt(568) = 888.
	const src = `fn bump(x: mut i64) -> i64 {
    return x
}

fn main() {
    arena a(64) {
        var x: i64 = 0
        let r = attempt(mut a, bump(mut x))
    }
}
`
	cp := mustCheck(t, src)
	const wantMainCost = 256 + 24 + 8 + 8 + 8 + 16 + (16 + 512 + 16 + 8 + 16)
	if cp.Main.FrameCost != wantMainCost {
		t.Fatalf("main FrameCost = %d, want %d", cp.Main.FrameCost, wantMainCost)
	}
}

// TestAttemptInvalidMemoryWatch checks that the interpreter's invalid-memory
// watch catches views (slices, column slices, lists, pools, maps, saves,
// strings) and rows (list, pool, map) from a discarded attempt, including when
// an inner attempt was kept and an outer attempt was discarded.
func TestAttemptInvalidMemoryWatch(t *testing.T) {
	t.Parallel()

	// 1. Views allocated from a mut Arena inside a discarded attempt (direct and
	// kept-inner-then-discarded-outer) are invalidated when the attempt is discarded.
	t.Run("views_from_discarded_attempt", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{
			allocArenaMem: func(n int64) ([]byte, error) { return make([]byte, n), nil },
			freeArenaMem:  func([]byte) {},
		}
		ar := &arenaObj{capacity: 1024}
		ar.mem = &memObj{arena: ar, buf: make([]byte, 1024)}

		// Snapshot ar for an outer attempt, then snapshot again for an inner attempt,
		// using the same helpers that execAttempt uses.
		beginArenaAttempt := func(a *arenaObj) attemptSnapshot {
			snap := newArenaAttemptSnap(a)
			snap.activateArena()
			return snap
		}

		// Allocate a pre-attempt slice that must remain valid after discard.
		preMem, preOff := ev.allocArena(ar, 2, 8, 8, Pos{})
		preSlice := &sliceView{mem: preMem, off: preOff, elemType: TypeI64, length: 2}

		outerSnap := beginArenaAttempt(ar)
		// Direct allocation in outer attempt: slice, zero-len slice, soa slice, list, pool, map, saves, str.
		pairType := ComputeStructLayout("Pair", []StructField{
			{Name: "a", Type: TypeI64},
			{Name: "b", Type: TypeI32},
		})
		soaSliceType := NewSoaSliceType(pairType)
		sMem, sOff := ev.allocArena(ar, 2, 8, 8, Pos{})
		leakedSlice := &sliceView{mem: sMem, off: sOff, elemType: TypeI64, length: 2}
		zMem, zOff := ev.allocArena(ar, 0, 8, 8, Pos{})
		leakedZero := &sliceView{mem: zMem, off: zOff, elemType: TypeI64, length: 0}
		soaMem, soaOff, soaTotal := ev.allocSoaArena(ar, 2, pairType, Pos{})
		leakedSoaSlice := &soaSliceView{mem: soaMem, off: soaOff, elemType: pairType, length: 2, totalSize: soaTotal}
		leakedList := &listHeader{mem: sMem, off: sOff, elemType: TypeI64, length: 0, capacity: 2}
		leakedStr := &strView{mem: sMem, off: sOff, length: 2}
		leakedPool := ev.allocPool(ar, 2, TypeI64, Pos{})
		leakedMap := ev.allocMap(ar, 2, TypeI64, TypeI64, Pos{})
		leakedSaves := ev.allocSaves(ar, NewPoolType(TypeI64), leakedPool, 1, Pos{})

		// Kept inner attempt allocates a slice; outer attempt is then discarded.
		innerSnap := beginArenaAttempt(ar)
		inMem, inOff := ev.allocArena(ar, 2, 8, 8, Pos{})
		leakedKeptInner := &sliceView{mem: inMem, off: inOff, elemType: TypeI64, length: 2}
		innerSnap.finishKept()

		// Kept inner slice is still valid while outer is running.
		checkRef(TySlice, leakedKeptInner)

		// Kept inner attempt allocates only a pool; outer attempt is then discarded.
		innerPoolSnap := beginArenaAttempt(ar)
		leakedKeptInnerPool := ev.allocPool(ar, 2, TypeI64, Pos{})
		innerPoolSnap.finishKept()
		checkPool(leakedKeptInnerPool)

		// Discard outer attempt: every view from outer AND from kept inner must fail checkRef.
		outerSnap.restore()

		// Pre-attempt slice stays valid.
		checkRef(TySlice, preSlice)

		expectDiscarded := func(name string, fn func()) {
			t.Helper()
			defer func() {
				r := recover()
				se, ok := r.(*StopError)
				if !ok || !se.IsInternal || !strings.Contains(se.Msg, "access through view from discarded attempt") {
					t.Fatalf("%s: got panic %+v, want discarded-attempt internal error", name, r)
				}
			}()
			fn()
		}

		expectDiscarded("slice", func() { checkRef(TySlice, leakedSlice) })
		expectDiscarded("zero_len_slice", func() { checkRef(TySlice, leakedZero) })
		expectDiscarded("soa_slice", func() { checkRef(TySoaSlice, leakedSoaSlice) })
		expectDiscarded("borrow_soa_slice", func() {
			ev.makeBorrow(placeRef{typ: soaSliceType, ref: leakedSoaSlice}, soaSliceType, false)
		})
		expectDiscarded("borrow_soa_column", func() {
			ev.makeBorrow(placeRef{
				mem:      leakedSoaSlice.mem,
				off:      leakedSoaSlice.off,
				typ:      NewSoaColumnType(TypeI64),
				ref:      leakedSoaSlice,
				soaLen:   leakedSoaSlice.length,
				soaIndex: 0,
			}, NewSliceType(TypeI64), false)
		})
		expectDiscarded("list", func() { checkRef(TyList, leakedList) })
		expectDiscarded("str", func() { checkRef(TyStr, leakedStr) })
		expectDiscarded("pool", func() { checkPool(leakedPool) })
		expectDiscarded("map", func() { checkMap(leakedMap) })
		expectDiscarded("saves", func() { checkSaves(leakedSaves) })
		expectDiscarded("kept_inner_then_discarded_outer", func() { checkRef(TySlice, leakedKeptInner) })
		expectDiscarded("kept_inner_pool_then_discarded_outer", func() { checkPool(leakedKeptInnerPool) })
	})

	// 2. Row watches: list, pool, and map rows shortened or modified by an attempt on RHS.
	watchCases := []struct {
		name    string
		src     string
		wantMsg string
	}{
		{
			name: "list_row_shortened_by_attempt_on_rhs",
			src: `fn clear_and_keep(l: mut List[i64]) -> i64 {
    clear(mut l)
    return 42
}

fn match_or_zero(r: Result[i64, Stop]) -> i64 {
    match r {
        Ok(v) {
            return v
        }
        Err(stop) {
            return 0
        }
    }
}

fn main() {
    arena att(128) {
        arena work(64) {
            var xs: List[i64] = alloc_list(mut work, 4)
            append(mut xs, 1)
            xs[0] = match_or_zero(attempt(mut att, clear_and_keep(mut xs)))
        }
    }
}
`,
			wantMsg: "assignment to list element 0 past length 0",
		},
		{
			name: "pool_row_removed_by_attempt_on_rhs",
			src: `fn rem_and_keep(p: mut Pool[i64], h: Handle[i64]) -> i64 {
    let old = remove(mut p, h)
    return 42
}

fn match_or_zero(r: Result[i64, Stop]) -> i64 {
    match r {
        Ok(v) {
            return v
        }
        Err(stop) {
            return 0
        }
    }
}

fn main() {
    arena att(256) {
        arena work(256) {
            var p: Pool[i64] = alloc_pool(mut work, 4)
            let h = insert(mut p, 1)
            p.rows[0] = match_or_zero(attempt(mut att, rem_and_keep(mut p, h)))
        }
    }
}
`,
			wantMsg: "assignment to pool row 0 past length 0",
		},
		{
			name: "map_row_modified_by_discarded_attempt_on_rhs",
			src: `fn touch_and_fail(m: mut Map[i64, i64]) -> Result[i64, i64] {
    let o = put(mut m, 2, 20)
    return Err(1)
}

fn unwrap_code(r: Result[Result[i64, i64], Stop]) -> i64 {
    return 99
}

fn main() {
    arena att(256) {
        arena work(256) {
            var m: Map[i64, i64] = alloc_map(mut work, 4)
            let o = put(mut m, 1, 10)
            m.values[0] = unwrap_code(attempt(mut att, touch_and_fail(mut m)))
        }
    }
}
`,
			wantMsg: "assignment to map row 0 after map was modified",
		},
	}

	for _, tc := range watchCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, stop, _ := runCollect(t, tc.src)
			if stop == nil || !stop.IsInternal || !strings.Contains(stop.Msg, tc.wantMsg) {
				t.Fatalf("got stop=%+v, want internal error containing %q", stop, tc.wantMsg)
			}
		})
	}
}

// TestAttemptEndOfGenerations checks 32.4 and 34.5 when a pool starts near
// MaxUint32: reaching 4,294,967,294 in a discarded attempt raises lowGen to
// 4,294,967,295 so every later insert stops with R0506, even if slots are free,
// while another pool in the same struct still works.
func TestAttemptEndOfGenerations(t *testing.T) {
	t.Parallel()

	const src = `struct World {
    a: Pool[i64]
    b: Pool[i64]
}

fn bump_a(w: mut World) -> Result[i64, Handle[i64]] {
    let h = insert(mut w.a, 10)
    return Err(h)
}

fn try_insert_a(w: mut World) -> i64 {
    let h = insert(mut w.a, 20)
    return w.a.rows.len
}

fn main() {
    arena store(512) {
        arena att(512) {
            var w = World{
                a: alloc_pool(mut store, 2),
                b: alloc_pool(mut store, 2),
            }
            // Gen MaxUint32-2 in discarded attempt -> lowGen becomes MaxUint32-1.
            let r1 = attempt(mut att, bump_a(mut w))
            // Gen MaxUint32-1 in discarded attempt -> lowGen becomes MaxUint32 (exhausted).
            let r2 = attempt(mut att, bump_a(mut w))
            // Now every insert into w.a stops with R0506, even though w.a has 2 free slots.
            match attempt(mut att, try_insert_a(mut w)) {
                Ok(v) {
                    assert(false)
                }
                Err(stop) {
                    print(stop.code)
                }
            }
            // w.b was untouched and still accepts inserts.
            let hb = insert(mut w.b, 99)
            print(w.b.rows.len)
            print(w.b.rows[0])
        }
    }
}
`
	out, caught, stop := runWithStops(t, src, 0, math.MaxUint32-2)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if out != "506\n1\n99\n" {
		t.Fatalf("stdout = %q, want %q", out, "506\n1\n99\n")
	}
	if len(caught) != 1 || caught[0].Code != "R0506" {
		t.Fatalf("caught = %+v, want 1 R0506", caught)
	}
}

// TestAttemptR0507AndPoolIDNotPutBack checks 34.5 and 34.11: R0507 is caught
// by an attempt, and pool IDs allocated in a discarded attempt are not reused.
func TestAttemptR0507AndPoolIDNotPutBack(t *testing.T) {
	t.Parallel()

	const src = `fn make_one(a: mut Arena) -> Result[i64, i64] {
    let p: Pool[i64] = alloc_pool(mut a, 0)
    return Err(1)
}

fn try_alloc(a: mut Arena) -> i64 {
    let p: Pool[i64] = alloc_pool(mut a, 0)
    return 1
}

fn main() {
    arena att(64) {
        arena work(64) {
            // Takes the last pool id (MaxUint32) in a discarded attempt.
            let r1 = attempt(mut att, make_one(mut work))
            // Pool id is not put back, so the next alloc_pool stops with R0507 (caught).
            match attempt(mut att, try_alloc(mut work)) {
                Ok(v) {
                    assert(false)
                }
                Err(stop) {
                    print(stop.code)
                }
            }
        }
    }
}
`
	out, caught, stop := runWithStops(t, src, math.MaxUint32-1, 1)
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	if out != "507\n" {
		t.Fatalf("stdout = %q, want %q", out, "507\n")
	}
	if len(caught) != 1 || caught[0].Code != "R0507" || caught[0].Pos.Line != 7 || caught[0].Pos.Col != 24 {
		t.Fatalf("caught = %+v, want 1 R0507 at line 7 col 24", caught)
	}
}

// TestAttemptStoppedPoolIDNotPutBack checks 10.10 and 34.5: a pool number
// used in a stopped attempt is not given again after the stop.
func TestAttemptStoppedPoolIDNotPutBack(t *testing.T) {
	t.Parallel()

	const src = `fn make_and_stop(a: mut Arena) -> i64 {
    let p: Pool[i64] = alloc_pool(mut a, 0)
    assert(false)
    return 0
}

fn main() {
    arena att(64) {
        arena work(64) {
            match attempt(mut att, make_and_stop(mut work)) {
                Ok(v) {
                    assert(false)
                }
                Err(stop) {
                    print(stop.code)
                }
            }
            let p: Pool[i64] = alloc_pool(mut work, 0)
            print(p.rows.len)
        }
    }
}
`
	out, caught, stop := runWithStops(t, src, math.MaxUint32-1, 1)
	if out != "301\n" {
		t.Fatalf("stdout = %q, want %q", out, "301\n")
	}
	if len(caught) != 1 || caught[0].Code != "R0301" || caught[0].Pos.Line != 3 || caught[0].Pos.Col != 5 {
		t.Fatalf("caught = %+v, want 1 R0301 at line 3 col 5", caught)
	}
	if stop == nil || stop.Code != "R0507" || stop.Pos.Line != 18 || stop.Pos.Col != 32 {
		t.Fatalf("stop = %+v, want R0507 at line 18 col 32", stop)
	}
}

// TestAttemptUncaughtStopsAndReplay checks 34.6 and 18.5:
//   - record replay continues across a caught stop;
//   - R0601, R0602, exit 103 (write error), exit 104 (arena refusal), and
//     unrecorded extern calls are NOT caught by an attempt.
func TestAttemptUncaughtStopsAndReplay(t *testing.T) {
	t.Parallel()

	const src = `extern "abs" fn absolute(x: i32) -> i32

fn call_and_stop(n: i32) -> i32 {
    let v = absolute(n)
    print(v)
    assert(false)
    return v
}

fn call_ok(n: i32) -> i32 {
    return absolute(n)
}

fn main() {
    arena room(0) {
        match attempt(mut room, call_and_stop(-3)) {
            Ok(v) {
                print(v)
            }
            Err(stop) {
                print(stop.code)
            }
        }
        match attempt(mut room, call_ok(-7)) {
            Ok(v) {
                print(v)
            }
            Err(stop) {
                print(stop.code)
            }
        }
    }
}
`
	cp := mustCheck(t, src)
	hash := fmt.Sprintf("%x", recordProgramHash([]byte(src)))

	// 1. Valid replay across a caught stop.
	t.Run("replay_across_caught_stop", func(t *testing.T) {
		recData := "chidoli-record v0.7.0\nprogram " + hash + "\ncall abs -3 = 3\ncall abs -7 = 7\n"
		rec, err := openRecord(t, src, recData)
		if err != nil {
			t.Fatalf("openRecord: %v", err)
		}
		defer rec.Close()
		var out bytes.Buffer
		var caught []*StopError
		stop := Run(cp, RunOptions{
			Replay: rec,
			WriteLine: func(b []byte) error {
				out.Write(b)
				return nil
			},
			OnStop: func(se *StopError) {
				cpErr := *se
				caught = append(caught, &cpErr)
			},
		})
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if out.String() != "3\n301\n7\n" {
			t.Fatalf("stdout = %q, want %q", out.String(), "3\n301\n7\n")
		}
		if len(caught) != 1 || caught[0].Code != "R0301" {
			t.Fatalf("caught = %+v, want 1 R0301", caught)
		}
	})

	// 2. R0601 inside attempt is NOT caught (34.6).
	t.Run("r0601_not_caught", func(t *testing.T) {
		recData := "chidoli-record v0.7.0\nprogram " + hash + "\ncall abs -4 = 4\n"
		rec, err := openRecord(t, src, recData)
		if err != nil {
			t.Fatalf("openRecord: %v", err)
		}
		defer rec.Close()
		var out bytes.Buffer
		var caught []*StopError
		stop := Run(cp, RunOptions{
			Replay: rec,
			WriteLine: func(b []byte) error {
				out.Write(b)
				return nil
			},
			OnStop: func(se *StopError) {
				cpErr := *se
				caught = append(caught, &cpErr)
			},
		})
		if stop == nil || stop.Code != "R0601" {
			t.Fatalf("stop = %+v, want R0601", stop)
		}
		if out.Len() != 0 || len(caught) != 0 {
			t.Fatalf("stdout=%q caught=%d, want empty", out.String(), len(caught))
		}
	})

	// 3. R0602 at end of main after attempts is NOT caught (34.6).
	t.Run("r0602_not_caught", func(t *testing.T) {
		recData := "chidoli-record v0.7.0\nprogram " + hash + "\ncall abs -3 = 3\ncall abs -7 = 7\ncall abs -1 = 1\n"
		rec, err := openRecord(t, src, recData)
		if err != nil {
			t.Fatalf("openRecord: %v", err)
		}
		defer rec.Close()
		var out bytes.Buffer
		stop := Run(cp, RunOptions{
			Replay: rec,
			WriteLine: func(b []byte) error {
				out.Write(b)
				return nil
			},
		})
		if stop == nil || stop.Code != "R0602" {
			t.Fatalf("stop = %+v, want R0602", stop)
		}
		if out.String() != "3\n301\n7\n" {
			t.Fatalf("stdout = %q, want %q", out.String(), "3\n301\n7\n")
		}
	})

	// 4. Write error (exit 103) inside attempt is NOT caught (34.6).
	t.Run("write_err_103_not_caught", func(t *testing.T) {
		const wsrc = `fn do_print() -> i64 {
    print(1)
    return 1
}

fn main() {
    arena room(0) {
        let r = attempt(mut room, do_print())
    }
}
`
		wcp := mustCheck(t, wsrc)
		stop := Run(wcp, RunOptions{
			WriteLine: func([]byte) error {
				return errors.New("broken pipe")
			},
		})
		if stop == nil || !stop.IsWriteErr {
			t.Fatalf("stop = %+v, want IsWriteErr", stop)
		}
	})

	// 5. Arena memory refusal (exit 104) inside attempt is NOT caught (34.6).
	t.Run("mem_err_104_not_caught", func(t *testing.T) {
		const msrc = `fn open_one() -> i64 {
    arena inner(64) {
        return 1
    }
}

fn main() {
    arena room(0) {
        let r = attempt(mut room, open_one())
    }
}
`
		mcp := mustCheck(t, msrc)
		stop := Run(mcp, RunOptions{
			AllocArena: func(size int64) ([]byte, error) {
				if size == 64 {
					return nil, errors.New("refused")
				}
				return make([]byte, size), nil
			},
			FreeArena: func([]byte) {},
		})
		if stop == nil || !stop.IsMemErr {
			t.Fatalf("stop = %+v, want IsMemErr", stop)
		}
	})

	// 6. Unrecorded extern call inside attempt is NOT caught (12.5, 34.6).
	t.Run("unrecorded_extern_not_caught", func(t *testing.T) {
		var out bytes.Buffer
		var caught []*StopError
		stop := Run(cp, RunOptions{
			VirtualClock: true,
			WriteLine: func(b []byte) error {
				out.Write(b)
				return nil
			},
			OnStop: func(se *StopError) {
				cpErr := *se
				caught = append(caught, &cpErr)
			},
		})
		if stop == nil || !stop.IsExtern {
			t.Fatalf("stop = %+v, want IsExtern", stop)
		}
		if out.Len() != 0 || len(caught) != 0 {
			t.Fatalf("stdout=%q caught=%d, want empty", out.String(), len(caught))
		}
	})
}

// TestAttemptExecActivateArena checks that execAttempt calls activateArena for
// a mut Arena argument: in onStop (before restore), the arena's mem is a new
// memObj distinct from the one before the attempt, and after the run that inner
// memObj is marked discarded.
func TestAttemptExecActivateArena(t *testing.T) {
	t.Parallel()

	const src = `fn work(a: mut Arena) -> i64 {
    let s: []i64 = alloc_zeroed(mut a, 2)
    assert(false)
    return s.len
}

fn main() {
    arena att(64) {
        arena work_a(64) {
            print(1)
            let r = attempt(mut att, work(mut work_a))
        }
    }
}
`
	cp := mustCheck(t, src)
	var workArena *arenaObj
	var memBefore, memInStop *memObj
	var stopCode string
	var discardedInStop, onStopCalled bool

	ev := &evaluator{
		globals:       make([]localSlot, len(cp.Globals)),
		stackUsed:     cp.Main.FrameCost,
		allocArenaMem: func(n int64) ([]byte, error) { return make([]byte, n), nil },
		freeArenaMem:  func([]byte) {},
	}
	ev.writeLine = func([]byte) error {
		if len(ev.openArenas) >= 2 {
			workArena = ev.openArenas[1]
			memBefore = workArena.mem
		}
		return nil
	}
	ev.onStop = func(se *StopError) {
		onStopCalled = true
		stopCode = se.Code
		if workArena != nil {
			memInStop = workArena.mem
			if memInStop != nil {
				discardedInStop = memInStop.discarded
			}
		}
	}

	ev.pushFrame(cp.Main, cp.Main.code)
	ev.exec()

	if workArena == nil || memBefore == nil {
		t.Fatal("failed to capture workArena.mem before attempt")
	}
	if !onStopCalled || stopCode != "R0301" {
		t.Fatalf("onStopCalled=%v stopCode=%q, want true R0301", onStopCalled, stopCode)
	}
	if memInStop == nil {
		t.Fatal("workArena.mem is nil in onStop")
	}
	if memInStop == memBefore {
		t.Fatal("workArena.mem in onStop equals mem before attempt; activateArena was not called")
	}
	if discardedInStop {
		t.Fatal("workArena.mem was already discarded in onStop before restore")
	}
	if !memInStop.discarded {
		t.Fatal("inner memObj is not marked discarded after attempt restore")
	}
}

func TestAttemptKeptArenaForgetsMemories(t *testing.T) {
	t.Parallel()

	const src = `fn fill(a: mut Arena) -> i64 {
    let s: []i64 = alloc_zeroed(mut a, 2)
    return s.len
}

fn outer(att: mut Arena, a: mut Arena) -> i64 {
    let r = attempt(mut att, fill(mut a))
    let s: []i64 = alloc_zeroed(mut a, 1)
    return s.len
}

fn main() {
    arena att(256) {
        arena inner(256) {
            arena work_a(64) {
                let r = attempt(mut att, outer(mut inner, mut work_a))
                print(1)
            }
        }
    }
}
`
	cp := mustCheck(t, src)
	printed := false
	ev := &evaluator{
		globals:       make([]localSlot, len(cp.Globals)),
		stackUsed:     cp.Main.FrameCost,
		allocArenaMem: func(n int64) ([]byte, error) { return make([]byte, n), nil },
		freeArenaMem:  func([]byte) {},
	}
	ev.writeLine = func([]byte) error {
		printed = true
		work := ev.openArenas[2]
		if work.used != 24 {
			t.Errorf("work_a: used = %d, want 24", work.used)
		}
		// Once the outer attempt has ended, the arena is back on its root memory.
		if work.attemptDepth != 0 || work.mem.parent != nil {
			t.Errorf("work_a: attemptDepth = %d, has a parent: %v, want 0 and false", work.attemptDepth, work.mem.parent != nil)
		}
		return nil
	}
	ev.onStop = func(se *StopError) { t.Errorf("unexpected stop: %v", se) }

	ev.pushFrame(cp.Main, cp.Main.code)
	ev.exec()
	if !printed {
		t.Fatal("print was not reached")
	}
}

// A kept attempt that took nothing from the arena leaves the arena's current
// memory and its list of memories as they were, so what the outer attempt
// takes afterwards is still marked when the outer one is discarded.
func TestAttemptKeptWithoutAllocation(t *testing.T) {
	t.Parallel()

	ev := &evaluator{}
	ar := newTestArena(64)
	outer := newArenaAttemptSnap(ar)
	outer.activateArena()
	mem := ar.mem

	inner := newArenaAttemptSnap(ar)
	inner.activateArena()
	inner.finishKept()
	if ar.mem != mem {
		t.Error("the kept attempt left another current memory")
	}

	taken, _ := ev.allocArena(ar, 1, 8, 8, Pos{})
	outer.restore()
	if !taken.discarded {
		t.Error("memory taken after the kept attempt is not discarded with the outer one")
	}
}

func expectDiscardedView(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		se, ok := r.(*StopError)
		if !ok || !se.IsInternal || !strings.Contains(se.Msg, "access through view from discarded attempt") {
			t.Fatalf("%s: got panic %+v, want discarded-attempt internal error", name, r)
		}
	}()
	fn()
}

// TestAttemptManyKeptInnerBounded checks that many kept inner attempts inside
// one outer attempt (allocating either 0 bytes or non-zero bytes) do not keep
// inner memObjs alive on the arena, while still marking views from both the
// outer attempt and any kept inner attempt as discarded when the outer attempt
// is discarded, and preserving used and validity when the outer attempt is kept
// (34.4, 34.5).
//
// Determinism: arenaObj holds only ar.mem (restored to outer.ownMem on every
// finishKept) and no slice of past memObjs. After the inner loop, no live
// variable references any unretained inner memObj, so two runtime.GC calls
// deterministically clear every weak.Pointer to an unretained inner memObj.
func TestAttemptManyKeptInnerBounded(t *testing.T) {
	const innerCount = 2000

	for _, allocElems := range []int64{0, 1} {
		allocName := "zero_bytes"
		if allocElems > 0 {
			allocName = "some_bytes"
		}
		for _, keepOuter := range []bool{false, true} {
			outerName := "outer_discarded"
			if keepOuter {
				outerName = "outer_kept"
			}
			t.Run(allocName+"/"+outerName, func(t *testing.T) {
				ev := &evaluator{}
				capBytes := int64(256) + innerCount*allocElems*8
				ar := newTestArena(capBytes)
				preMem := ar.mem
				preViewMem, preOff := ev.allocArena(ar, 1, 8, 8, Pos{})
				preView := &sliceView{mem: preViewMem, off: preOff, elemType: TypeI64, length: 1}
				preUsed := ar.used

				outer := newArenaAttemptSnap(ar)
				outer.activateArena()
				outerMem := ar.mem
				outerWeak := weak.Make(outerMem)

				outerBeforeMem, outerBeforeOff := ev.allocArena(ar, 1, 8, 8, Pos{})
				outerBefore := &sliceView{mem: outerBeforeMem, off: outerBeforeOff, elemType: TypeI64, length: 1}

				weaks := make([]weak.Pointer[memObj], 0, innerCount)
				var retainedInner *sliceView
				var retainedInnerPool *poolObj
				for i := range innerCount {
					inner := newArenaAttemptSnap(ar)
					inner.activateArena()
					m, off := ev.allocArena(ar, allocElems, 8, 8, Pos{})
					weaks = append(weaks, weak.Make(m))
					if i == innerCount/2 {
						retainedInner = &sliceView{mem: m, off: off, elemType: TypeI64, length: allocElems}
						retainedInnerPool = ev.allocPool(ar, 0, TypeI64, Pos{})
					}
					inner.finishKept()
				}

				if ar.mem != outerMem {
					t.Fatalf("after kept inner attempts: ar.mem != outerMem")
				}
				if ar.attemptDepth != 1 {
					t.Fatalf("after kept inner attempts: attemptDepth = %d, want 1", ar.attemptDepth)
				}

				// Two GC cycles collect all unreachable inner memObjs and clear their weak pointers.
				runtime.GC()
				runtime.GC()

				liveInner := 0
				for i, wp := range weaks {
					if wp.Value() != nil {
						liveInner++
						if i != innerCount/2 {
							t.Fatalf("inner memObj %d still live after GC", i)
						}
					}
				}
				if liveInner != 1 {
					t.Fatalf("live inner memObjs = %d, want 1 (only the explicitly retained view)", liveInner)
				}

				// An allocation in the outer attempt after the kept inner loop uses outerMem.
				outerAfterMem, outerAfterOff := ev.allocArena(ar, 1, 8, 8, Pos{})
				outerAfter := &sliceView{mem: outerAfterMem, off: outerAfterOff, elemType: TypeI64, length: 1}
				usedBeforeOuterEnd := ar.used

				// Retained inner views are still valid while outer is active.
				checkRef(TySlice, retainedInner)
				checkPool(retainedInnerPool)

				if !keepOuter {
					outer.restore()
					if ar.used != preUsed {
						t.Fatalf("after outer discard: used = %d, want %d", ar.used, preUsed)
					}
					if ar.mem != preMem || ar.attemptDepth != 0 {
						t.Fatalf("after outer discard: memRestored=%v depth=%d, want true and 0",
							ar.mem == preMem, ar.attemptDepth)
					}
					checkRef(TySlice, preView)
					expectDiscardedView(t, "outer_before", func() { checkRef(TySlice, outerBefore) })
					expectDiscardedView(t, "outer_after", func() { checkRef(TySlice, outerAfter) })
					expectDiscardedView(t, "retained_inner_slice", func() { checkRef(TySlice, retainedInner) })
					expectDiscardedView(t, "retained_inner_pool", func() { checkPool(retainedInnerPool) })
				} else {
					outer.finishKept()
					if ar.used != usedBeforeOuterEnd {
						t.Fatalf("after outer kept: used = %d, want %d", ar.used, usedBeforeOuterEnd)
					}
					if ar.mem != preMem || ar.attemptDepth != 0 {
						t.Fatalf("after outer kept: memRestored=%v depth=%d, want true and 0",
							ar.mem == preMem, ar.attemptDepth)
					}
					checkRef(TySlice, preView)
					checkRef(TySlice, outerBefore)
					checkRef(TySlice, outerAfter)
					checkRef(TySlice, retainedInner)
					checkPool(retainedInnerPool)

					// Drop all references to attempt views and verify outerMem is collected too.
					outerBefore = nil
					outerAfter = nil
					retainedInner = nil
					retainedInnerPool = nil
					outerMem = nil
					outer = nil
					runtime.GC()
					runtime.GC()
					if outerWeak.Value() != nil {
						t.Fatalf("outer memObj still live after outer kept and all views dropped")
					}
				}
				runtime.KeepAlive(ar)
				runtime.KeepAlive(preView)
			})
		}
	}

	// Full Chidoli program check for 0-byte and non-zero-byte inner kept attempts
	// inside both a discarded and a kept outer attempt.
	t.Run("program", func(t *testing.T) {
		const src = `fn inner_zero(a: mut Arena) -> i64 {
    let s: []i64 = alloc_zeroed(mut a, 0)
    return s.len
}

fn inner_some(a: mut Arena) -> i64 {
    let s: []i64 = alloc_zeroed(mut a, 1)
    return s.len
}

fn outer_run(att: mut Arena, a: mut Arena, fail: bool) -> Result[i64, i64] {
    var total: i64 = 0
    for i in 0..500 {
        match attempt(mut att, inner_zero(mut a)) {
            Ok(n) {
                total += n
            }
            Err(stop) {
                return Err(stop.code)
            }
        }
        match attempt(mut att, inner_some(mut a)) {
            Ok(n) {
                total += n
            }
            Err(stop) {
                return Err(stop.code)
            }
        }
    }
    if fail {
        return Err(total)
    }
    return Ok(total)
}

fn main() {
    arena att1(128) {
        arena att2(128) {
            arena work(8192) {
                let s0: []i64 = alloc_zeroed(mut work, 1)
                let r1 = attempt(mut att1, outer_run(mut att2, mut work, true))
                print(1)
                let r2 = attempt(mut att1, outer_run(mut att2, mut work, false))
                print(2)
            }
        }
    }
}
`
		cp := mustCheck(t, src)
		step := 0
		ev := &evaluator{
			globals:       make([]localSlot, len(cp.Globals)),
			stackUsed:     cp.Main.FrameCost,
			allocArenaMem: func(n int64) ([]byte, error) { return make([]byte, n), nil },
			freeArenaMem:  func([]byte) {},
		}
		ev.writeLine = func([]byte) error {
			step++
			work := ev.openArenas[2]
			switch step {
			case 1:
				if work.used != 8 || work.attemptDepth != 0 || work.mem.parent != nil {
					t.Errorf("after discarded outer: used=%d depth=%d parent=%v, want 8, 0, false",
						work.used, work.attemptDepth, work.mem.parent != nil)
				}
			case 2:
				wantUsed := int64(8 + 500*8)
				if work.used != wantUsed || work.attemptDepth != 0 || work.mem.parent != nil {
					t.Errorf("after kept outer: used=%d depth=%d parent=%v, want %d, 0, false",
						work.used, work.attemptDepth, work.mem.parent != nil, wantUsed)
				}
			}
			return nil
		}
		ev.onStop = func(se *StopError) { t.Errorf("unexpected stop: %v", se) }
		ev.pushFrame(cp.Main, cp.Main.code)
		ev.exec()
		if step != 2 {
			t.Fatalf("reached %d checkpoints, want 2", step)
		}
	})
}

// TestAttemptThreeLevelsMixed checks three nested attempt levels with kept and
// discarded attempts mixed, verifying used, attemptDepth, mem restoration, and
// discarded-view detection across all three levels (34.4, 34.5).
func TestAttemptThreeLevelsMixed(t *testing.T) {
	t.Parallel()

	for _, keepL1 := range []bool{false, true} {
		name := "L1_discarded"
		if keepL1 {
			name = "L1_kept"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ev := &evaluator{}
			ar := newTestArena(1024)
			preMem := ar.mem
			allocSlice := func(n int64) *sliceView {
				m, off := ev.allocArena(ar, n, 8, 8, Pos{})
				return &sliceView{mem: m, off: off, elemType: TypeI64, length: n}
			}

			preView := allocSlice(1) // +8 bytes
			preUsed := ar.used

			// Level 1 (outer).
			l1 := newArenaAttemptSnap(ar)
			l1.activateArena()
			vL1 := allocSlice(1) // +8 bytes

			// Level 2a (kept), containing Level 3a (discarded) and Level 3b (kept, 0-len + non-0-len).
			l2a := newArenaAttemptSnap(ar)
			l2a.activateArena()
			vL2a := allocSlice(1) // +8 bytes

			l3a := newArenaAttemptSnap(ar)
			l3a.activateArena()
			vL3a := allocSlice(1)
			vL3aZero := allocSlice(0)
			l3a.restore()

			expectDiscardedView(t, "L3a_after_L3a_discard", func() { checkRef(TySlice, vL3a) })
			expectDiscardedView(t, "L3aZero_after_L3a_discard", func() { checkRef(TySlice, vL3aZero) })
			checkRef(TySlice, vL2a)

			l3b := newArenaAttemptSnap(ar)
			l3b.activateArena()
			vL3b := allocSlice(1) // +8 bytes
			vL3bZero := allocSlice(0)
			vL3bPool := ev.allocPool(ar, 0, TypeI64, Pos{})
			vL3bMap := ev.allocMap(ar, 0, TypeI64, TypeI64, Pos{})
			vL3bSaves := ev.allocSaves(ar, NewPoolType(TypeI64), vL3bPool, 0, Pos{})
			l3b.finishKept()

			l2a.finishKept()
			checkRef(TySlice, vL2a)
			checkRef(TySlice, vL3b)
			checkRef(TySlice, vL3bZero)
			checkPool(vL3bPool)
			checkMap(vL3bMap)
			checkSaves(vL3bSaves)

			// Level 2b (discarded), containing Level 3c (kept).
			l2b := newArenaAttemptSnap(ar)
			l2b.activateArena()
			vL2b := allocSlice(1)
			l3c := newArenaAttemptSnap(ar)
			l3c.activateArena()
			vL3c := allocSlice(1)
			vL3cZero := allocSlice(0)
			l3c.finishKept()
			checkRef(TySlice, vL3c)
			l2b.restore()

			expectDiscardedView(t, "L2b_after_L2b_discard", func() { checkRef(TySlice, vL2b) })
			expectDiscardedView(t, "L3c_after_L2b_discard", func() { checkRef(TySlice, vL3c) })
			expectDiscardedView(t, "L3cZero_after_L2b_discard", func() { checkRef(TySlice, vL3cZero) })

			// Level 2c (kept), containing Level 3d (kept).
			l2c := newArenaAttemptSnap(ar)
			l2c.activateArena()
			vL2c := allocSlice(1) // +8 bytes
			l3d := newArenaAttemptSnap(ar)
			l3d.activateArena()
			vL3d := allocSlice(1) // +8 bytes
			l3d.finishKept()
			l2c.finishKept()

			// Kept bytes inside L1: vL1(8) + vL2a(8) + vL3b(8) + vL2c(8) + vL3d(8) = 40.
			wantKeptUsed := preUsed + 40
			if ar.used != wantKeptUsed {
				t.Fatalf("before L1 end: used = %d, want %d", ar.used, wantKeptUsed)
			}

			if !keepL1 {
				l1.restore()
				if ar.used != preUsed || ar.mem != preMem || ar.attemptDepth != 0 {
					t.Fatalf("after L1 discard: used=%d memRestored=%v depth=%d, want %d, true, 0",
						ar.used, ar.mem == preMem, ar.attemptDepth, preUsed)
				}
				checkRef(TySlice, preView)
				for _, tc := range []struct {
					name string
					fn   func()
				}{
					{"L1", func() { checkRef(TySlice, vL1) }},
					{"L2a", func() { checkRef(TySlice, vL2a) }},
					{"L3a", func() { checkRef(TySlice, vL3a) }},
					{"L3b", func() { checkRef(TySlice, vL3b) }},
					{"L3bZero", func() { checkRef(TySlice, vL3bZero) }},
					{"L3bPool", func() { checkPool(vL3bPool) }},
					{"L3bMap", func() { checkMap(vL3bMap) }},
					{"L3bSaves", func() { checkSaves(vL3bSaves) }},
					{"L2b", func() { checkRef(TySlice, vL2b) }},
					{"L3c", func() { checkRef(TySlice, vL3c) }},
					{"L2c", func() { checkRef(TySlice, vL2c) }},
					{"L3d", func() { checkRef(TySlice, vL3d) }},
				} {
					expectDiscardedView(t, tc.name, tc.fn)
				}
			} else {
				l1.finishKept()
				if ar.used != wantKeptUsed || ar.mem != preMem || ar.attemptDepth != 0 {
					t.Fatalf("after L1 kept: used=%d memRestored=%v depth=%d, want %d, true, 0",
						ar.used, ar.mem == preMem, ar.attemptDepth, wantKeptUsed)
				}
				checkRef(TySlice, preView)
				checkRef(TySlice, vL1)
				checkRef(TySlice, vL2a)
				checkRef(TySlice, vL3b)
				checkRef(TySlice, vL3bZero)
				checkPool(vL3bPool)
				checkMap(vL3bMap)
				checkSaves(vL3bSaves)
				checkRef(TySlice, vL2c)
				checkRef(TySlice, vL3d)
				expectDiscardedView(t, "L3a", func() { checkRef(TySlice, vL3a) })
				expectDiscardedView(t, "L2b", func() { checkRef(TySlice, vL2b) })
				expectDiscardedView(t, "L3c", func() { checkRef(TySlice, vL3c) })
			}
		})
	}
}

// Each check of a view that comes out of many nested kept attempts halves its
// way past them, until the memory of the outermost one is its parent, or that
// of the arena when that one is kept too. It is still marked with the outermost.
func TestAttemptDeepKeptShortWalk(t *testing.T) {
	t.Parallel()

	const depth = 1000
	for _, keepOuter := range []bool{false, true} {
		ev := &evaluator{}
		ar := newTestArena(64)
		root := ar.mem
		outer := newArenaAttemptSnap(ar)
		outer.activateArena()
		outerMem := ar.mem
		var inner []*arenaSnap
		for range depth {
			s := newArenaAttemptSnap(ar)
			s.activateArena()
			inner = append(inner, s)
		}
		m, off := ev.allocArena(ar, 1, 8, 8, Pos{})
		view := &sliceView{mem: m, off: off, elemType: TypeI64, length: 1}
		for _, s := range slices.Backward(inner) {
			s.finishKept()
		}
		want := outerMem
		if keepOuter {
			outer.finishKept()
			want = root
		}
		steps := 0
		for ; m.parent != want; steps++ {
			if steps > 10 { // each check halves the way
				t.Fatalf("keepOuter=%v: still a long way after %d checks", keepOuter, steps)
			}
			checkRef(TySlice, view)
		}
		checkRef(TySlice, view)
		if m.parent != want {
			t.Fatalf("keepOuter=%v: a check went past the attempt that still counts", keepOuter)
		}
		if !keepOuter {
			outer.restore()
			expectDiscardedView(t, "view", func() { checkRef(TySlice, view) })
		}
	}
}

// Closing an arena while attempts on it run, as a stop does, gives its bytes
// back once and leaves no way to them through the attempts that still run.
func TestAttemptCloseWhileRunning(t *testing.T) {
	t.Parallel()

	freed := 0
	ev := &evaluator{freeArenaMem: func(b []byte) {
		if len(b) != 64 {
			t.Errorf("gave back %d bytes, want 64", len(b))
		}
		freed++
	}}
	ar := newTestArena(64)
	ev.openArenas = append(ev.openArenas, ar)
	ev.arenaBudgetUsed = ar.capacity
	var views []*sliceView
	take := func() {
		m, off := ev.allocArena(ar, 1, 8, 8, Pos{})
		views = append(views, &sliceView{mem: m, off: off, elemType: TypeI64, length: 1})
	}
	running := []*memObj{ar.mem}
	take()
	for range 2 {
		newArenaAttemptSnap(ar).activateArena()
		running = append(running, ar.mem)
		take()
	}
	kept := newArenaAttemptSnap(ar)
	kept.activateArena()
	take()
	kept.finishKept()

	ev.closeLastArena()
	if freed != 1 || ev.arenaBudgetUsed != 0 {
		t.Errorf("freed %d times, budget used %d, want 1 and 0", freed, ev.arenaBudgetUsed)
	}
	for i, m := range running {
		if m.buf != nil {
			t.Errorf("memory %d still has the bytes", i)
		}
	}
	for i, v := range views {
		func() {
			defer func() {
				r := recover()
				if se, ok := r.(*StopError); !ok || !se.IsInternal || !strings.Contains(se.Msg, "closed arena") {
					t.Errorf("view %d: got panic %+v, want the internal error for a closed arena", i, r)
				}
			}()
			checkRef(TySlice, v)
		}()
	}
}

func TestAttemptDeepNestingStackBudget(t *testing.T) {
	t.Parallel()

	const src = `fn down() -> i64 {
    arena a(0) {
        match attempt(mut a, down()) {
            Ok(n) {
                return n + 1
            }
            Err(e) {
                print(e.code)
                return 1
            }
        }
    }
}

fn main() {
    print(down())
}
`
	stdout, caught, finalStop := runWithStops(t, src, 0, 0)
	if finalStop != nil {
		t.Fatalf("unexpected final stop: %+v", finalStop)
	}
	if stdout != "401\n74235\n" {
		t.Fatalf("stdout = %q, want %q", stdout, "401\n74235\n")
	}
	if len(caught) != 1 || caught[0].Code != "R0401" {
		t.Fatalf("caught = %+v, want one R0401", caught)
	}
}

func TestAttemptE4036OuterParen(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		arg  string
	}{
		{"double_parens", "((f(1)))"},
		{"paren_call_add", "(f(1)) + 1"},
		{"paren_lit", "(1)"},
		{"paren_add", "(f(1) + 1)"},
		{"paren_question", "(f(1))?"},
		{"paren_field", "(p).x"},
		{"paren_index", "(xs)[0]"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := fmt.Sprintf(`fn f(x: i64) -> i64 {
    return x
}

fn main() {
    arena a(0) {
        let r = attempt(mut a, %s)
    }
}
`, tc.arg)
			toks, err := Lex([]byte(src))
			if err != nil {
				t.Fatalf("Lex: %v", err)
			}
			prog, err := Parse(toks)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = Check(prog)
			if err == nil {
				t.Fatal("expected E4036 check error, got nil")
			}
			msg := err.Error()
			if !strings.Contains(msg, "E4036:") || !strings.Contains(msg, "at 7:32") {
				t.Fatalf("got %q, want E4036 at 7:32", msg)
			}
		})
	}
}

// A stop in the middle of an expression leaves values on the operand stack.
// They must not reach the expression around the attempt.
func TestAttemptStopDropsOperands(t *testing.T) {
	t.Parallel()

	const src = `fn boom() -> i64 {
    assert(false)
    return 0
}

fn add() -> i64 {
    return 100 + (20 + boom())
}

fn first(n: i64, r: Result[i64, Stop]) -> i64 {
    match r {
        Ok(v) {
            return v
        }
        Err(e) {
            return n * 1000 + e.code
        }
    }
}

fn main() {
    arena a(0) {
        print(7 + first(5, attempt(mut a, add())))
    }
}
`
	stdout, caught, finalStop := runWithStops(t, src, 0, 0)
	if finalStop != nil {
		t.Fatalf("unexpected final stop: %+v", finalStop)
	}
	if stdout != "5308\n" {
		t.Fatalf("stdout = %q, want %q", stdout, "5308\n")
	}
	if len(caught) != 1 || caught[0].Code != "R0301" {
		t.Fatalf("caught = %+v, want one R0301", caught)
	}
}

// TestAttemptRoomOverflowAndCheckOrder checks 34.3: exact room arithmetic
// (overflow in multiplication or sum across arguments still stops with R0503
// without advancing arena used or activating mut Arena snapshots) and that
// invalid-object watches fire before R0503.
func TestAttemptRoomOverflowAndCheckOrder(t *testing.T) {
	t.Parallel()

	pos := Pos{Line: 9, Col: 5}
	resTyp := NewResultType(TypeI64, TypeStop)
	sliceI64 := NewSliceType(TypeI64)
	poolI64 := NewPoolType(TypeI64)

	t.Run("mul_overflow_and_arena_not_activated", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		ar := newTestArena(1024)
		targetAr := newTestArena(128)
		targetMemBefore := targetAr.mem
		// length * elemSize overflows uint64 if multiplied naively:
		// (1<<61) * 8 = 1<<64 (wraps to 0 in uint64).
		hugeSlice := &sliceView{
			mem:      &memObj{arena: newTestArena(64), buf: make([]byte, 64)},
			elemType: TypeI64,
			length:   1 << 61,
		}
		fn := &FnDecl{
			Params:        []Param{{Mode: ModeMut}, {Mode: ModeMut}},
			ParamTypes:    []*Type{TypeArena, sliceI64},
			NumSlotParams: 2,
			NumSlots:      2,
			FrameCost:     64,
			ReturnType:    TypeI64,
		}
		ev.callArgs = []localSlot{{ref: ar}, {ref: targetAr}, {ref: hugeSlice}}
		usedBefore := ar.used

		got := catchStop(func() {
			ev.startAttempt(instr{typ: resTyp, extra: &instrExtra{fn: fn, pos: pos}})
		})
		if got == nil || got.IsInternal || got.Code != "R0503" || got.Pos != pos {
			t.Fatalf("got stop=%+v, want R0503 at %v", got, pos)
		}
		if ar.used != usedBefore {
			t.Fatalf("ar.used = %d, want %d", ar.used, usedBefore)
		}
		if targetAr.attemptDepth != 0 || targetAr.mem != targetMemBefore {
			t.Fatalf("targetAr activated on R0503: depth=%d memChanged=%v",
				targetAr.attemptDepth, targetAr.mem != targetMemBefore)
		}
	})

	t.Run("sum_overflow_across_args", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		ar := newTestArena(1024)
		// Each slice has room 1<<63 (fits uint64), sum is 1<<64 (wraps to 0 in uint64).
		half := func() *sliceView {
			return &sliceView{
				mem:      &memObj{arena: newTestArena(64), buf: make([]byte, 64)},
				elemType: TypeI64,
				length:   1 << 60,
			}
		}
		fn := &FnDecl{
			Params:        []Param{{Mode: ModeMut}, {Mode: ModeMut}},
			ParamTypes:    []*Type{sliceI64, sliceI64},
			NumSlotParams: 2,
			NumSlots:      2,
			FrameCost:     64,
			ReturnType:    TypeI64,
		}
		ev.callArgs = []localSlot{{ref: ar}, {ref: half()}, {ref: half()}}

		got := catchStop(func() {
			ev.startAttempt(instr{typ: resTyp, extra: &instrExtra{fn: fn, pos: pos}})
		})
		if got == nil || got.IsInternal || got.Code != "R0503" || got.Pos != pos {
			t.Fatalf("got stop=%+v, want R0503 at %v", got, pos)
		}
	})

	t.Run("invalid_pool_before_r0503", func(t *testing.T) {
		t.Parallel()
		ev := &evaluator{}
		// Attempt arena is too small for the pool (room >= 40), and pool's arena is closed.
		ar := newTestArena(16)
		poolAr := newTestArena(256)
		p := ev.allocPool(poolAr, 2, TypeI64, pos)
		poolAr.closed = true
		fn := &FnDecl{
			Params:        []Param{{Mode: ModeMut}},
			ParamTypes:    []*Type{poolI64},
			NumSlotParams: 1,
			NumSlots:      1,
			FrameCost:     64,
			ReturnType:    TypeI64,
		}
		ev.callArgs = []localSlot{{ref: ar}, {ref: p}}

		got := catchStop(func() {
			ev.startAttempt(instr{typ: resTyp, extra: &instrExtra{fn: fn, pos: pos}})
		})
		if got == nil || !got.IsInternal || got.Msg != "access through closed arena" {
			t.Fatalf("got stop=%+v, want internal closed-arena error before R0503", got)
		}
	})
}

// 34.3. A room that does not fit in 64 bits stays too large.
func TestRoomSumOverflow(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		add      func(*roomSum)
		total    uint64
		overflow bool
	}{
		{"rounds_each_part", func(r *roomSum) { r.addPart(1); r.addMul(3, 3) }, 24, false},
		{"largest_part", func(r *roomSum) { r.addPart(math.MaxUint64 - 7) }, math.MaxUint64 - 7, false},
		{"rounding", func(r *roomSum) { r.addPart(math.MaxUint64 - 6) }, 0, true},
		{"product", func(r *roomSum) { r.addMul(1<<61, 8) }, 0, true},
		{"parts", func(r *roomSum) { r.addPart(1 << 63); r.addPart(1 << 63) }, 0, true},
		{"stays", func(r *roomSum) { r.addMul(1<<61, 8); r.addPart(8) }, 0, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var r roomSum
			test.add(&r)
			if r.overflow != test.overflow || !test.overflow && r.total != test.total {
				t.Fatalf("got %+v, want total %d, overflow %v", r, test.total, test.overflow)
			}
		})
	}
}

// 37.6, 34.4, 34.5: an attempt of a function without a result finishes its
// bookkeeping after both success (kept) and a caught stop (restored): arena
// attemptDepth, memory parent chain, and attempt arena used return to zero
// after 1,000 attempts of each kind.
func TestAttemptVoidBookkeeping(t *testing.T) {
	t.Parallel()
	const src = `fn void_ok(a: mut Arena) {
    let s: []i64 = alloc_zeroed(mut a, 1)
    let n = s.len
    if n < 0 {
        print(n)
    }
}

fn void_stop(a: mut Arena) {
    let s: []i64 = alloc_zeroed(mut a, 1)
    var z: i64 = s.len - 1
    let q = 1 / z
    print(q)
}

fn main() {
    arena att(128) {
        arena work(16384) {
            for i in 0..1000 {
                match attempt(mut att, void_ok(mut work)) {
                    Ok {}
                    Err(stop) {
                        print(stop.code)
                    }
                }
            }
            print(1)
            for i in 0..1000 {
                match attempt(mut att, void_stop(mut work)) {
                    Ok {}
                    Err(stop) {
                        if stop.code != 102 {
                            print(stop.code)
                        }
                    }
                }
            }
            print(2)
        }
    }
}
`
	cp := mustCheck(t, src)
	step := 0
	caughtStops := 0
	ev := &evaluator{
		globals:       make([]localSlot, len(cp.Globals)),
		stackUsed:     cp.Main.FrameCost,
		allocArenaMem: func(n int64) ([]byte, error) { return make([]byte, n), nil },
		freeArenaMem:  func([]byte) {},
	}
	parentLen := func(m *memObj) int {
		n := 0
		for cur := m; cur != nil && cur.parent != nil; cur = cur.parent {
			n++
		}
		return n
	}
	ev.writeLine = func(b []byte) error {
		step++
		att := ev.openArenas[0]
		work := ev.openArenas[1]
		switch step {
		case 1:
			if work.used != 8000 || work.attemptDepth != 0 || parentLen(work.mem) != 0 || att.used != 0 || len(ev.attempts) != 0 {
				t.Errorf("37.6 after 1000 kept void attempts: work.used=%d depth=%d parentLen=%d att.used=%d active=%d, want 8000, 0, 0, 0, 0",
					work.used, work.attemptDepth, parentLen(work.mem), att.used, len(ev.attempts))
			}
		case 2:
			if work.used != 8000 || work.attemptDepth != 0 || parentLen(work.mem) != 0 || att.used != 0 || len(ev.attempts) != 0 {
				t.Errorf("37.6 after 1000 stopping void attempts: work.used=%d depth=%d parentLen=%d att.used=%d active=%d, want 8000, 0, 0, 0, 0",
					work.used, work.attemptDepth, parentLen(work.mem), att.used, len(ev.attempts))
			}
		default:
			t.Errorf("unexpected output line %q", string(b))
		}
		return nil
	}
	ev.onStop = func(se *StopError) {
		if se.Code != "R0102" {
			t.Errorf("unexpected caught stop: %v", se)
		}
		caughtStops++
	}
	ev.pushFrame(cp.Main, cp.Main.code)
	if uncaught := catchStop(func() { ev.exec() }); uncaught != nil {
		t.Fatalf("unexpected uncaught stop: %v", uncaught)
	}
	if step != 2 || caughtStops != 1000 {
		t.Fatalf("reached %d checkpoints and %d caught stops, want 2 and 1000", step, caughtStops)
	}
}
