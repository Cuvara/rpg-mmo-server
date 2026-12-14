# Tenant deploy path drill, 2026-12-15: fresh checkout, plugin, deploy and rollback

Target: AWS EC2 test VM `16.178.84.194`, instance `i-0e0b34428ab071e3c`,
`ap-southeast-2`; throwaway tenant `tdp1215`, compose project `rpg-t-tdp1215`.
Branch: `fix/tenant/deploy-path-tenant-deploy-path`, archived HEAD
`fcbd8ee4c50fe54dacd5d6cb3c371760fbe08f64`, including fixes `fcbb74b2` (#561)
and `8ff364c4` (#562), plus the tenant documentation commit `fcbd8ee4`.

The date in the filename is the operator's local date (UTC+7). All phase timestamps
in this record and its evidence are UTC on **2026-12-14**. The drill uses a new
`~/tdp-drill/rpg-mmo-server` directory populated by `git archive`; it never changes
the VM's existing `~/rpg-mmo-server` checkout.

The dispatch explicitly authorizes this live drill. `studio-hub`, `rpg-mmo-meta`
and `rpg-mmo-test-cloud` (`rpg-tc-*`) are outside its mutation scope. No registry
push or GitHub write is part of the drill. SSH worked through the existing rules;
no SSH rule was added.

## Expected observations

The executable assertions in [run.py](2026-12-15-tenant-deploy/run.py) encode these
expectations before invoking each phase:

| Check | Expected |
|---|---|
| Fresh archive | No `modules/nakama.so`, no tenant containers, no drill image tags |
| Provision | Exit 0, missing-plugin warning, no containers started |
| Start without plugin | Exit 1, explicit plugin refusal, 0 tenant containers |
| Start with `--build-plugin` | Plugin built without make; tenant starts |
| Initial smoke | `gateway_token_rpc` passes; `SMOKE=PASS` |
| Deploy and operator rollback | Distinct image IDs; health and smoke pass twice; two `live` history rows |
| Operator shell | All three credential variables absent; deploy reads the tenant file |
| Output secrets | 0 raw-output matches; grep finds none, positive control finds one |
| Cleanup | Volumes retained by stop/deprovision, then throwaway volumes purged; no tenant resources remain |
| Existing stacks | Container IDs, images, states, start times and restart counts unchanged |

## Results

The #561/#562 operator path completed successfully. These are observed live drill
results, not an offline suite verdict. Full command outputs and timestamps are in
[the evidence directory](2026-12-15-tenant-deploy/phases.jsonl).

| Check | Result | Evidence |
|---|---|---|
| Provision warning | PASS | Exit 0; missing `nakama.so` warning with concrete Docker build command |
| Start refuses without plugin | PASS | Exit 1 in 0.017 s; `Nakama plugin required; no containers started`; filtered container count 0 |
| `--build-plugin` start | PASS | Exit 0 in 11.569 s; plugin 19,227,272 bytes; six long-lived services running, one-shot DB provisioner exited 0 |
| Initial smoke / `gateway_token` | PASS | 7 passed, 0 failed, 3 skipped; RPC registered and sealed join succeeded |
| Deploy `tdp-base` to `tdp-new` | PASS | Exit 0 in 5.622 s; health on first attempt; smoke 7 passed, 0 failed, 3 skipped; `live` history row |
| Operator rollback to `tdp-base` | PASS | Exit 0 in 5.492 s; health on first attempt; smoke 7 passed, 0 failed, 3 skipped; second `live` row |
| Credentials absent from operator environment | PASS | All three removed before both deploys; script supplies tenant credentials to child smoke |
| No secret values in output | PASS | 0 raw-output matches; grep over three logs exits 1; positive control exits 0 |
| Volume retention then throwaway purge | PASS | Stop/deprovision retain all three volumes; explicit removal deletes those three only |
| Cleanup | PASS | 0 tenant containers, volumes, networks and image tags; drill directory and external evidence archive removed |
| Existing stacks | PASS | All 28 baseline containers unchanged, including 25 running and three completed one-shot containers |

The tenant used slot 0, port block 20000-20017; gateway 20000/tcp, game server
20002/udp, metrics 20003/tcp, Nakama HTTPS 20008/tcp. Default per-tenant TLS stayed
enabled. All three smokes used both certificate pins and sealed Protobuf/KCP.
`gameserver_join` reported 15 snapshots, `sealed=true`,
`identity_checked=true`, `key_hop_authenticated=true` and
`server_identity_verified=true` each time; `binding_verified=false` is retained
as reported. This drill makes no stronger binding claim.

The seven smoke passes per run were `nakama_health`, `device_auth`,
`gateway_token_rpc`, `gateway_auth`, `gameserver_join`, `nakama_account` and
`nakama_profile`. The three skips were `gamestate_migrations`,
`gamestate_player_row` and `gamestate_reload`: `GAME_DB_URL` was deliberately not
supplied to smoke. Total across the three runs: **21 passes, 0 failures, 9 skips**.
Database persistence is not verified by this drill.

Docker image IDs (Docker 29.10.1's image store reports these manifest-list IDs):

| Local tag | Image ID |
|---|---|
| `rpg-mmo/gameserver-dotnet:tdp-base` | `sha256:175ff681a8d3e5f534c996937e63bb317efe5f98bd64c63ea6fd1fe1a303f942` |
| `rpg-mmo/gameserver-dotnet:tdp-new` | `sha256:9e962c881eff0ff2a8392ecc42e6e763ba46de0654fc81a91a2c8d08c0fe8c40` |

Both image revision labels equal the archived SHA. Their binary/content inputs are
identical; only `drill.tenant-deploy=base|new` differs. The distinct IDs force the
deploy script to perform a swap. This validates deployment mechanics and credentials,
without claiming a gameplay change.

History, copied verbatim from [rollback-history.log](2026-12-15-tenant-deploy/rollback-history.log):

```text
time\ttenant\tfrom_image\tto_image\tresult\treason
2026-12-14T17:10:32Z\ttdp1215\trpg-mmo/gameserver-dotnet:tdp-base\trpg-mmo/gameserver-dotnet:tdp-new\tlive\thealthy and smoke passed
2026-12-14T17:10:38Z\ttdp1215\trpg-mmo/gameserver-dotnet:tdp-new\trpg-mmo/gameserver-dotnet:tdp-base\tlive\thealthy and smoke passed
```

Tabs are rendered as `\t` above for readability. Rollback is the documented
operator operation `deploy --image <previous>`, since no `rollback` verb exists.

## Timings

All times below are UTC on December 14; durations use a monotonic clock.

| Phase | Start to end | Seconds |
|---|---|---:|
| Provision | 17:05:59.293 to 17:06:01.028 | 1.735 |
| Plugin refusal | 17:06:01.079 to 17:06:01.096 | 0.017 |
| Base image build | 17:06:12.174 to 17:09:11.358 | 179.184 |
| New image build, cached | 17:09:11.359 to 17:09:12.199 | 0.841 |
| Go download | 17:06:14.000 to 17:06:14.880 | 0.880 |
| Smoketest compile | 17:06:16.948 to 17:07:25.224 | 68.276 |
| Build-plugin plus start | 17:09:50.976 to 17:10:02.545 | 11.569 |
| Initial smoke | 17:10:25.589 to 17:10:26.872 | 1.282 |
| Deploy including health/smoke | 17:10:26.924 to 17:10:32.546 | 5.622 |
| Rollback including health/smoke | 17:10:32.606 to 17:10:38.098 | 5.492 |
| Stop | 17:10:54.776 to 17:10:57.609 | 2.833 |
| Deprovision | 17:10:57.609 to 17:10:57.687 | 0.078 |
| Throwaway volume/image removal | 17:10:57.702 to 17:10:57.800 | 0.098 wall interval |
| Final directory purge and recheck | 17:13:00.676 to 17:13:01.206 | 0.530 wall interval |

Health and smoke sub-phases inside deploy are **NOT_MEASURED separately**: the
product script prints first-attempt health success and inner smoke timings, but
does not timestamp their boundaries. Build cache and dependency downloads affect
these measurements; they are not capacity or latency benchmarks.

## Commands and setup

Read first: [the L12 drill](2026-12-14-sgl-e2e-l12.md),
[RUNBOOK-CLOUD-VM.md](../RUNBOOK-CLOUD-VM.md), [TENANTS.md](../TENANTS.md) and issues
#561/#562 (read-only `gh issue view 561 --json number,title,body` and the same for
562). No test suites run in this implementation session; the task's verification
session owns them.

Local PowerShell preparation and transfer (the source SHA was resolved once):

```powershell
ssh -i C:/Users/duycu/.ssh/oracle_a1 -o BatchMode=yes ubuntu@16.178.84.194 'date -u'
aws ec2 describe-instances --region ap-southeast-2 --filters Name=ip-address,Values=16.178.84.194 `
  --query 'Reservations[].Instances[].{Id:InstanceId,State:State.Name,Key:KeyName,Groups:SecurityGroups[].GroupId}' --output json
aws ec2 describe-security-group-rules --region ap-southeast-2 `
  --filters Name=group-id,Values=sg-028ae3cac9bf9e296 `
  --query 'SecurityGroupRules[?FromPort==`22`].{Id:SecurityGroupRuleId,Description:Description,From:FromPort,To:ToPort}' --output json
$tdpSha=(git rev-parse HEAD).Trim()
git archive --format=tar.gz -o "$env:TEMP/tdp-drill-source.tar.gz" $tdpSha
[System.IO.File]::WriteAllText("$env:TEMP/tdp-drill-head.sha", "$tdpSha`n", [System.Text.UTF8Encoding]::new($false))
ssh -i C:/Users/duycu/.ssh/oracle_a1 -o BatchMode=yes ubuntu@16.178.84.194 `
  'umask 077; test ! -e ~/tdp-drill && mkdir -p ~/tdp-drill/rpg-mmo-server'
scp -i C:/Users/duycu/.ssh/oracle_a1 "$env:TEMP/tdp-drill-source.tar.gz" ubuntu@16.178.84.194:tdp-drill/source.tar.gz
scp -i C:/Users/duycu/.ssh/oracle_a1 "$env:TEMP/tdp-drill-head.sha" ubuntu@16.178.84.194:tdp-drill/head.sha
scp -i C:/Users/duycu/.ssh/oracle_a1 backend/deploy/docs/drills/2026-12-15-tenant-deploy/run.py ubuntu@16.178.84.194:tdp-drill/run.py
```

The transferred source archive has SHA-256
`580fc984aff5545e0c657d6ecef2909519cf611cbf1b4f9b35f109bee08d4feb`
on both machines (`Get-FileHash -Algorithm SHA256` / `sha256sum`). The archive has
no `.git` directory or ignored build artifacts. Initial default-key SSH failed
with `Permission denied (publickey)`; specifying the documented `oracle_a1` key
succeeded. No new credential or security-group access was needed.

VM commands are run through the same SSH identity. The runner preserves each
subprocess's command, UTC start/end, duration, exit and secret-match names in
`phases.jsonl`, with a separate output log per command. It checks raw subprocess
output for secret values before saving or printing it; any match aborts the
phase and is replaced in stored output. Secret values are never command arguments
or evidence. The private tenant file is parsed as data, never sourced.

```bash
tar -xzf ~/tdp-drill/source.tar.gz -C ~/tdp-drill/rpg-mmo-server
python3 ~/tdp-drill/run.py baseline
python3 ~/tdp-drill/run.py provision
python3 ~/tdp-drill/run.py refuse
python3 ~/tdp-drill/run.py images
python3 ~/tdp-drill/run.py toolchain
```

`images` and `toolchain` ran concurrently. `images` builds the same checkout twice
with distinct image labels, ensuring distinct IDs and a real image swap:

```bash
cd ~/tdp-drill/rpg-mmo-server/backend
docker build -f deploy/docker/Dockerfile.gameserver-dotnet \
  --build-arg GIT_REVISION=fcbd8ee4c50fe54dacd5d6cb3c371760fbe08f64 \
  --label drill.tenant-deploy=base -t rpg-mmo/gameserver-dotnet:tdp-base .
docker build -f deploy/docker/Dockerfile.gameserver-dotnet \
  --build-arg GIT_REVISION=fcbd8ee4c50fe54dacd5d6cb3c371760fbe08f64 \
  --label drill.tenant-deploy=new -t rpg-mmo/gameserver-dotnet:tdp-new .
```

The runner replaces the existing `GAMESERVER_IMAGE` key with `tdp-base` and sets
`GAMESERVER_SEALED=require` in this throwaway tenant's env file without displaying
it. It makes no changes to committed code or to another tenant.

`toolchain` downloads Go 1.26.0 into `~/tdp-drill/go`, checks the official download
metadata against SHA-256
`aac1b08a0fb0c4e0a7c1555beb7b59180b05dfc5a3d62e40e9de90cd42f88235`,
then builds the archive's smoketest on the VM:

```bash
curl -fLsS https://go.dev/dl/go1.26.0.linux-amd64.tar.gz -o ~/tdp-drill/go1.26.0.linux-amd64.tar.gz
tar -xzf ~/tdp-drill/go1.26.0.linux-amd64.tar.gz -C ~/tdp-drill
cd ~/tdp-drill/rpg-mmo-server/backend/smoketest
GOPATH=~/tdp-drill/gopath GOCACHE=~/tdp-drill/gocache PATH=~/tdp-drill/go/bin:$PATH \
  ~/tdp-drill/go/bin/go build -o ~/tdp-drill/smoketest ./cmd/smoketest
```

The Go binary is placed on PATH for its build only. Deploy and rollback use
`TENANT_SMOKETEST_BIN=~/tdp-drill/smoketest` with Go absent from the operator PATH.

## Start, deploy, rollback and secret audit commands

The remaining runner phases were invoked in this order:

```bash
python3 ~/tdp-drill/run.py start
python3 ~/tdp-drill/run.py smoke
python3 ~/tdp-drill/run.py deploy
python3 ~/tdp-drill/run.py rollback
python3 ~/tdp-drill/run.py audit
python3 ~/tdp-drill/run.py cleanup
```

Their tenant commands, run from `backend/deploy`, were:

```bash
./tenant/tenant.sh provision tdp1215 --apply
./tenant/tenant.sh start tdp1215 --apply                 # expected refusal, exit 1
./tenant/tenant.sh start tdp1215 --build-plugin --apply  # explicit build, then start
unset JWT_SECRET NAKAMA_SERVER_KEY TRANSPORT_KEY
TENANT_SMOKETEST_BIN=/home/ubuntu/tdp-drill/smoketest \
  ./tenant/tenant.sh deploy tdp1215 --image rpg-mmo/gameserver-dotnet:tdp-new --apply
./tenant/tenant.sh history tdp1215
TENANT_SMOKETEST_BIN=/home/ubuntu/tdp-drill/smoketest \
  ./tenant/tenant.sh deploy tdp1215 --image rpg-mmo/gameserver-dotnet:tdp-base --apply
./tenant/tenant.sh history tdp1215
./tenant/tenant.sh stop tdp1215 --apply
./tenant/tenant.sh deprovision tdp1215 --apply
```

`unset` above expresses the runner's actual environment construction: it removes
the keys from `os.environ.copy()` before the child process. Initial smoke supplies
credentials only in the smoke child's environment to verify the tenant before the
deployment run; the operator process never exports them. Deploy output itself prints:

```text
timeout 120 env JWT_SECRET=<redacted> NAKAMA_SERVER_KEY=<redacted> TRANSPORT_KEY=<redacted> SMOKE_SEALED=1 SMOKE_ENCODING=proto /home/ubuntu/tdp-drill/smoketest ...
```

The audit creates a mode-600, temporary pattern file using all three credential
values, invokes `grep -F -q -f <pattern-file> initial-smoke.log deploy.log rollback.log`,
and removes the pattern file in `finally`. Grep exits 1 (no matches). The same grep
receives one credential via stdin as a positive control and exits 0, proving it
can find a real value. Neither values nor matching lines are printed or saved.
The runner also checks raw command output against the live env file before
redaction and fails on any match. See
[secret-audit.json](2026-12-15-tenant-deploy/secret-audit.json).

## Cleanup and isolation

`stop` removed seven drill containers and three networks. `deprovision` printed
`containers and volumes unchanged`, retired the env file and TLS directory, and
removed the registry row. All three tenant volumes still existed at that point,
as required by retention policy. They contained only drill data and were then
explicitly removed:

```bash
docker volume rm rpg-t-tdp1215_postgres-data rpg-t-tdp1215_postgres-game-data rpg-t-tdp1215_redis-data
docker image rm rpg-mmo/gameserver-dotnet:tdp-base rpg-mmo/gameserver-dotnet:tdp-new
docker ps -aq --filter label=com.docker.compose.project=rpg-t-tdp1215
docker volume ls -q --filter label=com.docker.compose.project=rpg-t-tdp1215
docker network ls -q --filter label=com.docker.compose.project=rpg-t-tdp1215
docker image ls --format '{{.Repository}}:{{.Tag}}' --filter 'reference=rpg-mmo/gameserver-dotnet:tdp-*'
```

All four filtered listings were empty. The zero container result has a nonzero
control in [tenant-running.log](2026-12-15-tenant-deploy/tenant-running.log); volume
removal lists all three names and image removal lists both tags/IDs. Evidence was
archived on the VM, copied to the local evidence directory with scp, and extracted.
The final purge removed the VM drill directory (source, plugin, Go, caches,
smoketest, tenant state, retired credentials/certificate and logs) and the external
evidence archive. The first non-root `shutil.rmtree` attempt stopped at a read-only
Go module-cache file (`PermissionError: protogen.go`); no tenant product bug was
involved. The scoped finalizer was retried with passwordless sudo:

```powershell
scp -i C:/Users/duycu/.ssh/oracle_a1 ubuntu@16.178.84.194:tdp-drill-evidence.tar.gz "$env:TEMP/tdp-drill-evidence.tar.gz"
tar -xzf "$env:TEMP/tdp-drill-evidence.tar.gz" -C backend/deploy/docs/drills/2026-12-15-tenant-deploy
scp -i C:/Users/duycu/.ssh/oracle_a1 backend/deploy/docs/drills/2026-12-15-tenant-deploy/finalize.py ubuntu@16.178.84.194:tdp-drill/finalize.py
ssh -i C:/Users/duycu/.ssh/oracle_a1 -o BatchMode=yes ubuntu@16.178.84.194 `
  'sudo -n python3 /home/ubuntu/tdp-drill/finalize.py'
```

The finalizer checks the exact resolved directory `/home/ubuntu/tdp-drill` and
archive path, rejects symlinks, then removes only those paths. It repeats resource
listings and compares all original container IDs, states, start times, restart
counts and image IDs. [final-cleanup.json](2026-12-15-tenant-deploy/final-cleanup.json)
records four zero resource counts and 28 unchanged baseline containers. The
[before](2026-12-15-tenant-deploy/before.json) and
[after](2026-12-15-tenant-deploy/after.json) snapshots include 16 `rpg-mmo-meta`,
seven `rpg-mmo-test-cloud` and five `studio-hub` containers. No command stopped,
restarted or reconfigured those projects, and no existing checkout was modified.

No SSH rule was added or revoked by this drill, so add/revoke times are N/A.
The following pre-existing 22/tcp rules remained at the end, as they did at the
initial query (CIDRs deliberately omitted):

| Rule | Description |
|---|---|
| `sgr-0ffd803087253cfe7` | owner SSH 2026-12-08 (A4 cleanup) |
| `sgr-07950d58ac2b509ce` | no description |
| `sgr-0924fcac3bf4957f6` | monitoring-fixes SSH 2026-12-14 (temp, revoke at end) |

The other drill's temporary rule belongs to its operator; this drill did not
change it. See [ssh-rules-after.json](2026-12-15-tenant-deploy/ssh-rules-after.json).

## Local artifact checks

With `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie`, Python 3.14 compiled
`run.py` and `finalize.py` using `-m py_compile`: **2 files, 0 syntax errors**.
Generated `__pycache__` files were removed. JSON parsing succeeded for **6 JSON
documents and 28 JSONL phase records**; all 28 recorded exits equal their expected
exits (including the expected plugin refusal and grep's no-match exit), with
**0 unexpected exits and 0 recorded secret matches**. Evidence-derived smoke counts
were 7/0/3 passed/failed/skipped in each of the three runs. `git diff --check`
exited 0. These artifact checks do not execute tenant test suites.

## Limitations, deviations and follow-ups

- **NOT_RUN:** `bash backend/deploy/tests/tenant/tenant_test.sh` and
  `bash backend/deploy/tests/tenant/deploy_test.sh`; the implementation dispatch
  explicitly reserves suites for its verification session. Local checks here are
  Python syntax and evidence JSON parsing only.
- **NOT_RUN:** forced failure/automatic rollback and missing-credential negative
  deploy controls; the requested live path is successful deploy plus operator
  rollback. The existing harness covers those other branches in verification.
- Three database persistence checks skipped in every smoke. This drill verifies
  credentials, RPC login, pinned TLS, game join and deployment mechanics, not
  persistence recovery or migration correctness.
- The fresh checkout is a transferred `git archive` of the branch's exact SHA,
  because the VM has no GitHub credentials. No clone, fetch, registry push or
  GitHub write occurred on the VM.
- Two locally built images differ only in their drill label. The second build
  reused cache; no gameplay or compatibility change is claimed.
- Game server build emitted CS0420, CA2014, IL3053 and IL2104 warnings. They did
  not prevent the build and were not investigated or changed in this docs-only
  subtask. Docker build cache is retained; no daemon-wide prune was authorized.
- Factory plugin runtime 1.9.2 reported stale relative to source 1.10.1. The full
  task spec governed this worker; no plugin update or session restart occurred.
- No tenant-script bug was exposed. The task lead still owns verification,
  review, commit/PR and the PR-body closure of #561/#562. No files outside the
  assigned drill paths were edited by this worker; no stage, stash, commit,
  merge or push was performed.
