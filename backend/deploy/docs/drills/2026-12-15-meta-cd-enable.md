# Meta CD enable, 2026-12-15: manual `rpg-mmo-meta` stack follows `develop`

Sprint 4 lane F (ClickUp P4, J8 carry-over). The `deploy-meta` job, the
`meta-deploy.sh` wrapper and the internal-port changes (#560) merged in PR #583; the
VM-side owner steps were never done, so the manual stack did not follow `develop`.
This record covers those owner steps ([CICD.md](../CICD.md) "Manual meta stack after
test-cloud", [RUNBOOK-CLOUD-VM.md](../RUNBOOK-CLOUD-VM.md) section 12 "Owner steps:
CD for the manual stack") and the first `deploy-meta` run.

Target: the AWS cloud test VM (`ap-southeast-2`), manual stack `rpg-mmo-meta`
(prefix `rpg`), CD stack `rpg-mmo-test-cloud` (`rpg-tc-*`), and `studio-hub` (not
touched). The filename date is the operator's local date (UTC+7); every time below
is UTC on **2026-12-14**. Addresses are placeholders: `<vm>` is the VM's public
address, `<content-host>` the studio-hub content host name, `<operator-ip>` the
operator's own address. The owner approved the AWS and VM work for Sprint 4.

## Expected observations (written before the change)

| Check | Expected |
|---|---|
| Wrapper dry run as `gha-runner` with a hold set | exit 75, `held=true`, no backup, checkout and stack unchanged |
| Wrapper with a directory other than the configured one | exit 1, "META_DEPLOY_DIR variable disagrees" |
| `gha-runner` sudo outside the wrapper | refused ("a password is required") |
| First `deploy-meta` | green; both databases dumped; manual checkout fast-forwarded to the built SHA; `stack.sh health` OK |
| Manual gateway and game servers after | image revision label = built `develop` SHA |
| studio-hub HTTPS content | `/content` 200, `/status` 200, `/metrics` 404, before and after |
| Game server content listener | published on loopback and `192.168.250.1` only (no wildcard) |
| Alertmanager | no new alert; host-port scrape jobs `gateway`/`gameserver` may read DOWN (loopback publications, `MONITORING.md` "Behaviour per deploy mode") while `max(up{service=...})` stays 1 |

## Timeline

| Time (UTC) | Step |
|---|---|
| 18:28 | Base: develop push run `49360681146` (`5b9c3c04`, PR #587). Its `deploy-hold` reported a hold by `s4-d-backups` / `oncall-backups` at the legacy path, so `db-migrate`, `deploy` and `deploy-meta` were skipped; the run was green |
| 18:30 | SSH timed out; the previous rules did not cover the operator. Added a temporary `/32` rule for 22/tcp, description `meta-cd-enable temp SSH 2026-12-15` |
| 18:30 | Before state (below). No hold at either path (the `oncall-backups` hold was already removed). Wrapper, config, sudoers rule and `/var/lib/rpg-deploy-control` absent |
| 18:38 | After run `49360681146` completed: hold set at the then-active legacy path (`owner=lead-session`, `task=meta-cd-enable`, `expires=` +90 min). Owner steps 1, 2 and 4 |
| 18:38-18:39 | Step 3: hold copied to the shared path, repository variables `META_DEPLOY_DIR` and `DEPLOY_HOLD_FILE` set, legacy hold removed after `cmp` |
| 18:39 | Wrapper dry runs (held, wrong directory, broader sudo) |
| 18:40 | Shared hold cleared, `META_DEPLOY_ENABLED=true`, `cd.yml` dispatched for `develop` -> `test-cloud`: run **`49363037744`** |
| 18:48-18:50 | `deploy` (test-cloud) green; `post-deploy-smoke` green |
| 18:51:33-18:52:13 | `deploy-meta` (job `151923213438`) green, 40 s |
| 18:53 | After state (below) |

## Commands

From the operator machine (Git Bash on Windows; see the path-conversion finding):

```bash
aws ec2 authorize-security-group-ingress --region ap-southeast-2 --group-id <sg-id> \
  --ip-permissions "IpProtocol=tcp,FromPort=22,ToPort=22,IpRanges=[{CidrIp=<operator-ip>/32,Description=meta-cd-enable temp SSH 2026-12-15}]"
ssh -i <key> ubuntu@<vm>
```

On the VM as `ubuntu`, owner steps 1, 2 and 4 (hold first, at the path active at
that moment, which was the legacy default because `DEPLOY_HOLD_FILE` was unset):

```bash
sudo -u gha-runner sh -c 'umask 0027; test ! -e "$1" && printf "owner=lead-session\ntask=meta-cd-enable\nexpires=%s\nnote=owner setup for deploy-meta\n" "$2" > "$1"' \
  sh /home/gha-runner/deploy-hold "$(date -u -d '+90 min' +%Y-%m-%dT%H:%M:%SZ)"
cd /home/ubuntu/rpg-mmo-server
test -z "$(git status --short --untracked-files=no)"; test "$(git branch --show-current)" = develop
git fetch -q origin develop && git merge -q --ff-only origin/develop      # c65c1820 -> 5b9c3c04
sudo install -d -o ubuntu -g ubuntu -m 0700 /var/backups/rpg-mmo-meta
sudo install -d -o gha-runner -g ubuntu -m 2750 /var/lib/rpg-deploy-control
sudo install -o root -g root -m 0755 backend/deploy/meta-deploy.sh /usr/local/sbin/rpg-meta-deploy
# /etc/rpg-meta-deploy.conf written to a temp file, then installed root:root 0644:
#   META_DEPLOY_DIR=/home/ubuntu/rpg-mmo-server
#   META_BACKUP_DIR=/var/backups/rpg-mmo-meta
#   META_STACK_ADVERTISE_HOST=<elastic-ip>
#   DEPLOY_HOLD_FILE=/var/lib/rpg-deploy-control/deploy-hold
tmp=$(mktemp)
echo 'gha-runner ALL=(ubuntu) NOPASSWD: /usr/local/sbin/rpg-meta-deploy *' > "$tmp"
sudo visudo -cf "$tmp" && sudo install -o root -g root -m 0440 "$tmp" /etc/sudoers.d/rpg-meta-deploy
sudo visudo -c                       # all files "parsed OK"
sudo -l -U gha-runner                # (ubuntu) NOPASSWD: /usr/local/sbin/rpg-meta-deploy *  -- the only entry
# .env: private backup outside the checkout, then the two bridge keys (appended; neither existed)
install -m 0600 backend/deploy/.env /var/backups/rpg-mmo-meta/env.before-meta-cd-<UTC stamp>
printf 'GAMESERVER_CONTENT_BIND=192.168.250.1\nINTERNAL_BIND_ALLOW=192.168.250.1\n' >> backend/deploy/.env
```

The studio-hub network gateway was confirmed first:
`docker network inspect studio-hub_default --format '{{range .IPAM.Config}}{{.Gateway}}{{end}}'`
printed `192.168.250.1`, and the host has that address on the bridge.

Step 3, hold migration (exactly the documented commands), then the variables from
the operator machine:

```bash
sudo test ! -e /home/gha-runner/deploy-hold || sudo install -o gha-runner -g ubuntu -m 0640 /home/gha-runner/deploy-hold /var/lib/rpg-deploy-control/deploy-hold
sudo -u ubuntu test -r /var/lib/rpg-deploy-control
MSYS_NO_PATHCONV=1 gh variable set META_DEPLOY_DIR  --repo Cuvara/rpg-mmo-server --body /home/ubuntu/rpg-mmo-server
MSYS_NO_PATHCONV=1 gh variable set DEPLOY_HOLD_FILE --repo Cuvara/rpg-mmo-server --body /var/lib/rpg-deploy-control/deploy-hold
sudo test ! -e /home/gha-runner/deploy-hold || {
  sudo cmp /home/gha-runner/deploy-hold /var/lib/rpg-deploy-control/deploy-hold &&
    sudo -u ubuntu test -r /var/lib/rpg-deploy-control/deploy-hold &&
    sudo rm -f /home/gha-runner/deploy-hold
}
```

Dry runs as `gha-runner`, the shared hold still set:

```bash
sha=$(git -C /home/ubuntu/rpg-mmo-server rev-parse HEAD)
sudo -u gha-runner sudo -n -H -u ubuntu /usr/local/sbin/rpg-meta-deploy "$sha" /home/ubuntu/rpg-mmo-server /var/lib/rpg-deploy-control/deploy-hold   # rc=75
sudo -u gha-runner sudo -n -H -u ubuntu /usr/local/sbin/rpg-meta-deploy "$sha" /tmp /var/lib/rpg-deploy-control/deploy-hold                         # rc=1
sudo -u gha-runner sudo -n -u ubuntu /bin/true                                                                                                     # rc=1
```

Enable and trigger:

```bash
sudo -u gha-runner rm -f -- /var/lib/rpg-deploy-control/deploy-hold     # on the VM
MSYS_NO_PATHCONV=1 gh variable set META_DEPLOY_ENABLED --repo Cuvara/rpg-mmo-server --body true
gh workflow run cd.yml --repo Cuvara/rpg-mmo-server --ref develop -f environment=test-cloud
```

## Results

| Check | Result | Evidence |
|---|---|---|
| Wrapper dry run, hold set | PASS | rc=75; `held=true`, `::notice::meta deploy skipped by measurement hold; checkout and running stack are retained`; containers unchanged |
| Wrong directory argument | PASS | rc=1; `::error::meta deploy: META_DEPLOY_DIR variable disagrees with the owner-installed configuration` |
| Broader sudo refused | PASS | rc=1; `sudo: a password is required` |
| sudoers syntax | PASS | `visudo -c`: every file `parsed OK`; `sudo -l -U gha-runner` lists only the wrapper, run-as `ubuntu` |
| CD run | PASS | `49363037744` (workflow_dispatch, `develop` @ `5b9c3c047aa5f837f374130546aae8bd4df3e107`), conclusion `success` |
| `deploy-meta` | PASS | job `151923213438`, 18:51:33-18:52:13Z; log: backup of both databases, fast-forward, plugin up to date, gateway and C# images built, `nakama OK (https)`, `registry OK (gs-dotnet-map_01 serves map map_01)`, `Meta deployment healthy at 5b9c3c04...` |
| Backups | PASS | `/var/backups/rpg-mmo-meta/meta/meta-20261214T185140Z.dump` 60,830 B; `gamestate/gamestate-20261214T185140Z.dump` 164,618 B |
| Manual checkout | PASS | `develop` @ `5b9c3c04`, 0 tracked modifications; `.env` retained with both bridge keys |
| Manual images | PASS | `rpg-gateway`, `rpg-gameserver`, `rpg-gameserver-map02`: label `org.opencontainers.image.revision=5b9c3c047aa5f837f374130546aae8bd4df3e107` |
| studio-hub content | PASS | from the VM, `https://<content-host>/content` 200, `/status` 200, `/metrics` 404; same before (18:31Z) and after (18:53Z). `studio-hub-proxy-1` not restarted (StartedAt 2026-12-09, 0 restarts) |
| Content listener binding | PASS | `rpg-gameserver` 9101/tcp -> `127.0.0.1:9101` and `192.168.250.1:9101` (was `0.0.0.0:9101`) |
| Alerts | PASS | Alertmanager `/api/v2/alerts` returned 0 alerts at 18:53Z and at 18:55:54Z (past the 2m `for` of the target-down rules); 0 notify log lines since 18:50Z; the `alert` job was skipped (dispatch, not a push) |
| Holds after | PASS | no file at either hold path |

### Ports before and after (manual stack)

| Container | Before | After |
|---|---|---|
| `rpg-gateway` | 8000, 8100 on `0.0.0.0`; 9102 on `0.0.0.0` | 8000, 8100 on `0.0.0.0`; 9102 on `127.0.0.1` |
| `rpg-gameserver` | 9000, 9200/udp on `0.0.0.0`; 9101 on `0.0.0.0` | 9000, 9200/udp on `0.0.0.0`; 9101 on `127.0.0.1` and `192.168.250.1` |
| `rpg-nakama` | 7350, 9100 on `0.0.0.0` | 7350 on `0.0.0.0`; 7349, 7351, 9100 on `127.0.0.1` |
| `rpg-postgres`, `rpg-redis` | (not listed before) | 5432, 6379 on `127.0.0.1` |

Client ports (gateway TCP, Nakama 7350, game UDP) stay public, as #560 intends.

### Containers before (18:30Z) and after (18:53Z)

| Container | Before | After |
|---|---|---|
| `rpg-gateway` | `rpg-mmo/gateway:dev`, up 38 min | `rpg-mmo/gateway:dev` (revision `5b9c3c04`), recreated |
| `rpg-gameserver` | untagged `b3c156863597`, up 4 h | `rpg-mmo/gameserver-dotnet:dev` (revision `5b9c3c04`), recreated |
| `rpg-gameserver-map02` | untagged `b3c156863597`, up 11 h | `rpg-mmo/gameserver-dotnet:dev` (revision `5b9c3c04`), recreated |
| `rpg-nakama` | `heroiclabs/nakama:3.40.0`, up 4 days | same image, recreated (healthy) |
| `rpg-postgres`, `rpg-postgres-game`, `rpg-redis` | up 6 days / 6 days / 2 h | same images, recreated by the publication change (healthy) |
| `rpg-mmo-meta-postgres-game-roles-1` | exited 0 | re-ran, exited 0 |
| `rpg-alertmanager`, `rpg-alloy`, `rpg-docker-proxy`, `rpg-lgtm`, five exporters | up | unchanged |
| `rpg-tc-gateway`, `rpg-tc-gameserver` | revision `2b79bba0` | revision `5b9c3c04` (test-cloud `deploy` of the same run) |
| `rpg-tc-nakama`, `rpg-tc-postgres`, `rpg-tc-postgres-game`, `rpg-tc-redis` | up 3 h | unchanged |
| `studio-hub-*` (5) | up 5 days | unchanged |

### Prometheus targets after

`gameserver-container`, `gateway-container`, `nakama`, `node`, `postgres-game`,
`postgres-meta`, `redis`: up. `gameserver` (`host.docker.internal:9101`) and
`gateway` (`host.docker.internal:9102`): DOWN, connection refused, because both
listeners are now loopback-only on the host. This is the documented containers-mode
behaviour (`MONITORING.md`, "Behaviour per deploy mode"): `GatewayTargetDown` and
`GameServerTargetDown` use `max(up{service=...})`, which the container jobs keep at 1,
and `GameServerMapTargetDown` only matches the container jobs. No alert fired.

## Findings and doc fixes

1. **Git Bash path conversion corrupts `gh variable set` values.** From Git Bash on
   Windows, `gh variable set DEPLOY_HOLD_FILE --body /var/lib/...` stored
   `C:/Program Files/Git/var/lib/rpg-deploy-control/deploy-hold` (same for
   `META_DEPLOY_DIR`). Reset at once with `MSYS_NO_PATHCONV=1`; no CD run started in
   between (about 20 s). A wrong `DEPLOY_HOLD_FILE` would have failed both stacks red
   (wrapper "variable disagrees"). Fixed: CICD.md and RUNBOOK section 12 now prefix
   those commands with `MSYS_NO_PATHCONV=1` and say why, and step 5 reads the
   variables back.
2. **Dry run before enabling.** The documented steps went straight from the sudoers
   rule to the gate. A held dry run of the wrapper as `gha-runner` (rc 75) proves the
   sudoers rule, the config, the shared hold's readability by `ubuntu` and the
   directory/hold agreement without touching the stack. Added as a step.
3. **Hold ordering.** The steps did not say where to put the change hold while
   `DEPLOY_HOLD_FILE` is still unset. Set it at the then-active legacy path and let
   step 3 migrate it, as done here. Step 3 also removed the legacy file before
   step 5 set `DEPLOY_HOLD_FILE`; while that variable is unset the legacy path is
   the active one, so following the text literally drops the hold between steps 3
   and 5. This drill set the variable between the copy and the removal. Both
   fixed in CICD.md and RUNBOOK section 12.
4. The first `deploy-meta` recreates `rpg-postgres`, `rpg-postgres-game`, `rpg-redis`
   and `rpg-nakama` too (their publications move to loopback with #560). Health
   recovered inside the 40 s job; noted in the runbook so the first run is expected
   to restart the data tier.
5. Out of scope, not changed: a four-day-old `ubuntu` loop on the VM
   (`while pgrep -f "stack.sh up"; do sleep 10; done; ...`, left by an earlier drill)
   matches its own command line and never exits. Harmless; it is not this task's
   process, so it was left running and reported.

## Cleanup

- Hold: none left at either path (checked 18:53Z).
- Temporary SSH `/32` rule: revoked at 18:56Z after the final check; the group is
  back to its two earlier port-22 rules.
- `.env` backup `env.before-meta-cd-<stamp>` (mode 0600) stays in
  `/var/backups/rpg-mmo-meta/` as the rollback copy.

## Rollback (not needed)

`MSYS_NO_PATHCONV=1 gh variable set META_DEPLOY_ENABLED --repo Cuvara/rpg-mmo-server --body false`,
then on the VM restore `.env` from the backup above and run `./stack.sh up` in
`backend/deploy` only if the bridge keys must go (they keep the content route working).
