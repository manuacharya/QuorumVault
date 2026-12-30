# Failure guide

Use an isolated workspace so experiments do not consume ordinary record capacity.

```sh
go build -p 2 -o quorumvault .
./quorumvault -data /tmp/qv-lab -port 8900 -threshold 128
```

Open [the lab cluster](http://127.0.0.1:8900). Keep the same flags on every restart. The dashboard updates every half second. The observer can miss brief role transitions. UTC timestamps are observation times.

![Resilience lab showing the three owned voters](screenshots/03-lab.png)

| Scenario | Action | What to check |
|---|---|---|
| Healthy | Wait for 3 voters, save a key, fetch it and perform a conditional update | The revision advances. Repeating with an old expected revision conflicts. Run **Verify state** in Replication. |
| Leader crash | Start **Live traffic**, then **Crash leader** | The selected child exits. Watch the election in Cluster overview, then check that a different leader appears and write acknowledgements resume. |
| Follower failure | With all voters online, stop a follower and save another key | Two voters still commit. Restore the stopped voter. |
| Quorum loss | Choose **Lose quorum**, then save a new key | One voter cannot acknowledge a new write. Use **Restore all** and retry with the same ID. For a direct probe against the survivor, run **Quorum loss** in Performance. |
| Catch-up | Restore a stopped voter while the others have newer revisions | Watch applied indexes, the recovery observation and a successful digest comparison after traffic settles. |
| Durable restart | Record a value, revision and operation ID. Press Ctrl+C and relaunch | Read the key and look up the old ID. Replaying the original mutation returns its original outcome. |
| Snapshot | Run **Snapshot recovery** in Performance | A follower snapshots, stops, misses a write, restores its disk image and catches up. Inspect the report for snapshot index, restore and catch-up times. |
| Network isolation | Click **Isolate** on the leader and wait for a different leader before writing | HTTP stays available on the isolated voter. The connected majority can commit. Click **Reconnect** and verify convergence. |

Isolation tracks accepted and dialed Raft connections, closes established streams and rejects new ones in both directions. It covers all Raft traffic for that voter, with no firewall or root access. `TestPartitionAndFollowerLoss` submits a mutation directly to the isolated former leader and checks for an unsuccessful or ambiguous response, then confirms the majority can write. It models full isolation, with no packet-delay or asymmetric-link controls.

## Interpreting results

- **Catching up** reflects sampled applied-index lag. In steady traffic a healthy follower can momentarily trail by one entry. Click any node to inspect its local term, counters, first retained log and snapshot information.
- **Verify state** performs a replicated list and compares SHA-256 digests of the full state, including receipt history. Run it after traffic settles. The direct diagnostics are sampled separately and cannot certify a simultaneous distributed snapshot.
- **Restore all** relaunches stopped children and heals isolated voters. It preserves the workspace. Controls may be busy during an automated experiment. Wait for completion and inspect the report.
- **Live traffic** runs 120 paced attempts. Its success count describes responses received. Use the separate **Leader failover** run for per-ID acknowledgement checks, retries and timed recovery.
- If the workspace is busy or ports are occupied, stop the owning instance normally or use another empty workspace with a different port range. Never remove a voter's file to induce a normal failure.

For a terminal-only verification run use `go test -v -count=1 -timeout 120s -run 'TestCluster|TestPartitionAndFollowerLoss' .`.
