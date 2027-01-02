# Codebase-wide change

> find all implicit state machines and encode the correct states in the type system
>
> replace shared state with lock-free actors (tokio actor pattern)
>
> replace sequential async calls with tokio::join
>
> add OpenTelemetry and measure each bottleneck end to end by component

1. Trace the states and transitions. Use types that permit only valid
   states and test the transitions.
2. Where profiling shows contention on shared mutable state, give the
   state one owner and send it messages.
3. Run independent calls together with `tokio::join!` or Go `errgroup`.
   Use OpenTelemetry spans to measure each component and the full path.

## Worked example

Give a worker queue typed pending and running states and one actor that
owns them. Fetch independent job inputs concurrently. Compare queue wait,
fetch time and end-to-end latency on the same workload.
