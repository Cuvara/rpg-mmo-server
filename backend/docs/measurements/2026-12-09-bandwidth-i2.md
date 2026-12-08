# Bandwidth levers I2 — what each no-wire-change lever buys per client, in process (2026-12-09)

**Status: RECORD WRITTEN BEFORE THE FIRST ARM; sections 4-9 filled after the runs.** Sections 1-3 were written before any lever
arm ran; the commit that adds them is the proof of order. Sections 4 and later are added after
the runs and must not change sections 1-3 except to mark which expectations were wrong.

The only earlier readings of the instrument are the three **control** runs and the `still`
diagnostic of the bench's first report (task `i2`, subtask `s2`, develop `f8289fa`,
cluster movement, Debug build). They are quoted below as the reference for the expected values
and are not used as a control for any arm of this record: every arm is compared with a
control run in the same session (section 3.3).

## 1. Claim under test

Which bandwidth levers that need **no wire or proto change** lower the per-client downstream
snapshot bandwidth of one stock sealed Protobuf client at 25, 50, 100 and 200 players, how much
each lowers it, and what each one costs in per-entity update staleness?

The levers, each one thing against the stock control:

| Arm id | One change against the stock control | Knob |
|---|---|---|
| `kf60` | keyframe interval 60 snapshots | `GAMESERVER_KEYFRAME_INTERVAL` (stock 30) |
| `kf150` | keyframe interval 150 snapshots | same |
| `aoi40` | AOI radius 40 | `GAMESERVER_AOI_RADIUS` (stock 50) |
| `aoi35` | AOI radius 35 | same |
| `w20` | world rate 20 Hz, importance legacy, schedule off | `SIM_WORLD_HZ=20` (stock 15). Decomposition control of the next arm. |
| `w20bt` | world rate 20 Hz **and** importance balanced **and** schedule tiered | `SIM_WORLD_HZ=20`, `GAMESERVER_IMPORTANCE_PROFILE=balanced`, `GAMESERVER_REPLICATION_SCHEDULE=tiered`. A bundle by necessity: tiering is refused without importance weights, and it separates its bands only at a faster world rate (BENCHMARK.md Part XX). `w20` is the arm that splits the rate from the policy. |
| `w15bt` | importance balanced and schedule tiered at the stock 15 Hz | negative control: ADR-27 decision 11 caps a band at 105 ms, which is one world tick at 15 Hz, so no deferral is expected |
| `cap3300` | `MaxSnapshotBytes` 3300 | `GAMESERVER_MAX_SNAPSHOT_BYTES` (stock 8192). The "pass for the wrong reason" arm: `3300 B x 15 Hz` = 48.3 KiB/s of payload, so it is built to sit just under G2 by shedding. |

Out of scope by construction: any lever that needs a change to `wire.proto`, to the encoder
or to product code. This record prices configuration only.

This is **not** a load run, **not** a capacity figure and **not** a G2 verdict. G2 is decided
on the cloud VM; that re-measure is a separate run the run lead schedules.

## 2. Object measured

| | |
|---|---|
| Instrument | `backend/gameserver-dotnet/GameServer.Tests/Bench/SnapshotBandwidthBench.cs` (`BENCH_TICK=1`), committed `1bd1e23`, extended in this change by new arms. In-process: the real `TickLoop`, `EnemySpawner`, `Connection.DeltaState.Encode` and `SnapshotFrameWriter`; nothing is sent, the bytes are counted. |
| Product code | develop `f8289fa` for every arm. This change edits no product file; each lever is a property set at the bench's **single configuration point** (`CreateViewer` / `ConfigureDeltaState` and the `TickLoop` constructor arguments that carry the same knob). |
| Clock | Simulated ticks only, 60/15/5 Hz unless the arm sets the world rate. Bytes do not depend on host load. |
| Build / host | Debug build of `GameServer.Tests`, .NET 10.0.11, workstation GC, Windows 11, 20 logical cores. Several arms run as parallel processes; this changes wall time only. |
| Window | 5 s warm-up (not counted), 60 s measured, per level. |
| Levels | 25, 50, 100, 200 players, all at the origin, each one a viewer. |
| Metric | **Sealed-estimate KiB/s per client, mean across clients**: `(framed bytes + 26 B x frames) / 60 s / 1024` (`SEALED-FRAMING.md` section 2; an estimate, not a seal). Percent change is arm minus control, over control, at the same level and movement. |
| Also reported per arm | payload mean KiB/s, snapshots per client per second, mean AOI, entities shed per client per second and as percent of gathered entries, max shed age (snapshots), keyframe share of payload, the staleness figures below. |
| Run id | `BENCH_BW_RUN_ID`, one per invocation: `bwi2-<arm>-<movement>-<nn>`. The raw log of every invocation is copied under `backend/docs/measurements/2026-12-09-bandwidth-i2/`. |

### 2.1 Movement arms

- **`cluster`** — the D1 generator's movement and the bench's existing default: every player
  walks +X at 5 u/s forever. The control readings of `s2` are on it.
- **`engaged`** — new. Every player walks a closed circle of radius **20 u** at 5 u/s (heading
  rotates at `5 / 20 = 0.25 rad/s`, one lap in 25 s), starting at the origin like the others. Why
  this one: `s2` showed that under `cluster` the enemies (chase speed 2.5 u/s) fall out of the
  50 u AOI after about 20 s, while D1's own figures (6.2 to 12.8 B per AOI entity,
  `snapshot_max_gather` equal to the whole population, about 20x more enemy attacks decided)
  say the enemies stayed near the players for the whole run. A circle of diameter 40 u keeps
  every point of the loop within 40 u of every other point, so with stock AOI 50 the enemies
  that chase it stay inside the AOI, and the loop is slow enough for the 2.5 u/s chasers to
  keep up with its centre but never catch the walkers, so they keep moving. Radius 20 is
  chosen from this geometry **before any run**, not tuned to D1.
- **`engaged-tight`** — a sensitivity arm, **control only** (not the lever matrix): circle radius
  **8 u** (`0.625 rad/s`, lap 10 s). Enemies catch up and settle into attack range, so it
  reads lower than `engaged`. Its purpose is to bracket D1 from below. Pre-registered rule:
  if `engaged-tight` control is within +-15% of D1 at three of four levels and `engaged` is
  not, the lever matrix is rerun on `engaged-tight` as well and the report says so. The radius is
  never changed after seeing a number.
- `still` stays as the diagnostic (7.8 / 8.6 / 8.8 / 10.3 KiB/s sealed in `s2`).

All arms keep the client input rate at 15 Hz (one input per player per 4 base ticks), whatever the
world rate: the input rate is a property of the generator, not of the server lever, and `w20*`
must not change it.

### 2.2 Staleness instrument (new)

Per client, per entity handle, the bench records the simulated time of the last mention and
the time of the previous snapshot of that client. For every mention of an entity in a **non-keyframe**
snapshot at tick `T`, the gap is `T - max(last mention of that entity, previous snapshot of that client)`
in ms (`ticks x 1000 / 60`). This is the definition of `SnapshotDeltaState._owedFrom` /
`NoteSent`: an entity that stood still and then moved was not stale while it stood still, and
its wait starts at the previous encode. Reported: **p99 and max of that gap** over the measured
window, all clients pooled, and the server's own `MaxUpdateGap` (ms) next to it. The server's
gauge is a high-water mark since the viewer was created, so it includes the 5 s warm-up and the
join keyframe; the bench's own p99/max are windowed. A keyframe mention is excluded from the
distribution (its entities are listed whether or not they changed), but still resets the last
mention. The client's cover is `ReplicationSchedule.ClientInterpolationBudgetMs = 150 ms`
(TargetDelay 100 + MaxExtrapolation 50); a lever whose p99 is above 150 ms says so in the table.

Zero must be able to move: the `cap3300` arm and a deliberate small budget are the readings
where max gap and shed age rise above the control; the control's own max gap at 200 players
reads above one interval (shed 1.4%).

## 3. Expected values (written before any arm)

### 3.1 Reference points

Control, `cluster`, `f8289fa` (`s2`, three runs, sealed estimate KiB/s per client, mean):

| players | 25 | 50 | 100 | 200 |
|---|---|---|---|---|
| control-a / b / c | 17.6 / 17.7 / 17.5 | 20.9 / 21.7 / 21.3 | 30.3 / 30.4 / 30.4 | 48.7 / 48.6 / 48.3 |
| payload mean per snapshot, B | 1165 | 1393 | 2037 | 3289 |
| keyframe share of payload | 7.4% | 8.0% | 8.2% | 8.0% |
| shed, % of gathered | 0.59% | 0.58% | 0.88% | 1.39% |
| max shed age, snapshots | 1 | 1 | 1 | 2 |

Repeatability of the instrument from those three: the largest spread is 3.8% (at 50 players).
**An arm effect smaller than 4% is not distinguishable from run-to-run variation** and is
reported as such. To keep that claim measurable, the control is run **twice** per movement arm
in this record (`ctrl-a`, `ctrl-b`) and the spread is printed beside every percent.

D1 (`2026-12-09-load-d1.md` 5.2), the real-server numbers the engaged arm is compared with:
29.7 / 36.8 / 57.6 / 93.5 KiB/s at 25 / 50 / 100 / 200, server `max_update_gap_ms` 133 / 133 /
200 / 533.

### 3.2 Expected values per arm

Units: sealed-estimate KiB/s per client, and percent change against the same-session control
at the same level. Ranges are my plausible band, the point is in front.

**Control, `engaged` (r = 20 u).** 300 enemies stay in the AOI and keep moving, every
partial mention is handle 2 + wrapper 2 + changed_fields 2 + x 5 + y 5 = 16 B. The ceiling is
`300 x 16 B x 15 / 1024` = 70 KiB/s for the enemy term at full motion, plus the player term of
`cluster` (about 4.5 KiB/s at 25 up to about 30 at 200), plus keyframes; the 8192 B budget caps a
snapshot near 120 KiB/s. Expected: **~55 (30-80) / ~60 (35-90) / ~75 (50-110) / ~100 (70-120)**.
It will read above D1 if the real enemies settled more than the circle lets them; that is a
finding, not a failure. The gap to D1 is stated, not hidden.
**Control, `engaged-tight` (r = 8 u).** Enemies catch up and mostly settle: **~30 (10-50) / ~35 /
~50 / ~75**, between `still` (7.8-10.3) and `engaged`.

Lever arms (cluster / engaged). The reason is the arithmetic that predicts the number; if the
measurement disagrees, section 6 records the arithmetic that was wrong.

| Arm | Expected change vs control, `cluster` | Expected change, `engaged` | Reason |
|---|---|---|---|
| `kf60` | **-3.5%** (-2 to -4.5), all levels | **-1.5%** (-0.5 to -4) | Doubling the interval removes half of the keyframes. They are 7.4-8.2% of cluster payload, so the saving is at most half of that, 3.7-4.1%. Under `engaged` most enemies are mentioned every tick anyway, so a keyframe adds only the difference between a full and a partial mention, a smaller share. |
| `kf150` | **-6.4%** (-5 to -7.5) | **-2.5%** (-1 to -5) | Keyframes fall from 1/30 to 1/150 of snapshots: at most 80% of the keyframe share, 5.9-6.6% on cluster. |
| `aoi40` | **-12 / -10 / -6 / -3%** at 25/50/100/200 (all within -1 to -20) | **-8%** (-2 to -20) | `(40/50)^2 = 0.64` of a uniform crowd is not what is saved. Under cluster the players coincide and stay in the AOI; the enemies are the only thing that leaves, 4 s sooner at 2.5 u/s relative speed, and that transient matters most where enemies dominate (25 players) and least at 200 (players are 200 of 257). Under `engaged` the loop is 40 u across, so a 40 u radius cuts only the far side. |
| `aoi35` | **-20 / -17 / -10 / -5%** (-2 to -30) | **-20%** (-5 to -40) | Same reasoning at `(35/50)^2 = 0.49`; the 40 u loop now has a far side beyond the radius. |
| `w20` | **+33%** (+28 to +34) | **+30%** (+20 to +34) | 15 -> 20 snapshots per second and per entity mention, keyframes every 1.5 s instead of 2 s, per-snapshot framing +33% (9 B + 26 B seal). The decomposition control that says what the rate alone costs. |
| `w20bt` | **-28%** (-20 to -33) | **-22%** (-10 to -30) | BENCHMARK.md Part XX §61 measured -28% for walking players: a mover scoring below 8 waits 100 ms (10 Hz instead of 15 Hz, -33% of mentions) while the keyframe cost rises by a third (8% share: `0.92 x 0.667 + 0.08 x 1.333 = 0.72`). Under `engaged` any enemy that attacks or loses HP scores at least 8 and stays every tick at 20 Hz, a cost the walking case never sees. |
| `w15bt` | **0%** (-1 to +1) | **0%** (-1 to +1) | Negative control: 105 ms is one world tick at 15 Hz, so the band defers nothing. The importance weights reorder which entity is shed first when the budget bites (shed is 0.6-1.4% of gathered), a change of bytes of the order of the shed count. If this arm reads outside +-4% the instrument or the arm is wrong. |
| `cap3300` | **0 / -0.5 / -3 / -5%** at 25/50/100/200 | **-15 to -45%**, at the cap | The control payload mean is 1165-3289 B, so a 3300 B cap clips only what is above it. Cluster keyframes are about 2.4x the mean (1165 x 2.4 = 2800 at 25, 3350 at 50, 4900 at 100, 7900 at 200 players), so the cap clips them from 100 players up and nothing before. Under `engaged` the mean payload is already 3500-8000 B, so every snapshot is clipped: the saving is what lies above the cap. |

Absolute bounds (the arm must satisfy these in its own right):

- `kf60` saving `<= 0.5 x` and `kf150` saving `<= 0.8 x` the control's keyframe share (section 3.1).
- `cap3300`: sealed estimate `<= (3300 B + 9 B frame + 26 B seal) x 15 / 1024` = **49.0 KiB/s** at every level.
  A reading above that means the budget under-counts the bytes it limits, a finding of its own.
- `w15bt`: snapshots per client per second = 15.00; `w20*`: 20.00.
- Every arm: residual of the per-field attribution is 0 (the bench asserts it), coalesced is 0, and
  the control reproduces `s2` within 4%.
- **G2**: 50 KB/s downstream per client (`READINESS-GATES.md`). Read as KiB/s here, so the bound
  is slightly strict (50 KiB/s = 51.2 kB/s).

Staleness (bench p99 / max of the per-entity gap, ms; cover 150 ms):

| Arm | p99 expected | max expected | Reason |
|---|---|---|---|
| control | 66.7 (133 at 200) | 133 (200 at 200) | one world interval is 66.7 ms; shed 0.6-1.4% adds one or two intervals, as D1's gauge read 133-200 ms |
| `kf60`, `kf150` | same as control | same as control | keyframes carry no new owed update |
| `aoi40`, `aoi35` | same as control | same as control | an entity inside the AOI is sent as often as before |
| `w20` | 50 | 100 | interval 50 ms, shed adds one |
| `w20bt` | **100** | **100-150** | the deferred band waits exactly 100 ms (Part XX read 99.8-107.8 ms); under shed the schedule and the budget add (Part XX §62). Inside 150 ms cover, with no spread allowance in a no-link bench |
| `w15bt` | 66.7 | 133 | no deferral; same as control |
| `cap3300` | 133-200 at 200 players, 66.7 elsewhere on cluster; **200-400 on `engaged`** | **>= 200**, up to 500 on `engaged` | keyframes are clipped and the omitted entities wait for the following snapshots; the engaged mean payload is above the cap on every snapshot, so shed age grows: shed share 5-65%, max shed age >= 3 |

### 3.3 Control arm

Same binary, same session, same host, same movement, stock configuration (`f8289fa` product
code, protocol 3, intern, field delta, `MaxSnapshotBytes` 8192, importance legacy,
schedule off, AOI 50, keyframe 30, 60/15/5 Hz), run **twice** (`ctrl-a`, `ctrl-b`) per
movement arm. Every lever arm differs from it in exactly one row of the table in section 1. A
control from another day or another commit is labelled as such, not used.

Zero can move: `w20` must read **above** the control and `w15bt` must read **at** it. If `w20`
does not read more than +20%, or `w15bt` reads further than 4% from the control, the lever
readings of that run are discarded.

### 3.4 What this record cannot conclude, decided in advance

- No G2 verdict and no players-per-server ceiling. These are bytes of a simulated tick in a Debug
  process: no network, no KCP overhead, no coalescing or drops under overload, no seal (the
  sealed figure is the framed bytes plus 26 B per frame). The cloud re-measure is a separate run.
- No fidelity claim for `engaged` beyond "it lands at X against D1". The real D1 enemy
  behaviour could not be reproduced in process (`s2`); the arm is a model of "enemies stayed
  engaged", not a replica.
- The client's behaviour is not measured. A p99 gap inside 150 ms is arithmetic about the
  interpolation cover, not a rendering result (BENCHMARK.md Part XXI measured that for a 100 ms
  deferral on a real client; nothing here extends it to other gaps).
- Keyframe interval trades bandwidth for the time a client waits to heal from a lost delta. No
  loss is simulated, so that cost is not in these figures.
- Single seed. Repeatability is judged from the two controls of this record and the three of
  `s2`; effects below 4% are not claimed.
- Levers are priced alone. Their combination is not assumed to be the sum of the parts.

## 4. Runs

All runs on 2026-12-09, one host (Windows 11, 20 logical cores, Debug build of `GameServer.Tests`,
.NET 10.0.11, workstation GC), product code of develop `f8289fa` (this change edits no product
file), bench of this tree (`1bd1e23` plus the arms, the `engaged` movement and the gap tracker
described in 2.1 and 2.2). The binary was built once and copied to a private directory, so a
concurrent edit in the tree could not change it. Raw evidence, as text:
[`2026-12-09-bandwidth-i2/`](2026-12-09-bandwidth-i2/) — one `bwi2-<tag>-<movement>-02.log` per
invocation (full xunit output: summary table, `BWRESULT|` lines, per-level detail, per-field
attribution), `tables.md` (the generated tables of section 5 plus the AOI, keyframe-share and
snapshot-rate tables), `tables.py` (generator), `run-arm.sh` and `jobs.txt` (how an invocation is
made), `matrix-part1.out` and `matrix-part2.out`.

Run id = `BENCH_BW_RUN_ID` = `bwi2-<tag>-<movement>-02`; the tag is the arm id, or `ctrl-a` /
`ctrl-b` for the two controls.

| Movement | Tags (each run = 25, 50, 100, 200 players, 5 s warm-up, 60 s measured) | Validity |
|---|---|---|
| `cluster` | `ctrl-a`, `ctrl-b`, `kf60`, `kf150`, `aoi40`, `aoi35`, `w20`, `w20bt`, `w15bt`, `cap3300` | valid, 10 invocations |
| `engaged` (r = 20 u) | the same ten tags | valid, 10 invocations |
| `engaged-tight` (r = 8 u) | `ctrl-a` only | valid, **one** run: no repeat, so no spread for this arm |

21 invocations, all passed. The bench asserts attribution residual 0 and no unresolved mention
type in every one; snapshots coalesced is 0 everywhere.

Three things to know before reading the logs:

- **The first pass (`-01`) is superseded and no number below comes from it.** Its bytes were the
  same, but its gap column was defective: `aoi40` and `aoi35` on `engaged` read per-entity gaps of
  1200 to 9200 ms. Cause, in the bench: a wait that was open when an entity left the gathered set
  stayed open and was charged to the delivery when the entity came back. The server's
  `PruneOwed` ends a wait at that point, and the tracker now does too. The `-01` logs are kept
  under `superseded-instrument-pass-01/` as evidence of the defect. Their byte columns agree with
  `-02` to within the control spread (for example `w20bt` engaged at 25 players 54.6 and 54.8
  KiB/s; `cap3300` engaged 48.7 and 48.7).
- **Run order and parallelism.** The first eight `-02` invocations ran as parallel processes. The
  host then ran short of memory: the six running invocations were stopped (their partial logs
  deleted, not kept) and the remaining 13 were run two at a time. Bytes come from simulated ticks
  and do not depend on how many processes ran together.
- A label in the per-level "world check" line of the logs still says "walking +X" for the engaged
  runs. Cosmetic; the label is fixed in the bench source after the runs and no number depends on it.

## 5. Results

Sealed-estimate KiB/s per client (mean across clients; framed bytes + 26 B per frame, an
estimate). Percent = arm against the **mean of `ctrl-a` and `ctrl-b`** at the same level and
movement; `±` under control = half the spread between the two controls. Produced by `tables.py`
from the `BWRESULT|` lines.

### 5.1 Controls and the gap to D1

| Movement | Players | `ctrl-a` | `ctrl-b` | Mean | Spread | D1 (real server) | vs D1 |
|---|---|---|---|---|---|---|---|
| `cluster` | 25 | 18.2 | 17.4 | 17.8 | 4.5% | 29.7 | -40% |
| `cluster` | 50 | 20.6 | 20.9 | 20.8 | 1.4% | 36.8 | -44% |
| `cluster` | 100 | 30.4 | 30.1 | 30.2 | 1.0% | 57.6 | -47% |
| `cluster` | 200 | 48.4 | 48.0 | 48.2 | 0.8% | 93.5 | -48% |
| `engaged` | 25 | 64.3 | 63.6 | 64.0 | 1.1% | 29.7 | **+115%** |
| `engaged` | 50 | 71.5 | 71.7 | 71.6 | 0.3% | 36.8 | +95% |
| `engaged` | 100 | 85.8 | 85.6 | 85.7 | 0.2% | 57.6 | +49% |
| `engaged` | 200 | 114.3 | 114.2 | 114.2 | 0.1% | 93.5 | +22% |
| `engaged-tight` | 25 | 40.6 | — | 40.6 | n/a | 29.7 | +37% |
| `engaged-tight` | 50 | 46.6 | — | 46.6 | n/a | 36.8 | +27% |
| `engaged-tight` | 100 | 63.3 | — | 63.3 | n/a | 57.6 | +10% |
| `engaged-tight` | 200 | 91.5 | — | 91.5 | n/a | 93.5 | -2% |

`cluster` reproduces the `s2` controls (17.5 / 21.3 / 30.4 / 48.3) within 2.4%. The largest
control spread is 4.5% at 25 players, so **effects below about 4-5% at 25 and 50 players are not
distinguishable from run-to-run variation**; at 100 and 200 players the spread is 1.0% and 0.8% on
`cluster` and at most 0.2% on `engaged`.

### 5.2 Levers, `cluster`

| Arm | 25 | 50 | 100 | 200 |
|---|---|---|---|---|
| control | 17.8 (±2.2%) | 20.8 (±0.7%) | 30.2 (±0.5%) | 48.2 (±0.4%) |
| `kf60` | 17.7 (-0.6%) | 20.8 (+0.2%) | 29.1 (-3.8%) | 47.4 (-1.7%) |
| `kf150` | 18.0 (+1.1%) | 21.2 (+2.2%) | 28.9 (-4.5%) | 45.8 (-5.0%) |
| `aoi40` | 13.3 (-25.3%) | 17.8 (-14.2%) | 26.9 (-11.1%) | 44.5 (-7.7%) |
| `aoi35` | 12.1 (-32.0%) | 15.8 (-23.9%) | 24.4 (-19.3%) | 42.7 (-11.4%) |
| `w20` | 24.6 (+38.2%) | 28.8 (+38.8%) | 41.1 (+35.9%) | 65.1 (+35.1%) |
| `w20bt` | 14.6 (-18.0%) | 17.0 (-18.1%) | 24.0 (-20.7%) | 37.7 (-21.8%) |
| `w15bt` | 17.5 (-1.7%) | 21.5 (+3.6%) | 30.5 (+0.8%) | 48.4 (+0.4%) |
| `cap3300` | 15.4 (-13.5%) | 18.0 (-13.3%) | 25.2 (-16.7%) | 38.8 (-19.5%) |

### 5.3 Levers, `engaged` (r = 20 u)

| Arm | 25 | 50 | 100 | 200 |
|---|---|---|---|---|
| control | 64.0 (±0.5%) | 71.6 (±0.1%) | 85.7 (±0.1%) | 114.2 (±0.0%) |
| `kf60` | 62.3 (-2.6%) | 69.8 (-2.5%) | 84.8 (-1.1%) | 113.7 (-0.5%) |
| `kf150` | 61.4 (-4.0%) | 69.5 (-2.9%) | 83.7 (-2.3%) | 113.6 (-0.6%) |
| `aoi40` | 64.2 (+0.4%) | 71.7 (+0.1%) | 85.4 (-0.4%) | 114.0 (-0.2%) |
| `aoi35` | 63.8 (-0.2%) | 71.2 (-0.6%) | 84.9 (-0.9%) | 114.0 (-0.2%) |
| `w20` | 84.7 (+32.4%) | 94.0 (+31.3%) | 113.2 (+32.1%) | 148.7 (+30.2%) |
| `w20bt` | 54.8 (-14.3%) | 60.0 (-16.2%) | 71.2 (-16.9%) | 92.3 (-19.2%) |
| `w15bt` | 64.0 (+0.1%) | 71.8 (+0.3%) | 85.5 (-0.2%) | 114.2 (-0.0%) |
| `cap3300` | 48.7 (-23.8%) | 48.7 (-32.0%) | 48.7 (-43.2%) | 48.7 (-57.4%) |

### 5.4 Staleness and shed per arm

Each cell: shed share of gathered entries / max shed age (snapshots, high-water since join) /
**gap p99 ms / gap max ms** (windowed, section 2.2) / the server's own `MaxUpdateGap` ms
(high-water since join, includes warm-up). Client cover: 150 ms; values past it are in **bold**.
The windowed max equals the server gauge in every cell.

`cluster`:

| Arm | 25 | 50 | 100 | 200 |
|---|---|---|---|---|
| `ctrl-a` | 0.61% / 1 / 66.7 / 133.3 / 133.3 | 0.59% / 1 / 66.7 / 133.3 / 133.3 | 0.89% / 1 / 66.7 / 133.3 / 133.3 | 1.37% / 2 / 133.3 / **200.0** / 200.0 |
| `kf60` | 0.31% / 1 / 66.7 / 133.3 / 133.3 | 0.30% / 1 / 66.7 / 133.3 / 133.3 | 0.44% / 1 / 66.7 / 133.3 / 133.3 | 0.72% / 2 / 66.7 / **200.0** / 200.0 |
| `kf150` | 0.12% / 1 / 66.7 / 133.3 / 133.3 | 0.12% / 1 / 66.7 / 133.3 / 133.3 | 0.18% / 1 / 66.7 / 133.3 / 133.3 | 0.28% / 2 / 66.7 / **200.0** / 200.0 |
| `aoi40` | 0.49% / 1 / 66.7 / 133.3 / 133.3 | 0.46% / 1 / 66.7 / 133.3 / 133.3 | 0.64% / 1 / 66.7 / 133.3 / 133.3 | 1.04% / 2 / 66.7 / **200.0** / 200.0 |
| `aoi35` | 0.43% / 1 / 66.7 / 133.3 / 133.3 | 0.36% / 1 / 66.7 / 133.3 / 133.3 | 0.46% / 1 / 66.7 / 133.3 / 133.3 | 0.83% / 2 / 66.7 / **200.0** / 200.0 |
| `w20` | 0.63% / 1 / 50.0 / 100.0 / 100.0 | 0.61% / 1 / 50.0 / 100.0 / 100.0 | 0.92% / 1 / 50.0 / 100.0 / 100.0 | 1.42% / 2 / 100.0 / 150.0 / 150.0 |
| `w20bt` | 0.62% / 1 / 100.0 / 150.0 / 150.0 | 0.61% / 1 / 100.0 / 150.0 / 150.0 | 0.65% / 1 / 100.0 / 150.0 / 150.0 | 0.98% / 2 / 150.0 / **200.0** / 200.0 |
| `w15bt` | 0.59% / 1 / 66.7 / 133.3 / 133.3 | 0.60% / 1 / 66.7 / 133.3 / 133.3 | 0.89% / 1 / 66.7 / 133.3 / 133.3 | 1.38% / 2 / 133.3 / **200.0** / 200.0 |
| `cap3300` | 16.25% / 3 / **200.0 / 266.7** / 266.7 | 16.28% / 4 / **200.0 / 333.3** / 333.3 | 17.12% / 4 / **266.7 / 333.3** / 333.3 | 20.58% / 5 / **266.7 / 400.0** / 400.0 |

`engaged`:

| Arm | 25 | 50 | 100 | 200 |
|---|---|---|---|---|
| `ctrl-a` | 1.08% / 1 / 66.7 / 133.3 / 133.3 | 1.40% / 1 / 133.3 / 133.3 / 133.3 | 2.94% / 1 / 133.3 / 133.3 / 133.3 | 5.50% / 2 / 133.3 / **200.0** / 200.0 |
| `kf60` | 0.55% / 1 / 66.7 / 133.3 / 133.3 | 0.71% / 1 / 66.7 / 133.3 / 133.3 | 1.50% / 1 / 133.3 / 133.3 / 133.3 | 2.98% / 2 / 133.3 / **200.0** / 200.0 |
| `kf150` | 0.22% / 1 / 66.7 / 133.3 / 133.3 | 0.29% / 1 / 66.7 / 133.3 / 133.3 | 0.60% / 1 / 66.7 / 133.3 / 133.3 | 1.42% / 2 / 133.3 / **200.0** / 200.0 |
| `aoi40` | 1.08% / 1 / 66.7 / 133.3 / 133.3 | 1.40% / 1 / 133.3 / 133.3 / 133.3 | 2.93% / 1 / 133.3 / 133.3 / 133.3 | 5.34% / 2 / 133.3 / **200.0** / 200.0 |
| `aoi35` | 1.06% / 1 / 66.7 / 133.3 / 133.3 | 1.37% / 1 / 133.3 / 133.3 / 133.3 | 2.85% / 1 / 133.3 / 133.3 / 133.3 | 5.18% / 2 / 133.3 / **200.0** / 200.0 |
| `w20` | 1.08% / 1 / 50.0 / 100.0 / 100.0 | 1.39% / 1 / 100.0 / 100.0 / 100.0 | 2.94% / 1 / 100.0 / 100.0 / 100.0 | 5.26% / 2 / 100.0 / 150.0 / 150.0 |
| `w20bt` | 1.09% / 1 / 100.0 / 150.0 / 150.0 | 1.32% / 1 / 100.0 / 150.0 / 150.0 | 1.70% / 1 / 150.0 / 150.0 / 150.0 | 2.94% / 2 / 150.0 / **200.0** / 200.0 |
| `w15bt` | 1.08% / 1 / 66.7 / 133.3 / 133.3 | 1.41% / 1 / 133.3 / 133.3 / 133.3 | 2.92% / 1 / 133.3 / 133.3 / 133.3 | 5.39% / 2 / 133.3 / **200.0** / 200.0 |
| `cap3300` | 27.02% / 3 / **200.0 / 266.7** / 266.7 | 35.92% / 4 / **266.7 / 333.3** / 333.3 | 45.62% / 4 / **333.3 / 333.3** / 333.3 | 61.69% / 6 / **400.0 / 466.7** / 466.7 |

`engaged-tight` control: shed 1.11 / 1.34 / 2.77 / 4.70%, gap p99 66.7 / 66.7 / 133.3 / 133.3 ms,
gap max 133.3 / 133.3 / 133.3 / 200.0 ms at 25 / 50 / 100 / 200 players.

### 5.5 Absolute bounds

| Bound (section 3.2) | Result |
|---|---|
| `kf60` saving `<= 0.5 x` and `kf150` `<= 0.8 x` the control keyframe share | holds. Control share 7.2 / 8.1 / 8.2 / 8.1% (`cluster`); measured savings are 0.6 to 4.5%, none above the bound; the share fell to 3.8-4.3% and 1.5-1.8% as the interval doubled and quintupled |
| `cap3300` sealed `<= 49.0` KiB/s | holds: 48.7 at every `engaged` level, 15.4 to 38.8 on `cluster` |
| snapshots per client per second 15.00 (`w15bt`), 20.00 (`w20*`) | holds in every log |
| control reproduces `s2` within 4% | holds on `cluster`: 17.8 / 20.8 / 30.2 / 48.2 against 17.5 / 21.3 / 30.4 / 48.3 |
| zero can move: `w20` above control, `w15bt` at it | holds: `w20` +35 to +39% (`cluster`), +30 to +32% (`engaged`); `w15bt` within ±1% except at 25 and 50 on `cluster` (-1.7%, +3.6%), inside the 4% discard threshold and inside the 4.5% control spread at 25 players |

## 6. Expected vs measured

"Right" = inside the stated range and near the point; "wrong" = outside the range or the wrong
sign. Section 3 stays as written.

| Claim (section 3.2) | Expected | Measured | Verdict |
|---|---|---|---|
| `engaged` control | ~55 / ~60 / ~75 / ~100 (ranges 30-80 / 35-90 / 50-110 / 70-120) | 64.0 / 71.6 / 85.7 / 114.2 | inside every range, **points low by 16 to 19%**. Enemies stayed in motion: 219 of 300 are mentioned per snapshot at 25 players, every partial mention carries x and y (28.0% and 28.0% of payload) |
| `engaged-tight` control | ~30 / ~35 / ~50 / ~75 | 40.6 / 46.6 / 63.3 / 91.5 | points low by 22 to 35%; inside the 10-50 range at 25 players only |
| `kf60`, `cluster` | -3.5% (-2 to -4.5), all levels | -0.6 / +0.2 / -3.8 / -1.7% | not reproduced at 25 and 50 (inside noise); **under-delivered at 200**: where the 8192 B budget bites, bytes saved from keyframes are spent on entities that were shed (shed 1.37% -> 0.72%) |
| `kf150`, `cluster` | -6.4% (-5 to -7.5) | +1.1 / +2.2 / -4.5 / -5.0% | right at 100 and 200 (inside the 0.8 x share bound), noise at 25 and 50 |
| `kf60` / `kf150`, `engaged` | -1.5% / -2.5% | -2.6 to -0.5% / -4.0 to -0.6% | right in direction; **weakest at 200 players** (-0.5%, -0.6%) for the same reason: shed 5.5% -> 3.0% and 1.4% |
| `aoi40`, `cluster` | -12 / -10 / -6 / -3% | **-25.3 / -14.2 / -11.1 / -7.7%** | **wrong, effect 2 to 2.5x larger.** I assumed the enemies leave 4 s sooner. The bench says the enemy wave spends much of its time in the AOI at 40-50 u from the walkers, so a radius of 40 cuts a larger share of the enemy mentions. This explanation is read from the AOI means (87 -> 68 at 25 players), not from a per-distance count |
| `aoi35`, `cluster` | -20 / -17 / -10 / -5% | **-32.0 / -23.9 / -19.3 / -11.4%** | wrong, same reason |
| `aoi40` / `aoi35`, `engaged` | -8% (-2 to -20) / -20% (-5 to -40) | **+0.4 to -0.4% / -0.2 to -0.9%** | **wrong: no effect.** AOI mean is 325 / 350 / 400 / 500 at 40 and 323 / 345 / 395 / 496 at 35: the enemies of `engaged` stay inside 35 u of the players, so the smaller radius still holds them all. The players coincide, so their term does not move either |
| `w20`, `cluster` | +33% (+28 to +34) | +38.2 / +38.8 / +35.9 / +35.1% | slightly above the range: a third more mentions and keyframes, plus a per-snapshot fixed cost (9 B frame, 26 B seal estimate, tick fields) that is a larger share of small payloads |
| `w20`, `engaged` | +30% (+20 to +34) | +32.4 / +31.3 / +32.1 / +30.2% | right |
| `w20bt`, `cluster` | -28% (-20 to -33) | -18.0 / -18.1 / -20.7 / -21.8% | **wrong by 6 to 10 points**, under the range at 25 to 100 players. Keyframe share rose 7.2 -> 12.5% at 25 players as predicted; solving from it, the non-keyframe bytes fell to 0.72 of control, not the 0.667 that "every mover at 10 Hz" gives, so some mentions stay in the every-tick band |
| `w20bt`, `engaged` | -22% (-10 to -30) | -14.3 / -16.2 / -16.9 / -19.2% | inside the range, below the point: attacking and wounded enemies score at least 8 and are sent every tick |
| `w15bt` | 0% (-1 to +1) | `cluster` -1.7 / +3.6 / +0.8 / +0.4%; `engaged` +0.1 / +0.3 / -0.2 / 0.0% | right on `engaged` and at 100 and 200 on `cluster`; noise at 25 and 50 on `cluster` |
| `cap3300`, `cluster` | 0 / -0.5 / -3 / -5% | **-13.5 / -13.3 / -16.7 / -19.5%** | **wrong, far larger.** The arithmetic used the 60 s mean payload. The first 15 s of the window carry the enemy wave in the AOI at above 3300 B per snapshot (the `s2` time profile: 66.1 and 34.1 KiB/s windows at 25 players), and the cap clips exactly that. Shed is 16 to 21% of gathered entries |
| `cap3300`, `engaged` | -15 to -45%, at the cap | -23.8 / -32.0 / -43.2 / -57.4%, 48.7 KiB/s at every level | right on the bound; shed 27 to 62% |
| staleness, `w20bt` | p99 100, max 100-150 | `cluster` p99 100.0 at 25-100, 150.0 at 200; max 150.0 at 25-100, **200.0 at 200**. `engaged` p99 100 / 100 / 150 / 150, max 150 / 150 / 150 / 200 | right up to 100 players on `cluster`; **wrong at 200 players**: shed adds one interval to the deferred 100 ms (Part XX section 62: the two sources add), and the p99 reaches the cover |
| staleness, control | p99 66.7 (133 at 200), max 133 (200 at 200) | `cluster` as expected; `engaged` p99 **133.3** at 50, 100 and 200 players | wrong for `engaged`: shed of 1.4 to 5.5% of mentions puts more than 1% of the gaps one interval higher |
| staleness, `kf*`, `aoi*` | same as control | `aoi`: equal. `kf`: equal or better (p99 66.7 where control reads 133.3 at `engaged` 50) | right for `aoi`; `kf` is **better**: keyframes are the main source of shed, which falls by about 45% (`kf60`) and 75-80% (`kf150`) |
| staleness, `cap3300` | p99 133-200 at 200 `cluster`, 200-400 `engaged`; max >= 200 | `cluster` p99 200.0 to 266.7, max 266.7 to 400.0; `engaged` p99 200.0 to 400.0, max 266.7 to 466.7 | right in direction; `cluster` is worse than predicted at every level because the cap bites at 25 players too |

## 7. Attribution

- **Who pays.** Everything here is server egress and client downlink bytes of a simulated tick.
  A partial mention is handle (1-2 B) + wrapper (2) + changed_fields (2) + x (5) [+ y (5)]. On
  `engaged` at 25 players x is 28.0% and y 28.0% of payload, handle 14.3%, wrapper 11.2%,
  changed_fields 10.7%, keyframes 6.0% of payload (`bwi2-ctrl-a-engaged-02.log`). Only the
  **number of mentions** can move this by a large factor.
- **Why each lever moved or did not.**
  - `kf60`, `kf150`: remove keyframe share (`cluster` 7-8% to 3.8-4.3% and 1.5-1.8%; `engaged`
    6.0 -> 3.2 -> 1.3% at 25 players). Where the budget bites (200 players), the saved bytes are
    spent on previously shed entities, so the total falls less than the share. They also
    **lower staleness** (shed falls by about 45% and 75-80%), a benefit the byte column does not show.
  - `aoi40`, `aoi35`: remove mentions of entities beyond the radius. Large on `cluster`, where
    the enemy wave is at 40-50 u for much of its time in the AOI; none on `engaged`, where the
    enemies are inside 35 u. The effect depends on where the enemies are, not on the radius
    alone. D1's `snapshot_max_gather` equals the whole population at every level, which says the
    real enemies were near the players, the `engaged` situation.
  - `w20`: a third more snapshots and mentions, no change per mention. Gap p99 50 ms.
  - `w20bt`: movers below score 8 wait 100 ms (10 Hz instead of 15 Hz) while the fast band and
    the keyframes pay the 20 Hz rate. `engaged` keeps a larger share of every-tick mentions.
  - `cap3300`: moves entities from this snapshot to later ones; the byte total is the cap by
    construction. The cost is the shed (16-62%) and the gaps in 5.4. **This is the pass for the
    wrong reason**, and it is the only arm that reaches 50 KiB/s on the `engaged` mix.
- **Where the cost moves.** `w20` and `w20bt` raise the world rate from 15 to 20 Hz: one third
  more gather and encode work per second on the tick thread. D1's 200-player level was
  CFS-quota-bound on its one-vCPU container (`load-d1.md` 7.1). **This bench does not measure
  tick cost** and cannot (Debug build, simulated clock): the bytes `w20bt` saves are bought with
  tick CPU that is not priced here. It is the first thing the cloud re-measure has to read.
- **What the percentages say about G2.** Relative effects transfer between worlds that share the
  per-mention cost (`s2` report); absolute readings do not. Applied as arithmetic to D1's
  measured 57.6 and 93.5 KiB/s, `w20bt` at -17 to -21% (100 players) gives about 46 to 48 KiB/s
  and at -19 to -22% (200 players) about 73 to 76. That is an **extrapolation, not a measurement**:
  100 players would fall inside 50, 200 players would not.

## 8. Gate reading

| | Reading |
|---|---|
| G2 downstream `< 50 KB/s` per client | **Not decided here.** In process, `cluster` control reads 48.2 KiB/s at 200 players; `engaged` control reads 85.7 and 114.2 at 100 and 200 players. With the best lever that keeps the cover (`w20bt`), `engaged` reads 71.2 and 92.3 (above 50); `cluster` reads 24.0 and 37.7 (below 50). |
| the "pass for the wrong reason" arm | `cap3300` reads 48.7 KiB/s at every `engaged` level with 27 to 62% of mentions shed and gap p99 of 200 to 400 ms, past the 150 ms cover. Not an acceptable pass. |
| accepted limit | If no lever is adopted, the bytes at the D1 mix stay what D1 measured. No lever priced here brings the `engaged` mix under 50 KiB/s at 100 or 200 players with the cover intact. |

## 9. What cannot be concluded

- **No G2 verdict and no capacity.** These are simulated-tick bytes in a Debug process: no
  network, no KCP, no seal (an estimate of 26 B per frame), no coalescing under overload. The
  cloud re-measure is a separate run the run lead schedules. No player ceiling is stated or implied.
- **`engaged` is a model of D1, not a replica.** It overshoots D1 at every level (+115%, +95%,
  +49%, +22%); `cluster` undershoots it (-40% to -48%); `engaged-tight` is within 10% at 100 and
  200 players and +37% and +27% at 25 and 50. The pre-registered rule (`engaged-tight` within
  ±15% of D1 at three of four levels, to trigger a rerun of the lever matrix on it) is **not met**
  (two of four), so the matrix was not rerun on `engaged-tight`. Enemy attacks decided match
  neither: `engaged` 10 to 17 per invocation (like `cluster`), `engaged-tight` 575 to 600, D1 220 /
  408 / 814 / 1944 server-wide. The real enemy behaviour could not be reproduced in process.
- **`engaged-tight` is one run.** Its spread is unknown.
- **The AOI result depends on the enemy distribution**: `aoi40`/`aoi35` read -8 to -32% on
  `cluster` and nothing on `engaged`. D1's `snapshot_max_gather` points at `engaged`, but this
  record cannot prove it.
- **Staleness is wire-side arithmetic, not a rendering result.** A p99 of 150 ms with no link
  spread already reaches the 150 ms cover; a 45 ms link allowance (Part XX) takes `w20bt` at 200
  players past it. Whether a real client renders that smoothly is not measured here
  (BENCHMARK.md Part XXI covers a 100 ms deferral only).
- **Keyframe interval trades bytes against loss recovery.** No loss is simulated, so the longer
  wait to heal from a lost delta (10 s at 150 snapshots and 15 Hz, 2 s at 30) is not in the numbers.
- **Tick cost of `w20` and `w20bt` is not measured** (section 7).
- Single seed. Run-to-run spread is 4.5% at 25 players and at most 1.4% above; effects inside it
  (`kf` at 25 and 50 players, `w15bt` at 25 and 50) are reported as noise.
- Levers are priced alone. Their combination is not assumed to be the sum of the parts: neither
  `aoi*` nor `kf*` combined with `w20bt` was run.
