# Measurements

Records of load, soak, bandwidth and churn runs (one file per run, named `<date>-<kind>-<id>.md`, with raw output in a same-named directory where it exists).

- `2026-12-14-downlink-g5.md`: separate-host generator downlink loss/delay matrix; DC1 has one damaged hold-start continuity miss at 5% loss, so G5 remains open.

## Before a measurement on the test-cloud VM

A push to `develop` deploys to the cloud test VM automatically (when `TEST_CLOUD_ENABLED=true`), and a deploy recreates the containers. Hold the deploy for the length of the run:

1. Set the hold file first, with an `expires=` of the run plus a margin. Never set a hold without `expires`.
2. Then check for CD runs that started before the hold: `gh run list --workflow cd.yml --branch develop`. Wait for or cancel one that is in progress.
3. Run the measurement and record the hold (owner, task, expiry) in the run record.
4. Clear the hold when the run ends.

Commands and details: `backend/deploy/docs/RUNBOOK-CLOUD-VM.md`, section 12, "Measurement deploy hold".
