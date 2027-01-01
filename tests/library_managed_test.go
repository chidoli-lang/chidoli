package tests

import (
	"fmt"
	"path/filepath"
	"testing"
)

// libraryManagedNoPoolCase tests rules 38.7 and 35.12: a managed struct without
// a pool (`Names` of 38.7) opened from C, exact and short block sizes (208,
// 207, 79), state kept across calls, a stop (R0504) closing the world (-7 on
// the next call), reopening the block, and the generated C header (`struct Names;`
// and `names_open`).
var libraryManagedNoPoolCase = libraryCallCase{
	name: "managed_no_pool_38_7",
	libs: []librarySource{
		{
			fileName:    "names.chi",
			headerName:  "names.h",
			wantDefined: []string{"names_start", "names_open", "names_add", "names_count"},
			chiSrc: `struct Name {
    start: i64
    length: i64
}

struct Names {
    list: List[Name]
    heads: []i64
    lookups: i64
}

export "names_start"

// Takes from the same block as the fields of the world.
fn first_lookups(block: mut Arena) -> i64 {
    let start: []i64 = alloc_filled(mut block, 2, 0)
    return start[1]
}

export "names_open" fn open(storage: mut Arena, rows: i64) -> Names {
    let lookups = first_lookups(mut storage)
    return Names{list: alloc_list(mut storage, rows), heads: alloc_filled(mut storage, 8, -1), lookups: lookups}
}

export "names_add" fn add(names: mut Names, start: i64, length: i64) -> i64 {
    names.lookups += 1
    let row = names.list.len
    append(mut names.list, Name{start: start, length: length})
    names.heads[row % names.heads.len] = row
    return names.list.len
}

export "names_count" fn count(names: ref Names) -> i64 {
    return names.list.len + names.lookups * 10
}
`,
			handHeader: `#ifndef CHIDOLI_HEADER_names_start
#define CHIDOLI_HEADER_names_start
#include <stdbool.h>
#include <stdint.h>
struct Names;
int32_t names_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t names_open(void *storage, int64_t storage_len_, int64_t rows, struct Names **result_);
int32_t names_add(struct Names *names, int64_t start, int64_t length, int64_t *result_);
int32_t names_count(const struct Names *names, int64_t *result_);
#endif
`,
		},
	},
	cSrc: `#include "names.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

int main(void) {
    void *block = malloc(4096);
    void *work = malloc(1024);
    if (!block || !work) {
        return 2;
    }
    struct Names *w = NULL;
    int64_t n = -99;

    int32_t rc = names_start(work, 1024, 1048576);
    printf("%d\n", (int)rc);

    // 38.7: s = 48, first_lookups takes 16 and 4 rows take 64 + 64 = 128
    // -> 32 + 48 + 16 + 128 = 224 bytes.
    // 223 gives 503, 79 gives -4, 224 gives 0.
    rc = names_open(block, 223, 4, &w);
    printf("%d %d\n", (int)rc, w == NULL);
    rc = names_open(block, 79, 4, &w);
    printf("%d %d\n", (int)rc, w == NULL);
    rc = names_open(block, 224, 4, &w);
    printf("%d %d\n", (int)rc, (void *)w == block);

    // Changes are seen by subsequent calls.
    rc = names_add(w, 0, 2, &n);
    printf("%d %" PRId64 "\n", (int)rc, n);
    rc = names_count(w, &n);
    printf("%d %" PRId64 "\n", (int)rc, n);
    rc = names_add(w, 3, 1, &n);
    printf("%d %" PRId64 "\n", (int)rc, n);
    rc = names_count(w, &n);
    printf("%d %" PRId64 "\n", (int)rc, n);

    // Fill remaining two rows, then trigger R0504 to close the world.
    rc = names_add(w, 5, 1, &n);
    printf("%d %" PRId64 "\n", (int)rc, n);
    rc = names_add(w, 7, 1, &n);
    printf("%d %" PRId64 "\n", (int)rc, n);
    rc = names_add(w, 9, 1, &n);
    printf("%d\n", (int)rc);

    // Closed world gives -7, and can be opened again.
    rc = names_count(w, &n);
    printf("%d\n", (int)rc);
    rc = names_open(block, 224, 4, &w);
    printf("%d\n", (int)rc);
    rc = names_count(w, &n);
    printf("%d %" PRId64 "\n", (int)rc, n);
    rc = names_add(w, 1, 1, &n);
    printf("%d %" PRId64 "\n", (int)rc, n);

    free(block);
    free(work);
    return 0;
}
`,
	wantStdout: "" +
		"0\n" +
		"503 1\n" +
		"-4 1\n" +
		"0 1\n" +
		"0 1\n" +
		"0 11\n" +
		"0 2\n" +
		"0 22\n" +
		"0 3\n" +
		"0 4\n" +
		"504\n" +
		"-7\n" +
		"0\n" +
		"0 0\n" +
		"0 1\n",
	stopBase: "names.chi",
	wantStops: []expectedError{
		{code: "R0503", line: 15, column: 62},
		{code: "R0504", line: 21, column: 5},
	},
}

// TestLibraryManagedNoPoolCSyntax checks that the C driver and hand-written
// 35.5 header for libraryManagedNoPoolCase compile cleanly under C11.
func TestLibraryManagedNoPoolCSyntax(t *testing.T) {
	ccs := requireCCompilers(t)
	dir := t.TempDir()
	lib := libraryManagedNoPoolCase.libs[0]
	writeCLIFile(t, filepath.Join(dir, lib.headerName), lib.handHeader)
	cPath := filepath.Join(dir, "main.c")
	writeCLIFile(t, cPath, libraryManagedNoPoolCase.cSrc)
	for _, cc := range ccs {
		cc := cc
		t.Run(cc.name, func(t *testing.T) {
			t.Parallel()
			objPath := filepath.Join(dir, cc.name+"_main.o")
			res := (&testRunner{timeout: processTimeout}).execCmd(dir, cc.path, "-std=c11", "-Wall", "-Wextra", "-Werror", "-c", cPath, "-o", objPath)
			if err := (&testRunner{timeout: processTimeout}).checkBuildOK(res, cc.name+" -std=c11", "main.c"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestCompilerLibraryManagedNoPool checks rules 38.7 and 35.12 for an opening
// function that returns a managed struct without a pool (`Names`). It waits
// until compiler/conformance.txt lists a program of section 38 (or CHIDOLI_ALL=1).
func TestCompilerLibraryManagedNoPool(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "38")
	ccs := requireCCompilers(t)

	t.Run("compiles", func(t *testing.T) {
		t.Parallel()
		checkLibraryCallCaseCompiles(t, runner, listed, ccs, libraryManagedNoPoolCase)
	})

	t.Run("header", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		lib := libraryManagedNoPoolCase.libs[0]
		writeCLIFile(t, filepath.Join(dir, lib.fileName), lib.chiSrc)
		res := runner.execCmd(dir, runner.bin, "check", "--c-header", lib.fileName)
		if err := runner.checkExecOK(res, 0, "check --c-header", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if res.stderr != "" {
			failListed(t, listed, checkCleanSuccess(runner, res, "check --c-header"))
			return
		}
		if res.stdout != lib.handHeader {
			failListed(t, listed, fmt.Errorf("header mismatch:\n%s", diffOutput(lib.handHeader, res.stdout)))
		}
	})

	for _, cc := range ccs {
		cc := cc
		t.Run(cc.name, func(t *testing.T) {
			t.Parallel()
			runLibraryCallCase(t, runner, listed, cc, libraryManagedNoPoolCase)
		})
		t.Run(cc.name+"_ubsan", func(t *testing.T) {
			t.Parallel()
			runLibraryCallCaseSanitized(t, runner, listed, cc, libSanUBSan, libraryManagedNoPoolCase)
		})
		t.Run(cc.name+"_asan", func(t *testing.T) {
			t.Parallel()
			runLibraryCallCaseSanitized(t, runner, listed, cc, libSanASan, libraryManagedNoPoolCase)
		})
	}
}
