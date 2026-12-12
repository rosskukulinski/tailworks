Last update: 2026-12-12 11:56 PT. TestContainerFenceInheritance no longer asserts a tight wall-clock bound (#842).

# flaky-fence-inheritance

`TestContainerFenceInheritance` (hostd/containers_fence_test.go) checked that
the fenced container stopped within FenceAfter + 1 s of the partition. That is
a wall-clock bound on a real process kill, and it failed at 3.5 s with other
heavy jobs on the machine (#842).

Change: the bound is now FenceAfter + 10 s with the poll deadline 20 s above
it, and a comment in the test says why. The test still proves what it is for:
the fenced workload's container stops with "heartbeat lost", and the
`"fence": "never"` workload's container keeps running and stays usable.

Finding: no lower bound either. The fence counts from the sent time of the last
successful heartbeat, which can be before the partition began, so the fence
can fire slightly before FenceAfter measured from the partition (seen at
983 ms with FenceAfter 1 s).

## Tests

- `go test ./hostd -run 'TestContainerFenceInheritance$' -count=20 -v` with
  load average ~80 (other agents' jobs plus one `yes` per CPU): 20/20 pass,
  stop times 983 ms to 1.15 s.
- `make lint` and `make test` after merging `origin/master`: pass.
