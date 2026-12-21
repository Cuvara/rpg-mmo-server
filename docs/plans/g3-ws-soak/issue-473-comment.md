## G3 option C, attempt 3 (2026-12-21): blocked at S04, #473 stays open

Third attempt of the rendered-client soak for this issue, on the owner workstation (hardware GPU) with a scratch stack of develop `89d83ad6` on the cloud test VM, testlab rpg-factory `f96b28fe`. The host was the owner workstation in an announced 150 min window. It is not a separate clean host as #506 asks for.

**Result: BLOCKED at step 3. No S09 run id exists.**

| Gate | Result | Run id |
|---|---|---|
| Preflight P1-P7 (P3 measured) | PASS, all seven rows | `loadtest/results/2026-12-21-g3-owc3-89d83ad/preflight/preflight.json` |
| S01 untraced | PASS (13 pass, 0 fail) | `20261221T081852Z-S01-kmom` |
| S01 traced | INCONCLUSIVE on `provenance` (harness defect) | `20261221T082108Z-S01-b98m` |
| S04, run 1 of 3 | PASS | `20261221T082457Z-S04-agxo` |
| S04, run 2 of 3 | FAIL on `combat` (1 enemy damaged, threshold 3) | `20261221T082714Z-S04-xivm` |
| S04, run 3 of 3 | FAIL on `combat` (2 enemies damaged, threshold 3) | `20261221T082929Z-S04-11st` |
| S09, one hour | NOT RUN (the registered order stops at S04) | none |

**What this says about #473:** nothing yet. The five short runs (15 s and 40 s) show no snapshot gap above 102.8 ms. That is context only, not a one-hour reading. The delivery trace was not collected, so there is no attribution. #473 is neither reproduced nor shown not to reproduce. No threshold, guard or check was edited, skipped or relaxed, and no capacity or one-way-latency claim is made.

**Cause of the block (filed in rpg-factory):**

- rpg-factory #177: the S04 `combat` check samples `/debug/entities` at 5 Hz and may under-count enemies that die between samples (the server killed 5 or 6 enemies in each run). This is a reading, not proven. Both FAIL runs stay FAIL.
- rpg-factory #178: the trace fetch uses `docker cp`, which cannot read the game server's tmpfs, so every traced run on this stack is INCONCLUSIVE on `provenance`.
- rpg-factory #179: the 16 MiB trace store fills after about 32 min at about 8.8 KB/s, so a one-hour traced S09 would lose its second half.

**State:** the deploy hold is released, the temporary UDP 9300 and TCP 22 rules are revoked, and the scratch stack is down. Cost: 0 USD.

Evidence for closing does not exist. This issue stays open, with the cause filed. A repeat needs #177, #178 and #179 resolved (or an amendment written before the run) and an owner window. Closing #473 and G3 is an owner decision.

Record: `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md` section 9.7. Gate status: `backend/docs/READINESS-GATES.md` G3.
