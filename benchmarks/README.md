# Local verification results

The [raw supervisor export](results.json) contains seven reports in reverse chronological order, including two consistency passes and a manual traffic run. [Restart evidence](restart.json) records the following full-dataset check. All observations came from the running local three-voter cluster. Timing depends on storage, scheduling and election jitter.

## Healthy workload

Five concurrent clients completed a write phase and then a read phase. Each phase made 500 operations. Keys have the form `test.<run>.<number>` and values contain the key. Reads checked both the written value and the exact revision.

| Operation | Successful | Rejected | Ambiguous | Successful/s | p50 | p95 |
|---|---:|---:|---:|---:|---:|---:|
| PUT | 500 | 0 | 0 | 122.22 | 39.79 ms | 59.67 ms |
| GET | 500 | 0 | 0 | 120.35 | 40.69 ms | 59.82 ms |

The timer covers supervisor routing, loopback HTTP to a voter, Raft replication, application and return. It excludes browser rendering and the outer client-to-supervisor HTTP hop. Throughput divides completed successes by wall time for the whole phase. Latencies use nearest-rank percentiles of successful calls. Reads are replicated. The largest combined sampled process RSS was 70,420 KiB (68.77 MiB). Linux `/proc` RSS was summed across the supervisor and its current children at about 50 ms intervals, with an end sample. Sampling can miss short peaks and count shared pages more than once.

## Leader failure under writes

A separate one-client run issued 100 distinct mutations. The supervisor killed leader B after the first ten acknowledgements. Subsequent attempts included 40 ms of pacing. Election timing starts just before the kill and ends at the first attempt observing a replacement through the supervisor's 200 ms status sampling. The measured write-resumption time ends at the first successful response. Paced run latencies in JSON include the pacing delay.

| Measurement | Observed |
|---|---:|
| Before crash | 10 acknowledgements |
| Attempts during observed election | 34 |
| Replacement leader | A |
| Election observed | 1,422.01 ms |
| First successful write after crash | 1,440.03 ms |
| First successful ID | `test.91be7e09d3.044` |
| Total acknowledged / rejected / ambiguous | 66 / 34 / 0 |
| Restart to matching state | 2,429.87 ms |
| Missing or mismatched acknowledged records | 0 of 66 |
| Same-ID retry errors | 0 of 66 |

After recovery the verifier retrieved every acknowledged key, compared its value and revision, then replayed the exact mutation and checked the original revision. The three full state digests matched. This evidence applies to these acknowledged writes. Uncertain outcomes are tracked separately.

## Quorum, snapshots and shutdown

- Both followers stopped. The direct request to surviving A returned `ambiguous`. There was no minority success acknowledgement. A write succeeded 999.50 ms after restoration began. A subsequent lookup found the earlier probe committed at revision 683. Same-ID retries preserved the revision.
- A follower snapshot at index 1,342 took 59.02 ms including the internal call. First retained log index was 1,311. Restart to first observed restored status took 43.33 ms, with 7.35 ms inside FSM restore. Restart through digest convergence took 275.41 ms. A new mutation was committed while the follower was down.
- The additional manual browser traffic run observed 106 acknowledgements, 12 rejections and 2 ambiguous responses during C → B failover. The screenshots cover that run. The timed B → A workload above was separate.
- Before and after graceful shutdown of every process, an external client read every page in key order and hashed the complete record array as UTF-8 JSON with sorted object keys and compact separators. The count was 683 and both digests matched. A further three-node comparison verified matching records and receipts after restart.

## Reproduce

Start a fresh workspace with the default thresholds. In **Performance**, run **Healthy workload**, **Leader failover**, **Quorum loss**, **Snapshot recovery** and **Consistency check** in order, waiting for each report. Select **Export JSON** before closing the supervisor. The benchmarks commit real keys and leave them available. Use a workspace with sufficient record and receipt capacity. Unused measurement fields in the shared report structure are zero or empty. A traffic report only measures attempts and replies. Use the dedicated verification reports to assess convergence.
