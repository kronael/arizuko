# substrate

What an execution substrate can do, declared as data. `runed` builds the one
substrate at start and logs what it delivers (`runed/README.md` § The turn
substrate).

## The declaration holds or runed does not start

- `Profile` is what a substrate declares: its backend, where writes persist,
  whether a workload takes more than one command, and how egress is filtered.
- `NewGVisorRuntime` answers `gvisorProfile` only after every precondition holds,
  and an unqualified `runsc` registration or a failed sandbox probe is a refusal
  at start. A feature that quietly does not happen is the failure this package
  exists to end.

runed logs the profile on its `substrate` line at start, and `/dash/runed/`
shows it.

## The package imports nothing

Every `Profile` field is a bool or an enum, and the package has no import. A
field that held a folder, a grant or an allowlist could carry policy, and
policy is arizuko's, never a substrate's. That is also why the package can
ship outside arizuko (`tests/components/imports_test.go`).

| Field         | Values         | The gVisor substrate                  |
| ------------- | -------------- | ------------------------------------- |
| `Backend`     | `gvisor`       | `gvisor`                              |
| `Persistence` | `mounted_home` | `mounted_home`                        |
| `Sessions`    | bool           | false: one process from start to exit |
| `Egress`      | `domain`       | `domain`: names matched at CONNECT    |
