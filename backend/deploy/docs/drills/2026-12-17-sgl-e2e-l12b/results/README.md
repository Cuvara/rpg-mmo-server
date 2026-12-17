# L12b operator-fallback run, 2026-12-17: filtered raw output

Raw output of the L12b operator-fallback recapture on the cloud test VM. The plan is
[`../../2026-12-17-sgl-e2e-l12b.md`](../../2026-12-17-sgl-e2e-l12b.md); this directory does
not change it. The run lead approved the fallback in message `msg_d99073ebeafc`
("operator: yes"). The Hub leg stayed BLOCKED and was not attempted.

Filtering: tenant credentials appear only as `<redacted>`, `[REDACTED]` or `<random>`.
No token, key value or operator address is in these files. Peer addresses in server
log lines are replaced by `<addr>`. The VM address appears only in the two public
sslip.io status URLs that the plan names.

All times are UTC on 2026-12-17.

## Files

| File | Run id or phase |
|---|---|
| `00-hold-baseline.txt` | Deploy hold, CD and runner state, SSH rule state, untouched stacks before |
| `01-f-build.txt` | `l12b-20261217-f-build-r1`: SGL ids, local probe and smoketest builds, VM clones, image builds, build-cache cleanup |
| `02-f-start.txt` | `l12b-20261217-f-start-r1`: provision, env change, `probe-tls.sh` diff, start with `--build-plugin` |
| `03-control-r1.txt` | `l12b-20261217-control-r1` |
| `04-f-deploy-r1.txt` | `l12b-20261217-f-deploy-r1` |
| `05-probe-new-r1.txt` | `l12b-20261217-probe-new-r1` |
| `06-probe-old-sgl-r1.txt` | `l12b-20261217-probe-old-sgl-r1` |
| `07-f-rollback-r1.txt` | `l12b-20261217-f-rollback-r1`, plus `tenant.sh history` |
| `08-probe-base-r1.txt` | `l12b-20261217-probe-base-r1` |
| `09-probe-cust-refused-r1.txt` | `l12b-20261217-probe-cust-refused-r1` |
| `10-cleanup.txt` | Stop, deprovision, purge, image and file removal, untouched stacks after, hold clear, SSH rule state after |

## Inputs

| Item | Value |
|---|---|
| Engine base | VM checkout `~/rpg-mmo-server` at `0cc600286d1d88340589077d4d04967736d3b2b3`, an ancestor of `develop` `15fb2e1d`. It is not the L12 base `c65c1820`. Reason: `tenant/purge-tenant.sh`, which the plan's cleanup uses, does not exist at `c65c1820`. `Shared.GameLogic` is identical between `c65c1820`, `0cc60028` and `15fb2e1d`. `backend/deploy/tenant`, `gameserver-dotnet`, `smoketest` and `shared` are identical between `0cc60028` and `15fb2e1d` |
| Customer SGL | `Cuvara/sgl-customer-l12-test` rule commit `8ba9a1de2dd3b62aea6ef6682be5f20d4eb289be`. `git archive` tarball sha256 `2517a86f2743928c3ff40ecc9b75fc981b738c5fb9b7bcadc98f74973ba46a0d`. `GameContent` is identical to `backend/content` (`diff -r` empty). In the `cust` clone, only 3 files differ from the engine: `Systems/CombatLogic.cs`, `GoldenVectors/combat.json` and `SglIdentity.cs` |
| `repo` check (read-only) | Repository present. Rule commit present. `combat.json` case `damage_l12_player_vs_scaffold_enemy` has `expectedDamage` 16 |
| SGL ids (recomputed: `sgl-identity.py --print` and `--check`, both exit 0) | Base `sgl1-sha256:76940bea4dde2f61688823d5b1fa0333d298b3364f786f425eb87de757f896b5`. Customer `sgl1-sha256:302db719c11090bfee0a15c54ed224ea1a24c1e7f726527bf2ed7936255e832e`. Both match the L12 ids and the server start logs |
| Probe | `l12bprobe.go.txt` sha256 (LF) `93a652f4113d9cf639051b482c54fe0dde076008449d45ac10b51065a27b0fab`, which matches `../README.md`. Built from a temporary copy `backend/smoketest/cmd/l12bprobe/main.go`, deleted afterwards (worktree clean). `GOOS=linux GOARCH=amd64 CGO_ENABLED=0`, go1.27.0. Binary sha256 `7ac0ec1dced037c31c3abfa31ea44f30598b664977438eb417f7c37f68d77a9a`. `go vet` exit 0 |
| Smoketest | `backend/smoketest/cmd/smoketest`, built locally for linux/amd64. sha256 `0d4805b0156ea7486de84e0b12d054cecd19a316cfc5a6516642f3a69da8ff54`. Passed to the deploy as `TENANT_SMOKETEST_BIN`, so no Go toolchain was installed on the VM |

## Results against the plan (section 4, operator fallback)

| Run id | Start to end | Result | Plan pass rule |
|---|---|---|---|
| `f-build-r1` | `l12b-base` 00:14:52.332Z to 00:14:53.199Z (0.87 s, cached), image `sha256:105cccb54145b4be3d5af91c22a191b1acca109d2ee332be1d6807f854787ce1`. `l12b-cust` 00:14:53.246Z to 00:19:10.159Z (256.9 s, NativeAOT), image `sha256:2d447e79d3a810850472c0507ac8889b3f82fc222eb63373b28605912773f487` | Both built, rc 0 | PASS |
| `f-start-r1` | Provision 00:20:31Z (end). Start 00:21:14.088Z to 00:22:34.528Z (80.4 s, includes the Nakama plugin build through `--build-plugin`) | Server log 00:22:33.446Z: SGL identity `76940bea…`. Log 00:22:33.480Z: "Sealed session: REQUIRED" | PASS |
| `control-r1` | 00:22:49.185Z to 00:22:51.317Z | `L12B_DAMAGE_DEALT [8 8 8 8]`, `L12B_UNRESOLVED_SOURCE 0`, `L12B_SELF_HANDLE_CHANGES 1` (0 to 1, first keyframe). Targets: `[enemy-15  enemy-16 ]`, so 2 of 4 targets are empty (see finding 1) | Damage and unresolved: PASS. Targets: see finding 1 |
| `f-deploy-r1` | 00:23:21.510Z to 00:23:28.623Z (7.113 s), rc 0 | "APPLIED: gameserver-dotnet live on rpg-mmo/gameserver-dotnet:l12b-cust". Health attempt 1 ok. SMOKE=PASS over TLS with sealed session, `server_identity_verified=true` | PASS |
| `probe-new-r1` | 00:23:40.240Z to 00:23:42.416Z | Join ok. Server `sgl_id` is the customer id. `L12B_DAMAGE_DEALT [16 16 16 16]`, `L12B_UNRESOLVED_SOURCE 0`. `L12B_SELF_HANDLE_CHANGES 2` (0 to 7 at tick 833 and 7 to 13 at tick 897, both keyframes). The events after tick 897 resolve source handle 13 to the player's id, so attribution held across the change. `L12B_TARGETS [   ]`: all 4 targets are empty (finding 1) | Damage, join, unresolved and handle changes: PASS. Targets: see finding 1 |
| `probe-old-sgl-r1` | 00:23:44.588Z to 00:23:44.610Z | `ok=false error="sgl_version_mismatch"`, server `sgl_id` is the customer id, rc 3. Server WARN "Handshake … refused: client runs SGL …76940bea…, this server runs …302db719…" | PASS |
| `f-rollback-r1` | 00:23:58.805Z to 00:24:06.438Z (7.633 s), rc 0 | "APPLIED: … live on rpg-mmo/gameserver-dotnet:l12b-base". Container image `sha256:105cccb5…`. Server log: base SGL id | PASS |
| `probe-base-r1` | 00:24:11.256Z to 00:24:13.030Z | Join ok. Server `sgl_id` is the base id. `[8 8 8 8]`, unresolved 0. Self-handle changes 2 (0 to 9 and 9 to 16 at tick 505, a keyframe). Targets `[enemy-9  enemy-10 ]`, 2 of 4 empty | Damage and unresolved: PASS. Targets: see finding 1 |
| `probe-cust-refused-r1` | 00:24:15.093Z to 00:24:15.114Z | `ok=false error="sgl_version_mismatch"`, server `sgl_id` is the base id, rc 3. Server WARN shows the reverse refusal | PASS |

In every probe run, every resolved target of a player event was an enemy id, never the
player's id. No probe run had an unresolved source.

Tenant release history (`tenant.sh history l12btest`):

```
2026-12-17T00:23:28Z l12btest l12b-base -> l12b-cust live "healthy and smoke passed"
2026-12-17T00:24:06Z l12btest l12b-cust -> l12b-base live "healthy and smoke passed"
```

## Deploy sub-phase timings (from the per-line timestamps of `deploy.sh`)

| Phase | `f-deploy-r1` (base to cust) | `f-rollback-r1` (cust to base) |
|---|---|---|
| Wrapper start to first tenant line | 00:23:21.510Z to 00:23:22.131Z, 0.62 s | 00:23:58.805Z to 00:23:59.460Z, 0.66 s |
| Preflight and image inspect (first line to the stop command) | 22.131 to 23.281, 1.15 s | 59.460 to 00.493, 1.03 s |
| Graceful stop (stop command to "Stopped") | 23.281 to 25.793, 2.51 s | 00.493 to 03.178, 2.69 s |
| Env swap ("Env:" line) | 25.797 | 03.188 |
| `up -d --no-deps` (command to "Started") | 25.845 to 26.387, 0.54 s | 03.318 to 04.287, 0.97 s |
| Health (first check command to "attempt 1 … ok") | 26.897 to 27.254, 0.36 s, 1 attempt | 04.979 to 05.279, 0.30 s, 1 attempt |
| Smoketest (command to `SMOKE=PASS`) | 27.256 to 28.606, 1.35 s; `gameserver_join` 1.13 s | 05.282 to 06.433, 1.15 s |
| Verdict line `APPLIED` | 28.616 | 06.435 |
| Whole wrapper | 7.113 s | 7.633 s |

Other timings:

- Stop: 00:24:28.707Z to 00:24:32.659Z.
- Deprovision: 00:24:32.661Z to 00:24:33.004Z.
- Purge attempt 1: 00:24:41.698Z to 00:24:41.953Z, rc 1.
- Purge attempt 2: 00:24:58.920Z to 00:24:59.856Z, rc 0.

## Deviations from the plan and from L12

1. **SSH rule: none added, none revoked.** The operator's /32 was already allowed on
   port 22 by a pre-existing rule, `sgr-028d17415c169a76d` ("temp-run-lead-2026-12-15").
   This drill did not create that rule. AWS refuses a second rule with the same CIDR in
   the same group, so the plan's L12b-named temporary rule could not be added. The
   existing rule was left unchanged because it is not this drill's to revoke. As a
   result, the plan's check "SSH from the operator host times out" was NOT_RUN. The
   three port-22 rules were the same before and after the drill.
2. **Hold contention.** The first hold attempt at 00:11:31Z found the hold held by
   `disk-hygiene-lead` (task `s6-d-vm-disk-hygiene`). Nothing was changed on the VM.
   The drill waited until both hold paths were absent (00:13:48Z) and took the hold
   at 00:14:03.815Z. The hold was cleared at 00:26:33.544Z, and both paths were then
   absent. No CD job was unfinished at the hold or at the clear.
3. **Tenant TLS on, probe wrapper `probe-tls.sh`.** At `0cc60028`, `provision` turns on
   TLS by default: Nakama uses https and the gateway hop uses TLS. L12 ran with
   neither. The committed `probe.sh` passes no TLS flags. A VM-only copy,
   `probe-tls.sh`, was used. It changes only the Nakama URL to `https://` and adds
   `-gateway-tls-cert` and `-nakama-tls-cert` with the tenant's public certificate.
   The diff is in `02-f-start.txt`. The probe's existing pinned-certificate code was
   used, and the probe source did not change. The gateway hop therefore ran over TLS
   with a pinned self-signed certificate. That is not real CA-backed TLS, and it does
   not close rpg-mmo-server#564.
4. **No Go toolchain on the VM.** `deploy-tenant.sh` now accepts `TENANT_SMOKETEST_BIN`.
   A locally built smoketest binary was exported for both deploys, and `deploy.sh` was
   run unchanged.
5. **Nakama plugin** was built through the product path
   `tenant.sh start --build-plugin --apply`, not by hand as in L12 (#562).
6. **Purge backup root.** With the default `/var/backups/rpg-mmo-tenants` (not
   writable by `ubuntu`), `purge --apply` failed with "Cannot create backup root for
   run lock" before it removed anything. The second attempt set
   `TENANT_BACKUP_ROOT=$HOME/l12b-drill/backups`, the same workaround as the 2026-12-15
   purge drill, and succeeded. Purge proof: waiver
   `l12b-20261217-test-tenant-no-customer-data` (synthetic test data only).
7. **Disk pressure.** Before the drill the root filesystem had 2.5 GB free (92%). The
   customer NativeAOT build left 529 MB free (99%). The build-cache records created
   inside the hold window were pruned by id only, at 00:19:38Z to 00:20:15Z, and
   again at cleanup. Two records remain, about 257 MB of layers pulled for
   `heroiclabs/nakama-pluginbuilder:3.40.0`, because that image holds them. After
   cleanup the filesystem had 2.2 GB free (93%).

## Findings

1. **A killing blow's damage event carries `target=0` on interned (Protobuf)
   connections.** On every hit that killed its target (2 of 4 in the control and
   `probe-base` runs, 4 of 4 in `probe-new`, where 16 damage kills a 16 HP enemy in one
   hit), the raw target handle was 0, so the probe could not resolve a target id.
   Cause in the server: `GameServer/Snapshot/SnapshotDeltaState.cs` lines 1042 and
   1069 report a participant as 0 when its key is no longer in the connection's
   `_lastSent`. A target that dies in the same tick is already gone from that set,
   although the client saw it in the previous snapshot. As a result, the plan's rule
   "each target an enemy id" can be checked only for non-lethal hits. On those hits it
   held in every run. The source attribution, which is the probe fix under test, is
   not affected. Whether this is a product defect or intended AOI behaviour is for
   the server owner to decide. Product code was not changed.
2. **The default purge backup root is not writable by the operator user.** Deviation 6.
   This was already recorded in the 2026-12-15 purge drill.
3. **A stale temporary SSH rule is still open:** `sgr-028d17415c169a76d`
   "temp-run-lead-2026-12-15", plus an undescribed rule, `sgr-07950d58ac2b509ce`, on
   port 22 of `sg-028ae3cac9bf9e296`. Their owners should review them.

## Cleanup

- Tenant `l12btest` was stopped, deprovisioned and purged: 3 named volumes removed,
  and the retired env, retired TLS directory, registry row and watch target removed.
  Release history is retained by design, inside the deleted clone. Afterwards 0
  containers, 0 networks and 0 volumes remained for `rpg-t-l12btest`, and no Docker
  object name contained `l12btest`.
- Images `l12b-base` and `l12b-cust` were removed. `~/l12b-drill` was removed: clones,
  probe, smoketest, tarball, wrappers and the drill backup root.
  `/opt/rpg-mmo-tenants/l12btest` was never created.
- Untouched stacks: the same 28 containers (`rpg-mmo-meta`, `rpg-mmo-test-cloud`,
  `studio-hub`) before and after, with identical ids, start times, images and restart
  counts. Both URLs returned `200` before and after. `rpg-tc-gameserver` and
  `rpg-tc-gateway` had restarted at 00:09Z, before this drill's hold.
