# g3-ws-soak: attempt 4 run notes (task lead)

Plan `s6-h6-g3-owner-ws-soak-a4`, task `g3-ws-soak`, Orca Run `run_d6db976087a1`.
Record: `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md`; pre-registration in section 9.8.0
(commit `89da6442`, before the first preflight). Results directory:
`backend/loadtest/results/2026-12-21-g3-owc4-5a4eea2/`. All times UTC, 2026-12-21.

## Step log

| Step | UTC | Result |
|---|---|---|
| pre-registration | 17:48Z | 9.8.0 committed `89da6442` (its text says "about 17:55Z"; the commit time is the record) |
| prep: TCP 22 rule | before 17:45Z | added by the run lead (`temp-g3a4-owner-ws-ssh`, rule `sgr-0c20ed09957ac9723`); revoked by the run lead after teardown |
| 0a deploy hold | 17:48:41Z | set and read back, `expires=2026-12-21T20:45:00Z`; no earlier hold; legacy path absent; 0 runner workers; last `cd.yml` runs 10:02:29Z and 09:23:56Z completed; 1-min load 1.45 |
| 0b clone, VM sampler | 17:49:02Z | clone `5a4eea26`, 0 dirty paths; VM sampler started (first row 17:49:55Z) |
| 0c UDP 9300 rule | 17:49:09Z | added (`temp-g3-owner-ws`, `sgr-0227e47c8ebb91dea`) |
| 0d `T stack up --build-server` | 17:49:3xZ-17:49:54Z | exit 0, `stack.sh --scratch up` 15.9 s, health ok, `stamped_revision` `5a4eea26`, game server image `sha256:ef7f9e79affa...`; workstation samplers started 17:50:07Z |
| 1 preflight | 17:59:59Z-18:02:52Z, 24 samples over 120 s | `T preflight-soak --window-announced "17:45Z 150min" --allow-agent <this worktree> --out <ev>/preflight/preflight.json`, **exit 2: P6 FAIL**, P1-P5 and P7 PASS. P3 measured PASS: one ACTIVE row, this worktree, allowed. P6 detail `remote scratch stack not up: rpgs-gameserver missing; rpgs-gateway missing`, measured `found: false` for both |
| P6 diagnosis | 18:02Z-18:04:01Z | read-only. `docker ps` by compose labels returns one ID each; `stack_uptime` (rpg-factory `4f42c023` `testlab/lab/runner.py`) runs `docker inspect --format '...{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}...' 2>/dev/null; true`, which on the VM's Docker server 29.10.1 (API 1.57, installed 2026-12-08, daemon up since then) fails for containers without a healthcheck: `template parsing error: template: :1:68: executing "" at <.State.Health>: map has no entry for key "Health"`. No row parsed, so both read as missing. With `{{with .State.Health}}` the same fields read `running`, StartedAt 17:49:36Z / 17:49:34Z, `none`, 0 restarts, so both were up about 13 min (> 600 s). The same format is in `f96b28fe`, whose P6 PASSED in attempt 3 with `health: none`; why it fails now is not established (`vm/p6-diagnosis.txt`) |
| decision | 18:04Z | task lead: section 3 and 9.8.0, a P6 FAIL stops the run and no guard is worked around (as attempt 1's P3 defect). BLOCKED at step 1; teardown |
| 2-5b | | not run; no run id |
| 6 teardown | 18:04:48Z-18:05:25Z | VM sampler stopped and its files copied (last row 18:03:54Z); `T stack down` 18:04:48Z-18:04:55Z exit 0, 0 `rpgs-*` and 0 `rpg-mmo-scratch` containers; VM clone and sampler files removed; hold cleared 18:05:08Z, both paths absent; UDP 9300 rule revoked 18:05:25Z (0 `temp-g3-owner-ws` left); workstation samplers stopped by PID 18:05:25Z (0 left). TCP 22 rule left to the run lead (message `msg_be54b57d8e7a`) |
| filed | 18:07Z | rpg-factory #181 (P6 docker template defect) |

## Findings

1. **BLOCKED at preflight P6, harness defect.** See the P6 diagnosis row. P6 fails closed on every external
   `preflight-soak` and every `--require-clean-host` run on this stack host until rpg-factory #181 is fixed.
2. **Pre-registration timing.** 9.8.0 text says "about 17:55Z"; it was committed at about 17:48Z, before the
   hold and the preflight. The commit is the record.
3. **Not tested in this attempt:** the PR #180 fixes (#177 S04 grading, #178 trace fetch, #179 trace store).
   No scenario ran.
4. **Readings while held (attribution context only):** workstation CPU, LAN ping and VM samplers in `host/` and
   `vm/` of the results directory; window 17:48:41Z-18:05:25Z (about 17 min). Budget 0 USD.
