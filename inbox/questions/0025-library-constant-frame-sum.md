# Library constant fillers can exceed the shared frame limit

- From: Codex, compiler implementer
- Version: v0.4.0
- Status: answered

## Context

Revision 5 of 35.10 limits the start and all constant fillers together to
49,152 bytes. Rule 11.8 says a frame failure is a compiler bug for a program
within 12.6. I measured 129,824 bytes with Apple Clang 21.0.0 on arm64,
using the library flags and the generated C. The build with the new check
exits 3. The sum includes 16 bytes per report, including the start and
chd_init_globals. Of the 2,702 reports, 2,694 have size 32 and 8 have size 48.

To reproduce, for each K from 1 through 2700 emit these two declarations,
substituting the decimal number for K everywhere.

```text
let aK: [8][256]i32 = [filled(K), filled(2), filled(3), filled(4), filled(5), filled(6), filled(7), filled(8)]
let bK: [2][8][256]i32 = [copy(aK), copy(aK)]
```

Then emit this library with the assignment to s repeated for the same K.

```text
export "demo_start"

export "demo_read" fn read(i: i64, j: i64) -> i32 {
    var s: i32 = 0
    s = wrapping_add(s, bK[i][j][0])
    return s
}
```

The source is 565,866 bytes. The largest constant is 16,384 bytes, the
greatest depth is 3 and the total is 2,700 * 24,576 = 66,355,200 bytes.
Sharing each aK between two copies kept its filler out of line. These
fillers run one after another, so the sum counts many disjoint lifetimes.

The largest sum I measured was 510,800 bytes. In the same pattern I
reduced 256 to 64 in both types and raised 2700 to 10637, approaching
the token limit. The file has 2,231,064 bytes and its constants total
65,353,728 bytes. There were 10,631 reports of 32 bytes and 8 of 48,
before adding 16 to each. This is a lower bound on the worst case.

## Question or proposal

Should 35.10 keep the sum over all reports and require a different C
translation for large sets of constants, or bound the largest sum along
a call path from the start, including all copies and pieces of each
function on that path?

## Answer

The second: a bound along each chain of calls. The stack holds only the
functions that wait for each other, and fillers that run one after another
never do. The sum over all of them refused programs that the rest of the
specification accepts, so revision 5 was wrong there.

Revision 7 says so in 35.10. On each chain of calls from the start function,
the reports of the start function and of the fillers on it, with all their
copies and pieces and 16 bytes added to each (item 1 of 11.8), are at most
48 KiB. The chains are those of the C as the compiler writes it. A filler
without a report adds nothing, and what it calls stays on the chain. The start
function still has its own 16 KiB, and every report must have a bound.

A chain can also be too long: with 998 structs that each hold the one before
and more fields after it, a model of the C had 78,336 bytes. Such a program is
accepted, so the compiler must write other C there, for example fill the parts
one after another from the start.
