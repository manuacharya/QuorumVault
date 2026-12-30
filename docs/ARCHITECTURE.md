# Process architecture and API

## Runtime

The Linux executable has two roles. The default supervisor takes an exclusive workspace directory lock, checks port availability, prepares the cluster, launches three copies of itself and serves embedded HTML, CSS and JavaScript. Only the fixed identities A, B and C can be launched. Node mode is internal. The supervisor retains the exact child process handles, waits for exits, and sends signals only to those children. Stopped nodes stay down until restored. Normal shutdown requests SIGTERM and waits up to five seconds before killing a remaining child.

| Address at the default base | Service |
|---|---|
| 127.0.0.1:8700 | Console, REST routing, controls, reports, metrics |
| 127.0.0.1:8701–8703 | Node HTTP A, B, C |
| 127.0.0.1:8704–8706 | Raft TCP A, B, C |

The base port ranges from 1024 through 65529. Each node has its own `identity`, `raft.db`, `snapshots/` and in-memory state. The manager retains telemetry and workload results only. It polls node HTTP every 200 ms and routes when a voter reports itself as leader and another non-isolated voter reports the same leader. The routing cache can be stale. The destination's Raft instance decides whether an entry commits.

The node API exposes `GET /health` and `GET /metrics` directly. A per-run supervisor token gates internal commands, snapshot controls, isolation, state digests and status polling. Host checks, browser cross-origin protection and loopback binding reduce accidental exposure. Local processes are trusted. There is no security boundary between hostile users on the host.

## Client contract

Use JSON over HTTP on the supervisor. A key or mutation ID contains 1–96 ASCII letters, digits or `_.:-`, excluding the path segments `.` and `..`. Mutation IDs are unique across the entire workspace. Send the `Idempotency-Key` header on every mutation. Values are UTF-8 strings up to 2,048 bytes. Empty strings are valid. Write JSON is limited to 16 KiB. HTTP handlers admit up to 48 concurrent requests per process. Internal node requests time out after four seconds.

| Method and path | Input or effect |
|---|---|
| PUT `/api/kv/{key}` | `{"value":"new value"}` creates or replaces |
| PATCH `/api/kv/{key}` | `{"value":"replacement","expected":7}` requires a matching positive revision |
| DELETE `/api/kv/{key}` | Removes an existing record |
| GET `/api/kv/{key}` | Returns `record` with `key`, `value` and `revision` |
| GET `/api/kv?after={key}` | Up to 50 records sorted by key, exclusively after the cursor. Use `next` when returned. Pages observe separate committed points. An omitted `records` means empty. |
| GET `/api/operations/{id}` | Returns the recorded outcome with its original status code |
| GET `/health` | 200 when routing is available, otherwise 503 |
| GET `/api/status` | Node observations, counters, events and runs |
| GET `/metrics` | Prometheus text with per-node labels and cluster counters |
| GET `/api/reports` | JSON download of the latest 20 runs, newest first |

A mutation response looks like `{"code":"ok","id":"dispatch-1042","revision":7}`. A conflict may include the observed revision. Revisions start at 1. A missing revision on a CAS conflict means no existing key.

| HTTP | Meaning |
|---|---|
| 200 | Committed result or successful diagnostic |
| 400 | Invalid command, body or control |
| 404 | `missing` key or `unknown_id` at this read |
| 409 | `revision_conflict`, `id_conflict` or a busy experiment control |
| 503 | `unavailable`, `not_leader`, admission busy or experiment requires recovery |
| 504 | `ambiguous` mutation, retry with the exact original ID and payload |
| 507 | `dataset_full` or `history_full` |

## Controls and instrumentation

POST `/api/control/{action}/{id}` with one fixed uppercase node ID and `stop`, `restore`, `isolate`, `heal` or `snapshot`. POST `/api/control/minority/all` stops both nonleaders. POST `/api/control/reset/all` restores processes and connectivity. Neither reset nor restart clears records.

POST `/api/runs/{kind}` starts a bounded experiment with HTTP 202. Poll `Running` and `Runs` on `/api/status`. Kinds are `healthy`, `failover`, `quorum`, `snapshot`, `verify` and `traffic`. One run is admitted at a time. Only traffic permits concurrent fault controls. Workloads leave test records under a unique `test.` prefix and consume receipt capacity.

- Online means the HTTP probe replied. Available excludes intentionally isolated voters. Quorum reflects observed availability. Reachability alone cannot certify an individual write.
- Raft role, term, leader, last log, commit, applied and snapshot indexes are library observations. Applied is the library's dispatch position. A matching index does not establish state equality. Replication lag is the nonnegative difference between observed leader commit and node applied.
- Node requests, errors and mean latency refer to internal apply calls since process start. The leader latency includes reads and unsuccessful calls. Supervisor throughput counts successful routed operations per sampling interval, including same-ID replies. The write counter counts acknowledgements. Direct minority probes bypass supervisor counters.
- Events label sampled Raft states separately from controls, process exits, routing decisions and recovery observations. Recovery indicates matching leader identity and record revision after downtime. Verification separately compares state digests. Short-lived transitions can be missed. Up to 80 events, 60 rate samples and 20 reports are kept in supervisor memory.

## Source map

| File | Responsibility |
|---|---|
| `main.go`, `manager.go` | Process ownership, lifecycle, sampling, forwarding |
| `node.go`, `transport.go` | Bootstrap, Raft, BoltDB, internal API, TCP isolation |
| `state.go` | Deterministic commands, receipts and snapshot validation |
| `api.go`, `web/` | Client boundary and console |
| `experiments.go` | Workloads, convergence checks and timing |
| `integration_test.go`, `state_test.go` | Real-process and deterministic tests |
