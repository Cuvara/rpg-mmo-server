# Per-tenant restore drill, 2026-12-15: back up a tenant on one host, restore it on another

Plan `s4-d-live-drill`, task `live-drill` (backlog K2 10.6, live part). Procedure under
test: [TENANTS.md, Restore a tenant](../TENANTS.md#restore-a-tenant) through
`tenant/restore-tenant.sh`, fed by a set that `tenant/backup-tenants.sh` writes. The
owner approved AWS work for this sprint (H-S4-1). This drill uses only free-plan or
credit-covered resources. All times are UTC.

## 1. Plan (written before the drill)

### 1.1 State found and target

- Repository `rpg-mmo-server`, branch `docs/deploy/tenant-restore-drill-live-drill`, input
  revision `384d85c9` (merge of #593: `tenant/restore-tenant.sh`, the backup run lock,
  secret-only redaction). The scripts go to each VM as a separate `git archive` snapshot
  under `/home/ubuntu/rsdrill-1215/`. The source VM's `develop` checkout is not changed.
- **Source host**: the cloud test VM `rpg-test` (`i-0e0b34428ab071e3c`, m7i-flex.large,
  `ap-southeast-2`). It also runs the manual stack (`rpg-mmo-meta`, prefix `rpg`), the CD
  stack (`rpg-tc-*`) and `studio-hub-*`. This drill does not touch them. The tenant on this
  host reuses the images that already exist there, so no image is rebuilt or retagged.
- **Restore host**: a new EC2 instance in the same region and subnet, Ubuntu 24.04 (the
  source VM's AMI), free-plan-eligible `c7i-flex.large` (2 vCPU, 4 GiB; fall back to
  `m7i-flex.large` if the first image build is memory killed), 30 GiB gp3 root volume,
  tags `Name=rpg-mmo-tenant-restore-drill` and `purpose=s4-d-live-drill`, the existing
  key pair, and a new security group that allows only 22/tcp from the operator `/32`.
  The smoke test runs on the restore host against loopback, so no game port is opened.
  The instance id is recorded; its address is not.
- **Tenant**: throwaway id `rsdrill`, default TLS, provisioned on both hosts with the same
  id (the id selects the off-host prefix). Ports and compose project can differ per host.
- **Off-host set**: the source VM's existing off-host configuration (bucket, public age
  recipient file, instance role) with the sub-prefix `tenants/rsdrill/` under the existing
  test-cloud prefix, as the 2026-12-14 backup drill did. No new long-lived credential.
- **Restore principal**: the restore host gets the existing off-site instance profile, the
  one the 2026-12-09 drill restored with. If reading the bucket needs an IAM change, the
  drill stops and reports BLOCKED.
- **SSH to the source VM**: an existing temporary `/32` rule of the run lead already admits
  the operator address. This drill uses it and does not add or revoke a rule there.

### 1.2 Data load

The 2026-12-09 drill restored about 85 KB of dumps. This drill loads several MB. Synthetic
rows go straight into the tenant's own databases with SQL (`generate_series`):

| Store | Load | Expected size |
|---|---|---|
| `gamestate.player_states` | 200,000 rows (`user_id` uuid text, map, position, hp) | gamestate dump about 4-8 MB |
| `nakama.users` | 20,000 synthetic users (unique username, `create_time`) plus the system user | meta dump about 3-8 MB with storage |
| `nakama.storage` | 60,000 objects (3 per user), JSON value about 200 B each | (in the meta dump) |
| Redis | 5,000 entries in one non-bootstrap stream `drill:events` plus 2,000 `drill:kv:*` strings | RDB about 0.3-1 MB |

For each table the source records `count(*)` and an md5 over the ordered rows
(`md5(string_agg(t::text, E'\n' ORDER BY <key>))`). Redis records `DBSIZE`, the stream length,
an md5 over the full `XRANGE drill:events - +` output and an md5 over the sorted `drill:kv:*`
key/value pairs. The last-write time is taken right after the final write.

### 1.3 Expected values

| Quantity | Expected | Why |
|---|---|---|
| Plaintext dumps | meta + gamestate + RDB several MB in total, at least 30x the 85 KB of 2026-12-09 | Section 1.2 |
| RPO (last write to set time) | 1-3 min | `backup-tenants.sh --apply --tenant rsdrill` runs right after the load; the set id is the off-site stamp |
| Restore host build (launch to tenant healthy) | 10-20 min | 2026-12-09: 40 s to SSH, 33 s tools, 4 min 36 s first build on 8 GiB; this host has 4 GiB and also builds the Nakama plugin and Go |
| RTO (start of `restore-tenant.sh --apply` to smoke `SMOKE=PASS`) | 1-4 min | Download, verify and decrypt of a few MB, three restores, `postgres-game-roles`, writer restart, then one smoke run (about 10-30 s) |
| Row counts after restore | Equal to the source for every table above | Restore replaces the stores of an empty tenant; the guard refuses a non-empty one |
| md5 per table and Redis checks | Equal to the source | Same |
| Empty-tenant guard | Passes on the freshly started restore-host tenant (system user excluded, registry keys and virgin streams allowed) | `REDIS_DATA_CHECK` and the system-user exclusion |

Pass criteria: smoke `SMOKE=PASS` with `-sealed` against the restored tenant on the restore
host, counts and checksums equal to the source, both host names recorded, RPO and RTO measured.

The smoke run that proves an empty tenant works **before** the restore creates a user and a
player row, which the guard then sees as data. So the pre-restore proof uses the tenant's
health (`tenant.sh status`, healthy data containers), not a full smoke run. The full smoke
runs only after the restore.

Known risks, decided before the run:

- `-sealed` needs `GAMESERVER_SEALED=require` on the game server, and `provision` does not
  write that key (compose defaults it to `off`). The drill adds
  `GAMESERVER_SEALED=require` to the restore-host tenant's env file before `start`, as the
  2026-12-15 tenant-deploy drill did, and records it as a deviation.
- The 2026-12-09 drill saw `gamestate_player_row` fail on `y != 0` because map enemies push
  the smoke player. If that happens, the drill records the failed run, which still counts
  in the RTO, and runs smoke again.

### 1.4 Safety

- Read both deploy-hold paths first and wait while another task holds the VM or a CD run is
  in progress. Take the hold at the configured path (`DEPLOY_HOLD_FILE`,
  `/var/lib/rpg-deploy-control/deploy-hold`) as `owner=s4-d-live-drill`, `task=live-drill`
  with a short `expires`, while changing or timing anything on the source VM; clear it after.
- The operator address is never written to a file, log or commit.
- The age private key exists only on the owner PC. It is copied to the restore host only for
  the restore, to `/dev/shm` with mode 0600, and shredded right after. It is never printed,
  logged or committed. The source VM never holds it.
- The backup run's notifier is replaced with `true` (`TENANT_BACKUP_NOTIFY_CMD`), so the
  drill sends nothing to the shared Alertmanager.
- Kill nothing by image name; close tunnels by PID. Kill only containers this drill started.
- No secrets, account ids, bucket names or IP addresses in this record.

### 1.5 Cleanup

- Stop and deprovision `rsdrill` on both hosts and remove its volumes; remove local dumps,
  the run state and the archive snapshots.
- Shred the age key on the restore host and remove any plaintext work directory.
- Terminate the restore host and delete its security group (no AMI or snapshot).
- Clear the hold. Verify the source VM's manual stack (`stack.sh health` 5/5) and that the
  CD and studio container inventory is unchanged.
- Off-host test objects the instance role cannot delete stay until the bucket lifecycle
  expires them (current objects 35 days, noncurrent versions 7 days).

## 2. Results

All times are UTC on 2026-12-15. Section 1 was written before the first live step.

### 2.1 Hosts

| Role | Name | Instance | Type | Notes |
|---|---|---|---|---|
| Source | `rpg-test` | `i-0e0b34428ab071e3c` | m7i-flex.large (2 vCPU, 8 GiB) | Manual, CD and studio stacks untouched; checkout `384d85c9` with the two pre-existing untracked `.env.bak-*` files |
| Restore | `rpg-mmo-tenant-restore-drill` | `i-026b85e8fa3d9640f` | c7i-flex.large (2 vCPU, 4 GiB), 30 GiB gp3 | Source VM's AMI (Ubuntu 24.04), same subnet, tags `Name=rpg-mmo-tenant-restore-drill`, `purpose=s4-d-live-drill`; security group `sg-0f38714cfacc83d5d` (22/tcp from the operator `/32` only); existing off-site instance profile. **Terminated** after the drill |

The restore host read the bucket with the existing off-site instance profile. No IAM change
was needed.

### 2.2 Data size

| File | Plaintext bytes | Ciphertext bytes |
|---|---:|---:|
| `meta-20261215T022931Z.dump` | 5,493,250 | 5,496,237 |
| `gamestate-20261215T022932Z.dump` | 6,827,029 | 6,830,352 |
| `redis-20261215T022934Z.rdb` | 163,032 | 164,723 |
| `manifest.txt` | - | 609 |
| **Total** | **12,483,311 (11.9 MiB)** | **12,491,921** |

That is about 147 times the 85 KB of the 2026-12-09 drill. The meta and game-state dumps
match the section 1.2 estimate. The RDB is 163 KB, below the 0.3-1 MB estimate, because the
stream payloads compress well in RDB.

### 2.3 Timeline

| Time | Host | Step | Duration |
|---|---|---|---|
| 02:20:48 | source | Preflight over SSH: both hold paths absent; 25 containers | - |
| 02:22:48 | PC | `run-instances` (restore host); `LaunchTime` 02:22:52 | - |
| 02:23:16 | restore | SSH reachable | 24 s from launch |
| 02:23:27-02:24:01 | restore | Docker Engine, age v1.4.0, AWS CLI v2.44.0, Go 1.26.0 (SHA-256 checked), UDP sysctl, snapshot extracted | 34 s |
| 02:24:35 | restore | `tenant.sh provision rsdrill --apply` (TLS); `GAMESERVER_SEALED=require` added to the env file | 1 s |
| 02:24:36-02:25:42 | restore | `tenant.sh start rsdrill --build-plugin --apply` built the Nakama plugin, then **failed**: compose tried to pull `rpg-mmo/gateway:dev` (section 3, gap 1). A `compose build` retry had no services to build | 66 s |
| 02:26:09-02:29:58 | restore | `docker build` gateway (70.6 s) and NativeAOT game server (158.6 s), the same commands as `stack.sh up`. No memory kill on 4 GiB | 3 min 49 s |
| 02:28:46 | source | Hold set at `/var/lib/rpg-deploy-control/deploy-hold` (`owner=s4-d-live-drill`, `task=live-drill`, expires 04:28:46Z), after CD run `49445400583` completed | - |
| 02:28:51 | source | Baseline: container inventory hash `9c34a7cfeda080cd`, `stack.sh health` 5/5 OK | - |
| 02:28:52-02:29:06 | source | `provision rsdrill --apply`, `start rsdrill --build-plugin --apply` (existing images reused) | 14 s |
| 02:29:19-02:29:24 | source | Data load (section 1.2) | 5.2 s |
| **02:29:24.240** | source | **Last write** (after the Redis load) | - |
| 02:29:30.8-02:29:42.4 | source | `backup-tenants.sh --apply --tenant rsdrill`: dumps at 02:29:31, 02:29:32, 02:29:34; set **`20261215T022935Z`** complete, 4 objects verified | 11.6 s |
| 02:29:58-02:30:17.9 | restore | `tenant.sh start rsdrill --apply`: running and healthy | 19 s |
| 02:31:49 | restore | Go module cache warmed (`go build -o /dev/null ./cmd/smoketest`) so smoke's `go run` does not download | - |
| 02:32:14.166 | restore | Age identity copied to `/dev/shm/rsdrill/identity.txt` (directory 0700, file 0600); dry run printed the plan | - |
| **02:32:21.191** | restore | **RTO start**: `restore-tenant.sh rsdrill --set 20261215T022935Z ... --apply` | - |
| 02:32:54.893 | restore | `RESTORE_COMPLETE tenant=rsdrill set=20261215T022935Z elapsed_seconds=33` | 33.7 s |
| 02:32:54.896 | restore | Identity shredded (`shred -u`), 40.7 s after the copy; plaintext and ciphertext shredded, work directory removed | - |
| 02:32:59-02:33:01 | restore | Counts and checksums (section 2.5); registry re-registered | - |
| 02:33:01.804 | restore | Smoke start (TENANTS.md snippet with `-sealed -encoding proto`) | - |
| **02:33:38.227** | restore | **`SMOKE=PASS`, RTO stop** | 36.4 s (`gamestate_reload` 33.1 s of it) |
| 02:34:11-02:34:23 | both | Tenant stopped, `down --volumes`, deprovisioned, snapshot and evidence directories removed | - |
| 02:34:35-02:34:36 | source | Inventory hash `9c34a7cfeda080cd` (unchanged), health 5/5 OK, hold cleared | - |
| 02:34:45-02:35:25 | PC | Restore host terminated; its security group deleted | 40 s |

### 2.4 RPO and RTO: expected and measured

| Quantity | Expected (section 1.3) | Measured |
|---|---|---|
| RPO (last write to set time) | 1-3 min | **10.8 s** (02:29:24.240 to set `20261215T022935Z`); 6.8 s to the first dump stamp |
| RTO (start of `restore-tenant.sh --apply` to `SMOKE=PASS`) | 1-4 min | **1 min 17.0 s** (02:32:21.191 to 02:33:38.227) |
| of which `restore-tenant.sh --apply` | - | 33.7 s (download, verify, decrypt 12.5 MB, three restores, roles, writer restart) |
| of which counts and checksums | - | 6.5 s |
| of which smoke | 10-30 s | 36.4 s; `gamestate_reload` waits 33 s for the 30 s disconnect hold |
| Restore host: launch to tenant running | 10-20 min | **7 min 26 s** (02:22:52 to 02:30:17.9), including 1.5 min lost to the failed `start` (gap 1) |

- **RPO** is small because the backup ran 6 s after the load. It measures the backup path, not
  a schedule. With the daily 04:45 tenant timer the worst case stays at about 24 h plus the
  run time.
- **RTO** excludes noticing the loss, deciding, building the host and bringing the identity
  over. Those steps are in the table above. Do not extrapolate either number to data much
  larger than 12.5 MB.

### 2.5 Counts and checksums

The source was counted at 02:29:24-02:29:25, right after the last write. The restore host was
counted at 02:32:59-02:33:01, after `RESTORE_COMPLETE` and **before** smoke.

| Check | Source | Restored | Match |
|---|---|---|---|
| `gamestate.player_states` count | 200,000 | 200,000 | yes |
| `gamestate.player_states` md5 | `41e59d075fcf4385a87d5252ff2a35a8` | `41e59d075fcf4385a87d5252ff2a35a8` | yes |
| `nakama.users` without system user, count | 20,000 | 20,000 | yes |
| `nakama.users` md5 | `c8084c07b2bbaf93459188e6dcd9b6d5` | `c8084c07b2bbaf93459188e6dcd9b6d5` | yes |
| `nakama.storage` count | 60,000 | 60,000 | yes |
| `nakama.storage` md5 | `8676c6b0e142f6c097df85a487946739` | `8676c6b0e142f6c097df85a487946739` | yes |
| Redis `XLEN drill:events` | 5,000 | 5,000 | yes |
| Redis `XRANGE drill:events - +` md5 | `9db73e1c64ccc8ac40ab180f9bc668f9` | `9db73e1c64ccc8ac40ab180f9bc668f9` | yes |
| Redis `drill:kv:*` count | 2,000 | 2,000 | yes |
| Redis `drill:kv:*` sorted key=value md5 | `bf167d77110b40494ef6919d2377a4de` | `bf167d77110b40494ef6919d2377a4de` | yes |
| Redis `DBSIZE` | 2,006 | 2,006 | yes (2,001 drill keys, 3 `events:*` streams, `servers:map:map_01`, `servers:id:gs-dotnet-map_01`) |

- **Empty-tenant guard.** Before the restore the wrapper printed
  `gamestate.player_states=0 meta.users_without_system=0 redis.keys=5 redis.data_keys=0`, and
  after the writer stop `redis.keys=3 redis.data_keys=0`. The guard passed on the fresh
  tenant, as expected. After the restore it printed `player_states=200000
  users_without_system=20000 redis.keys=2005 redis.data_keys=2001`.
- **Registry.** Five seconds after the writer restart, `servers:id:gs-dotnet-map_01` was a
  hash with TTL 13 and `servers:map:map_01` a set with TTL -1, as DISASTER-RECOVERY.md expects.
- **Restored, not fresh.** Smoke's `gamestate_migrations` read `applied=2026-12-15T02:29:05Z`,
  the source tenant's migration time, so the game-state database is the restored one.

### 2.6 Smoke output

Restore host, TENANTS.md snippet with `-sealed -encoding proto` added, TLS pins on both hops,
loopback database:

```
PASS  nakama_health               8ms  https://127.0.0.1:20008/healthcheck
PASS  device_auth                11ms  device_id=smoketest-9ec697788c265dc9
PASS  gateway_token_rpc           3ms  user_id=e004f7cb-8b82-4b32-92bc-1b6687e6e256
PASS  gateway_auth               14ms  gateway=tcp map=map_01 server=:20002 (kcp)
PASS  gameserver_join          1.115s  snapshots=16 (keyframes=2 deltas=14) final_x=5.61 ack_tick=10 sealed=true binding_verified=false identity_key=true identity_checked=true key_hop_authenticated=true server_identity_verified=true
PASS  nakama_account              3ms  user=e004f7cb-8b82-4b32-92bc-1b6687e6e256 username=doFWxBjhkl devices=1
PASS  nakama_profile              2ms  player/profile level=1 display_name=doFWxBjhkl
PASS  gamestate_migrations        6ms  version=4 (004_economy_ops) applied=2026-12-15T02:29:05Z
PASS  gamestate_player_row        8ms  map=map_01 x=5.6137 y=0.0000 hp=99/100 updated_at=2026-12-15T02:33:04Z (1 polls)
PASS  gamestate_reload         33.12s  respawned at x=5.6137 y=0.0000 from persisted x=5.6137 y=0.0000 (waited 33s for hold)
SMOKE=PASS
```

10 passed, 0 failed, 0 skipped. The `y != 0` risk of section 1.3 did not occur.

### 2.7 Commands

Placeholders: `<src>` and `<dst>` are the hosts' public addresses, `<op>` the operator
address, `<key>` the key pair's private key file, `<s3-uri>` the source VM's existing
`OFFSITE_S3_URI`, `<recipients>` its public recipients file, `<sg>` and `<subnet>` the
security group and subnet. The snapshot lives at `~/rsdrill-1215/rpg-mmo-server`; commands
under it run from `backend/deploy`.

```bash
# PC: snapshot and restore host
git archive --format=tar.gz --prefix=rpg-mmo-server/ -o snap.tgz 384d85c9 backend
aws ec2 create-security-group --group-name rpg-mmo-tenant-restore-drill-sg --vpc-id <vpc> ...
aws ec2 authorize-security-group-ingress --group-id <sg> \
  --ip-permissions 'IpProtocol=tcp,FromPort=22,ToPort=22,IpRanges=[{CidrIp=<op>/32,Description=s4-d-live-drill temp SSH}]'
MSYS_NO_PATHCONV=1 aws ec2 run-instances --image-id ami-02929a2256f3ab695 --instance-type c7i-flex.large \
  --key-name <key-pair> --subnet-id <subnet> --security-group-ids <sg> --associate-public-ip-address \
  --iam-instance-profile Name=<existing-offsite-profile> \
  --block-device-mappings 'DeviceName=/dev/sda1,Ebs={VolumeSize=30,VolumeType=gp3,DeleteOnTermination=true}' \
  --metadata-options HttpTokens=required,HttpPutResponseHopLimit=2 \
  --tag-specifications 'ResourceType=instance,Tags=[{Key=Name,Value=rpg-mmo-tenant-restore-drill},{Key=purpose,Value=s4-d-live-drill}]' ...

# Restore host: RUNBOOK-CLOUD-VM.md section 2 (Docker Engine, age v1.4.0 tarball, AWS CLI v2),
# Go 1.26.0 tarball checked against its published SHA-256, UDP sysctl; then:
bash tenant/tenant.sh provision rsdrill --apply
printf 'GAMESERVER_SEALED=require\n' >> tenant/state/env/rsdrill.env
docker build -f docker/Dockerfile.gateway --build-arg GIT_REVISION=<sha> -t rpg-mmo/gateway:dev ..
docker build -f docker/Dockerfile.gameserver-dotnet --build-arg GIT_REVISION=<sha> -t rpg-mmo/gameserver-dotnet:dev ..
bash tenant/tenant.sh start rsdrill --build-plugin --apply
bash tenant/tenant.sh status rsdrill

# Source VM: hold, tenant, load, backup
sudo -u gha-runner sh -c 'umask 0027; cat > "$1"' sh /var/lib/rpg-deploy-control/deploy-hold \
  <<< $'owner=s4-d-live-drill\ntask=live-drill\nexpires=<now+2h>'
bash tenant/tenant.sh provision rsdrill --apply
bash tenant/tenant.sh start rsdrill --build-plugin --apply
# Data load and checks: the helpers and `checks` of the next block
load_data; echo "LAST_WRITE $(date -u +%FT%T.%3NZ)"; checks
TENANT_OFFSITE_S3_BASE=<s3-uri>/tenants OFFSITE_AGE_RECIPIENTS_FILE=<recipients> AWS_DEFAULT_REGION=ap-southeast-2 \
  TENANT_BACKUP_ROOT=~/rsdrill-1215/backups TENANT_BACKUP_NOTIFY_CMD=true \
  bash tenant/backup-tenants.sh --apply --tenant rsdrill

# Restore host: identity, restore, checks, smoke
mkdir -m 0700 /dev/shm/rsdrill
ssh -i <key> ubuntu@<dst> 'umask 077; cat > /dev/shm/rsdrill/identity.txt' < <owner-pc-identity-file>
export TENANT_OFFSITE_S3_BASE=<s3-uri>/tenants AWS_DEFAULT_REGION=ap-southeast-2
bash tenant/restore-tenant.sh rsdrill --set 20261215T022935Z --identity /dev/shm/rsdrill/identity.txt --dir /dev/shm/rsdrill/set
bash tenant/restore-tenant.sh rsdrill --set 20261215T022935Z --identity /dev/shm/rsdrill/identity.txt --dir /dev/shm/rsdrill/set --apply
shred -u /dev/shm/rsdrill/identity.txt
find /dev/shm/rsdrill/set -type f -exec shred -u {} +; rm -rf /dev/shm/rsdrill
sleep 5; checks   # the same `checks` as on the source, before smoke
# Smoke: the TENANTS.md snippet (tenant_setup, require_row, secrets exported from the env
# file, GAME_DB_URL on the loopback game-state port, TLS pins), with this final command:
go run ./cmd/smoketest -nakama-url "$scheme://127.0.0.1:${ROW_PORTS[8]}" \
    -gateway-addr "127.0.0.1:${ROW_PORTS[0]}" -map-id "$map_id" \
    --require-db -expect-migration-version 4 -sealed -encoding proto "${pins[@]}"

# Cleanup, both hosts
bash tenant/tenant.sh stop rsdrill --apply
docker compose -p rpg-t-rsdrill -f docker-compose.yml -f docker-compose.tls.yml \
  --env-file tenant/state/env/rsdrill.env --profile realtime down --volumes
bash tenant/tenant.sh deprovision rsdrill --apply
rm -rf ~/rsdrill-1215
# Source VM
sudo -u gha-runner rm -f -- /var/lib/rpg-deploy-control/deploy-hold
# PC
aws ec2 terminate-instances --instance-ids i-026b85e8fa3d9640f
aws ec2 delete-security-group --group-id <sg>
```

The data load and the 11 checks ran through these helpers, sourced on both hosts from
`backend/deploy` of the snapshot. They are copied as they ran. The helpers read user names,
database names and the Redis password from the tenant's env file at run time, so no value
appears here. `load_data` is the body of the source VM's load step; `checks` produced every
row of section 2.5, on the source right after `LAST_WRITE` and on the restore host five
seconds after `RESTORE_COMPLETE`.

```bash
ID=rsdrill
envget() { grep -m1 "^$1=" "tenant/state/env/$ID.env" | cut -d= -f2- | sed -e "s/^['\"]//" -e "s/['\"]$//"; }
prefix() { awk -F'\t' -v e="tenant-$ID" '$1==e{print $4}' "tenant/state/tenants.tsv"; }
meta_sql() { docker exec -i -e PGUSER="$(envget POSTGRES_USER)" -e PGDATABASE="$(envget POSTGRES_DB)" "$(prefix)-postgres" psql -X -v ON_ERROR_STOP=1 -tA "$@"; }
game_sql() { docker exec -i -e PGUSER="$(envget POSTGRES_GAME_USER)" -e PGDATABASE="$(envget POSTGRES_GAME_DB)" "$(prefix)-postgres-game" psql -X -v ON_ERROR_STOP=1 -tA "$@"; }
rcli() { REDISCLI_AUTH="$(envget REDIS_PASSWORD)" docker exec -i -e REDISCLI_AUTH "$(prefix)-redis" redis-cli --no-auth-warning "$@"; }

load_data() {
  game_sql <<'SQL'
INSERT INTO player_states(user_id,map_id,x,y,hp,max_hp,updated_at)
SELECT md5('rsdrill-'||i)::uuid::text, CASE WHEN i%2=0 THEN 'map_01' ELSE 'map_02' END,
       (i%1000)/10.0, (i%777)/7.0, 50+i%50, 100, timestamptz '2026-12-15 00:00:00+00' + i*interval '1 second'
FROM generate_series(1,200000) i;
SQL
  meta_sql <<'SQL'
INSERT INTO users(id,username,display_name,create_time,update_time)
SELECT md5('rsuser-'||i)::uuid, 'rsdrill_'||i, 'Drill User '||i,
       timestamptz '2026-12-15 00:00:00+00' + i*interval '1 second', timestamptz '2026-12-15 00:00:00+00' + i*interval '1 second'
FROM generate_series(1,20000) i;
INSERT INTO storage(collection,key,user_id,value,version,read,write,create_time,update_time)
SELECT 'drill', 'k'||k, md5('rsuser-'||i)::uuid,
       jsonb_build_object('i',i,'k',k,'pad',repeat(md5(i::text||'/'||k::text),5)),
       md5(i::text||'-'||k::text), 1, 1,
       timestamptz '2026-12-15 00:00:00+00' + i*interval '1 second', timestamptz '2026-12-15 00:00:00+00' + i*interval '1 second'
FROM generate_series(1,20000) i, generate_series(1,3) k;
SQL
  rcli EVAL "for i=1,5000 do redis.call('XADD','drill:events','*','seq',tostring(i),'kind','drill','payload',string.rep(string.format('%05d',i),16)) end for i=1,2000 do redis.call('SET','drill:kv:'..string.format('%05d',i),'value-'..i..'-'..string.rep('v',40)) end return 'OK'" 0
}

checks() {
  echo "game.player_states $(game_sql -c "SELECT count(*)||' '||md5(string_agg(t::text, E'\n' ORDER BY user_id)) FROM player_states t")"
  echo "meta.users_nonsystem $(meta_sql -c "SELECT count(*)||' '||md5(string_agg(t::text, E'\n' ORDER BY id)) FROM users t WHERE id <> '00000000-0000-0000-0000-000000000000'")"
  echo "meta.storage $(meta_sql -c "SELECT count(*)||' '||md5(string_agg(t::text, E'\n' ORDER BY collection, key, user_id)) FROM storage t")"
  echo "redis.xlen_drill_events $(rcli XLEN drill:events | tr -d '\r')"
  echo "redis.xrange_md5 $(rcli --raw XRANGE drill:events - + | md5sum | cut -c1-32)"
  echo "redis.kv_count $(rcli --raw EVAL "return #redis.call('KEYS','drill:kv:*')" 0 | tr -d '\r')"
  echo "redis.kv_md5 $(rcli --raw EVAL "local ks=redis.call('KEYS','drill:kv:*'); table.sort(ks); local o={} for _,k in ipairs(ks) do o[#o+1]=k..'='..redis.call('GET',k) end return table.concat(o,'\n')" 0 | md5sum | cut -c1-32)"
  echo "redis.dbsize $(rcli DBSIZE | tr -d '\r')"
}
```

In the drill script the env and state paths were absolute under the snapshot
(`$D/tenant/state/...`, `D=~/rsdrill-1215/rpg-mmo-server/backend/deploy`); they are shown
relative to `backend/deploy` here. The stream XADDs use `*` ids, so the XRANGE md5 checks
that the restore kept the source's ids; it is not reproducible across separate loads. The
other checksums are deterministic for a given load.

## 3. Deviations and gaps found

1. **`tenant.sh start` cannot start a tenant on a fresh host.** The tenant compose files
   (`docker-compose.yml`, `docker-compose.tls.yml`) have no `build:` for the gateway and game
   server; the build is in `docker-compose.override.yml`, which tenants do not use. On a host
   without `rpg-mmo/gateway:dev` and `rpg-mmo/gameserver-dotnet:dev`, `start` fails with
   `pull access denied for rpg-mmo/gateway, repository does not exist or may require 'docker login'`.
   The drill built both images with the two `docker build` commands of `stack.sh up`. TENANTS.md,
   "Restore a tenant", says to install the stack per RUNBOOK-CLOUD-VM.md but does not name
   this step. Follow-up for the docs owner.
2. **`-sealed` needs more than the flag.** The smoke test needs `-sealed -encoding proto`
   (`-sealed` alone is rejected), and the tenant's game server must run
   `GAMESERVER_SEALED=require`. `provision` does not write that key, so compose defaults it to
   `off`, and a sealed client against an `off` server is never answered. The drill added the
   key to the restore-host env file before `start`.
3. **Smoke time.** `gamestate_reload` waits for the 30 s disconnect hold, so smoke takes about
   36 s, almost half the RTO.
4. **Notifier.** `TENANT_BACKUP_NOTIFY_CMD=true` kept the drill's success resolve out of the
   shared Alertmanager. The backup path itself was unchanged.
5. **Go module cache.** The smoke's Go modules were downloaded at 02:31:49, before the RTO
   window, as part of preparing the host (like installing Go).
6. **Stale note.** `redis-restore.sh` still prints the G1 note "Nothing in the running code
   re-registers a game server today". The registry re-registered within 5 s (section 2.5).
7. **Manifest `git_sha=unknown`.** The snapshot is a `git archive`, not a working tree; the
   input revision is `384d85c9`.
8. **Source checkout.** At the 02:20 preflight the source checkout was `3b901a4f`; CD run
   `49445400583` (02:16:47-about 02:27) moved it to `384d85c9` before the drill took its hold.
   The drill did not change it. The container inventory hash was the same at 02:28:51 and
   02:34:35.
9. **SSH rules.** On the source VM's group the drill used the run lead's existing temporary
   `/32` rule and added none, so it revoked none. The restore host's group (`sg-0f38714cfacc83d5d`)
   held one drill rule; the group was deleted after termination.

## 4. Cleanup

| Item | State |
|---|---|
| `rsdrill` on the source VM | Stopped, `down --volumes`, deprovisioned; 0 containers, volumes and networks; snapshot, dumps, run manifest and state directory removed |
| `rsdrill` on the restore host | Same, before termination |
| Age identity | On the restore host 40.7 s in `/dev/shm`, mode 0600, then `shred -u`; never on the source VM, never printed or committed |
| Plaintext work directory | `/dev/shm/rsdrill/set` files shredded and the directory removed at 02:32:54.941 |
| Restore host | **Terminated** at 02:35:25 (root volume `DeleteOnTermination=true`; 0 volumes left with tag `purpose=s4-d-live-drill`); no AMI or snapshot. Termination, not stop: a stopped instance keeps a billed 30 GiB volume for no further use |
| Restore host security group | Deleted (`InvalidGroup.NotFound` afterwards) |
| Deploy hold | Cleared 02:34:36; both hold paths absent |
| Source VM stacks | Inventory hash `9c34a7cfeda080cd` before and after; `stack.sh health` 5/5 OK; 25 containers |
| Off-host set `tenants/rsdrill/20261215T022935Z/` | 4 objects retained. The instance role cannot delete (2026-12-14 drill); the bucket lifecycle expires them (current 35 days, noncurrent 7 days) |
| Operator PC | Temporary scripts, logs, snapshot and the restore host's `known_hosts` entry removed |

## 5. Verdict

| Criterion (section 1.3) | Result |
|---|---|
| `SMOKE=PASS` with `-sealed` against the restored tenant on another host | Met: 10/10 passed, sealed, 02:33:38Z |
| Counts and checksums equal to the source | Met: 11/11 checks equal (section 2.5) |
| Both host names recorded | Met: `rpg-test` (`i-0e0b34428ab071e3c`), `rpg-mmo-tenant-restore-drill` (`i-026b85e8fa3d9640f`) |
| RPO measured | **10.8 s** (backup right after the last write) |
| RTO measured | **1 min 17 s** for 12.5 MB |
| Restore host terminated, identity shredded, tenants removed | Met (section 4) |
