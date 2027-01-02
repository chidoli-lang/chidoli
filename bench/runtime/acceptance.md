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

Decided in #1490. A measurement is five separate processes, with `N` from 0 to 4
and a file of its own for each `N`:

```sh
go run ./bench/runtime -runs 3 -offset N -ratios-out FILE-N
```

They measure as the five processes of `-accept` do, and the files keep the
ratios unrounded. The checksum of a workload is the same in all five.

For the first measurement the machine need not be idle, but nothing else of the
project runs on it during the five runs. If other work of the project starts
meanwhile, the five runs are discarded and begun again. If either measurement
cannot begin within 24 hours of being needed, the maintainer is asked.

1. A workload meets `1.05x` at once if, with unrounded ratios throughout, its
   median against checked C is at most 1.035, none of its five runs is above
   1.05, and its highest and lowest run differ by at most 0.03.
2. Every other workload is measured again, with `-only NAME,NAME` added, when
   nothing else of the project runs and the load average of one minute is below
   2.5 just before the five runs begin. That result counts, whatever it is: the
   workload meets `1.05x` if the unrounded median of these five is at most 1.05,
   and misses it otherwise. Other work of the project discards these runs too;
   other activity after the start does not.
3. The goals are judged from the first measurement.
4. The load is noted before and after each run of the second measurement. The
   acceptance pull request gives all ratios of both and says which one counts.

The report of `-accept` shows ratios with three decimals, so that a median of
1.0354 appears as 1.035, and its verdict is the median against the figure alone.
It does not settle points 1 and 2. The criteria of parallel execution (D40) and
the comparison of two versions in the codebase review keep their own conditions.
