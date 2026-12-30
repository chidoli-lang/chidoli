# How the claims of the threat model have been tested

The claims are in [threat-model.md](threat-model.md). As of 2026-12-31.

For the programs that Chidoli builds:

- **Conformance tests** with the coverage that 15.4 and 15.5 require, run
  with Clang, with GCC and with the undefined behavior sanitizer (14.11), and
  in CI also under the address sanitizer, which skips the cases of 14.7 and
  10.9 that it cannot run.
- **Random programs** run by both the compiler and the interpreter, which
  agree (12.5), with the checks of 30.2 left out and with all of them (15.7).
  `tests/README.md` lists the generators.
- **Libraries called from C programs** (35.12), with Clang and GCC and with the
  sanitizers, and a benchmark of such calls.
- **Searches for holes** in the safety rules, by agents that read only the
  specification, for every version since v0.0.2 (the last: #1285, for v0.5.0).

For the compiler and its tools:

- **Fuzzing** of the path from source to C (15.6) and of the formatter, in
  the nightly runs.
- **The limits of 12.6,** on both sides of each, through `build`, `check`
  and `fmt --check`.
- **The cases of 15.7 and 15.8:** usage errors, failures of the C compiler,
  changed or damaged stored results, external functions and records.
- **A codebase review** of each version (`docs/codebase-review.md`): the deep
  ones were v0.1.0 in #961, v0.2.0 in #1082, v0.3.0 in #1139, v0.4.0 in
  #1231 and v0.5.0 in #1291 (still open).

The audit (#397) attacked the compiler and its tools. Every search so far found
something to fix, so expect more.
