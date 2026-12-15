# Tenant public endpoint drill, 2026-12-15

Live acceptance passed at committed HEAD
`23b601a649b08023da6d7605629cbf2e46640cc2`. The throwaway tenant was `tep1215`,
compose project `rpg-t-tep1215`, port block **20000–20017**. The operator machine
ran the external probes on Windows; the target was the authorized AWS test VM.
Target identifiers and addresses below and in the evidence use placeholders.

The later changes in commits `93cb28cf` and `b3d4e899`, plus this fix round, were not live-tested; they have offline regression coverage only, and this fix round awaits the separate verification session.

Read first: [the previous tenant deploy drill](2026-12-15-tenant-deploy.md),
[TENANTS.md](../TENANTS.md), backend `NETWORKING.md`, hosting-platform backlog
row 2.6 and mapping gaps 10/11. No test suite was run. The new tenant used the
default required sealed transport, Protobuf encoding and both tenant certificate
pins. The VM's existing checkout was not changed.

## Expected observations and results

| Check | Expected | Result and observed evidence |
|---|---|---|
| Public host in env | Operator host and game UDP address persisted | PASS: runner asserts `GAMESERVER_PUBLIC_ADDR=<vm-public-host>:20002` in the rewritten env and transfers it to the VM |
| Firewall apply | Exactly indices 0/2/8, single ports, operator IPv4 /32 | PASS: 3 additions; TCP 20000, UDP 20002, TCP 20008; all prior rules unchanged |
| Status JSON | Public host and all three endpoint objects | PASS: gateway TCP 20000, game UDP 20002, Nakama HTTPS 20008 |
| Outside gateway | TCP connects and pinned TLS auth succeeds | PASS: TCP connect plus `gateway_auth` smoke |
| Outside Nakama | HTTPS answers and pinned auth works | PASS: healthcheck HTTP 200, body `{}`; pinned smoke health/auth/RPC pass |
| Outside game UDP | Authenticated sealed KCP replies | PASS: 16 snapshots, 1 keyframe, 15 deltas; sealed join succeeds |
| Nonpublic ports | All 15 unreachable externally | PASS: 15/15 TCP timeouts and 15/15 UDP no-reply timeouts |
| Deprovision firewall | Exactly the same three rules revoked | PASS: 3 revoke commands; complete rule snapshot exactly equals baseline, 11 rules before/after including egress |
| Tenant resources | No tenant container, volume, network or image tag remains | PASS after explicit anonymous-volume cleanup; 0/0/0 filtered resources, drill image removed |
| Existing resources | Baseline containers, volumes, networks unchanged | PASS: exact equality for 28 containers, 34 volumes and 12 networks |
| Private artifacts | Drill checkout, tenant state and local private copy removed | PASS: VM finalizer and local audit confirm removal |

The smoke summary is **7 PASS, 0 FAIL, 3 SKIP**. Skipped checks are the three
database persistence checks because `GAME_DB_URL` was deliberately absent.
`gameserver_join` reports `sealed=true`, `identity_checked=true`,
`key_hop_authenticated=true`, `server_identity_verified=true` and
`binding_verified=false`; no stronger binding or persistence claim is made.
See [outside-smoke.log](2026-12-15-tenant-endpoint/outside-smoke.log).

Status reported `state=partial`: six services were running, the completed
`postgres-game-roles` one-shot had exited, and Nakama's container health was
still `starting` immediately after restart. External HTTPS and sealed gameplay
subsequently succeeded. Endpoint JSON was correct; this drill does not redefine
the status aggregation policy.

## Port-by-port outside observations

These probes ran while the three temporary ingress rules were present, from the
operator machine, with a three-second socket timeout. TCP checked the entire
block, including TCP on the UDP-only game port. UDP checked all 15 nonpublic
indices. UDP silence alone cannot distinguish filtering from a non-listening
service; the exact security-group diff independently confirms no rule permits
these ports. The game port has positive reply proof from the sealed smoketest.

| Index | Port | Service | Outside TCP | Outside UDP |
|---|---|---|---|---|
| 0 | 20000 | gateway | connected; pinned auth PASS | N/A, TCP service |
| 1 | 20001 | gateway metrics | timeout | timeout/no reply |
| 2 | 20002 | game | timeout | sealed KCP PASS, 16 snapshots |
| 3 | 20003 | game metrics | timeout | timeout/no reply |
| 4 | 20004 | Postgres | timeout | timeout/no reply |
| 5 | 20005 | game Postgres | timeout | timeout/no reply |
| 6 | 20006 | Redis | timeout | timeout/no reply |
| 7 | 20007 | Nakama gRPC | timeout | timeout/no reply |
| 8 | 20008 | Nakama HTTPS | connected; HTTP 200 | N/A, TCP service |
| 9 | 20009 | Nakama console | timeout | timeout/no reply |
| 10 | 20010 | Nakama metrics | timeout | timeout/no reply |
| 11 | 20011 | Grafana | timeout | timeout/no reply |
| 12 | 20012 | Prometheus | timeout | timeout/no reply |
| 13 | 20013 | OTLP gRPC | timeout | timeout/no reply |
| 14 | 20014 | OTLP HTTP | timeout | timeout/no reply |
| 15 | 20015 | Loki | timeout | timeout/no reply |
| 16 | 20016 | MinIO | timeout | timeout/no reply |
| 17 | 20017 | MinIO console | timeout | timeout/no reply |

Raw sanitized observations: [TCP](2026-12-15-tenant-endpoint/outside-tcp.json),
[UDP](2026-12-15-tenant-endpoint/outside-udp.json),
[Nakama](2026-12-15-tenant-endpoint/outside-nakama.json),
[status](2026-12-15-tenant-endpoint/vm-status.log).
Monitoring/storage profiles were not started; their unreachable allocated ports
are not evidence that those services were listening behind the firewall.

## Commands and execution split

[run.py](2026-12-15-tenant-endpoint/run.py) is the operator runner;
[vm.py](2026-12-15-tenant-endpoint/vm.py) handles the scoped VM phases.
[phases.json](2026-12-15-tenant-endpoint/phases.json) records exact command
arguments, UTC start times, durations and exit codes. Main phases ran from
02:09 to 02:11 UTC on December 15. Scripts accept the target only through runtime
environment. AWS credentials were never copied to the VM or written into evidence.

Operator preparation, with target placeholders:

```powershell
$env:RPG_FACTORY_WORKSPACE = 'C:/Workspaces/UnityIndie'
$env:DRILL_HOST = '<vm-public-host>'
$env:DRILL_REGION = '<region>'
$env:DRILL_SSH_KEY = '<operator-home>/.ssh/oracle_a1'
aws ec2 describe-instances --region <region> --filters Name=ip-address,Values=<vm-public-host> --output json
python run.py
```

The actual Python interpreter was the installed Python 3.14 executable, not the
Windows Store `python3` alias. The runner discovers `<instance-id>` and its one
`<security-group-id>` with the operator AWS CLI, obtains `<operator-cidr>` as the
operator public IPv4 `/32`, and snapshots all security-group rules. The VM's role
returned `UnauthorizedOperation` for an authorize-ingress **dry run**, so all
actual firewall mutations ran on the operator machine with its existing credentials.
No SSH rule was changed.

The fresh checkout uses `git archive HEAD`, transferred with SSH stdin to the new
`<vm-home>/tep1215-drill/source` directory. The archive is also extracted in a
private local temporary directory so the **same committed scripts** execute the
firewall leg. Only the throwaway tenant's env and registry are copied privately.
No env contents are printed. `TENANT_FIREWALL_SG_ID`,
`TENANT_FIREWALL_REGION` and `TENANT_FIREWALL_CIDR` exist only in child environments.

VM lifecycle commands, from the archived `backend/deploy`:

```bash
bash tenant/tenant.sh provision tep1215 --tls-host <vm-public-host> --apply
# Build archived backend with its HEAD revision into the unique drill tag:
docker build -f deploy/docker/Dockerfile.gameserver-dotnet --build-arg GIT_REVISION=23b601a649b08023da6d7605629cbf2e46640cc2 --label drill.tenant-endpoint=tep1215 -t rpg-mmo/gameserver-dotnet:tep1215-drill .
# Runner changes only this tenant's GAMESERVER_IMAGE to that tag.
bash tenant/tenant.sh start tep1215 --build-plugin --apply
# After the operator endpoint step and env transfer:
bash tenant/tenant.sh stop tep1215 --apply
bash tenant/tenant.sh start tep1215 --apply
bash tenant/tenant.sh status tep1215 --json
```

The Docker build runs from `backend`, as the helper specifies. Operator-side
endpoint and teardown commands run under Git Bash in the private archived deploy
directory, with the runtime security-group configuration:

```bash
bash tenant/tenant.sh endpoint tep1215 --host <vm-public-host> --apply --firewall aws-sg
bash tenant/tenant.sh deprovision tep1215 --apply --firewall aws-sg
```

The deprovision Docker guard uses a small SSH wrapper that queries the **real VM**
for this tenant's containers. It does not simulate Docker state. Actual containers
are stopped on the VM first. The operator command revokes all three rules and
retires its private copy; VM deprovision then retires the real VM state without
repeating the cloud mutation. This execution split was necessary because the
VM's role cannot modify EC2 rules. The endpoint env rewrite is privately copied
back to the VM before stop/start so the game server advertises the public host.

External probe command (secrets supplied only in the process environment):

```bash
go build -o <private-dir>/smoketest.exe ./cmd/smoketest
SMOKE_SEALED=1 SMOKE_ENCODING=proto <private-dir>/smoketest.exe \
  -nakama-url https://<vm-public-host>:20008 \
  -gateway-addr <vm-public-host>:20000 -map-id map_01 \
  -nakama-tls-cert <private-dir>/tenant.crt \
  -gateway-tls-cert <private-dir>/tenant.crt
```

Both certificate flags pin the tenant certificate. A separate preliminary HTTPS
health probe allowed the self-signed certificate without verification; the full
smoke provides the pinned TLS acceptance. TCP socket commands are implemented in
`run.py`; [udp_scan.py](2026-12-15-tenant-endpoint/udp_scan.py) ran separately with
`DRILL_PORT_BASE=20000` before teardown. Its output has 15 timeout rows.

## Cleanup proof and limitations

[operator-deprovision.log](2026-12-15-tenant-endpoint/operator-deprovision.log)
contains exactly three `revoke-security-group-ingress` commands, for TCP 20000,
UDP 20002 and TCP 20008 with the original source CIDR. The sanitized
[before](2026-12-15-tenant-endpoint/sg-before.log) and
[after](2026-12-15-tenant-endpoint/sg-after.log) rule snapshots match;
[sg-equality.json](2026-12-15-tenant-endpoint/sg-equality.json) records the comparison
performed **before** redaction, including original rule IDs and addresses.
Thus redaction cannot hide a replacement rule. SSH and every pre-existing rule
remained untouched.

Stop removed all tenant containers and networks. Deprovision retained the three
named volumes as designed; the helper explicitly removed those three and the
unique drill image. Its initial global-resource assertion then failed because
two anonymous volumes survived the two tenant starts. All 28 baseline containers
already matched exactly; no baseline volume or network had been removed.
This intermediate harness exit **1** is preserved in `vm-retire.log` and
`result.json`; it is not presented as an endpoint failure.

[finalize.py](2026-12-15-tenant-endpoint/finalize.py) inspected the two additions,
verified anonymous-volume labels, creation timestamps within the two start
phases, no attached containers and absence from the baseline, then removed just
those two volumes. It never pruned globally. See
[anonymous-cleanup.log](2026-12-15-tenant-endpoint/anonymous-cleanup.log).
The final baseline comparison passes exactly for all 28 containers (IDs, images,
states, start times, restart counts), 34 volumes and 12 networks.
[final-cleanup.log](2026-12-15-tenant-endpoint/final-cleanup.log) records these counts
and removal of the resolved drill directory with passwordless sudo. This also
removes the plugin artifact, retired credentials, private certificate/key and
source archive. Existing `studio-hub`, `rpg-mmo-meta` and `rpg-mmo-test-cloud`
resources were unchanged. Anonymous-volume retention is an out-of-scope lifecycle
finding, not a new firewall behavior.

The committed `vm-baseline.log` and `vm-retire.log` summarize the other stacks'
inventory as counts and equality results. The original snapshots were compared during
the live run; their full container, volume and network inventories are not retained here.

Live scope covers one slot, not every possible block. Automated block/allocation
tests remain owned by the verification session. **NOT_RUN:** tenant shell test
suites; the dispatch explicitly prohibits them here. Database persistence,
continuous load, performance and public access from arbitrary source networks
were not tested. Access was intentionally limited to the operator `/32`.

## Artifact verification

[audit.py](2026-12-15-tenant-endpoint/audit.py) runs Python syntax checks, JSON
parsing and secret/identifier scans, then removes only the resolved private
operator directory under the system temp directory. It checks all recorded
secret values against every text artifact without displaying the patterns.
[audit.json](2026-12-15-tenant-endpoint/audit.json) records exact counts and the
`rg --pcre2` command: zero address, EC2/security-group identifier, account-id or
EC2 hostname matches; grep exit **1** means no matches. Long Docker hashes are
excluded from the account-number pattern. No secrets or real target identifiers
are retained in this drill's files. Syntax and JSON checks do not run test suites.

The audit compiled **5 Python files with 0 syntax errors**, parsed **7 JSON
documents** before writing its own result, and scanned **34 text files against
22 secret patterns with 0 matches**. The final JSON parse includes `audit.json`:
**8 documents, 0 parse errors**. `git diff --check` exits **0**.
