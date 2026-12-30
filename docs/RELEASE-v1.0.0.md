# QuorumVault 1.0.0

Local release candidate for manual publication. This is the first workspace format. The executable reports `1.0.0` with `-version`.

## Included

- Three persistent Linux voters and one supervisor in a single Go binary using HashiCorp Raft and the Raft BoltDB adapter.
- Replicated reads, PUT, DELETE, conditional PATCH, key pagination and operation outcomes.
- File snapshots with validation, deduplication and recovery from compacted history.
- Five embedded views, local process and network fault controls, Prometheus-compatible metrics and downloadable verification reports.
- [Browser evidence](screenshots/), [measured results](../benchmarks/README.md) and [reproduction instructions](FAILURE_SCENARIOS.md).

## Operator notes

Build with `go build -p 2 -o quorumvault .` and run `./quorumvault`. Open [the console](http://127.0.0.1:8700). The workspace stores persistent data outside the executable. Reuse the same settings to restart. Keep the complete workspace together. There is no import or migration support.

Use trusted loopback access only. Static membership, a shared host, bounded records and permanent receipt retention constrain deployment. Failure experiments can interrupt service and add records. The history limit blocks further new mutation IDs at 50,000. Supervisor telemetry is session-local.

## Evidence boundary

Local checks include module verification, formatting, vet, Go tests, race detection, executable build, a browser workflow, real minority probes, snapshot recovery and a full restart comparison. The Linux CI workflow is included. Hosted execution remains unverified. No remote publication or release tag is part of this preparation.
