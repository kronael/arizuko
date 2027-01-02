# Measured 10x redesign

> make this 10x faster
>
> measure and redesign for optimal IO, memory and CPU use based on all our historical data

1. Replay the historical workload. Record end-to-end time, I/O, peak
   memory and CPU use.
2. Set the time target to one tenth of the baseline. Use the profiles to
   find the bottleneck and redesign the structure that causes it.
3. Replay the same workload. Check that results match and report the
   measurements and any target you missed.

## Worked example

Replay a day's imports. If the profile shows one write per row dominates
runtime, batch writes with a fixed memory bound. Compare imported rows,
end-to-end time, write count, peak memory and CPU on the same input.
