# Snapshot delivery trace: soak procedure (#473)

Issue #473: in a one-hour soak, snapshots the server produced on time reached every client up
to 1.2 s apart at once, and client RTT crept from 10 to 27 ms in the last 15 minutes, while
tick time, CPU, GC and KCP datagram drops stayed flat.

**The root cause is unknown.** This change adds the server-side evidence the next soak needs;
it does not explain the gap. The code read for it found no defect (see "What the code read
ruled out"). No wire byte changed and there is no new environment knob.

Column meanings are in `docs/METRICS.md` ("Snapshot delivery trace" and the two KCP files
under it). This file is the procedure and the reading guide.

## 1. Switch it on

Set the existing `GAMESERVER_SNAPSHOT_TRACE` to a file path before the server starts. It is
**dev/test only**: it writes every player's user id and grows without bound. Never set it on a
fleet. No other variable is involved.

```
GAMESERVER_SNAPSHOT_TRACE=/tmp/trace.csv
```

The server truncates and writes three files at startup:

| File | One line per | Written by |
|------|--------------|------------|
| `/tmp/trace.csv` | connection and sent snapshot: gather, enqueue, write start and write end times, lane depth, KCP counters at write end | the write task |
| `/tmp/trace.csv.delivery.csv` | connection and tracked snapshot frame: `handed_us`, `first_sent_us`, `acked_us`, outcome | the KCP session, when the frame is acknowledged, evicted or closed |
| `/tmp/trace.csv.kcp.csv` | live KCP connection per second: queue, window, RTO, srtt, retransmits | the 1 Hz sampler |

A path that cannot be created exits 2 at startup. Rows go through a bounded ring (65 536 rows
per file) and are flushed every 250 ms. A full ring drops the new row and counts it: check
`snapshot_trace_rows_dropped`, `snapshot_delivery_rows_dropped` and `kcp_sample_rows_dropped`
on `/status` before trusting a missing row. All three read `-1` when the trace is off.

Pick a path on a writable volume. Copy the files out before the pod or container goes away:

```bash
docker cp <container>:/tmp/trace.csv ./soak/
docker cp <container>:/tmp/trace.csv.delivery.csv ./soak/
docker cp <container>:/tmp/trace.csv.kcp.csv ./soak/
# Kubernetes: kubectl cp <namespace>/<pod>:/tmp/trace.csv ./soak/trace.csv   (repeat per file)
```

The files are flushed every 250 ms while running, so they can be copied during the soak. The
last 250 ms are lost if the process is killed.

## 2. What `/metrics` and `/status` add

These are **always on**, with or without the trace. The sampler reads each live KCP session
once per second on its own thread; a scrape reads the published result and takes no KCP lock.

`/metrics` (labels `map_id`, `game` only; no per-connection label):

| Series | Reads |
|--------|-------|
| `gameserver_kcp_retransmits_total{kind="fast"}` | Fast and early retransmissions: duplicate-ACK evidence of reordering or isolated loss |
| `gameserver_kcp_retransmits_total{kind="timeout"}` | RTO expiries: each costs at least one RTO of latency |
| `gameserver_kcp_snd_queue_max` | Largest `snd_queue` over live sessions: segments accepted but held outside the send window |
| `gameserver_kcp_snd_buf_max` | Largest `snd_buf`: segments inside the window not yet removed by `una` |
| `gameserver_kcp_unacked_max` | Largest count of sent segments waiting for an ACK |
| `gameserver_kcp_rto_max_ms` | Largest retransmission timeout |
| `gameserver_kcp_srtt_max_ms`, `gameserver_kcp_srtt_avg_ms` | Largest and mean server-measured smoothed RTT |
| `gameserver_kcp_rmt_wnd_min` | Smallest receive window any client advertises; `0` means a client stopped reading; `-1` with no session |

`/status` (port `METRICS_ADDR`, default `:9101`): `kcp_snd_queue_max`, `kcp_unacked_max`,
`kcp_srtt_max_ms`, `kcp_sample_age_ms` (normally 0 to 1000; well above that means the sampler
is not running), the older `kcp_wait_snd_max`, `kcp_rto_max_ms`, `kcp_rmt_wnd_min` and
`kcp_segments_retransmitted`, the trace row counters above, and **`kcp_connections`**: one
object per live KCP connection with `conn_id`, `user_id`, `wait_snd`, `snd_queue`, `snd_buf`,
`unacked`, `snd_wnd`, `rmt_wnd`, `rto_ms`, `srtt_ms`, `retrans_fast_total`,
`retrans_timeout_total`, `bytes_queued`, `bytes_first_sent` and `bytes_acked`. It is the only
place per-connection values live besides the CSV files.

The `.kcp.csv` file already holds the same per-connection values every second. When the trace
is off, or to watch a soak live, poll `/status` at 1 Hz and keep the history. The sample is
refreshed once a second, so polling faster only repeats a row:

```bash
while true; do
  curl -s http://127.0.0.1:9101/status > "soak/status-$(date +%s).json"
  sleep 1
done
```

## 3. Correlate with the client's arrival log

The join key is **`user_id` plus `world_tick`**. `world_tick` is the tick the client reads in
the snapshot (`SnapshotMessage.tick`, a base tick). A user id is not unique over a run: a
reconnect reuses it, so also split on `conn_id`, and on the client side on the connect time.

1. The client logs, per snapshot, the received `tick` and its own local arrival time.
2. Join the client log to `trace.csv` and `trace.csv.delivery.csv` on `user_id` and
   `world_tick`.
3. **Compare intervals and per-connection offsets. Never compare absolute times.** The server
   `*_us` values are microseconds on a monotonic clock since the server process started. The
   client has its own clock. Neither is wall time, and the two are not synchronised.
   - Server interval: `handed_us` of snapshot N+1 minus `handed_us` of snapshot N (same
     connection).
   - Client interval: arrival of N+1 minus arrival of N.
   - The gap to explain is the client interval minus the server interval. Where the two match,
     the server delivered at the pace the client saw.
   - For delay rather than spacing, take the offset `client_arrival - server_handed_us` at the
     start of the run for that connection and look at how it **changes**, not its value.

Ticks that appear on the server but not on the client are lost or never read. Ticks missing
from the server files may be rows dropped from a full ring: check the drop counters first.

## 4. Reading the patterns

Check every connection at once first. A pattern that is the same on all connections at the
same moment points at something shared (the process, the host, the UDP path). A pattern on one
connection points at that client or its path.

| Pattern | Look at | Points at |
|---------|---------|-----------|
| **Server queueing.** `enqueue_us - gather_us` or `write_start_us - enqueue_us` is large, `queue_depth` or `dropped_oldest_total` rising, `handed_us` (`write_end_us`) late against the tick that produced the snapshot | `trace.csv` | The snapshot waited inside the server before KCP saw it: gather, the data lane, the write task or the write mutex. |
| **KCP send-window stall.** `first_sent_us - handed_us` is large (positive), `snd_queue` above 0, `rmt_wnd` 0 or `unacked` near the send window (128), `bytes_queued - bytes_first_sent` growing. A zero advertised window is probed with a first probe after 500 ms and each further wait 1.5 times longer, up to 120 s, so a stalled client resumes in steps of that size | `delivery.csv`, `kcp.csv`, `/status` `kcp_connections` | KCP held the frame back because the window was full or the client advertised no room. The client is slow to ACK or to read, or ACKs are not arriving. |
| **Path loss or delay.** `first_sent_us` close to `handed_us`, but `acked_us - first_sent_us` large; `srtt_ms` and `rto_ms` rising; `gameserver_kcp_retransmits_total{kind}` rising (`timeout` costs at least one RTO each); `retrans_*_at_ack` above `retrans_*_at_hand` | `delivery.csv`, `kcp.csv`, `/metrics` | The frame left the server on time and the acknowledgement came back late or the frame was resent. Loss or delay after the server's socket. **On every connection at once**, suspect the shared host or the WSL or Docker UDP path rather than clients. |
| **Client side.** The server stamps `handed_us` and `first_sent_us` on time, `acked_us` follows promptly, `srtt_ms` flat, no retransmits, yet the client's arrival gap is large | all three files against the client log | The frame reached the client's KCP layer and was late being read, decoded or logged above it. |

What each pattern cannot prove:

- **Server queueing** shows the delay is before KCP, not why. A late `handed_us` can come from
  the tick thread, the write task or the write mutex; the stamps separate gather, enqueue and
  write, not what blocked inside one of them.
- **Window stall** shows KCP held the frame. It cannot say whether the client stopped reading,
  the ACKs were lost, or the client's receive window was small for another reason.
- **Path loss or delay** is inferred from ACK timing as the server sees it. It cannot tell the
  forward path from the return path, nor the network from a slow client NIC, driver or kernel
  buffer. `srtt_ms` is the server's measure and includes ACK delay at the client.
- **Client side** is inferred by exclusion. `acked_us` is when the client's KCP layer
  acknowledged, not when the application read the frame, so a stall between the two is
  invisible to the server.
- `first_sent_us` is when KCP put the last byte of the frame in a datagram, not when the
  kernel sent it or the NIC emitted it. The trace stops at the socket call. A delay inside the
  host's UDP stack looks like path delay.
- `acked_us` is `-1` for `evicted` (128 frames outstanding when a newer one was tracked) and
  `closed` frames, so a long stall shows as missing `acked_us`, not as large ones. A run of
  `evicted` rows is itself the stall.
- A coarse `kcp.csv` sample (1 s) can miss a stall shorter than a second. The per-frame
  `delivery.csv` columns do not have that limit.

## What the code read ruled out

Reading the transport for this change found no defect that explains #473. This is not proof.

- **Clock wrap.** KCP time is `(uint)Stopwatch.ElapsedMilliseconds`, compared only through
  signed differences (`Diff`), so a wrap at about 49.7 days is handled; the soak is one hour.
- **Update cadence.** One listener thread wakes every 10 ms (`KcpTuning.Interval`) and ticks
  every session; the flush timer resynchronises when it falls behind. A tick that throws is
  caught and logged per session. This is **not** cleared as a cause: the single thread serves
  all sessions, so one slow tick delays every connection, which matches "all clients at once".
  The trace does not time the update loop. If the next soak shows the shared pattern with the
  server stamps on time, timing that loop is the next probe.
- **Sequence numbers.** Compared through `Diff` on `uint`, with the receive window bounding
  what is accepted.
- **Bounded queues.** The data lane holds 64 items and drops the oldest, the control lane 256
  and closes the connection when full, the KCP send window is 128 segments, and pending
  receive bytes per session are capped. None grows without bound in the code read.

## Related

- `docs/METRICS.md`: column and series reference.
- `docs/RUNBOOK.md`: operator procedures.
- `docs/README.md`: the `GAMESERVER_SNAPSHOT_TRACE` row of the knob table.
