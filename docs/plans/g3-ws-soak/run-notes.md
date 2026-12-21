# g3-ws-soak: attempt 3 run notes (task lead)

Plan `s6-h4-g3-owner-ws-soak`, task `g3-ws-soak`, Orca Run `run_8243d53b7abb`.
Record: `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md` (sections 1-8 unchanged).
Results directory: `backend/loadtest/results/2026-12-21-g3-owc3-89d83ad/`.

## Written before the preflight (pre-run statements)

These notes were committed before step 1 (preflight). They change nothing in the pass rules,
the expected values or the attribution table of the record.

1. **Revisions.** Server `rpg-mmo-server` develop `89d83ad6` (fresh clone on the VM, scratch
   stack, `REDIS_PORT 7399`); the local `server_repo` for `--expect-server-sha` is a shallow clone
   of develop at the same commit. Testlab: rpg-factory `main` at `f96b28fe` (git checkout; contains
   PR #175 `adbe3130` and PR #176). Player: CUVARA_TESTLAB Windows build of client `f3cf87fc`
   (`client_dirty: true`, as record section 4 states).
2. **Step 0a load condition.** Record section 9.4 item 3 found the "1-min load below 1.5 for 5 min"
   condition not reachable on the VM. For attempt 3 the condition is read and reported, but it does
   not hold the start; VM load is judged with the base record 4.2 bucket flags (steal >= 2 %,
   foreign containers >= 50 % of one vCPU, 1-min load >= 2.0), which localise a gap and do not grade.
3. **Temporary TCP 22 rule (deviation from record 2f).** The owner's public IPv4 changed since the
   last SSH rule was written, so SSH to the VM timed out. The run lead authorised a temporary
   inbound TCP 22 rule for the owner /32 with description `temp-g3-owner-ws-ssh`, revoked at
   teardown with the UDP 9300 rule. The address is not written anywhere.
4. **Deploy hold** at the `DEPLOY_HOLD_FILE` path, `expires=2026-12-21T13:30:00Z`; rewritten with a
   new expiry if the window slips (base record 4.1 step 3).
5. **GO.** Preflight starts only after the run lead's GO (AnyDesk stopped by the owner, other agents
   idle). If a guard fails, the order stops and the attempt is recorded BLOCKED with the failing
   guard; no guard is edited, skipped or relaxed.

## Step log

| Step | UTC | Result |
|---|---|---|
| prep: TCP 22 rule | 08:02:55Z | added (`temp-g3-owner-ws-ssh`) |
| 0a deploy hold | 08:03:33Z | set and read back; no earlier hold; legacy path absent; 0 runner workers; last `cd.yml` run 05:19Z completed; 1-min load 0.94 |
| 0b clone, VM sampler | 08:03Z | clone `89d83ad6`; VM sampler started |
| 0c UDP 9300 rule | 08:03:51Z | added (`temp-g3-owner-ws`) |
| 0d `T stack up --build-server` | 08:04:01Z-08:04:41Z | exit 0, health ok, game server revision label `89d83ad6`; workstation samplers started 08:05Z |
| GO | 08:08Z | run lead GO: window `08:09Z 150min`; AnyDesk stopped by the run lead with the owner's authorisation at about 08:07Z (by PID, `ad.trace` untouched); other agents idle |
| 1 preflight | 08:15:20Z, 24 samples over 120 s | **P1-P7 all PASS**, exit 0. P1 0 backends; P2 AnyDesk PASS; P3 **measured** PASS: the only ACTIVE agent was this worktree (`--allow-agent`, allowed), 2 067 rows SETTLED; P4 PASS; P5 PASS; P6 PASS (`rpgs-gameserver`, `rpgs-gateway` up >= 600 s); P7 PASS. `paths.ad_trace` not null |
| 2a `T run S01 --keep-stack` | 08:18:52Z-08:20:51Z | `20261221T081852Z-S01-kmom` **PASS** (13 pass, 0 fail, 0 inconclusive, 2 info); all 3 clients in world after 15.5 s; G5 quiet (`paths.ad_trace` not null in `host/guard-summary.json`) |
| 2b `T run S01 --snapshot-trace --keep-stack` | 08:21:08Z-08:23:04Z | `20261221T082108Z-S01-b98m` **INCONCLUSIVE** (exit 2; 12 pass, 1 inconclusive `provenance`, 2 info). Cause: the harness fetches the trace with `docker cp`, which cannot read the game server's tmpfs `/tmp`; the files existed (911 lines in the main CSV, read with `docker exec cat`) |
| 3 `T run S04 --keep-stack` x3 | 08:24:57Z-08:31:44Z | `20261221T082457Z-S04-agxo` **PASS** (14 pass); `20261221T082714Z-S04-xivm` **FAIL** (13 pass, 1 fail: `combat` enemies_damaged 1 < 3); `20261221T082929Z-S04-11st` **FAIL** (13 pass, 1 fail: `combat` enemies_damaged 2 < 3). Record section 4 stop rule: the order stops |
| decision | about 08:32Z | run lead: decision (1), no post-hoc amendment of the stop rule; record BLOCKED at step 3; tear down |
| 4, 5b | | not run |
| 6 teardown | 08:32:37Z-08:33:24Z | VM sampler stopped 08:32:37Z and its files copied; `T stack down` 08:32:48Z-08:32:55Z exit 0, 0 `rpgs-*` containers; VM clone and sampler files removed; hold cleared 08:33:05Z, both paths absent; UDP 9300 rule revoked 08:33:18Z (0 `temp-g3-owner-ws` left); TCP 22 rule revoked 08:33:21Z (0 `temp-g3-owner-ws-ssh` left); workstation samplers stopped by PID 08:33:24Z |

## Findings (for the record write-up)

1. **S04 combat 2 of 3 FAIL.** Per run: casts 143 / 143 / 143; enemies_damaged 3 / 1 / 2 (want >= 3);
   enemies_damaged_then_gone 2 / 1 / 1; status_attack_kills_delta 5 / 5 / 6. Every other check passed and
   no host-guard event fired. Reading, **not proven**: the server kills 5-6 enemies per run, so casts
   reach and damage enemies; the check counts enemies it sees damaged in `/debug/entities` sampled at
   5 Hz, and an enemy killed between two samples is never seen damaged; on this WAN path the check
   under-counts. Filed as rpg-factory #177.
2. **Traced runs cannot pass on this stack.** `docker cp` cannot read tmpfs (rpg-factory #178). Size: on
   b98m, 94 711 + 86 937 + 5 909 bytes over world ticks 1993-3269 (1 276 ticks, 21.3 s at 60 Hz), so
   4.45 + 4.08 + 0.28 = 8.8 KB/s for 3 clients; one hour is about 32 MB against a 16 MiB tmpfs, full at
   about 30 min; `CsvTraceWriter` then drops rows and the server keeps running (rpg-factory #179). Before
   the S04 result the run lead had chosen to run S09 without `--snapshot-trace` under a pre-S09
   amendment; that amendment was never written because S04 stopped the order first.
3. **Readings while held (attribution context only).** Workstation total CPU mean 20.4 %, max 64.7 %
   (338 samples, 08:05Z-08:33Z, includes the player runs); LAN-gateway ping 1 693 replies, max 38 ms,
   0 timeouts; VM 33 rows 08:03Z-08:31Z, 1-min load 0.98-2.50, steal max 0.02 %, foreign containers max
   38.15 % of one vCPU summed, 0 runner workers.
4. **Budget.** 0 USD. Workstation and VM held 08:02:55Z-08:33:24Z (about 31 min).
5. **Evidence copy.** Run directories copied scrubbed into `runs/`; files above 500 KB gzipped after
   scrubbing (so the run manifests' hashes no longer match those files); screenshots (`shots/*.png`,
   22 MB) and the AnyDesk `ad-trace-excerpt.txt` not committed (size; third-party log content);
   preflight P3 keeps only non-SETTLED rows (`settled_rows_omitted`).
