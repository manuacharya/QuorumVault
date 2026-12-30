# Consensus and durability

## Formation and restart

A fresh empty workspace is initialized offline before any voter starts. The supervisor writes three identities and calls HashiCorp Raft's `BootstrapCluster` against each empty persistent store with the **same** ordered three-voter configuration. Raft records initial term and membership in those stores. Only after all three initializations succeed does the supervisor write `cluster.json` with the base port, capacity and threshold.

On subsequent starts the supervisor checks the manifest, identities and stores. Each child checks for existing Raft state and opens it with `NewRaft`. No restart path invokes bootstrap. A changed configuration, missing identity, missing database or nonempty directory without a manifest fails closed. Preserve the whole directory if initialization fails. Use a separate empty directory to start a different cluster. There is no automatic repair for lost stores.

Each voter uses a single synchronous BoltDB file for its own log and stable metadata, including current term and vote. Local file snapshots retain the two newest generations. Neither the supervisor nor another voter opens a live peer's file to answer a request.

## Ordering and authority

A majority is two of three. The Raft library handles elections, log matching, replication, commit advancement and snapshot installation. A leader can briefly still believe it leads after losing contact with followers. Success depends on its applied Raft future. A cached role cannot authorize a mutation.

Each request is encoded as a command. The node enqueues via `Raft.Apply` with a 400 ms enqueue timeout. An error from the future prevents a successful acknowledgement. A successful future contains the deterministic command result, which can itself be a revision conflict or capacity error. The enqueue timeout does not bound commitment. A response can be lost after application.

GET, list and receipt lookup use the same replicated command path. The returned data is computed inside the ordered application of that read. This avoids an isolated former leader answering from stale memory. It incurs replication, disk traffic, log growth and snapshot work even for read-only workloads. No client read is served from the diagnostic counters.

## Deterministic outcomes

Successful PUT, CAS and DELETE each advance a global revision by one. CAS compares the current record's revision at application time. A delete followed by reinsertion gets a new revision. Failed comparisons and missing deletes consume a receipt without advancing the revision. Ordering, lexicographic pagination and explicit command fields determine results. Wall clocks, random IDs and request timing are outside committed transitions.

For each admitted mutation ID, the replicated receipt stores a SHA-256 fingerprint of the canonical command, the result code and the revision. A replay checks the receipt before evaluating the current key or capacity. A mismatched command produces `id_conflict`. Identical operations with different IDs are independent. Validation failures and routing failures do not reserve IDs.

The record limit is configurable from 1 to 4,096. The receipt limit is 50,000 distinct admitted mutation IDs per workspace, including deterministic rejections. Deletion frees a record slot but keeps the receipt. Once the receipt limit is reached, old requests can be replayed and reads still work. All new mutation IDs receive `history_full`. No entry is silently evicted. This is bounded retry protection, with no claim of unlimited exactly-once delivery.

## Lost responses

1. Retain the original ID, method, key, value and expected revision.
2. On a timeout, disconnect or `ambiguous` response, wait for majority leadership. An isolated leader may have appended the command without knowing its eventual fate.
3. Look up the ID or retry the exact request. An unknown ID at a given read does not exclude a later commit.
4. After a recorded CAS conflict, fetch the record again. Use a new ID for a newly decided update.

The [captured minority probe](../benchmarks/restart.json) returned no committed acknowledgement during isolation. Its outcome later became success at revision 683. Replaying the same ID before and after restart returned 683 both times.

## Snapshots

The FSM serializes an immutable point-in-time image under its state lock. The image contains format, dataset limit, revision, records and all receipts. A checksum prefixes the encoded state. Persistence streams the bytes to a Raft snapshot sink. Restore checks size, checksum, format, capacity, receipt outcomes, revision coverage and record references in a temporary structure before replacing live state. Corruption detection does not authenticate files against an adversary.

The default threshold is 2,048 entries, configurable from 64 to 8,192. Raft checks periodically with a five-second base interval and retains 32 trailing log entries on compaction. A forced snapshot may find that nothing has changed. Restart restores an available snapshot and replays subsequent committed entries. A voter behind the compacted prefix can receive a snapshot over TCP.

`TestCluster` stops a voter, writes beyond the trailing-log window, snapshots both survivors, checks the first retained log index and requires a restore on the returning voter. It also restarts every node from disk and validates a previously acknowledged conditional update and its earlier receipt. This exercises process loss and healthy local disks. It does not simulate power interruption during storage writes, hostile peers or failure of the shared host.
