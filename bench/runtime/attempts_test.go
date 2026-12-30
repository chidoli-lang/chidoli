package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/chidoli-lang/chidoli/bench/benchutil"
)

func compileCWithFlags(t *testing.T, dir, name string, src []byte, extraFlags ...string) string {
	t.Helper()
	srcPath := filepath.Join(dir, name+".c")
	binPath := filepath.Join(dir, name)
	if err := os.WriteFile(srcPath, src, 0o644); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-I", dir}, cFlags...)
	args = append(args, extraFlags...)
	args = append(args, "-o", binPath, srcPath)
	if out, err := exec.Command(benchutil.CCompiler(), args...).CombinedOutput(); err != nil {
		t.Fatalf("compile %s: %v\n%s", name, err, out)
	}
	return binPath
}

func runCExitCodeArgs(t *testing.T, bin string, args ...string) int {
	t.Helper()
	cmd := exec.Command(bin, args...)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		if exitErr.ExitCode() != 101 {
			t.Logf("%s %v output:\n%s", filepath.Base(bin), args, out)
		}
		return exitErr.ExitCode()
	}
	t.Fatalf("run %s %v: %v\n%s", filepath.Base(bin), args, err, out)
	return -1
}

// TestAttemptsCheckedRecovery checks rule 34.9 recovery in attempts_checked.c:
// a stop after mutating the pool, list and buckets restores all of them
// (raising the pool's lowest generation), leaves the next step matching a
// clean run, restores chd_used and the handler pointer (including to an outer
// handler), distinguishes a stop from a returned error, and exits 101 on a
// stop outside any attempt.
func TestAttemptsCheckedRecovery(t *testing.T) {
	attemptsSrc, err := workloadFS.ReadFile("workloads/attempts_checked.c")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}

	const hookTarget = "    entry_list_append(log, e);\n"
	if bytes.Count(attemptsSrc, []byte(hookTarget)) != 1 {
		t.Fatalf("expected 1 occurrence of %q in attempts_checked.c", hookTarget)
	}
	hooked := bytes.Replace(attemptsSrc, []byte(hookTarget),
		[]byte(hookTarget+"    if (test_stop_after_append) { if (log->len < 2) _Exit(98); log->data[0].step_num = 999999; log->data[0].delta = -999999; stop_now(); }\n"), 1)
	incPath := filepath.Join(dir, "attempts_inc.c")
	if err := os.WriteFile(incPath, hooked, 0o644); err != nil {
		t.Fatal(err)
	}

	driver := fmt.Sprintf(`static int test_stop_after_append = 0;
#define main attempts_bench_main
#include %q
#undef main

typedef struct {
    uint8_t *storage_buf;
    uint8_t *room_buf;
    Arena storage;
    Arena room;
    State state;
    EntryList log;
    I64Slice buckets;
} World;

static void init_world(World *w) {
    int64_t storage_cap = 8192;
    int64_t room_cap = 4696;
    w->storage_buf = (uint8_t *)malloc((size_t)storage_cap);
    w->room_buf = (uint8_t *)malloc((size_t)room_cap);
    if (!w->storage_buf || !w->room_buf) _Exit(99);
    w->storage = (Arena){w->storage_buf, storage_cap, 0};
    w->room = (Arena){w->room_buf, room_cap, 0};
    w->state = (State){
        item_pool_alloc(&w->storage, MAX_ITEMS),
        10,
        0,
        (uint32_t)2463534242u,
    };
    w->log = entry_list_alloc(&w->storage, MAX_LOG);
    w->buckets = i64_slice_alloc_zeroed(&w->storage, BUCKET_COUNT);
    for (int64_t i = 0; i < 48; i++) {
        Item it = {i, (i * 13 + 7) %% 100, 25 + (i %% 10)};
        (void)item_insert(&w->state.items, it);
    }
    for (int64_t i = 0; i < BUCKET_COUNT; i++) {
        w->buckets.data[i] = i * 3 + 1;
    }
    Entry e0 = {-1, 42};
    Entry e1 = {-2, 99};
    entry_list_append(&w->log, e0);
    entry_list_append(&w->log, e1);
}

static void free_world(World *w) {
    free(w->room_buf);
    free(w->storage_buf);
}

int main(int argc, char **argv) {
    if (argc < 2) return 2;

    if (strcmp(argv[1], "outside") == 0) {
        World w;
        init_world(&w);
        chd_used = COST_MAIN;
        /* Run both a kept step and a stopped step first to ensure the handler is cleared. */
        ResI64 r1 = attempt_run_step(&w.room, &w.state, &w.log, w.buckets, 0);
        if (r1.ok != STEP_OK) return 10;
        test_stop_after_append = 1;
        ResI64 r2 = attempt_run_step(&w.room, &w.state, &w.log, w.buckets, 0);
        test_stop_after_append = 0;
        if (r2.ok != STEP_STOP) return 11;
        free_world(&w);
        /* Stop outside every attempt must exit with 101. */
        (void)chk_idx(-1, 1);
        return 12;
    }

    if (strcmp(argv[1], "recover") == 0) {
        World a, b;
        init_world(&a);
        init_world(&b);

        if (chd_attempt != NULL) return 20;
        chd_used = 12345;

        State snap_state = a.state;
        chd_slot snap_slots[MAX_ITEMS];
        Item snap_rows[MAX_ITEMS];
        Entry snap_log[MAX_LOG];
        int64_t snap_buckets[BUCKET_COUNT];
        memcpy(snap_slots, a.state.items.slots, (size_t)a.state.items.fresh * sizeof(chd_slot));
        memcpy(snap_rows, a.state.items.rows, (size_t)a.state.items.len * sizeof(Item));
        int64_t snap_log_len = a.log.len;
        memcpy(snap_log, a.log.data, (size_t)snap_log_len * sizeof(Entry));
        memcpy(snap_buckets, a.buckets.data, (size_t)a.buckets.len * sizeof(int64_t));
        int64_t snap_room_used = a.room.used;

        /* 1. Stop after mutating pool, list, and buckets. */
        test_stop_after_append = 1;
        ResI64 r_stop = attempt_run_step(&a.room, &a.state, &a.log, a.buckets, 0);
        test_stop_after_append = 0;

        if (r_stop.ok != STEP_STOP) return 21;
        if (chd_attempt != NULL) return 22;
        if (chd_used != 12345) return 23;
        if (a.room.used != snap_room_used) return 24;
        if (a.state.total != snap_state.total) return 25;
        if (a.state.step_num != snap_state.step_num) return 26;
        if (a.state.rng != snap_state.rng) return 27;
        if (a.state.items.len != snap_state.items.len) return 28;
        if (a.state.items.free != snap_state.items.free) return 29;
        if (a.state.items.fresh != snap_state.items.fresh) return 30;
        if (a.state.items.low <= snap_state.items.low) return 31;
        if (memcmp(a.state.items.rows, snap_rows, (size_t)snap_state.items.len * sizeof(Item)) != 0) return 32;
        if (memcmp(a.state.items.slots, snap_slots, (size_t)snap_state.items.fresh * sizeof(chd_slot)) != 0) return 33;
        if (a.log.len != snap_log_len) return 34;
        if (memcmp(a.log.data, snap_log, (size_t)snap_log_len * sizeof(Entry)) != 0) return 35;
        if (memcmp(a.buckets.data, snap_buckets, (size_t)a.buckets.len * sizeof(int64_t)) != 0) return 36;

        /* 2. Stop inside run_step's stack-budget check restores chd_used and handler. */
        int64_t tight_budget = CHD_BUDGET - COST_RUN_STEP + 1;
        chd_used = tight_budget;
        ResI64 r_budget = attempt_run_step(&a.room, &a.state, &a.log, a.buckets, 0);
        if (r_budget.ok != STEP_STOP) return 37;
        if (chd_attempt != NULL) return 38;
        if (chd_used != tight_budget) return 39;
        chd_used = 12345;

        /* 3. A next step after the stopped one matches a world without the stopped step. */
        ResI64 ra = attempt_run_step(&a.room, &a.state, &a.log, a.buckets, 0);
        ResI64 rb = attempt_run_step(&b.room, &b.state, &b.log, b.buckets, 0);
        if (ra.ok != STEP_OK || rb.ok != STEP_OK || ra.val != rb.val) return 40;
        if (chd_attempt != NULL) return 41;
        if (chd_used != 12345) return 42;
        if (a.state.total != b.state.total) return 43;
        if (a.state.step_num != b.state.step_num) return 44;
        if (a.state.rng != b.state.rng) return 45;
        if (a.state.items.len != b.state.items.len) return 46;
        if (memcmp(a.state.items.rows, b.state.items.rows, (size_t)a.state.items.len * sizeof(Item)) != 0) return 47;
        if (a.log.len != b.log.len) return 48;
        if (memcmp(a.log.data, b.log.data, (size_t)a.log.len * sizeof(Entry)) != 0) return 49;
        if (memcmp(a.buckets.data, b.buckets.data, (size_t)a.buckets.len * sizeof(int64_t)) != 0) return 50;

        /* 4. Returned error is distinct from a stop and also restores chd_used and handler. */
        ResI64 r_err = attempt_run_step(&a.room, &a.state, &a.log, a.buckets, 1);
        if (r_err.ok != STEP_ERR) return 51;
        if (chd_attempt != NULL) return 52;
        if (chd_used != 12345) return 53;

        /* 5. Nested handler: a stop in an inner attempt leaves prev set so a later stop is caught by the outer one. */
        chd_attempt_frame outer;
        outer.prev = chd_attempt;
        volatile int outer_caught = 0;
        if (_setjmp(outer.env) == 0) {
            chd_attempt = &outer;
            test_stop_after_append = 1;
            ResI64 r_inner = attempt_run_step(&a.room, &a.state, &a.log, a.buckets, 0);
            test_stop_after_append = 0;
            if (r_inner.ok != STEP_STOP) return 54;
            if (chd_attempt != &outer) return 55;
            stop_now();
        } else {
            outer_caught = 1;
        }
        chd_attempt = outer.prev;
        if (!outer_caught) return 56;
        if (chd_attempt != NULL) return 57;

        free_world(&a);
        free_world(&b);
        return 0;
    }

    return 3;
}
`, incPath)

	for _, tc := range []struct {
		name  string
		flags []string
	}{
		{"plain", nil},
		{"asan_ubsan", []string{"-fsanitize=address,undefined", "-fno-sanitize-recover=all"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := compileCWithFlags(t, dir, "driver_"+tc.name, []byte(driver), tc.flags...)
			if got := runCExitCodeArgs(t, bin, "recover"); got != 0 {
				t.Fatalf("recover exited %d, want 0", got)
			}
			if got := runCExitCodeArgs(t, bin, "outside"); got != 101 {
				t.Fatalf("outside exited %d, want 101", got)
			}
		})
	}
}
