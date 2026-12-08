# Game server runtime hardening

Scope: the game server containers of the Docker Compose stack (ADR 0002 section 7,
Follow-up 14, container part). Services: `gameserver-dotnet` (`docker-compose.yml`)
and `gameserver-dotnet-map02` (`docker-compose.override.yml`). Tenants run the same
`docker-compose.yml`, so they inherit every control (see [TENANTS.md](TENANTS.md)).

Measured on `rpg-mmo/gameserver-dotnet:dev` with Docker Desktop 29.6.2 and Compose
v5.3.1 on 2026-12-08. Nothing here was measured on a Linux VPS.

## Controls

Every control is set in `docker-compose.yml` through the `x-gameserver-hardening`
anchor. `docker-compose.override.yml` carries an identical copy, because YAML anchors
do not cross files. The `pids` limit is set on each service, not in the anchor.

| Control | Setting | Evidence | Verified by |
|---------|---------|----------|-------------|
| Non-root user | `user: "65532:65532"` | The image already ends with `USER 65532:65532`; the Dockerfile is unchanged. The setting makes the rendered config checkable. Measured Uid and Gid 65532. | Preflight check 5 (root or unset user fails). Tests in `tests/test_runtime_hardening.py`: `test_base_game_server_is_hardened`, `test_override_game_server_is_hardened`, `test_each_failure_mode_fails`. |
| Read-only root filesystem | `read_only: true` | The server started and served `/healthz`. `docker diff` was empty. | Preflight check 5 (`read_only` not true fails). Same tests. |
| Writable path | `tmpfs: /tmp:rw,noexec,nosuid,nodev,size=16m` | Only `/tmp` is writable. It is 16 MiB and lost on restart. The only file write in the server is the dev-only `GAMESERVER_SNAPSHOT_TRACE` CSV, which must point under `/tmp`. | Preflight check 5 (a writable path other than `/tmp` fails). `test_snapshot_trace_comment_names_tmp`. |
| No capabilities | `cap_drop: [ALL]` | The server binds 9000/udp and 9101/tcp, both above 1024. Measured CapEff 0 and CapBnd 0. | Preflight check 5 (`cap_drop` without ALL fails). Same tests. |
| No privilege gain | `security_opt: no-new-privileges:true` | Measured NoNewPrivs 1. | Preflight check 5 (missing option fails). Same tests. |
| Default seccomp | No `seccomp:unconfined` anywhere | Measured Seccomp 2 (filter mode). | Preflight check 5 (`unconfined` fails). `test_no_file_weakens_isolation`. |
| Process limit | `deploy.resources.limits.pids: 256` | `docker compose create` gave `HostConfig.PidsLimit` 256. Measured threads: 10 with `--cpus 1.0`, 31 with no CPU limit on 20 CPUs, 33 on a live stack. | Preflight check 5 (no positive limit fails; `limits.pids` and `pids_limit` are both accepted). `test_pids_limit_form_is_accepted`. |
| Network allowlist | Game servers join only `gameserver-data` (internal) and `gameserver-edge`. They are not on `default`. | See the next section. | Preflight check 5 (`network_mode`, `default` network, no network, or no internal network fails). `test_networks`, `test_data_services_join_data_network_and_keep_default`, `test_only_allowlisted_services_join_the_data_network`. |

Deviation: Compose v5.3.1 rejects `pids_limit` next to `deploy.resources.limits`, so the
limit uses `deploy.resources.limits.pids`.

Preflight check 5 reads the rendered config of base plus override with
`--profile '*'`, and skips with a note when `python3` or `compose` is missing or the
render fails. Other tests: `test_anchor_copies_are_identical`,
`test_real_compose_files_pass_preflight`, `test_hardened_stack_passes`.

Run the checks:

```bash
python -m pytest backend/deploy/tests/test_runtime_hardening.py
bash backend/deploy/preflight-isolation.sh   # needs the inputs listed in its header
```

## Egress allowlist: what is enforced

The intended allowlist is redis, postgres-game, nakama and lgtm (the OTLP and
Prometheus side). Nakama is needed for the kill-reward RPC. The game server has no
OTLP exporter variable in Compose today.

Enforced by Docker with the compose file alone (measured):

- The game server reaches redis, postgres-game, nakama and lgtm by name over
  `gameserver-data`, which has `internal: true` (no gateway, no route out).
- It has no route to other services of the stack (postgres meta, minio, gateway,
  alloy, docker-socket-proxy, exporters). They are not on its networks. An unpublished
  port of a container on another bridge did not answer.
- `gameserver-edge` has IP masquerade off, so Docker writes no MASQUERADE rule for it.
- The published UDP game port works on that bridge: a datagram sent to it was echoed.

## Egress allowlist: what is NOT enforced

- **Internet egress is not blocked.** Missing SNAT is the only obstacle. On Docker
  Desktop the container reached 1.1.1.1:80 and pinged 8.8.8.8, because the VM
  translates the traffic again. On a Linux VPS packets would leave with a private
  source address; whether replies return depends on the upstream network. Untested.
- **The host's own addresses are reachable** from the game server, including the
  published ports of this stack and of other stacks.
- **Published ports of other containers are reachable** on their container address.
- **Every port of an allowed service is reachable**, not only the one the server uses.

Do not describe the stack as egress-isolated. It is a network allowlist between
services, with no firewall.

## Documented-only host rule (not applied)

Closing the gaps needs host firewall rules, which a human must apply. This task applied
none. Shape of the rules:

```bash
# Drop NEW flows that a game server starts on the edge bridge (replies still pass).
iptables -I DOCKER-USER -i <edge-bridge> -m conntrack --ctstate NEW -j DROP
# Drop traffic from the edge subnet to the host's own addresses.
iptables -I INPUT -s <edge-subnet> -j DROP
```

Look up `<edge-bridge>` and `<edge-subnet>` with `docker network inspect`. Check that
the published UDP port still answers after the change, and allow the metrics scrape
if it comes in through the edge bridge. These rules were not tested.

## Gaps

- Host egress rule above: documented only, human gate, not applied.
- Preflight cannot see the host firewall, stale running containers, the image `USER`
  line, services renamed to avoid the `gameserver` name match, or Agones fleets.
- Follow-up 13 (split of the database login) is still open. The game server keeps its
  current Postgres login.
- Kubernetes and Agones fleets (`k8s/`, `agones/`) are not covered. These controls
  apply to the Compose stack only.
- The base plus override stack publishes `gameserver-dotnet` on both 9200/udp and
  9000/udp (the port lists merge). This is old behaviour and is not changed here.
- The local image used for the read-only run was built before the KCP-only change.
  Rebuild and rerun it before relying on the `docker diff` result.
