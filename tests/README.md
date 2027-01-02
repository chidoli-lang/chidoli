# Conformance tests

Pass/fail tests written from the specification only. Each test refers to a
rule number and checks the expected error code, exit code or output. The
format is defined by section 15 of the specification. There are two versions in
this tree:

- `tests/v0.6.1/`: the older conformance suite for v0.6.1 (frozen), which the
  compiler implements.
- `tests/v0.7.0/`: the conformance suite for v0.7.0 (current, frozen).

A suite is removed once a later version replaces it and nothing lists it; git
history keeps the older suites.

When the suite of a new version is added beside an older one:

- A program of the older suite whose expected result the new version changes
  leaves `compiler/conformance.txt` when the compiler follows the new rule; the
  formatter tests then leave it out too.
- When a program of the older suite has an identical twin in the current version
  that is also run, the corpus suites run it once unless the checks depend on
  the version (external-function records, or version-specific help or copy-size
  rules); otherwise the implementations take no version flag and behave the
  same. `-run` for such a program needs its path in the current version.
- The compiler accepts only records of its own version (18.2), and the runner has
  the interpreter replay what the compiler wrote. So while two versions stand
  side by side, `interp` accepts only records of the current version (`v0.7.0`),
  and the runner uses `interp-records` (taking the record version as its first
  argument, e.g. `interp-records v0.6.1`) to replay records of the older version.

## Running

Every program that the tests start, the compiler above all, gets an `XDG_CACHE_HOME`
of its own: a temporary directory made for the test run and removed after it. So
stored build results (rule 12.9) never come from or go into the user's own
directory, and builds reuse only what this run stored. Tests that need a fresh
build say `--no-cache` themselves.

- `go test ./tests/...` runs format checks (also of the pairs of files in
  `tests/v0.6.1/16/` and `tests/v0.7.0/16/`), runner unit
  tests, and every test listed in each implementation's `conformance.txt`. This
  includes the generated rule 5.6 type depth limit tests in `limits_test.go`,
  which run when at least one test of a `05/` section is listed. It
  includes the generated rule 12.6 limit tests in `limits_test.go` when at
  least one test of a `12/` section is listed, the `chidoli
  check` limit tests in `limits_test.go` when such a test and `check` are both
  listed, the limit of columns (12.6) in `limits_columns_test.go` when tests of
  a `12/` and a `21/` section and `check` are listed (some of its cases also need a
  `22/` or a `16/` section), the `chidoli check` tests in `check_test.go` when
  `compiler/conformance.txt` lists `check`, and the `chidoli fmt` /
  `fmt --check` tests in `fmt_test.go` for each version whose `<version>/16/`
  is listed in `compiler/conformance.txt`. The tests of records in `replay_test.go`
  (rule 15.8) always run on the interpreter, and on the compiler when at least one
  test of a `18/` section is listed. The `chidoli check --layout` tests in
  `layout_list_test.go` (rule 12.11) always run for structs, unions and pool
  structs, while `TestCompilerLayoutListColumns` (column arrays) runs when
  `compiler/conformance.txt` lists tests of a `21/` and a `22/` section (some of its cases use vectors), and
  `TestCompilerLayoutListVectors` (vectors) when it lists a test of a
  `22/` section; both also run under `CHIDOLI_ALL=1`.
  `TestGameSample` (`game_test.go`) checks the game sample (Appendices H, I and
  J) of the newest version whose `27/` section `compiler/conformance.txt` names
  (or the current version under `CHIDOLI_ALL=1`): header, C11/C23,
  `--sanitize`, replay, `@noalloc`, no screen, the pictures, the going-back
  limits and refused save bytes; it runs when a test of a `27/` section is
  listed, or under `CHIDOLI_ALL=1`.
  `TestCompilerLibraryCommands` (`library_test.go`) checks section 35
  (`tests/v0.6.1/35/` and `tests/v0.7.0/35/`) command rules for `export` without `main` and
  `build --library`; it runs when a test of a `35/` section is listed, or under
  `CHIDOLI_ALL=1`.
  `library_parallel_test.go` checks rule 39.10 and the library points of 39.12
  (`CHIDOLI_PARALLEL_<start>` headers, stack limits, pieces and elements, stops
  in parts including `store4` and `defer`, guarded-stack worker threads, and
  deep `read_bytes` in a part): `TestLibraryParallelHeaderCasesValid` and
  `TestLibraryParallelCallCasesValid` always run against the interpreter and C11,
  while `TestCompilerLibraryParallelHeader`, `TestCompilerLibraryParallelCalls`,
  and `TestCompilerLibraryParallelCallsSanitized` run the compiler when a test
  of a `35/` section is listed, or under `CHIDOLI_ALL=1`.
- `CHIDOLI_ALL=1 go test ./tests/...` also runs unlisted conformance tests, the
  generated rule 5.6 and 12.6 limit tests, the `chidoli check` tests, the tests of
  records on the compiler, and the formatter tests, skipping any unlisted case that
  does not pass yet.
- `CHIDOLI_REQUIRE_ALL=1 go test ./tests/...` fails if any conformance test or
  formatter section of the current version (the last in `suiteVersions`) — or of
  the newest version that has a listed test, while the compiler still implements
  an older version — is missing from `compiler/conformance.txt`; once the list
  names tests of the current version, tests of older versions are no longer
  required of it (without this variable, missing compiler entries are printed
  without failing, which requires `-v` to see on a passing run:
  `go test -v ./tests/...`). Run and stop tests missing from
  `interp/conformance.txt` always fail.
- `go test -short ./tests/...` skips the generated rule 5.6 and 12.6 limit tests, the
  random differential tests, and the interpreter stop-share check.
- `CHIDOLI_SANITIZE=1 go test ./tests/...` builds every compiler run and stop
  test (and the random differential tests) with `--sanitize` (rule 14.10), using
  a longer per-process timeout. It skips `TestCompilerStopAgreement` (rule 14.11),
  which chooses its builds itself, `--sanitize` included, in the runs without it.
- `CHIDOLI_SANITIZE=address go test ./tests/...` emits C with
  `chidoli build --emit-c` and compiles it with `$CC` (default `clang`), the
  rule 14.9 flags, and `-fsanitize=address` (rules
  14.7 and 14.10), skipping `R0401` stop tests per rule 14.7 and running with
  `ASAN_OPTIONS=detect_leaks=0`. Any AddressSanitizer report fails the test.
  `build` has no `--record`, so nothing is recorded or replayed in this mode.
- Values of `CHIDOLI_SANITIZE` other than empty, `0`, `1`, or `address` fail
  the test. Set `CC` to choose the C compiler (rule 14.9).
- `CHIDOLI_SANITIZE=0` also switches on `TestCompilerPoolFreeSlotOrder` (rule
  10.10), which is skipped when the variable is empty because it takes about 20 s
  of processor time. So the nightly workflow must keep the `0` for its builds
  without a sanitizer.

## External functions and records

A `run` or `stop` test may list stops caught by `attempt` (34.6) on
`// caught: stop <code> [file] line <n> column <c>` header lines directly after
`// expect:` (15.2), in order. Each run must write those lines to standard error
in order (before the final stop line for a `stop` test).

A run or stop test that declares external functions is run as rule 15.3
says (`external_test.go`):

- `TestCompilerConformance` builds and runs it as every other test, records a run with
  `--record`, checks the form and the hash of the record (18.2), and replays it on the
  compiler and on the interpreter. If the record has a `call` line, both also replay it
  cut off before the first one and must stop with R0601 at the same call of that
  function (its name in C compared after escapes, 4.8) after the lines of the stops
  caught before that call (their count given in `firstExternCalls`), where they also
  stop with the same caught stops when that line is replaced by one that fits no call,
  so not at a later call; and the interpreter without `--replay` must exit with code 2
  after the same output, with the lines of the same caught stops on standard error
  before one line that has the C name of the function.
  Otherwise the interpreter also runs the test as every other.
- `TestInterpConformance` has no record, so it checks the test against
  `firstExternCalls`: exit code 2 with the exact output and caught-stop lines before
  the first external call, followed by one line of standard error naming the C function.
  Tests not in `firstExternCalls` run as every other.

Such a test uses only functions of the C library that macOS and Linux both have with
exactly the declared types, that return, and that give the same result everywhere.

`replay_test.go` has the tests of rule 15.8. Its programs stand next to the records that
18.2 gives for them: `TestCompilerRecord` checks that the compiler writes exactly these,
and that the compiler and the interpreter replay what it wrote, and `TestCompilerReplay`
and `TestInterpReplay` replay them unchanged, changed, and in forms that 18.4 refuses.
For the limits of the integer types and `bool`, which no single function of the C library
takes and gives with exactly the types of 10.9 on all platforms of 1.3, the program
`flip` calls the functions of `testdata/replay_flip.c`, which `TestCompilerRecord` gives
with `--link`.

## Random differential tests

`TestRandomDifferential` generates deterministic, valid, terminating
programs (half of them with the strings, borrows, arenas, slices and lists of v0.0.2
in `random_views_test.go`; the rest with random structs, arrays, globals, functions,
nested statements and precedence-mixed expression trees, or a full-construct
skeleton), builds each with `chidoli build --virtual-clock`
(plus `--sanitize` when `CHIDOLI_SANITIZE=1`, or `--emit-c` + `-fsanitize=address`
when `CHIDOLI_SANITIZE=address`), runs the binary and `interp --virtual-clock`
on the same relative file name, and compares exit code, standard output, and
every stop line (caught or not) in order up to the column (rules 12.5, 34.6).
Both generators take the type rules from `random_types_test.go`: one
Go type for a generated type, its name, sameness (5.8) and whether a place of it
needs `copy` (5.7, 9.3). A rule given a kind it does not handle panics.

Each index also gets a program of `random_checks_test.go` (subtest
`checks_<index>`, rule 15.7): indices, ranges, divisors and shift amounts on
both sides of each item of rule 12.10, in `main`, a function, an inner loop and
a `defer`, so that a check the compiler leaves out wrongly changes the result.
Program `i` ends with the `i`-th required case that must stop, each group of
them in every context, so a run has at least as many of these programs as
required cases (`len(checksStops)`), whatever `CHIDOLI_RANDOM_COUNT` says.
`TestChecksGeneratorModel` fails if the default run misses a required case or
context, and, with the interpreter alone, checks that every program stops as
its model says, in its last probe.

`TestRandomLayout` runs `chidoli check --layout` on the programs with random
structs and compares its lines (12.11) with the generator's own types; it
follows the same three variables and is left out with `-short`.

Every fourth index (and any single index given with `CHIDOLI_RANDOM_ONLY`) also
gets a two-module program of `random_modules_test.go` (subtest `mod_<index>`).
Each program has `main.chi` and one imported module, with `pub` and private
declarations, same-name declarations across both files, and C-name collision
pairs (`a.b` beside `a_b` and `a.c` beside `a_c`); many programs also declare
generic structs, unions or functions with the same name in both files, or
`a.gf_0` beside `a_gf_0`.
Types reach depth 3 over integers, floats, `bool`, distinct types, structs,
unions, arrays, `Option`, `Result`, and 3 to 5 random generic structs and
unions.
3 to 8 random generic functions are called with multiple type-argument lists:
the module's generic functions from both files, and `main`'s generic functions
from `main` only.
Arrays, slices and column arrays hold a module generic struct; pools hold a
module generic struct or generic union; and when `main` declares a generic
struct or union with the same name as one in the module, two `List` values hold
each of those two types.
Each program also runs 1 to 3 `Map[K, V]` instances with integer or distinct
keys (boundary and random values) over 20 to 150 modeled operations, plus an
exact-size arena for the first map; deterministic index-chosen programs end
with a stop in either file (including an arena one byte too small for
`alloc_map`, `R0503`).
`TestRandomModulesDeterminism` and `TestRandomModulesGeneratorProperties` check
determinism, generic value flow out of bodies, type-argument variety and depth,
name collisions, map transitions, `chidoli check`, `chidoli fmt --check`, and
exact stop codes and files.

Every fourth index (and any single index given with `CHIDOLI_RANDOM_ONLY`) also
gets a program of `random_attempts_test.go` (subtest `attempt_<index>`, section 34):
up to three levels of non-recursive functions called directly or by `attempt`,
returning `i64`, `Option`, `Result` (including `Err` with a handle created inside a
discarded attempt) and `Stop`, with `mut` values, slices, `soa`, columns, lists,
maps, pools, a pool struct with `Saves`, and arenas, kept handles checked before and
after discarded attempts, stops of ten codes at varied steps, arenas with exact
(34.3) and one-byte-short room, and state printed after each top-level attempt.
`TestRandomAttemptsGenerator` checks determinism, construct and stop coverage,
canonical layout (`chidoli fmt --check`), and that over 64 seeds both kept and
discarded attempts happen often without stopping most programs early.

`TestRandomResources` (`random_resources_test.go`) generates deterministic
programs with resources, moves, `defer`, loops, early exits (`?` and `return`),
stops while resources are open, and external C functions taking pointers,
slices, structs, vectors and resources, together with mutated rejected programs
checking resource error codes and help lines. Each accepted program runs with
`--record` and `--link`, its `call` lines are compared with the model, and both
the compiler and the interpreter replay the record; every second program also
runs with plain `chidoli run --link`, and under `CHIDOLI_SANITIZE=address`
every program runs only as an AddressSanitizer binary built with `--emit-c` and
the C helper. `TestRandomResourcesGenerator` checks that every form appears in
20 programs across 200 seeds. `TestRandomResources` follows the same three
variables below, is skipped with `-short`, and caps its count with
`max(min(count, 20), count/20)` (so 200 gives 20 and 1000 gives 50).

`TestRandomSavesBytes` (`random_saves_bytes_test.go`) generates deterministic
programs for sections 32 (saves) and 33 (bytes) with an independent model that
predicts exact output and stop locations: one or two pools in a struct with
plain fields, modeled `insert`, `set`, `remove`, `save` and `restore` sequences
(including old and repeated restores, handles kept outside, a `List` or `Map`
left alone by restores, and `R0201`, `R0509` and `R0510` stops), and random
byte-type values (all integer types, floats with NaN, infinities and `-0.0`,
`bool`, distinct types, structs, unions, arrays, column arrays, `Option`,
`Result`, vectors, lanes and masks) written with `append_bytes`, read back with
`read_bytes`, and tested with shortened, out-of-range and changed bytes (plus
`R0504`). Each program runs through `chidoli fmt --check`, `chidoli check --checks`,
the compiler and the interpreter; 7 of every 20 also run under `--sanitize`
and `-fsanitize=address` when `CHIDOLI_SANITIZE` is unset or `0`. `TestRandomSavesBytesGenerator`
checks determinism and verifies that every construct and stop appears in a sample
of 64 programs. `TestRandomSavesBytes` follows the same three variables below,
is skipped with `-short`, and runs at most 20 programs for counts up to 400 and a
twentieth of the count above that (`CHIDOLI_RANDOM_ONLY` is not affected).

`TestRandomManagedStructs` (`random_managed_test.go`) and `TestRandomManagedWide`
(`random_managed_wide_test.go`) cover section 38 (managed structs with list and
slice fields). The first checks worlds with and without a pool, varied field
orders, `soa` loops, saves, and attempts against an independent model; the
second compares compiler and interpreter over varied element types (`i64`, `u8`,
`i16`, `bool`, `f32`, `f64`, padded structs, `[3]u8`, `Option[i64]`, `f64x4`, `i32x4`,
unions, `Vec3`, and `Handle[i64]`), varied `World` field orders, 0 to 2 pools,
generic managed structs, two arenas, `defer`, saves and
restores across places, `mut Saves[World]` in attempts, nested attempts, stops,
and exact versus one-byte-short arenas for the saves and attempts of `World`
(38.5, 38.6; `Box` and `mut Saves[World]` get exact-size arenas only). Both
check `chidoli fmt --check`, run a subset under `--sanitize` and
`-fsanitize=address` when `CHIDOLI_SANITIZE` is unset or `0`, are skipped with
`-short`, follow the three variables and count cap of `TestRandomSavesBytes`,
and have generator tests (`TestRandomManagedStructsGenerator`,
`TestRandomManagedWideGenerator`).

`TestRandomParallelInterp`, `TestRandomParallelCompiled`,
`TestRandomParallelOverlap`, `TestRandomParallelCovers` and
`TestRandomParallelFaults`
(`random_parallel_test.go`, `random_parallel_model_test.go`) cover section 39
(`parallel` statements, rule 39.12). Each generated program chooses 3 to 8
independent units in varied order with an independent Go model, covering these
combinations of place, piece or element, and `ref` or `mut` (arrays,
slices, lists, list fields, pool rows, map values, indexed places and nested
structs as `ref`/`mut` pieces and elements; map keys as `ref` pieces and
elements; `soa` columns as `ref`/`mut` pieces); element types by form — pieces
(`x[part]`) over `i64`, `u8` (array and `List[u8]`), `i32`, `f32`, `f64`
(checking `-0.0`, `0.0` and `NaN` via canonical bytes and comparisons), `bool`,
structs (`Pair`), unions (`Item`), handles (`Handle[i64]`) and lanes (`i32x4`),
and elements (`x[part.index]`) over `i64`, `u8`, `f32`, structs (`Pair`) and
grid rows (`[8]i64` passed to `mut []i64`), plus `i32x4` lane indexing as a
value argument; `parts(n, size)` with literals, variables, `.len` and sums over
empty, single, dividing, non-dividing, oversized, and size-1 (up to 12 parts)
ranges; `part.start`, `part.len` and `part.index`; additive and swapping
updates (the additive ones also in single-part cases); helper and generic calls with loops,
chained statements, statements in loops and functions; and `R0511` (piece
length, element length, two wrong lengths checked left to right, non-positive
size, negative `n`), a caught `R0201` while evaluating part arguments
(`limits[part.index + 1]` in the last part), and part stops
(`R0101`–`R0104`, `R0201`, `R0301`) with single-part and distinct competing
multi-part stops, winner and loser codes, first/middle/last winner positions,
caught in `attempt` and uncaught winners by code (including one length and one
range `R0511` per 20-program block; writes made by parts after another part
stops are checked by library tests per 39.10, not here).
`TestRandomParallelInterp` runs each program on the interpreter with
`CHIDOLI_PARTS` unset and set to `reverse` and compares exit code, stdout, and
the code, line and column of every caught and uncaught stop against the model
(using a smaller count with `-short`, and following the three variables below
with `CHIDOLI_RANDOM_ONLY` generating only the requested index).
`TestRandomParallelCompiled` compiles each program once, runs it with 1, 2, 3,
4 and 8 threads, each with `CHIDOLI_PARTS` unset, `reverse` and `mixed`,
compares the same with the model, and stderr with that of the first run, text
included; it has the count cap of `TestRandomSavesBytes`.
`TestRandomParallelCompareFaults` and `TestRandomParallelStripEnv` check that
comparison and the environment of the runs. `TestRandomParallelOverlap` checks each non-stopping statement on its own:
extending each non-final part by one element in any statement with a `mut`
piece and at least two parts must change stdout, and running part 0 twice in
any non-empty statement must change stdout. `TestRandomParallelCovers` verifies
determinism, index-overflow safety, structural variation, and counts every
covered combination, range shape and stop category over one default run.
`TestRandomParallelFaults` injects single faults (`E2013`, `E4017`, `E4041`,
`E4042`, `E5003`, `E5009`, `E5020`, `E5021`) with expected code, line and
column into a valid generated program and checks every diagnostic the
interpreter reports.

- `CHIDOLI_RANDOM_SEED`: non-negative integer seed (default `1`).
- `CHIDOLI_RANDOM_COUNT`: number of programs to run, at least `1` (default `20`).
- `CHIDOLI_RANDOM_ONLY`: non-negative index to repeat a single program.

Invalid values for any of these variables fail the test.
