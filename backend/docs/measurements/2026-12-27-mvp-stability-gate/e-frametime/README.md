# Leg (e): Android default-quality frame time

Run `gate-e-20261227`. Result: **FAIL** (world >=45 ms share 20.183% > 14.36%; p99 50.273 ms
passes). Validity: **VALID**. Analysis and evidence: [`results.md`](results.md). The text below is
the preparation note written before the window.

The pre-registered bounds in the parent record are unchanged: pooled world p99
at most 50.5 ms and interval share at least 45 ms at most 14.36%; minimum interval
at least 15.67 ms, 20 samples at 30 s monotonic deadlines, at least 600 s in world,
portrait lock at start/mid/end, and at least one player with increasing server
uptime at all three world checkpoints. The picker control is 180 s / 6 samples.

Scripts are copied and adapted from the historical attribution record's Low
arm. Read the SurfaceFlinger actual-present timestamp ring first, clear second,
then perform all other instrumentation. Each sample retains its quiet-gap proof
and the independently timestamped operation journal. Failed samples are counted
and excluded. Intervals are never joined across sample boundaries. Quantiles use
nearest rank, except the median uses the middle observation(s).

The historical Low reference is a different session and build: median/p90/p99/max
33.366953/49.979791/50.314479/50.561979 ms, >=45 ms 14.36%, >50 ms 9.68%, median
TOTAL PSS 362.687988 MiB. It is not a same-session control or causal proof.

The task lead reordered leg e first while Windows rebuilds and explicitly
requested uninstalling the measured package if present, then a fresh install,
guest login and new character. This prevents a saved quality choice from masking
the Android default. The prior package removal and fresh-install hashes are
recorded in `installation.json` after GO.

No phone command other than device enumeration and no cloud-stack request is
permitted before parent FREEZE GO. Only the explicit START/hard-stop gate enables
the phone wrapper. Full screenshots, artifacts and private device identity remain
outside repositories. No peer is required for this leg.

The task lead confirmed that this leg requires only Android; Windows build
verification belongs to the two-device leg. Windows run 52119327529 attempt 1
failed with exit 137 while Android ran concurrently; the task lead plans one
failed-job rerun after Android completes. No Windows player is started by leg e.

Test suites are NOT_RUN under the implementation spec; only script syntax,
JSON/JSONL parsing, measurement analysis and privacy checks are performed here.
