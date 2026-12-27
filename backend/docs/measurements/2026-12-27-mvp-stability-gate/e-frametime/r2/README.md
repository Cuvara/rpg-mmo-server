# Leg (e) rerun r2: Android default-quality frame time

Run `gate-e-20261227-r2`. Result and analysis: [`results.md`](results.md).

This directory is the rerun of leg (e) after client PR #211 (Swappy off, no Android frame
cap, Low as the Android default). The first run `gate-e-20261227` (FAIL, in the parent
directory, committed `bee3f6ba`) is unchanged; nothing in the parent directory was edited.

Object: client `Cuvara/IndieRPGMMOAdventure` `develop`
`f06da41fc5bbc7f0219acb9f0ebd7debcccbfa93`, workflow Build / Development, environment
cloud-test, Android run `52134758963` attempt 1. The verified build, artifact digest and
APK facts are in `preflight.json` and `android-build-excerpts.txt`.

Method: same as `gate-e-20261227`, with the same metrics and pre-registered bounds (world
p99 <= 50.5 ms and >= 45 ms share <= 14.36%; minimum interval >= 15.67 ms; 20 world samples
at 30 s host-monotonic deadlines; >= 600 s in world; portrait lock at start/mid/end; at
least one player with increasing server uptime at the three world checkpoints). The picker
control is 180 s / 6 samples. SurfaceFlinger `--latency` is read first and
`--latency-clear` second in every sample; all other instrumentation follows. Each sample
keeps its quiet-gap proof and the operation journal.

Scripts are copied from the parent directory and adapted:

- `preflight.py`: client SHA and Android run id of r2; records (does not assert) the frame
  cap constant and the Swappy flag, because PR #211 changed both; still asserts Low as the
  Android default; `ROOT` depth for the `r2/` subdirectory.
- `window.py`: run id `gate-e-20261227-r2`.
- `operate.py`: install authorization text for the rerun.
- `analyze.py`: adds the `gate-e-20261227` world arm (from `../summary.json`) as a second
  reference next to the historical Low arm.
- `scan-evidence.py`: `ROOT` depth for the `r2/` subdirectory.
- `capture.py`, `host-preflight.py`, `review-images.py`: unchanged copies.

Both references are other sessions and builds. Neither is a same-session control, and a
difference from them is an observation, not proof of a cause.

Test suites are NOT_RUN under the implementation spec; only script syntax, JSON parsing,
the measurement analysis and the privacy scan run here.
