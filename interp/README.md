# Reference interpreter

A simple interpreter written only from the specification, used to compare
results with the compiler. Written by a different model from the compiler's.

Section and rule numbers below refer to the
[v0.7.0 specification](../spec/v0.7.0/README.md).

| File | Rules |
| --- | --- |
| `arena_mmap.go` | OS memory mapping and unmapping for arenas (§§7.9, 11.7) |
| `arenas.go` | Arena allocation, alignment, capacity stops, and column slices (§§10.5, 11, 21.6) |
| `arith.go` | Literal parsing, arithmetic, vectors, lanes, masks, conversions, and stops (§§2.7, 2.8, 5.15, 6.3, 6.4, 6.5, 6.6, 6.7, 6.14, 10.8, 11, 22, 28) |
| `ast.go` | AST nodes for modules, declarations, types, statements, and expressions (§§3, 23, 24, 26, 39) |
| `attempt.go` | Attempt lifecycle: start, abort, finish, and rollback (§§34.3–34.6, 37.6) |
| `attempt_snapshot.go` | Per-type attempt room calculation, state snapshots, restore, and discarded-view watch (§§32.4, 34.3, 34.5, 38) |
| `borrows.go` | Run-time borrow tracking, conflict checks, and place borrowing (§§8, 20, 21, 25, 38) |
| `builtins.go` | Built-in function table and argument passing modes (§§6.20, 9.4, 10, 11.3, 20, 22.5, 25.3, 28.4, 28.5, 32, 33, 34) |
| `bytes.go` | Canonical byte encoding and decoding for `append_bytes` and `read_bytes` (§§11.2, 33) |
| `check.go` | Type checking, name resolution, constant evaluation, and frame costs (§§4, 5, 6, 7, 8.3, 9, 10, 11.3, 20, 21, 22, 23, 24, 25, 26, 28, 38, 39) |
| `cmd/interp-records/main.go` | `interp-records` command requiring `--replay` and a record version (§§18.2, 18.4) |
| `cmd/interp/main.go` | `interp` command entry point (§§12.5, 18.2) |
| `eval.go` | Evaluator state, run entry point, and budgets (§§6.9, 7.12, 11, 12.5, 18, 39) |
| `generics.go` | Generic instantiation, type inference, use limits, and AST cloning (§§24.2, 24.4, 24.5, 24.6, 24.8, 39) |
| `internal/cli/cli.go` | CLI options, path checks, exit codes, stop messages, signals, and stdout writes (§§11.1, 11.7, 12.2, 12.3, 12.4, 12.5, 13.2, 18.1, 18.4, 27.4, 34) |
| `lexer.go` | Lexical scanning, keywords, operators, literals, and newlines (§§2, 29, 31, 35) |
| `load.go` | Module discovery, file loading, and import-cycle checks (§§12.3, 23.2, 23.3, 23.7) |
| `lower.go` | Lowering checked AST to bytecode instructions (§§6, 7, 8, 10, 20.1, 21, 22.6, 25.2, 26.2, 28.3, 37.2, 38, 39) |
| `maps.go` | Map allocation, lookups, updates, and full-map stops (§§11, 25) |
| `memory.go` | Frame/heap memory, init and move states, views, and place checks (§§5.8, 8, 20.1, 21, 25.2, 26, 38) |
| `parallel.go` | Parallel statement checking, frame costs, lowering, part execution, and `CHIDOLI_PARTS` (§§11.3, 11.7, 39) |
| `parser.go` | Recursive-descent parser for declarations, types, statements, and expressions (§§3, 6.3, 23, 24, 26, 29, 35, 39) |
| `pools.go` | Pool allocation, handles, insert/remove/lookup, lowest generation, state save/restore, and pool stops (§§5.17, 10.10, 11, 20, 32.4, 34.5, 38) |
| `print.go` | `print` formatting for integers, booleans, and floats (§12.4) |
| `record.go` | Record validation, copying, program hashing, and call replay (§§4.8, 12.6, 18.1, 18.2, 18.4, 23.3, 23.14, 27.4) |
| `saves.go` | Saves allocation, place layout, attempt room of a pool or managed struct, save/restore, and stops (§§5.11, 11, 32, 34.3, 38) |
| `spans.go` | AVL tree of borrowed byte spans for overlap queries (§8) |
| `types.go` | Type definitions, struct/union/column layouts, and equality (§§5, 20, 21.2, 22, 24.2, 25.1, 26.1, 28, 38, 39) |
| `values.go` | Value encoding, memory access, column elements, tags, and UTF-8 checks (§§5.5, 5.12, 5.13, 5.14, 5.16, 10.1, 21) |
| `vm.go` | Bytecode interpreter, frames, defer/arena unwinding, attempt stop catching, external calls, and built-ins (§§5.12, 5.14, 6, 7, 9.4, 10, 11, 12.4, 12.5, 18.4, 20, 21, 22, 25, 26, 27.2, 28, 32, 33, 34, 37, 38, 39) |
