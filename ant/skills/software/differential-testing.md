# Differential testing and TigerStyle rewrites

> differentially test this against <reference> and close all gaps
>
> using TigerStyle, reimplement <project> in <language>

1. Run the same normal, boundary and invalid inputs through the reference
   and implementation. Compare results and errors.
2. Keep a test for each difference. Close every difference against the
   reference or a documented exception approved by the owner.
3. In a rewrite, set explicit bounds, assert invariants and make allocation
   explicit. Check that the hot path performs zero hidden allocations.

## Worked example

Compare a record parser with the reference on empty, full and oversized
records. Test each difference. Assert the record size bound and measure
allocations with a buffer supplied by the caller.
