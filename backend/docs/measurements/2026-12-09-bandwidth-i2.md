# Bandwidth levers I2 — what each no-wire-change lever buys per client, in process (2026-12-09)

**Status: RECORD WRITTEN BEFORE THE FIRST ARM.** Sections 1-3 were written before any lever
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
