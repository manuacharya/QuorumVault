# <img src="web/logo.svg" width="35" alt=""> QuorumVault

**Servers Fail. Data Survives.**

A three-voter key-value database with a local operations console. Crash the elected leader during a write workload and watch a replacement take over. Stop a second voter and the database loses availability. The difference is a majority of two.

QuorumVault integrates **HashiCorp Raft** with a deterministic Go state machine, persistent BoltDB stores and file snapshots. A single binary runs four independent Linux processes. The console shows observations from those processes.

![Live cluster with C leading two followers](docs/screenshots/01-healthy.png)

## Start locally

Use Linux, Go 1.27.5 or compatible, and a modern browser. The first build downloads pinned Go dependencies. The web assets are embedded.

```sh
go build -p 2 -o quorumvault .
./quorumvault
```

Open [127.0.0.1:8700](http://127.0.0.1:8700). Wait for a leader and **3 / 3** voters. Press Ctrl+C to shut down and run the same command to reopen the database.

- The default workspace is `data/`. Each workspace needs seven consecutive loopback ports.
- For an isolated experiment, run `./quorumvault -data /tmp/qv-trial -port 8800 -limit 4096 -threshold 256`. Keep these flags on restart. Use a new empty directory for a fresh cluster.
- Use a trusted local machine. Anyone with local API access can change data and disrupt the cluster. Keep the services off public networks.

## Follow a write

```mermaid
flowchart TB
    U[Browser or REST client] --> M[Supervisor · HTTP routing and observations]
    M -->|command to elected leader| C
    M -. health .-> A
    M -. health .-> B
    subgraph voters [Independent Go processes · example term]
        C[Node C · Leader] <-->|Raft TCP| A[Node A · Follower]
        C <-->|Raft TCP| B[Node B · Follower]
    end
    A --> DA[(A · BoltDB and snapshots)]
    B --> DB[(B · BoltDB and snapshots)]
    C --> DC[(C · BoltDB and snapshots)]
```

1. A client sends an operation with a unique mutation ID. The supervisor routes it to the observed leader.
2. Raft replicates an ordered log entry. A successful mutation response requires majority commitment and local application. One follower can still be behind.
3. Leaders can change. If heartbeats stop, voters can elect a replacement in a new term. The supervisor only observes this election.
4. Reads, lists and outcome lookups also pass through Raft. That gives them a place in the committed order and costs a replicated log entry per request.

Try these commands against a fresh workspace, or use **Data explorer**.

```sh
base=http://127.0.0.1:8700/api
curl -X PUT "$base/kv/orders.1042" -H 'Idempotency-Key: create-1042' \
  -H 'Content-Type: application/json' -d '{"value":"processing"}'
curl "$base/kv/orders.1042"
# Use the actual revision from the read if the workspace already contained data.
curl -X PATCH "$base/kv/orders.1042" -H 'Idempotency-Key: dispatch-1042' \
  -H 'Content-Type: application/json' -d '{"expected":1,"value":"dispatched"}'
curl "$base/operations/dispatch-1042"
```

![Authoritative records and conditional update in Data explorer](docs/screenshots/02-data.png)

A successful mutation advances a cluster-wide revision. Replaying an ID with the same command returns the original outcome, including conflicts. A different command with that ID receives HTTP 409. If a response is lost or returns **504 ambiguous**, retry the exact command with the **same ID**. Absence of an outcome at one instant cannot rule out a later commit.

## Break the cluster

In **Resilience lab**, start live traffic and crash the leader. In the recorded browser session, C went offline while A and B were still followers.

![Live election window after C crashed](docs/screenshots/04-election.png)

B became leader in term 3. Write acknowledgements increased with C still offline. A was one applied index behind in this observation.

![B elected with one voter down](docs/screenshots/05-failover.png)

Restore C and open **Replication**. Each voter reopens its own storage, restores an available snapshot and catches up from the log or a transferred snapshot. Snapshots preserve records, revisions and operation history.

![Restarted C with a recorded recovery event and ongoing traffic](docs/screenshots/06-recovery.png)

Now choose **Lose quorum**. A lone voter cannot commit a new write. An operation sent just before leadership is lost can have an unknown outcome. In the direct probe recorded here, one such request later committed when a majority returned.

![One voter remains after losing quorum](docs/screenshots/07-quorum-loss.png)

Choose **Restore all**, retry the pending ID and run **Verify state**. Verification compares the full replicated records and receipt history across all three nodes. The browser session recovered the earlier order at revision 7.

![Three restored voters with matching applied indexes](docs/screenshots/08-restored.png)

## Measured locally

| Five clients, sequential phases | Completed | Operations/s | Median | p95 |
|---|---:|---:|---:|---:|
| Writes | 500/500 | 122.22 | 39.79 ms | 59.67 ms |
| Replicated reads | 500/500 | 120.35 | 40.69 ms | 59.82 ms |

In the separate automated failover run, the replacement was observed after **1.422 s** and a write succeeded after **1.440 s**. Of 100 requests, 66 were acknowledged and 34 rejected. All 66 acknowledged values and revisions were present after catch-up. All 66 retries returned the original revisions. A later clean restart preserved all 683 records in the demonstration dataset.

![Measured experiment history and verification controls](docs/screenshots/09-performance.png)

See [measurement methodology and JSON](benchmarks/README.md) for timing boundaries, ambiguity and memory sampling. These observations describe one local workload.

## Verification and scope

```sh
go mod download && go mod verify
test -z "$(gofmt -l .)"
go vet ./...
go test -p 2 -count=1 -timeout 120s ./...
go test -race -p 2 -count=1 -timeout 150s ./...
go build -p 2 -o quorumvault .
```

Tests launch actual voter processes on temporary ports and stores. They cover majority writes, partitions, competing conditional updates, snapshot transfer after compaction, restart and retries. The [CI workflow](.github/workflows/ci.yml) covers Linux formatting, vet, tests and build.

**Limits.** All three voters share one host and failure domain. Membership is fixed. There is no client authentication, TLS, sharding, multi-key transaction support or disaster recovery from host loss. Active records are capped at 4,096 by default. At 50,000 recorded mutation IDs the workspace refuses new IDs to preserve past outcomes. Future work includes authenticated transport, tested backup export and a read-index optimization.

[Architecture and API](docs/ARCHITECTURE.md) · [Consensus and durability](docs/CONSENSUS_AND_DURABILITY.md) · [Failure guide](docs/FAILURE_SCENARIOS.md) · [Portfolio](docs/PORTFOLIO.md) · [Release notes](docs/RELEASE-v1.0.0.md) · [Changelog](CHANGELOG.md)
