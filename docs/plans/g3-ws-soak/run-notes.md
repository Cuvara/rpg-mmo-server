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
| 0d `T stack up --build-server` | 08:04:23Z-08:04:41Z | exit 0, health ok, game server revision label `89d83ad6`; workstation samplers started 08:05Z |
