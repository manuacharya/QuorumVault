# QuorumVault engineering portfolio

## Resume bullets

- Built a Go key-value database integrating HashiCorp Raft across three independent voter processes with BoltDB log and stable storage, file snapshots and an embedded operations console.
- Designed replicated mutation receipts and revision-checked updates. Verified that all 66 acknowledged writes in a controlled leader-crash workload survived catch-up and that 66 same-ID retries returned their original revisions.
- Implemented process failure and TCP isolation controls. Observed a replacement leader after 1.422 seconds and the first successful write after 1.440 seconds in one local failover run.
- Exercised snapshot transfer after log compaction and compared all 683 demonstration records across a complete graceful restart.

## Interview discussion

**Why integrate a Raft library?** HashiCorp Raft handles elections, replication and commitment. The project implements the deterministic database commands, receipt policy, snapshot format, lifecycle management, routing, instrumentation and evidence collection. Discuss the boundary between a library future completing and the application's own result code.

**Why replicate reads?** The ordering guarantee is easy to inspect. The cost is a logged majority round trip for every query. Explain why a stale leader flag cannot safely replace that step and what a read-index protocol would need to establish.

**Why can a rejected connection and an ambiguous write differ?** A client losing a response cannot tell whether a mutation committed. The isolated probe later appeared at revision 683. Retrying with its original ID preserved that outcome.

**Why compare digests after convergence?** A library applied index and a state machine's contents are different observations. Compare an independent set of acknowledged values and revisions, then include both records and receipts in a state comparison.

**What remains untested?** Power loss, disk corruption during a write, shared-host loss, adversarial clients and sustained production workloads are outside the measurements. The local benchmark and failure tests do not establish a general performance guarantee.

[Raw measurements](../benchmarks/results.json) · [Restart evidence](../benchmarks/restart.json) · [Process tests](../integration_test.go)
