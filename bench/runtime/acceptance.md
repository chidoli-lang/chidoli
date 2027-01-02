# Measuring a version for its acceptance

## Figures

Per decision D19, the `1.05x` figure against checked C is **binding** on every
workload. The figures against unchecked C (`1.10x` for float-heavy workloads,
`1.50x` for mixed and integer-heavy workloads) are **goals** and reported only:
missing a goal does not fail `-accept`, and the cause of each missed goal
belongs in the acceptance pull request. A workload meets a figure when the
unrounded median of five ratios from five separate `bench/runtime` runs is at
most the figure on the reference machine (D19, D26).

## Measuring

Decided in #1490. The machine need not be idle, but
nothing else of the project runs on it during the five runs. If other work of
the project starts meanwhile, the five runs are discarded and begun again.

1. A workload meets `1.05x` at once if, unrounded, its median against checked C
   is at most 1.035, none of its five runs is above 1.05, and its highest and
   lowest run differ by at most 0.03.
2. Every other workload is measured again, five runs, when nothing else of the
   project runs and the load average of one minute is below 2.5 just before they
   begin. That result counts, whatever it is: the median against `1.05x`. Other
   activity after the start does not undo it. If the runs cannot begin within 24
   hours after the first measurement, the maintainer is asked.
3. The goals are judged from the first measurement.
4. The acceptance pull request gives all ratios of both measurements, says which
   one counts, and gives the load before and after each run.

The verdict that `-accept` prints is the median against the figure; points 1 and
2 are applied by whoever reads the report. The criteria of parallel execution
(D40) and the comparison of two versions in the codebase review keep their own
conditions.
