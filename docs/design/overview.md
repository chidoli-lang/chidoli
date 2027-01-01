# Design overview

This directory explains **why** Chidoli is designed the way it is. It is the
rationale behind the rules. Implementers do not work from these documents:
they work from the per-version specifications in [`spec/`](../../spec/), which
state rules only.

Code here shows an idea and may be older than the syntax: where the two
differ, the specification is right. Performance and frame-time stability are
goals verified by measurement ([`bench/`](../../bench/)), not claims.

## Concept

A language for reproducible real-time processing. Without a garbage
collector, it uses argument-mode borrows, arenas and generational handles to
provide memory safety without lifetime annotations and with stable processing
time. The same input always gives the same result, the whole state can be
saved and restored, and code looks the same no matter who writes it. Games
and simulations are the first subjects.

## The core idea

References are demoted to two things: **argument modes** and **views that
cannot be stored in structures** (from v0.6.1, [lists and slices can be
fields](syntax-v0.6.1.md)). Temporary data lives in **arenas**, and
long-lived relationships are expressed as **generational handles**. With this
three-way split, safety can be checked mechanically without lifetime
annotations.

| Lifetime | Example | Mechanism | Safety is checked |
| --- | --- | --- | --- |
| Within a function or frame | Temporary computation | Arena + slice | At compile time |
| Stage | Map, terrain | Arena around the stage loop | At compile time |
| Whole program | Settings, shared data | Outermost arena | At compile time |
| Individual objects | Enemies, bullets, effects | `Pool` + `Handle` | At run time (generation check) |

## Properties that follow from the design

| Property | Rules it comes from | What it is good for |
| --- | --- | --- |
| Same input, same result | No undefined behavior, fixed evaluation order, defined overflow, restricted floating-point optimization, no global mutable state | Lockstep networking, replays, recovery by replaying input, replicated servers |
| Whole state can be saved and restored | Data contains no pointers, only values and handles | Rollback, save states, hot code reload |
| Processing time is stable | No GC, fixed capacities, no reallocation while running | Frame time, audio, control loops |
| Memory use has a known upper bound | Arena, list and pool capacities are fixed at allocation | Embedded systems, long-running processes |
| Builds with any C compiler | The compiler emits C | Consoles, microcontrollers, embedding into existing C code |
| One way to write code | No synonymous syntax, enforced naming, errors that say how to fix | Team development, mechanical checking of AI-written code |

The first two are by-products of the safety rules, and they are hard to add to
a language afterwards. They are Chidoli's main strength, and new features
must not break them.

## Target domains

A target system matches all four of these:

1. It runs on a fixed tick or once per input.
2. It keeps its state in memory, not in a database.
3. Upper bounds on the amount of data can be decided in advance.
4. Reproducibility and low latency jitter are valuable.

| Domain | Properties that help | What is still missing |
| --- | --- | --- |
| Games, especially netcode and game servers | Reproducibility, state snapshots (`save` and `restore`, v0.2.0), frame time | Parallelism, hot code reload |
| Core of trading systems (order matching, backtesting) | Reproducibility, no GC, recovery by replay, the state from before a message put back if its function returns `Err` or `None`, or stops and its attempt catches that (`attempt`, v0.3.0), calls from an existing C program (v0.4.0) | Nothing known; no use in practice yet |
| Real-time audio | No allocation while processing (`@noalloc`, v0.0.7), stable timing, lanes of `f32` (v0.0.7), of `i32`, `u32` and `f64` (v0.5.0) | `sin` and `cos` |
| Machine control loops | Fixed capacity, C output, periodic processing, the state from before a step put back if its function returns `Err` or `None`, or stops and its attempt catches that (`attempt`, v0.3.0), calls from an existing C program (v0.4.0) | Small runtime |
| Simulation (logistics, traffic, factories, particles, flocks) | Reproducibility, save states, data layout | Parallelism |
| Replicated state machines (e.g. distributed database cores) | Reproducibility, no undefined behavior, bytes of values without handles (v0.2.0), the state from before a command put back in the same way (`attempt`, v0.3.0), calls from an existing C program (v0.4.0) | Nothing known; no use in practice yet |

## Not targeted

| Domain | Why |
| --- | --- |
| General web applications and business systems | State lives in a database; strings and variable-length data dominate; a concurrency runtime is needed |
| Document and text processing | No string slicing, so it is awkward to write |
| General GUI applications | Widgets form trees that reference each other; everything becomes handles |
| Machine learning | Decided by existing libraries, not by the language |

## How it is meant to be adopted

Replacing engines or platforms is not the goal. The basic form is to write a
small core component in Chidoli and embed it as C into an existing system.
Games remain the subject for samples, although they are also the domain with
the highest ecosystem barrier.

Going beyond games needs two things. A game can drop a frame and continue;
trading and control cannot stop half-way. Attempts (v0.3.0) answer that: when
the attempted function itself returns `Err` or `None`, or the attempt catches a
stop, what the function got as `mut` is put back and the program goes on (34.4;
34.5 says what stays, such as output). And the core must be callable from the system around it: since
v0.4.0 a C program can call the functions that a library of Chidoli exports,
and can keep a world between calls while it is open (section 35).

## Further reading

- [Safety model](safety.md)
- [Errors, handles and data layout](runtime.md)
- [Syntax and style](syntax.md)
- [Roadmap and verification plan](roadmap.md)
- [Parallel execution](parallel.md): the design, for the next larger version
