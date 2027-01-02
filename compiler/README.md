# Compiler

The Chidoli compiler, written in Go. It emits C and builds it with the
C compiler in `CC`: Clang, the default, or GCC (§§12.2, 14.1).

## Packages

Section numbers refer to the [v0.7.0 specification](../spec/v0.7.0/README.md).

| Package | Rules |
| --- | --- |
| `lexer` | Source text, tokens and byte literals (§§2, 31) |
| `parser`, `ast` | Grammar and syntax tree (§3), including module syntax (§23), `drop` and `is` (§37), and `parallel` (§39) |
| `check` | Static semantics and diagnostics (§§4–14, 17, 19–39) |
| `cgen` | C translation and run-time support (§§5–7, 10–11, 14, 18–28, 30, 32–35, 37–39) |
| `cmd/chidoli` | Commands, diagnostic output, build and stack retry, record/replay, module loading (§§11–14, 16, 18–19, 23, 27, 35) |
| `format` | Canonical layout (§16) |
| `internal/builtin` | Predeclared names and built-in signatures (§§4, 10, 20–22, 25, 28–29, 32–34) |
| `internal/fuzzseed` | Seed inputs for compiler fuzz tests |

## Checker

| File | Rules |
| --- | --- |
| `check/arguments.go` | Argument modes, borrows, and whole columns and rows (§§6.20, 20.1, 21.10, 25.2, 26.2) |
| `check/attempt.go` | Stop, attempted calls and resource diagnostics (§34) |
| `check/body.go` | Local scopes, statements, fields, and indexing (§§4, 6.11–6.13, 7) |
| `check/body_calls.go` | Function calls, allocation, and built-ins (§§6.14, 6.20, 7.4, 10, 20–22, 25–29, 32–34) |
| `check/borrows.go` | Borrow lifetimes and overlap (§8) |
| `check/bytes.go` | Byte type eligibility and diagnostics (§33) |
| `check/call_graph.go` | Call graph, source reachability and diagnostic routes (§§29, 34.7, 39.5) |
| `check/parallel.go` | Part names, pieces, elements and sources in a parallel statement (§39) |
| `check/check.go` | Declaration and type checking, including type position and name rules (§§4–5, 13.3) |
| `check/column_loops.go` | Column loop optimization plans (§21.9) |
| `check/composite.go` | Constant calls, conversions, and aggregate literals (§§5.13–5.15, 6.14–6.19, 10, 21.5) |
| `check/dependencies.go` | Type and constant dependency ordering and cycles (§§5.4, 6.10, 24.6) |
| `check/diagnostic_text.go` | Type names, argument counts, and suggestions (§13) |
| `check/diagnostics.go` | Checker phase order and diagnostic selection and recovery (§§13.3, 17) |
| `check/drop.go` | Dropped values, obligations at generic uses, and call statement diagnostics (§37) |
| `check/eval.go` | Constant evaluation and stops (§§6.9–6.10, 11) |
| `check/expr.go` | Expression typing, operators, constant contexts, and copy checks (§§6, 9) |
| `check/external.go`, `check/export.go` | C-facing signatures, export names and worlds (§§19, 27, 35, 38) |
| `check/flow.go` | Initialization, control flow, and frame accounting (§§8, 11.3) |
| `check/generic.go` | Generic declaration and type instance checking (§24) |
| `check/generic_cycles.go` | Type dependencies, and growing type and function cycles (§§5.4, 24.7) |
| `check/generic_functions.go` | Generic function calls, bodies and limits (§§24.3–24.6) |
| `check/generic_layout.go` | Specialized layout and copy classification (§§5.6, 9, 24.6) |
| `check/generic_uses.go` | Reachable generic uses, their budgets and column types (§§12.6, 24.6, 24.8) |
| `check/index_checks.go` | Bounds checks and loop counter proofs (§§12.10, 30.2) |
| `check/inference.go` | Type argument inference and argument order (§§24.4–24.5) |
| `check/lanes.go` | Lane and mask types, operators and transfers (§28) |
| `check/layout.go` | Type sizes, alignment, the limit of columns and layout notices (§§5, 12, 14.3, 21.2) |
| `check/literals.go` | Literal typing, default types, and folded minus (§§6.1–6.3, 31) |
| `check/maps.go` | Map types and map and pool row types (§§20.1, 25) |
| `check/match.go` | Match patterns and exhaustiveness (§7.10) |
| `check/modules.go` | Imported names, public interfaces and external declarations (§23) |
| `check/noalloc.go` | No-allocation sources and diagnostics (§29) |
| `check/notices.go` | Copy, remaining-check and layout reports (§§9, 12, 24.8) |
| `check/owners.go` | Resource ownership across control flow (§26) |
| `check/placement.go` | Resource placement and shared diagnostics (§§5.14, 6.16, 7.3, 10.1–10.2, 13.3, 24.2, 24.4–24.5, 26.1–26.3) |
| `check/program.go` | Types and checked program facts used by C generation (§14) |
| `check/ranges.go` | Integer interval calculations for proofs (§30) |
| `check/runtime_checks.go` | Arithmetic and conversion check planning (§§11, 12.10, 30) |
| `check/transfers.go` | Resource transfers and propagation within a statement (§26.4) |
| `check/vectors.go` | Vector types, operators, built-ins and swizzles (§22) |

## C generator

| File | Rules |
| --- | --- |
| `cgen/cabi.go` | C type names, declarations and signatures (§§19, 27.2, 27.5–27.6) |
| `cgen/cattempt.go` | Attempt functions, snapshots and recovery (§34) |
| `cgen/cbytes.go` | Byte sizing, writing and reading (§33) |
| `cgen/cbytes_fixed.go` | Bytes of small types of a fixed form (§33.6) |
| `cgen/ccolumns.go` | Column layout, access, borrows and loop functions (§21) |
| `cgen/cconstants.go` | Static constants and startup initialization (§§14.5, 35.10) |
| `cgen/cgen.go` | Translation entry point, declarations, statements, functions, and loops over columns (§§11, 14, 19, 21.9, 23–24) |
| `cgen/clanes.go` | Lane and mask operators and memory transfers (§28.6) |
| `cgen/cleave.go` | Scope exits, deferred calls and propagation (§§7.11–7.12, 14.15) |
| `cgen/cmap.go` | Typed map helpers and built-in calls (§25) |
| `cgen/cops.go` | Operand evaluation, expressions, checked operations and built-in calls (§§6, 10, 14, 30) |
| `cgen/cparallel.go` | Fixed argument places, captures and part functions (§39) |
| `cgen/cplace.go` | Place loads, stores and addresses (§§6, 14, 21) |
| `cgen/cpool.go` | Pool built-in calls (§20) |
| `cgen/crecord.go` | External call tracing and resource values (§§18, 19.5, 27) |
| `cgen/cruntime.go` | Embedded runtime, entry point and stop locations (§§11, 14.8, 14.12, 18, 23, 27.5) |
| `cgen/csaves.go` | Saved pool layouts and built-in calls (§§32, 38) |
| `cgen/csymbols.go` | Runtime symbol tracking for stack reports (§§11.8, 14) |
| `cgen/ctagged.go` | Tagged types, case values and match translation (§§5.13–5.14, 7.10, 14) |
| `cgen/cvector.go` | Vector operators, swizzles and built-ins (§22) |
| `cgen/header.go` | External C header output (§§27.6, 35) |
| `cgen/inline.go` | Inlining choices and C rewrites for the first compilation and stack retries (§11.8) |
| `cgen/library.go` | Library translation and C boundary wrappers (§§35.4, 35.6–35.10) |
| `cgen/stack_frames.go` | Stack report kinds, limits and requirements (§§11.8, 19.2, 35.10) |

## Command

| File | Rules |
| --- | --- |
| `cmd/chidoli/acl_darwin.go` | macOS ACL checks and cleanup for outputs, formatting and stored results (§§12.2, 12.9, 16, 18.1) |
| `cmd/chidoli/acl_linux.go` | Linux ACL checks and cleanup for formatting and stored results (§§12.9, 16) |
| `cmd/chidoli/cc.go` | C compiler selection, flags, link inputs and invocation (§§11.8, 12.2, 12.8, 14.1, 14.9–14.10, 19.4) |
| `cmd/chidoli/cc_process.go`, `cmd/chidoli/cc_process_darwin.go`, `cmd/chidoli/cc_process_linux.go` | C compiler process groups, job control and exit observation |
| `cmd/chidoli/diagnostics.go` | Usage errors and tracking C compiler diagnostics (§§12.3, 12.9) |
| `cmd/chidoli/fileinfo.go` | File identity and timestamps for result keys and source replacement (§§12.9, 16) |
| `cmd/chidoli/fmt.go` | Layout checking and source replacement (§16) |
| `cmd/chidoli/inputs.go` | Stored-result keys for compiler, toolchain, environment and generated C (§12.9) |
| `cmd/chidoli/main.go` | Command options and dispatch, translation, check reports and C headers (§§11.8, 12–13, 16, 18, 27.6, 35) |
| `cmd/chidoli/modules.go` | Source and module loading, input limits and record hashes (§§12.6, 18.2, 23) |
| `cmd/chidoli/outputs.go` | Output path resolution, reservation, publication and cleanup (§§12.2, 12.9, 16, 18.1) |
| `cmd/chidoli/process.go` | Child execution, signal forwarding, exit status and record descriptors (§§11, 12.3, 18, 19.5) |
| `cmd/chidoli/record.go` | Record output validation and replay input (§§12.9, 18, 27.4) |
| `cmd/chidoli/results.go` | Stored-results directory and output conflicts (§12.9) |
| `cmd/chidoli/stack.go` | Compilation attempts, stack usage reports and retry handling (§§11.8, 12.9, 19.2) |
| `cmd/chidoli/store.go` | Stored-result reads, publication, locking and eviction (§12.9) |
| `cmd/chidoli/toolchain.go` | Apple toolchain inventory for stored results (§12.9) |
