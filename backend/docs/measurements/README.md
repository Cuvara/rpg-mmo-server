# Measurements

Records of load, soak, bandwidth and churn runs (one file per run, named `<date>-<kind>-<id>.md`, with raw output in a same-named directory where it exists).

## Before a measurement on the test-cloud VM

A push to `develop` deploys to the cloud test VM automatically (when `TEST_CLOUD_ENABLED=true`), and a deploy recreates the containers. Hold the deploy for the length of the run:

1. Set the hold file first, with an `expires=` of the run plus a margin. Never set a hold without `expires`.
2. Then check for CD runs that started before the hold: `gh run list --workflow cd.yml --branch develop`. Wait for or cancel one that is in progress.
3. Run the measurement and record the hold (owner, task, expiry) in the run record.
4. Clear the hold when the run ends.

Commands and details: `backend/deploy/docs/RUNBOOK-CLOUD-VM.md`, section 12, "Measurement deploy hold".

## Recent records

- [`2026-12-25-g1-cpu-shapes-r3.md`](2026-12-25-g1-cpu-shapes-r3.md): G1 container CPU shapes, third attempt, run ids `g1cs3-20261225-*`, 30 runs (28 valid). 2 vCPU / 512 MiB bracketed 100 / 125 at 8.33 ms; 0.5 vCPU / 256 MiB INCONCLUSIVE as registered, 75 / 100 only under the post-hoc Amendment A1. A bracket per container shape, not a players-per-server ceiling (ADR-7). Raw: `backend/loadtest/results/2026-12-25-g1-cpu-shapes-r3/f0c1849/`.
- [`2026-12-25-g1-half-cpu-r4.md`](2026-12-25-g1-half-cpu-r4.md): G1 0.5 vCPU / 256 MiB re-run on a quiet generator host, run ids `g1hc4-20261225-*`, 17 runs (17 valid). Bracketed as registered: last pass 75 / first fail 100 at 8.33 and 16.67 ms; 1-vCPU anchor tied (4.74 ms median). Includes a co-tenant restore incident and lesson (section 4.5).
- [`2026-12-25-g6-nakama-login-r2.md`](2026-12-25-g6-nakama-login-r2.md): G6 Nakama login under load, round 2, run ids `g6n2-*`. RESULT: gateway auth with Nakama-minted tokens PASS in 11 of 11 valid cells, first valid 100-player pair; the round-2 100-player control is INVALID. Raw: `backend/loadtest/results/2026-12-25-g6-nakama-login-r2/f37323c/`.
- [`2026-12-26-j5-two-device.md`](2026-12-26-j5-two-device.md): J5 two-device run (Android SM-A025F + Windows PC) with the baked cloud-test builds from client `3ea529d` (runs `51787837927`, `51761321632`). RESULT: FAIL. Neither build has a baked backend profile (the client pins `com.company.build-pipeline` `#v5.2.0`, which lacks the `BuildEnvironmentLoader` the game-ci lane needs; both players carry the `base.json` identity, e.g. Android package `com.cuvara.indierpgmmo` instead of `com.cuvara.indierpgmmo.cloudtest`), and the arm64-only APK does not install on the phone's 32-bit Android. No client reached the stack; server-side evidence NOT_RUN. Attempt 2: RESULT FAIL. First builds (`a42849e`, runs `51931354746`, `51931359645`) unusable (Windows unbaked, Android killed with exit code 137); final builds from client `343ddad` (runs `51938720997`, `51938725473`) bake the `cloud-test` profile and the ARMv7 APK installs, but both clients fail login on the missing certificate pin (`Curl error 60`), and with the server certificate copied by hand (recorded deviation) on `Server key invalid` (no Nakama server key baked). C1 NOT_RUN (`/status` unreachable by address). Two VM reads beyond the access grant (connect-only port probes, certificate reads on 7350/8000) are recorded as access-gate deviations. Attempt 3: RESULT PASS. Builds from client `2a79328` (runs `51968822133` attempt 2, `51968826287`) bake the Nakama server key and the TLS pin; with nothing copied to either device both clients log in as guests, join `map_01` over KCP with a verified sealed session and each sees the other; C1 `/status` by the content-site host name shows `players_online: 2` with both user ids. The Windows login click was done by the owner (synthetic input blocked, breaking the zero-owner-clicks rule), so the predeclared 120 s Windows join bound (A2t) is NOT_RUN and A2 is PASS for the join only; the J5 claim (both join, each sees the other) does not include that bound. Nakama social socket TLS and the content URL remain open follow-ups. Evidence: `2026-12-26-j5-two-device/`.
