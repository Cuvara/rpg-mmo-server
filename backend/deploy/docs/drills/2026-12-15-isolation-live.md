# Live tenant isolation drill, 2026-12-15

## 1. Plan and expected values (written before measurement)

Plan `s4-d-isolation-live`, task `isolation-live`, live-run subtask. Owner approval
H-S4-1 permits the AWS work. The shared `rpg-test` VM is not changed.
Input revision: `3d8f2f5190879c6bccc74137ff112bcc4c6faf43`, plus the uncommitted
`tests/isolation/` changes recorded below. A `git archive` of HEAD supplies the
backend; the edited harness and offline test overlay it before upload.

Dedicated host: Ubuntu 24.04, AMI `ami-02929a2256f3ab695`, `ap-southeast-2`,
`m7i-flex.large` (2 vCPU, 8 GiB), the source VM's subnet and existing key pair.
30 GiB gp3 root volume, DeleteOnTermination, IMDSv2 required. Instance and volume
tags: `Name=rpg-mmo-isolation-live`, `purpose=s4-d-isolation-live`. A new security
group permits only 22/tcp from the operator `/32`; all probes use loopback.
Build gateway and game-server images locally, then build the Nakama plugin.

Tenants `isoa` (stressed) and `isob` (measured) use default TLS and pilot/default
resource limits. Provision adds `GAMESERVER_SEALED=require` before start. Both
tenants use these realtime limits, copied from `.env.example`:

| Service | CPU key = limit | Memory key = limit |
|---|---|---|
| postgres | POSTGRES_META_CPU_LIMIT=1.0 | POSTGRES_META_MEM_LIMIT=512M |
| postgres-game | POSTGRES_GAME_CPU_LIMIT=1.0 | POSTGRES_GAME_MEM_LIMIT=512M |
| postgres-game-roles (one-shot) | POSTGRES_GAME_ROLES_CPU_LIMIT=0.25 | POSTGRES_GAME_ROLES_MEM_LIMIT=128M |
| nakama | NAKAMA_CPU_LIMIT=1.0 | NAKAMA_MEM_LIMIT=1G |
| redis | REDIS_CPU_LIMIT=0.5 | REDIS_MEM_LIMIT=256M |
| gateway | GATEWAY_CPU_LIMIT=0.5 | GATEWAY_MEM_LIMIT=128M |
| gameserver-dotnet | GAMESERVER_CPU_LIMIT=1.0 | GAMESERVER_MEM_LIMIT=256M |

Memory sum including both one-shots: 2,816 MiB per tenant, 5,632 MiB (5.5 GiB)
for both, below 8 GiB host RAM. The harness's additional memory generator is
capped at 256 MiB. This is a limit sum, not a host reservation.
The running OS reported 7,776 MiB RAM, still above the sum. Per-tenant CPU caps
sum to 5.25 vCPU including the one-shot (10.5 for both) on two shared vCPUs;
these are ceilings, not reservations.

Control arm: B's baseline with A idle. Default duration 30 s per phase, 20 probes
per measurement. Before any measurement, fix tolerance at 20% and floor at 10 ms,
as proposed in `TENANT-ISOLATION.md`:

| Metric | Expected / judging rule |
|---|---|
| tick rate | at least baseline x 0.8 |
| tick p50 and p99 | at most max(baseline x 1.2, baseline + 10 ms) |
| RTT median and p95 | same latency bound; timed TCP connect from host to B's published gateway, including process overhead |
| Postgres/Redis median and p95 | same latency bound |
| failed probes, restart count | no increase from baseline |
| OOM-killed containers | zero |
| B game-server running | one |
| CPU and memory percent per B container | INFO, as in the harness; resource usage has no acceptance bound |
| cross-tenant probes | A's Redis control reachable; every B target refused by name and every network IP |

Tick p50/p99 use the same pair of histogram scrapes and report bucket upper
bounds. RTT covers loopback TCP setup, not WAN/player/gameplay latency. Missing
values are NOT_MEASURED, never PASS. Thresholds remain provisional; this single
idle-B run cannot establish production capacity or a tenants-per-host promise.

| Requested stress | Harness phase | Coverage limits |
|---|---|---|
| CPU | cpu (A game-server quota), also capped clients | quota contention; no uncapped whole-host saturation |
| memory | memory (256 MiB cgroup) | generator OOM, not host OOM or A service memory exhaustion |
| disk | pgbench (16 clients, scale 5) | Postgres I/O; no raw disk/fsync storm or I/O isolation guarantee |
| network | connections (TCP gateway + UDP game packets), redis | capped local traffic; no WAN/NIC saturation or bandwidth shaping proof |
| crash | kill | SIGKILL A's game server only |

Cleanup on success or failure: remove stress containers, stop both tenants,
compose down with volumes, deprovision both, terminate this instance, delete its
security group. Verify no live instances or volumes tagged with this purpose and
`InvalidGroup.NotFound` for the security group. No AMIs or snapshots are created.

## 2. Results

Run `iso-live-20261215-r3`, 2026-12-15 UTC, instance `i-054541bfd868824be`,
`m7i-flex.large`, dedicated security group `sg-05f2415d81548c20a`. The instance
was Ubuntu 24.04 in `ap-southeast-2b`; the evidence deliberately omits its public
address. Input harness SHA-256 on the VM matched the local edited files. The first
measurement attempt (`iso-live-20261215`) completed with an invalid zero-Hz
control: the game server's first `/status` reporting interval had not elapsed.
Its diagnostic evidence is retained in `2026-12-15-isolation-live/r1/`. A second
attempt with a valid control completed with FAIL, building the plugin before the
harness rather than through tenant start; it is retained in `.../r2/`. The final attempt below included
the readiness fix and is the result used for this record.

Baseline B: tick rate 59.984 Hz, tick p50 0.500 ms, tick p99 0.500 ms; Postgres
63.047/86.706 ms median/p95; Redis 60.831/72.580 ms; gateway TCP RTT
2.839/3.078 ms. Failed probes 0, restarts 0, OOM containers 0, game server up 1.

| Phase | Tick rate Hz | Tick p50/p99 ms | Postgres med/p95 ms | Redis med/p95 ms | RTT med/p95 ms | Verdict |
|---|---:|---:|---:|---:|---:|---|
| cpu | 60.017 | 0.500 / 0.500 | 89.374 / 143.164 | 79.434 / 82.832 | 3.777 / 3.932 | FAIL (PG median+p95, Redis median) |
| memory | 60.027 | 0.500 / 0.500 | 64.379 / 65.477 | 62.115 / 78.891 | 2.867 / 2.988 | PASS |
| connections | 60.029 | 0.500 / 0.500 | 64.355 / 66.103 | 60.739 / 78.198 | 2.853 / 3.056 | PASS |
| pgbench | 60.015 | 0.500 / 0.500 | 96.215 / 104.463 | 94.903 / 135.749 | 4.236 / 7.983 | FAIL (PG median+p95, Redis median+p95) |
| redis | 60.014 | 0.500 / 0.500 | 81.767 / 89.516 | 85.768 / 128.308 | 2.990 / 5.932 | FAIL (PG median, Redis median+p95) |
| kill | 60.016 | 0.500 / 0.500 | 62.501 / 74.604 | 65.846 / 80.966 | 2.909 / 5.206 | PASS |

All six phases had zero failed probes, zero B restarts, zero B OOM-killed
containers, and B remained up. Every cross-tenant target (B Postgres, game
Postgres, Redis, gateway, gameserver metrics and Nakama, by service name and all
reported IPs) was REFUSED; the A Redis control probe was reachable. The run is
**FAIL** under the fixed 20% plus 10 ms thresholds because CPU, pgbench and Redis
load moved B's database probe latency outside those provisional limits. Tick and
gateway RTT metrics passed throughout. The result measures increased end-to-end
probe latency under A's load; it does not separate probe overhead from latency
inside B's services (attribution below), or establish a tenant density or
production availability guarantee. The full per-metric limits, verdicts and
baseline/stressed numbers are in [report.md](2026-12-15-isolation-live/report.md)
and [report.tsv](2026-12-15-isolation-live/report.tsv); raw measurements and the
paired histogram scrapes are alongside them. Final latency bounds (ms): tick
p50/p99 10.500 each, PG median/p95 75.656/104.047, Redis median/p95
72.997/87.096, RTT median/p95 12.839/13.078. Tick rate must be at least 47.987 Hz.

| Phase | Gameserver CPU% / memory% | Game Postgres CPU% / memory% | Redis CPU% / memory% | Verdict |
|---|---:|---:|---:|---|
| baseline | 0.82 / 6.77 | 4.99 / 5.37 | 0.45 / 1.66 | control |
| cpu | 0.50 / 6.88 | 0.02 / 5.62 | 4.30 / 1.57 | INFO |
| memory | 0.79 / 7.02 | 0.02 / 5.71 | 0.47 / 1.66 | INFO |
| connections | 0.75 / 7.16 | 0.02 / 5.72 | 4.40 / 1.66 | INFO |
| pgbench | 0.86 / 7.32 | 0.00 / 5.72 | 0.47 / 1.47 | INFO |
| redis | 0.76 / 7.47 | 0.00 / 5.72 | 0.52 / 1.56 | INFO |
| kill | 0.82 / 7.60 | 0.00 / 5.72 | 0.46 / 1.57 | INFO |

These are single `docker stats --no-stream` samples, CPU as Docker reports it
(100% is one CPU), and memory as percent of each container's limit. Other B
services' usage is NOT_MEASURED. CPU/memory usage has no pass/fail bound in the
harness; it is INFO as declared before measurement.

### Attribution of the 10 latency FAILs

The evidence points mostly to probe-path overhead from `docker exec` on a
contended host. Each database sample times a fresh `docker exec` and client
process, including the Docker daemon/containerd/runc path, before a trivial
Postgres `select 1` or Redis `PING`. Even with A idle, these probes take about
60 ms (Postgres median 63.047 ms, Redis median 60.831 ms), consistent with
startup overhead dominating such small operations. The run did not measure
server-side query time, so sub-millisecond execution of these trivial commands
is an expectation, not a measured result of this drill.

B's game Postgres CPU was only 0.02%, 0.00% and 0.00% in the `cpu`, `pgbench`
and `redis` phases. Those single `docker stats` samples suggest an idle service;
they cannot exclude short stalls or I/O waits. Postgres and Redis probe medians
rose together in every FAIL phase, including when A stressed only its Redis
or only its Postgres. That common-cause pattern is consistent with the shared
exec/process-start path competing for host CPU, rather than demonstrating a
service-specific database bottleneck. It does not prove that disk or database
contention was absent.

B's realtime probe path also saw smaller changes: gateway RTT median rose from
2.839 ms to 3.777 ms under CPU stress (+0.938 ms) and to 4.236 ms under pgbench
(+1.397 ms); pgbench RTT p95 was 7.983 ms against baseline 3.078 ms. These changes
are consistent with some host contention reaching that path, but remained inside
the fixed bounds. Tick rate, tick p50/p99 and gateway RTT passed in all phases.
RTT times loopback TCP connection setup and process overhead, not player latency.

**Verdict stays FAIL, and condition 9 stays OPEN.** Probe-path overhead is the
leading explanation, but no in-container service-latency measurement or exec-only
control was collected. The FAILs cannot be fully attributed, and some portion
may be real latency B's services would see. The harness path to closing condition
9 remains incomplete; an explicit owner decision D3 (tenant count and acceptance
of ADR 0001 trigger 5) remains the alternative. No acceptance of D3 is inferred.

Proposed next run, with thresholds fixed before measurement and A-idle baseline:

1. Time repeated probes inside B's containers, using one long-running probe per
   container rather than a fresh `docker exec` per sample (for example, a
   persistent `psql` session with `\timing` and repeated queries, and
   `redis-cli --latency`). This separates service-path latency from exec startup.
2. Collect timed `docker exec <B-container> true` controls for both database
   containers at baseline and in every stress phase to isolate the exec/process
   overhead from database/client work.
3. Optionally repeat with tighter CPU and/or explicit I/O limits on A, stating
   those limits beforehand; compare both service and exec-control measurements.

No follow-up run has been performed by this documentation update. The 80 metric
PASS, 10 metric FAIL, 16 probe PASS and zero NOT_MEASURED counts remain unchanged.

| Probe target | By name | By each network IP | Verdict |
|---|---|---|---|
| A Redis control | reachable | not applicable | OK |
| B Postgres :5432 | refused | 1/1 refused | PASS |
| B game Postgres :5432 | refused | 2/2 refused | PASS |
| B Redis :6379 | refused | 2/2 refused | PASS |
| B gateway :8000 | refused | 1/1 refused | PASS |
| B gameserver :9101 | refused | 2/2 refused | PASS |
| B Nakama :7350 | refused | 2/2 refused | PASS |

Six names and ten IP targets passed. The default network is the only probe
origin; the compose file now also has game-data and edge networks. Paths from
those other A networks remain unmeasured even though every B IP is targeted.

Known deviations: Docker was started manually with `dockerd -H unix:///var/run/docker.sock`
after the Ubuntu package's socket activation failed; this did not alter the
compose stack. The run built gateway, gameserver and Nakama plugin images locally;
gateway and gameserver images were not pulled; supporting images were pulled.
The archive has no `.git`, so raw reports show `git SHA: unknown`; section 1
records the input revision and the matching harness hashes are below. Numeric
addresses in retained evidence were replaced consistently with
`<network-address-<hash>>`, preserving distinct probe targets. The host name is
the instance id. Harness source and all retained reports contain
no operator address, key path, secret, account id or public host IP.
An initial setup attempt before the retained measurement runs stopped on an
unset state-directory override in the new sealed-mode code. It made no
measurements; the provisioned tenant was deprovisioned before retry, the code
was fixed to use the resolved state directory, and offline coverage is green.
The diagnostic first measurement pass skipped preflight; both later passes
ran the normal preflight successfully. Local shell calls initially installed
Ubuntu's Docker packages, then replaced them with the official packages before
any image build or measurement. Socket-activation startup failed after the
replacement, so only the dedicated host's daemon was started directly.

Cleanup completed after evidence capture: both tenants stopped, compose `down
--volumes` completed, tenant state deprovisioned, the dedicated instance
terminated, and its security group deleted. AWS tag queries returned zero
instances and zero volumes with `purpose=s4-d-isolation-live`; querying the
deleted group returned `InvalidGroup.NotFound`.

| Cleanup item | Verified result (UTC) |
|---|---|
| isoa and isob stop, compose down with volumes, deprovision | Completed 04:39:19; 0 containers, 0 volumes, 0 registry rows |
| Instance `i-054541bfd868824be` | Termination waiter completed; 0 live tagged instances |
| Tagged EBS volumes | 0 |
| Group `sg-05f2415d81548c20a` | Deleted; `InvalidGroup.NotFound` verified |
| Shared source VM | No SSH, stack or security-group changes |

## 3. Commands

All addresses, key files and operator details below are placeholders. AWS commands
ran from the owner PC. `<dst>` is this dedicated instance; no command SSHed to the
shared source VM. The source instance was read through the AWS metadata API only.

```bash
aws ec2 describe-instances --region ap-southeast-2 --instance-ids <source-instance> \
  --query 'Reservations[0].Instances[0].{Subnet:SubnetId,Vpc:VpcId,Key:KeyName,Image:ImageId}'
aws ec2 create-security-group --region ap-southeast-2 \
  --group-name rpg-mmo-isolation-live-sg-20261215 --vpc-id <vpc> \
  --description 'Dedicated isolation drill SSH only' \
  --tag-specifications 'ResourceType=security-group,Tags=[{Key=Name,Value=rpg-mmo-isolation-live},{Key=purpose,Value=s4-d-isolation-live}]'
aws ec2 authorize-security-group-ingress --region ap-southeast-2 --group-id <sg> \
  --protocol tcp --port 22 --cidr <op>/32
aws ec2 run-instances --region ap-southeast-2 --image-id ami-02929a2256f3ab695 \
  --instance-type m7i-flex.large --key-name <key-pair> --subnet-id <subnet> \
  --security-group-ids <sg> --associate-public-ip-address \
  --block-device-mappings 'DeviceName=/dev/sda1,Ebs={VolumeSize=30,VolumeType=gp3,DeleteOnTermination=true}' \
  --metadata-options HttpTokens=required,HttpPutResponseHopLimit=2 \
  --tag-specifications 'ResourceType=instance,Tags=[{Key=Name,Value=rpg-mmo-isolation-live},{Key=purpose,Value=s4-d-isolation-live}]' \
  'ResourceType=volume,Tags=[{Key=Name,Value=rpg-mmo-isolation-live},{Key=purpose,Value=s4-d-isolation-live}]'
git archive --format=tar.gz --prefix=repo/ -o <archive> HEAD backend
scp -i <key> <archive> ubuntu@<dst>:/tmp/repo.tar.gz
scp -i <key> backend/deploy/tests/isolation/*.sh ubuntu@<dst>:/tmp/
ssh -i <key> ubuntu@<dst>
# VM:
mkdir -p ~/repo
tar xzf /tmp/repo.tar.gz -C ~/repo --strip-components=1
cp /tmp/*.sh ~/repo/backend/deploy/tests/isolation/
sudo hostnamectl set-hostname <instance-id>
sudo sysctl -w net.core.rmem_max=7500000 net.core.wmem_max=7500000
sudo apt-get update -qq
sudo apt-get install -y -qq git curl jq netcat-openbsd postgresql-client redis-tools
# Initial install was corrected before building anything:
sudo apt-get install -y -qq docker.io docker-compose-v2
sudo apt-get remove -y -qq docker.io docker-compose-v2 containerd runc
# Docker's official apt repository (RUNBOOK-CLOUD-VM section 2):
sudo install -m 0755 -d /etc/apt/keyrings
sudo curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
sudo chmod a+r /etc/apt/keyrings/docker.asc
printf 'deb [arch=amd64 signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu noble stable\n' | sudo tee /etc/apt/sources.list.d/docker.list
sudo apt-get update -qq
sudo apt-get install -y -qq docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
sudo usermod -aG docker ubuntu
# Reconnect for group membership; see installation deviation below.
sudo rm -f /var/run/docker.sock # no containers existed yet
sudo nohup dockerd -H unix:///var/run/docker.sock --containerd=/run/containerd/containerd.sock > /tmp/dockerd.log 2>&1 &
cd ~/repo/backend
docker build -f deploy/docker/Dockerfile.gateway --build-arg GIT_REVISION=<sha> -t rpg-mmo/gateway:dev .
docker build -f deploy/docker/Dockerfile.gameserver-dotnet --build-arg GIT_REVISION=<sha> -t rpg-mmo/gameserver-dotnet:dev .
cd deploy
DOCKER_BUILDKIT=1 docker build -f nakama-plugin.Dockerfile --build-arg NAKAMA_VERSION=3.40.0 --target export --output type=local,dest=modules ..
bash tests/isolation/noisy-neighbour.sh --apply --scratch-host-ack \
  --tenant-a isoa --tenant-b isob --run-id <run-id> \
  --out docs/drills/2026-12-15-isolation-live --duration 30 --samples 20
# Internally, after successful provision, before start:
printf 'GAMESERVER_SEALED=require\n' >> tenant/state/env/<tenant>.env
bash tenant/tenant.sh start <tenant> --build-plugin --apply
# Each retry used clean tenant state, after this teardown of both ids:
for t in isoa isob; do
  bash tenant/tenant.sh stop "$t" --apply
  docker compose -p "rpg-t-$t" -f docker-compose.yml -f docker-compose.tls.yml \
    --env-file "tenant/state/env/$t.env" --profile realtime down --volumes
  bash tenant/tenant.sh deprovision "$t" --apply
done
# PC, offline checks under WSL (RPG_FACTORY_WORKSPACE supplied):
RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie bash backend/deploy/tests/isolation/noisy_neighbour_test.sh
RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie bash backend/deploy/tests/isolation/isolation_test.sh
bash -n backend/deploy/tests/isolation/noisy-neighbour.sh
bash -n backend/deploy/tests/isolation/noisy_neighbour_test.sh
bash -n backend/deploy/tests/isolation/isolation-check.sh
bash -n backend/deploy/tests/isolation/isolation_test.sh
git diff --check
# PC, after collecting sanitized evidence and tearing down both tenants:
aws ec2 terminate-instances --region ap-southeast-2 --instance-ids <instance-id>
aws ec2 wait instance-terminated --region ap-southeast-2 --instance-ids <instance-id>
aws ec2 delete-security-group --region ap-southeast-2 --group-id <sg>
aws ec2 describe-instances --region ap-southeast-2 \
  --filters Name=tag:purpose,Values=s4-d-isolation-live Name=instance-state-name,Values=pending,running,stopping,stopped,shutting-down
aws ec2 describe-volumes --region ap-southeast-2 --filters Name=tag:purpose,Values=s4-d-isolation-live
aws ec2 describe-security-groups --region ap-southeast-2 --group-ids <sg>
```

## 4. Verification and harness changes

| Check | Result |
|---|---|
| `noisy_neighbour_test.sh` | 49 cases, 49 passed, 0 failed |
| `isolation_test.sh` | 70 cases, 70 passed, 0 failed (includes nested noisy-neighbour suite) |
| `bash -n` on four edited shell files | 4 passed, 0 failed |
| `git diff --check` | PASS |

The harness now records tick p50 from the same histogram window as p99, gateway TCP connect RTT median/p95, and rejects a zero-Hz startup interval as a baseline. It sets `GAMESERVER_SEALED=require` after provision and starts tenants with `--build-plugin`. The static checker now scopes host namespace and bind checks to the realtime tenant profile, with regression coverage for active host namespaces. Offline Docker shims accept plugin builds and isolate watcher output in their temporary directory.

Final report totals are 80 metric PASS, 10 metric FAIL, 36 resource INFO, 16 probe PASS, and zero NOT_MEASURED. B had no connected players; tick p50/p99 stayed in the first 0.5 ms bucket. Database probes include Docker exec/process overhead. The memory phase OOM-kills only its 256 MiB generator; pgbench mixes CPU and disk. Host published ports, full NIC saturation, shared kernel/daemon failure, host OOM, and loaded-player RTT remain unmeasured.

SHA-256 of the live-run snapshot (before the review fixes below): `noisy-neighbour.sh` `30f798a0e96c2b379dc1cb364f4f26bf1f7becf53d6bee90e63a979c2713a70b`; `isolation-check.sh` `76d5965ebfa5a76a2e5c9faa038d7160f144b900f21c52871ec3afea5ee6c5b8`.

### Post-run review fixes, 2026-12-15

The dry-run plan now prints the conditional sealed-setting append using the same command builder as `--apply`, followed by both `--build-plugin` starts in execution order. A new offline regression case checks that the printed setup commands can be replayed with a state path containing spaces, append only once and preserve an existing sealed setting. Documentation now states the static check's realtime service scope and its unsupported indentless YAML block lists; readiness S6 opens with the measured evidence. These changes do not alter the recorded measurements or the live-run snapshot hashes above. The verification counts in the table are from before these review fixes; the fix worker runs syntax checks only, and the verify session owns the updated test-suite results.

Fix-worker checks with `RPG_FACTORY_WORKSPACE=C:/Workspaces/UnityIndie`: `bash -n` on `noisy-neighbour.sh`, `noisy_neighbour_test.sh` and `isolation-check.sh`: 3 passed, 0 failed; `git diff --check`: 1 passed, 0 failed. `bash backend/deploy/tests/isolation/noisy_neighbour_test.sh` and `bash backend/deploy/tests/isolation/isolation_test.sh`: NOT_RUN, because the fix-round spec reserves test-suite execution for the verify session. No new VM run was required for these review fixes; the original live FAIL and cleanup evidence remain unchanged.

The subsequent attribution update changes four Markdown files only (this record, `TENANT-ISOLATION.md`, `READINESS-REVIEW.md` and `CHANGELOG.md`); no shell syntax check applies to that update. `git diff --check`: 1 passed, 0 failed. Both test suites and a new VM run remain NOT_RUN for this documentation-only follow-up; the verify session owns suite execution.
