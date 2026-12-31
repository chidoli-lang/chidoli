# Performance

Figures against two baselines, set again after measuring v0.0.1. D19
gives the rule: which figure binds, and when a workload meets one.

| Baseline | What it shows | Figure |
| --- | --- | --- |
| Hand-written C with the same checks | Quality of this compiler's translation | Within 1.05x, required to accept a version |
| C without checks | The price of the safety policy | Within 1.1x for float-heavy, 1.5x for mixed and 1.5x for integer-heavy code; goals, reported at each acceptance |

Overflow checks prevent auto-vectorization, so loops that keep adding
integers are the worst case. Floating-point math and `for` counters are not
checked. Three workloads are measured:

1. Particle update (float-heavy). Starting at one million particles; AoS and
   SoA, spawn/delete rate and arena reuse are measured separately.
2. Integer aggregation (worst case).
3. Mixed work, such as collision.

Inputs are non-zero and supplied at run time, and a checksum of every element
is verified outside the timed region, so the optimizer cannot delete the
computation. From v0.0.4: random handle lookups, mass spawn and delete,
`get`/`set` of large structs, and frame arena allocation and reuse.

If integer-heavy code misses its goal, as v0.0.1 does, checks are still not
removed. More places are proven check-free, and if that is not enough a
wrapping integer type is added, built on the same mechanism as distinct
types:

```text
type Hash = wrapping u32
```

- Record inputs, results, layout, safety checks and optimization settings. State what cannot be aligned.
- Frame time: mean, median, P95, P99, P99.9 and max; allocation count
  and peak memory.
- CI measures every run. A 5% slowdown triggers a re-run; a reproduced 10%
  slowdown fails the build.
- Warm-up and measured frame counts are fixed. Lines of code are kept for
  reference.

## Compile time

The D26 targets and how they are measured: [compile-time.md](compile-time.md).
