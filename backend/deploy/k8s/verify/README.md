# Deployment verification suite

> No `verify.sh` run exists at current develop because no k3d cluster exists (checked 2026-12-23). See [K3S.md](../../docs/K3S.md#mvp-deploy-path-recorded-2026-12-23).

One command that answers, for any deployment of this system, **"is it actually
working?"** — with a pass/fail and, on failure, the observed value, the expected
value and where to look.

It exists because the move to k3s/Agones must not be judged by eyeball. Every
claim it makes is a check that can fail; a check that cannot fail is noise, and
a check that did not run says so.

```
./verify.sh --target dev-agones
```

## Design rules

- **Every check states what it proves and what it cannot.** `./verify.sh --list`
  prints both for all of them; a failure prints the "proves" line next to the
  diagnosis.
- **Skips are loud.** A check that could not run is `SKIP`, listed again in the
  summary under *"NOT verified — absence of coverage, not evidence of health"*,
  and turns the whole run red under `--strict`. A check function that returns
  without stating a verdict is recorded as **FAIL**, not PASS — this project has
  a documented history of a soft `return` reading as a green line.
- **The target is configuration.** Namespaces, addresses, map id and the exec
  prefixes used to reach Postgres/Redis all live in `targets/*.env`, so the same
  suite runs against dev-on-Agones today and the in-cluster stack tomorrow.
- **Read-only, except for named joins.** It starts nothing, restarts nothing,
  reconfigures nothing and deletes no volume or PVC. It does, however, make real
  game-server joins: `registry.addr_kcp_join` and `flow.smoke` each join the
  advertised server, which spawns an entity, saves player state, and reports
  Agones `Allocate` (a `Ready` GameServer becomes `Allocated`) -- see layer 3.
  The one opt-in exception beyond those is `refusal.unknown_map`
  (`--allow-allocation`).

## Layout

```
verify.sh            entry point: target loading, layer selection, summary
lib/common.sh        check framework (register / pass / fail / skip / warn)
lib/checks_*.sh      the checks, one file per layer
targets/*.env        per-deployment configuration
probe/               small Go module: the two protocol-level observations
                     curl and redis-cli cannot make
```

`probe/` is its own Go module (`github.com/duycuong/rpg-mmo/deployverify`) with a
`replace` onto `../../../../shared`. It does not touch the existing modules.

**Where the binaries come from.** `probe/` and `backend/smoketest` are built on
demand into `$TMPDIR` when `VERIFY_PROBE_BIN` / `VERIFY_SMOKETEST_BIN` are unset
— convenient for an operator with `go` installed, and wrong for CI. The `deploy`
job in `.github/workflows/cd.yml` runs on a **self-hosted runner with no Go
toolchain on PATH**, and should not have one: its job is to apply prebuilt
artifacts to a cluster. CD therefore builds both on `ubuntu-latest` from the same
commit (`build-smoketest` → `bin/smoketest`, `build-verify-probe` →
`bin/verify-probe`), ships them in the deployment bundle and exports:

```bash
export VERIFY_SMOKETEST_BIN="$GITHUB_WORKSPACE/dist/bin/smoketest"
export VERIFY_PROBE_BIN="$GITHUB_WORKSPACE/dist/bin/verify-probe"
```

Either variable set to a path that is not executable is a hard error naming the
path, not a quiet fall-through to a source build: a stale bundle path must not
be reported as "the probe could not be built".

## The checks

### Layer 1 — cluster invariants (`kubectl`, always `--context $KUBE_CONTEXT`)

| id | proves | cannot prove |
|----|--------|--------------|
| `cluster.reachable` | kubectl reaches the API server on the expected context | nothing about workload health |
| `cluster.namespaces` | the declared namespaces exist | nothing about their contents |
| `cluster.workloads` | every Deployment/StatefulSet/DaemonSet in those namespaces has all declared replicas Ready | readiness is the probe's opinion; a workload with no readiness probe passes while broken |
| `cluster.pvcs` | each declared PVC is `Bound` | nothing about the data on it, nor about PVCs nobody declared |
| `cluster.fleet` | the Agones fleet exists and carries ≥ `VERIFY_FLEET_MIN_REPLICAS` GameServers | nothing about which map those pods serve — that is layer 3 |
| `cluster.autoscaler` | no `FleetAutoscaler` targets **any** fleet in `VERIFY_NAMESPACES` whose pod template pins one `GAMESERVER_MAP_ID` for every replica | nothing about fleets outside `VERIFY_NAMESPACES`, and nothing about a map id supplied per pod through `valueFrom` — that case is reported as unpinned and the rule stands down. It also says nothing about whether a *permitted* autoscaler is correctly **sized**: buffer sizing is a capacity question and nothing here measures capacity |
| `cluster.restarts` | no container in the namespaces restarted within the last `VERIFY_RESTART_WINDOW` seconds (default 1800), **and** every container is `Running` right now — so an active crash loop fails at any age | restarts **older** than the window are a WARN naming every container, and are not judged: the check says nothing about why they died. It also cannot see a crash that predates the current pod, because `restartCount` resets when a pod is recreated |
| `cluster.secrets` | each declared Secret exists and every key decodes to a non-empty value | nothing about the value being *correct*. Values are never printed — only key names and byte lengths |
| `cluster.log_collector` | the log collector named by `VERIFY_LOG_COLLECTOR` (`<namespace>/<daemonset>`, `rpg-k8s-logging/alloy` on both k8s targets) exists, is scheduled on at least one node with ready equal to desired, and the Service `loki` in that namespace has an EndpointSlice address. **FAIL** when the namespace or the DaemonSet is absent, desired is 0, or ready differs from desired. **WARN** when it is Ready but the Service has no address. SKIP when `VERIFY_LOG_COLLECTOR` is empty | that a log line reached Loki: it does not query Loki or read Alloy's own log, it cannot see a collected namespace whose Role is missing (Alloy logs a `403` for it), and the address is the one `connect-loki.sh` wrote, not proof that Loki answers on it |
| `cluster.hub_rbac` | the Studio hub identity named by `VERIFY_HUB_RBAC` (`<namespace>/<serviceaccount>`, `rpg-k8s-hub/studio-hub` on both k8s targets) holds exactly the rights of `k3s/hub_contract.py`: the ServiceAccount exists; in `rpg-k8s-realtime`, `rpg-k8s-data` and every `rpg-k8s-realtime-<game>` that `gateway-config` lists, the Role `studio-hub` equals the allow-list triple for triple and its RoleBinding has the one subject and the one `roleRef`; no RoleBinding in any namespace outside that list and no ClusterRoleBinding names the account (except `studio-hub-nodes`); no legacy `kubernetes.io/service-account-token` Secret exists for it; the ValidatingAdmissionPolicy `studio-hub-restart-only` and its binding equal the repository's (`patch deployments` is a restart only because of it); the opt-in node ClusterRole is absent or exact. **FAIL** on an extra verb, an extra resource or a missing triple, a rule with `resourceNames` or a `*`, a missing Role, RoleBinding or ServiceAccount, a foreign binding, a legacy token Secret, a missing, unreadable or edited policy or binding, or a node ClusterRole that differs from its allow-list. **PASS** says whether node access is not granted (opt-in) or enabled. SKIP when `VERIFY_HUB_RBAC` is empty | that a token is valid or unexpired; rights every ServiceAccount has through a binding to `system:serviceaccounts`, `system:authenticated` or `system:unauthenticated` (it cannot see those, see "What it cannot see" below); that the policy's CEL *evaluates* as intended (its text is compared, not run: the live dry-run in `docs/RUNBOOK.md` is the proof); or that the API server admits the account (no `can-i`, no impersonation). Games come from `gateway-config`'s `games`, so a rendered game namespace left out of it is reported as a foreign binding |

`cluster.fleet` reports **WARN** when the fleet is at size but has zero Ready
replicas (everything Allocated) **and** the fleet does not pin a fleet-wide
`GAMESERVER_MAP_ID`. On a fleet that does pin one — the map fleet — `ready=0` is
the designed steady state rather than a shortfall, and the check passes saying
so. Warning about the correct state trains the reader to reach for the fix that
breaks it. Either way `refusal.unknown_map` cannot reach the branch it tests in
that state, and its own SKIP says so.

`cluster.autoscaler` is a **FAIL**, not a warning, and it is the one check here
that guards a change nothing else can see. A buffer `FleetAutoscaler` on the map
fleet applies cleanly, brings a pod to `Ready`, and makes `cluster.fleet` look
*better* — while the spare pod self-registers as a second live server for
`map_01`, because the C# server registers at startup rather than on allocation.
Measured on k3d 2026-08-18: `1 -> 2` replicas put a second member into
`servers:map:map_01` 5.4 s later with no allocation involved. See **ADR-18** and
`backend/deploy/docs/K3S.md`. A fleet with a per-pod map id does not trip this
check, which is the point — it must stop being an error the moment the real fix
lands.

Since 2026-09-13 it **sweeps every Fleet in `VERIFY_NAMESPACES`** rather than the
single fleet a target names, because there are two fleets in `rpg-k8s-realtime`
now and the old form could not see an autoscaler placed on the other one. That
same change admitted the project's first `FleetAutoscaler` —
`app/70-fleetautoscaler-dungeon.yaml`, on the **dungeon** fleet, whose pods pin
no map id and register no map (ADR-26 decision 8), so its spare Ready pods are
idle instances rather than second live servers. Nothing was loosened to allow it:
a template with no `GAMESERVER_MAP_ID` already read as unpinned.
`tests/autoscaler_rule_test.sh` runs the rule offline against the real shape of
both fleets and shows the two different answers — FAIL for the map-pinned one,
PASS for the map-less one — so the prohibition can be demonstrated without
creating the forbidden object on a shared cluster:

```bash
bash backend/deploy/k8s/verify/tests/autoscaler_rule_test.sh
```

`cluster.restarts` is scoped by **time**, and this is a deliberate narrowing the
verdict prints out loud. `restartCount` is cumulative for the life of a pod and
is never reset, so on k3d a single restart of Docker or of the WSL2 host — which
terminates every container in the cluster with exit 255 — would fail a bare
`restartCount == 0` assertion on every deploy from then until somebody deleted
every pod. That check measures the box's uptime, not the deployment. Instead:

- **FAIL** — a container that restarted inside `VERIFY_RESTART_WINDOW` seconds
  (default `1800`), *or* that is not `Running` right now. A crash loop always
  satisfies one of those, at any age.
- **WARN** — a container whose only restarts are older than the window. It is
  named, with its previous exit code, reason and age, and the message states
  that outside the window the check proves nothing about why it died.

When every recent restart shares one timestamp across more than one namespace,
the failure additionally says so: a simultaneous cluster-wide termination is the
node or the container runtime going down, not a workload defect. That is
**diagnosis, not an exemption** — the check still fails, because a cluster that
lost every container minutes before the run has not been shown to have settled.
It clears on its own once the event is `VERIFY_RESTART_WINDOW` seconds old.

Keys that are legitimately empty are named one at a time in
`VERIFY_SECRETS_ALLOW_EMPTY="ns/name:key,key"` and print as `empty-by-config`.
The exemption is per key on purpose: an unset `REDIS_PASSWORD` looks exactly
like a forgotten one.

### Layer 2 — data tier reachability

| id | proves | cannot prove |
|----|--------|--------------|
| `data.pg_meta` | the meta instance answers, on the expected database, with a populated public schema (Nakama migrated it) | nothing about the content, nor about Nakama's own connection to it |
| `data.pg_game` | the game-state instance answers on the expected database, `schema_migrations` is at the expected version, `player_states` exists | nothing about rows being written — `flow.smoke` proves that |
| `data.redis_ping` | the shared Redis is reachable and accepting commands | nothing about contents or durability |
| `data.redis_policy` | `maxmemory-policy = noeviction` (**ADR-4**) | nothing about `maxmemory` itself or RDB/AOF |
| `data.nakama_health` | the Nakama process serves HTTP | **nothing about the Go plugin** — Nakama returns 200 with no plugin loaded |
| `data.nakama_plugin` | the `gateway_token` RPC exists, returns a signed token, and that token verifies locally under the shared `JWT_SECRET` | nothing about the gateway accepting it |

`data.redis_policy` is load-bearing rather than hygienic: this Redis is the
server registry and the event stream, not a cache. Any other policy silently
drops live registrations under memory pressure, and the symptom ("the map has no
server") appears far from the cause.

`data.nakama_plugin` exists because process liveness is not plugin liveness. It
is the difference between "Nakama is up" and "clients can obtain a token signed
with the secret the gateway verifies with".

### Layer 3 — the registry contract

| id | proves | cannot prove |
|----|--------|--------------|
| `registry.one_server` | exactly one non-expired `servers:id:*` hash carries `map_id = $VERIFY_MAP_ID` (**ADR-2**) | nothing about an in-memory registry (`--backend=memory` is invisible from outside), nothing about other maps |
| `registry.addr_qualified` | the advertised address carries a real host — a hostless `:9000`, `0.0.0.0:…` or `[::]:…` fails | it does not prove the host is reachable from the *client's* network |
| `registry.transport_kcp` | every live registration says `transport = kcp`, the only gameplay transport (the gateway refuses to assign anything else; empty no longer means TCP) | not that the advertised **UDP** address is reachable -- `registry.addr_kcp_join` proves that. Replaces `registry.addr_dialable`, a TCP connect that is meaningless on a UDP port |
| `registry.addr_kcp_join` | `probe enterworld` (gateway over TCP, then the advertised game server over **KCP/UDP**) completes `MsgJoinToken`: output carries `kcp_join=ok`. Needs `VERIFY_TRANSPORT_KEY` equal to the fleet's `transport-key`. The probe joins in legacy JSON, so a `GAMESERVER_SEALED=require` server answers `encoding_cannot_seal` (`join_reply=refused_encoding_cannot_seal`) -- decided after the token is verified, so it proves the same path; a wrong key or unreachable port reads `kcp_join=timeout`, any other refusal `kcp_join=rejected`. **This is a real join with server-side side effects** (see below) | reachability from the *client's* network, and the gameplay loop (`flow.smoke`) |

**`registry.addr_kcp_join` is not read-only.** The game server decides the
`encoding_cannot_seal` refusal only *after* it has admitted the player
(`GameServer.cs`, the join handler: `_admission.Commit`, then
`PlayerJoined`, `NotifyPlayerCountChanged`, `NotifyAgonesAllocatedOnce` and the
`_everHadPlayer` latch, then the refusal). So even on a
`GAMESERVER_SEALED=require` server one probe run:

- spawns an entity for the probe's fresh `verify-*` user and holds an admission
  slot until the connection is torn down; the teardown then puts the entity in
  the normal reconnect hold (30 s map / 60 s dungeon), and hold expiry saves its
  player state (a `player_states` row when the server has `GAME_DB_URL`);
- counts a `PlayerJoined`/`PlayerLeft` pair in the metrics and refreshes the
  registry player count;
- reports **Agones `Allocate`** once per process: a `Ready` GameServer becomes
  `Allocated` and stays so (there is no un-allocate);
- latches "ever had a player", which on a **dungeon** instance lets the pod shut
  itself down once it empties (ADR-26).

On a server that is **not** in `require` mode the join is simply accepted: the
probe really enters the world, then drops the connection (it never sends an
input), with the same consequences. Do not point it at a `Ready` server you do
not want allocated; `flow.smoke` already makes a real join of its own, so the
CD post-deploy run makes two. Running the suite against production needs
explicit authorization, as for any action with side effects; set
`PROBE_KCP_JOIN=0` to stop the probe at the gateway hop (the check then fails,
since it requires `kcp_join=ok`).

Liveness is read from the `servers:id:*` hashes, never from the
`servers:map:{map_id}` index — the index has no TTL and outlives dead servers,
so it is pruned lazily and would otherwise over-count.

`registry.addr_qualified` is the check that must never regress: a listen-style
address is what made the whole Agones path unusable, and it *works by accident*
on a single host because the client rewrites it to loopback. A **loopback**
address is accepted only where `VERIFY_ADDR_ALLOW_LOOPBACK=1` (k3d node ports
mapped onto the host), and even then only as a **WARN** that names the
limitation. On the k8s target the flag is `0`, so loopback fails.

### Layer 4 — the flow

| id | proves | cannot prove |
|----|--------|--------------|
| `flow.smoke` | Nakama auth → `gateway_token` → `MsgAuth` → `MsgEnterWorld` → a **direct dial of the advertised address** → input/snapshot → the `player_states` write → the reload after the reconnect hold | one client on one map: nothing about concurrency, capacity, or any other map |

This runs the existing `backend/smoketest` — it does not reimplement it — with
the two flags that make it strict:

- `--strict-addr`: a listen-style `ServerAddr` is a hard failure instead of
  being silently rewritten to loopback. That rewrite once hid the exact defect
  this suite is here to catch.
- `--require-db`: a persistence check that cannot run **fails** instead of
  skipping, so "no DSN configured" cannot read as green. With
  `VERIFY_GAME_DB_URL` unset the check still runs the realtime flow but reports
  **WARN**, naming what was not proven.

The binary is taken from `VERIFY_SMOKETEST_BIN`, or built from
`backend/smoketest` on demand when that variable is empty. A missing binary is a
property of the runner, not of the deployment, so it is never allowed to become
a coverage gap — but a `VERIFY_SMOKETEST_BIN` that is *set* and not executable
fails loudly with the path, rather than falling back and blaming the toolchain.

### Layer 5 — the client

| id | proves | cannot prove |
|----|--------|--------------|
| `client.playmode` | the real Unity client, with its real netcode package, completed its live-backend PlayMode tests against **this** gateway and Nakama — asserted from the NUnit XML | nothing if the XML is stale or was produced against a different backend; the suite prints the file mtime so that is visible |

**This suite never launches Unity.** The Editor for `IndieRPGMMOAdventure` has
exactly one driver; a second Unity process on the same project fights over the
`Library` lock and produces fake package-resolution errors. So the contract is:
the suite prints the exact invocation, the operator runs it, and the suite
asserts on the resulting XML (`total` / `passed` / `failed` on the root element,
`test-case` elements for the failures). No XML → visible SKIP, never a pass.

The invocation, with the deployment's own addresses substituted:

```
CUVARA_GATEWAY_HOST=127.0.0.1  CUVARA_GATEWAY_PORT=8000
CUVARA_NAKAMA_HOST=127.0.0.1   CUVARA_NAKAMA_PORT=7350
CUVARA_NAKAMA_SERVER_KEY=defaultkey  CUVARA_MAP_ID=map_01
Unity.exe -batchmode -projectPath E:\SecretProject\IndieRPGMMOAdventure \
  -runTests -testPlatform PlayMode \
  -testResults <abs>\playmode.xml -logFile <abs>\playmode.log
```

Then:

```
./verify.sh --target dev-agones --layer 5 --unity-results /abs/playmode.xml
```

`VERIFY_UNITY_MIN_TESTS` guards the other direction: a run where the filter
matched almost nothing still reports `failed=0`, so set it once the expected
PlayMode count is stable and a shrunken run fails instead of passing.

### Layer 6 — the refusals

A deployment that only serves the happy path is not verified.

| id | proves | cannot prove |
|----|--------|--------------|
| `refusal.unknown_map` | a map no fleet hosts gets the **terminal** refusal `"map is not available"`, not the retryable `"server is starting, retry shortly"` | it costs one unreclaimable GameServer to run, and is **INCONCLUSIVE** when the fleet has no Ready replica |
| `refusal.alloc_wait` | the gateway binary exits rather than starting with an allocation wait that outlives the client heartbeat | it tests the **image**, not the running gateway's configured value |
| `refusal.split_world` | at most one live server per `map_id`, and that the gateway's own duplicate-detection warning agrees with the registry | it cannot manufacture a split, so a clean run proves the detector was correctly silent, not that it fires when it should |

**`refusal.unknown_map` is opt-in** (`--allow-allocation` /
`VERIFY_ALLOW_ALLOCATION=1`) and skips loudly otherwise. Probing an unserved map
makes the gateway attempt one Agones allocation; Agones has no un-allocate and
the gateway has no `Deallocate`, so that GameServer is consumed permanently. On
a `replicas: 1` fleet that is the whole fleet. Run it against a scratch
deployment, or one with spare Ready replicas. It distinguishes four outcomes and
only one of them is a pass:

| gateway answer | verdict |
|---|---|
| `RESULT=ok` (admitted) | FAIL — the gateway served a map no fleet hosts |
| `"map is not available"` | PASS |
| `"server is starting, retry shortly"` | FAIL — retryable refusal; every retry leaks a GameServer |
| `"all servers busy, retry shortly"` | SKIP (inconclusive) — the fleet had no `Ready` pod to allocate, so the branch under test was never reached. Expected for an empty fleet since #157, and not a gateway fault: that refusal allocates nothing, so retrying it is safe |
| `"no server available for map"` | SKIP (inconclusive) — since #157 this means the allocation failed for a reason *other* than an empty fleet (transport error, non-2xx, undecodable body); check the gateway logs before re-running |

`refusal.alloc_wait` runs a throwaway container: `--network none`, no published
ports, `--backend=memory`, expected to die on startup. It cannot touch the
running deployment.

`refusal.split_world` separates two different failures: a split world, and a
split world nobody noticed. With `VERIFY_GATEWAY_LOG_CMD` unset it reports
**WARN** — the absence of a split is proven, the detector is not.

## Running it

```bash
# whole suite
JWT_SECRET=<the deployment's secret> ./verify.sh --target dev-agones

# one layer at a time (1..6)
./verify.sh --target dev-agones --layer 3 --layer 4

# with the Unity results the operator produced
./verify.sh --target dev-agones --unity-results /abs/playmode.xml

# skips count as failures — use this as the release gate
./verify.sh --target dev-agones --strict

# what every check proves and cannot prove
./verify.sh --list
```

Exit code `0` = `VERIFY=PASS`, `1` = `VERIFY=FAIL`, `2` = the suite could not
run (bad target, missing `JWT_SECRET`).

**A run that verified nothing is `VERIFY=FAIL`.** Layers are selected by
**number**; `--layer data` matches no check, and until this rule existed it
printed `checks: 0 ... VERIFY=PASS` with exit 0. An empty selection, or a run in
which every check was skipped, now fails and says which.

**The Nakama scheme comes from the cluster, not the target file.**
`k8s-dev` and `k8s-stg` read the cluster's own meta-hop opt-in (the
`tls-cert-path` key of the `nakama-config` ConfigMap, ADR-24) through
`lib/nakama_endpoint.sh`. Opted in: `https://` with a pin read out of the
`nakama-tls` Secret and passed as `--cacert`. Not opted in: `http://`. An
explicitly set `VERIFY_NAKAMA_URL` always wins. This used to be a literal
`http://`, relying on `dev-up.sh` to export the https URL -- which works by hand
and never in CD, where `dev-up.sh` and `verify.sh` run in separate steps and an
export cannot cross them.

`JWT_SECRET` is required and never stored in a target file. The value the
running gateway uses:

```bash
docker inspect rpg-gateway --format '{{range .Config.Env}}{{println .}}{{end}}' | grep '^JWT_SECRET='
```

`docker exec <c> printenv` does **not** work on the distroless gateway image: it
returns the exec error text, which reads exactly like a value.

Requirements on the runner: `kubectl`, `curl`, `python3`, `bash` ≥ 4, and
whatever the target's exec prefixes need (`docker` for the compose data tier).
`go` is required **only** when `VERIFY_PROBE_BIN` and `VERIFY_SMOKETEST_BIN` are
unset, i.e. when the two binaries have to be built from source. Point both at
prebuilt binaries and the suite needs no Go toolchain at all — that is how CD
runs it.

### The log collector check

`cluster.log_collector` exists because the collector can be missing, or Ready but
cut off from Loki, while every other check is green: no client path uses it. It is
**opt-in per target**: a target that predates the collector (`dev-agones`) leaves
`VERIFY_LOG_COLLECTOR` empty, and the check SKIPs saying that log shipping is
unverified, which is not a statement that logs flow. `targets/k8s-dev.env` and
`targets/k8s-stg.env` set it to `rpg-k8s-logging/alloy` and list
`rpg-k8s-logging` in `VERIFY_NAMESPACES`, so the collector's pods are also held to
`cluster.namespaces`, `cluster.workloads` and `cluster.restarts`.
`VERIFY_LOG_SERVICE` (default `loki`) names the Service whose EndpointSlice is
read.

A missing address is a **WARN**, not a PASS and not a FAIL: the collector is
healthy and the logs are going nowhere, which is true after `lgtm` has been
recreated until `k8s/logging/connect-loki.sh` runs again, and which must not fail
a deploy because logs are not in the client path. The message names that script.
Not-ready and absent collectors FAIL. This is where a collector that never becomes
Ready fails the deploy: `k8s/dev-up.sh` only warns about it (logs are not in the
client path, so the rest of the stack is brought up first), and CD runs this suite
after `dev-up.sh`.

The decision is shown **offline** with fixtures, without a cluster:

```bash
bash backend/deploy/k8s/verify/tests/log_collector_test.sh
```

It runs the check's own function against a fake `kubectl` that answers only its
three reads, for an absent namespace, an absent DaemonSet, desired 0, a status that
is not filled in yet, ready below desired, no address, a healthy collector and a
target that declares no collector, and compares each verdict. It has
not been run against a live cluster: no cluster was touched.

`bash backend/deploy/k8s/verify/tests/dev_up_logging_test.sh` is the offline test of
the two log-shipping blocks of `dev-up.sh` (fake `kubectl`, no cluster), including
that a collector that does not become Ready warns and does not stop the script.

### The Studio hub check

`cluster.hub_rbac` exists because the Studio hub's rights are a security boundary that
can drift without any workload noticing: a Role widened by one verb, a game namespace
that never got its Role, or a binding added by hand all leave every other check green.
It is **opt-in per target**: a target with no `k8s/hub` (`dev-agones`) leaves
`VERIFY_HUB_RBAC` empty and the check SKIPs, saying that the hub's rights are
unverified. `targets/k8s-dev.env` and `targets/k8s-stg.env` declare
`rpg-k8s-hub/studio-hub`. What the hub may do, the rule table and the costs are in
[`../README.md`](../README.md), "The Studio hub identity".

How it decides. It reads live objects as JSON with `kubectl get` only (no create,
patch or delete) and compares them through `k3s/hub_contract.py`: `compare` for a Role or
ClusterRole, `bindings` for the bindings, `policy` for the admission policy and its
binding, `secrets` for the legacy-token listing. **No Secret value is read**: the one
Secret call is a `jsonpath` over `metadata.name`, `type` and the account annotation of the
Secrets in `rpg-k8s-hub` (names and types; `.data` is never requested). Rules are compared as (apiGroup, resource, verb) triples, never by Role name
or rule order, and in both directions (an extra triple and a missing one are both a
difference).

| State | Verdict |
|---|---|
| ServiceAccount `studio-hub` absent in `rpg-k8s-hub` | **FAIL** |
| Role `studio-hub` absent in an expected namespace | **FAIL** |
| Role has an extra verb, an extra resource, a missing triple, `resourceNames` or a `*` | **FAIL**, naming each triple |
| RoleBinding `studio-hub` absent, or with another subject or another `roleRef` | **FAIL** |
| Another RoleBinding in an expected namespace, **a RoleBinding in any other namespace** (`kube-system`, `agones-system`, `rpg-k8s-hub`, a game not in `gateway-config`), or any ClusterRoleBinding other than `studio-hub-nodes`, names the account (as ServiceAccount, as User `system:serviceaccount:rpg-k8s-hub:studio-hub`, or as Group `system:serviceaccounts:rpg-k8s-hub`). A binding to a group that contains every ServiceAccount or every user (`system:serviceaccounts`, `system:authenticated`, `system:unauthenticated`) is **not** that, so the cluster's own defaults pass | **FAIL** |
| A Secret of type `kubernetes.io/service-account-token` for `studio-hub` exists in `rpg-k8s-hub` (none is documented: the runbook mints bound tokens), or the Secrets cannot be listed | **FAIL** |
| ValidatingAdmissionPolicy `studio-hub-restart-only` or its binding is absent, or cannot be read (the API must serve `admissionregistration.k8s.io/v1`, Kubernetes 1.30 or newer) | **FAIL** (every Role of the allow-list grants `patch` on deployments) |
| The policy differs from `hub_contract.py`: an expression, `matchConditions`, `failurePolicy`, the resource rules, an `excludeResourceRules`, a `paramKind`; or the binding is not `validationActions: [Deny]`, carries a `namespaceSelector`, an exclusion or a `paramRef`, or names another policy | **FAIL**, one `differs: spec.<path>` line each |
| `gateway-config` cannot be read (NotFound or another error): the game list is unknown | **FAIL** |
| ClusterRole `studio-hub-nodes` differs from the node allow-list, or exists without its binding, or the binding exists without the ClusterRole | **FAIL** |
| Everything exact, no node ClusterRole | **PASS** ("node access NOT granted (opt-in ...)") |
| Everything exact, node ClusterRole present and exact | **PASS** ("node access ENABLED ...") |
| `VERIFY_HUB_RBAC` empty | SKIP |

Expected namespaces: `rpg-k8s-realtime` (realtime shape), `rpg-k8s-data` (data shape)
and `rpg-k8s-realtime-<game>` (realtime shape) for every game other than `cuvara` in
`gateway-config`'s `games`. That is the same list `dev-up.sh` derives from the same
ConfigMap; verify has no list of game namespaces of its own.

**What it does not prove.** Not that a token is valid or unexpired (it never sees one).
Not that the API server admits the account (no `kubectl auth can-i`, no impersonation).
**Not that the policy's CEL expressions evaluate as intended**: they are compared as
text with the repository's, so an edited expression is caught, but whether an API
server denies an image change is shown only by the server-side dry runs in
`docs/RUNBOOK.md` ("Studio hub: the live check"). RoleBindings are read in **every**
namespace (`kubectl get rolebindings -A`); the expected ones are checked in full and
any other that names the account is a FAIL.

Which subjects count as naming the account. The rule is decided **by subject, never by
the name of the binding**, so a future Kubernetes default (or one a cluster adds) cannot
break it by being called something new, and a binding that is called like a default but
lists the hub is still foreign:

| Subject | Names the hub? |
|---|---|
| `ServiceAccount` `studio-hub` (namespace `rpg-k8s-hub`, empty or missing) | yes |
| `User` `system:serviceaccount:rpg-k8s-hub:studio-hub` | yes |
| `Group` `system:serviceaccounts:rpg-k8s-hub` (every ServiceAccount of the hub's namespace: the hub alone) | yes |
| `Group` `system:serviceaccounts` (every ServiceAccount of the cluster) | no |
| `Group` `system:authenticated`, `system:unauthenticated` (every user) | no |

Kind and name are compared exactly. One subject that names the hub is enough, whatever else
the binding lists beside it. (A `ServiceAccount` subject with an empty or missing namespace
inside a RoleBinding of `rpg-k8s-hub` does not arise: that namespace is not inspected, as no
hub binding lives there.)

**What it cannot see: rights every ServiceAccount has through a broad group.** The hub's
token is in `system:serviceaccounts` and `system:authenticated`, so it holds whatever any
binding gives those groups, and a binding that gives a broad role to one of them (for
example `edit` to `system:serviceaccounts`) widens the hub together with every other
ServiceAccount. The check does not see that, on purpose: those groups are how Kubernetes
binds its own defaults, so reading them as "names the hub" made the check FAIL on every
stock cluster (the live QA of this branch, on k3s v1.35.5, with
`system:service-account-issuer-discovery`). If a cluster adds such a binding it is a
cluster-wide decision, reviewed as one, not something the hub check can prove absent.

The Kubernetes defaults bound to those groups that this repository knows of (all labelled
`kubernetes.io/bootstrapping: rbac-defaults`, all read-only, none grants a resource of the
hub's namespaces):

| ClusterRoleBinding | Group | What it grants |
|---|---|---|
| `system:service-account-issuer-discovery` | `system:serviceaccounts` | `get` of four non-resource URLs: `/.well-known/openid-configuration`, `/openid/v1/jwks` (and the slashed variants); the object the QA read live |
| `system:basic-user` | `system:authenticated` | `create` of SelfSubjectAccessReview, SelfSubjectRulesReview and SelfSubjectReview (what `kubectl auth can-i` uses) |
| `system:discovery` | `system:authenticated` | `get` of the API discovery URLs (`/api`, `/apis`, `/version`, `/openapi`, ...) |
| `system:public-info-viewer` | `system:authenticated`, `system:unauthenticated` | `get` of `/healthz`, `/livez`, `/readyz`, `/version` |

A distribution or an add-on (Agones, a CNI, an ingress controller) can add more; each one a
cluster has shows up in `kubectl get clusterrolebindings -o json` with a broad group as its
only subject. None of them is read by the check.

**Unreadable `gateway-config`.** If the ConfigMap `gateway-config` cannot be read
(NotFound or any other error) the game list is unknown, not empty, so the check **FAILs**
saying the hub's per-game Roles are unverified. An existing ConfigMap with an empty
`games` value is a PASS over `rpg-k8s-realtime` and `rpg-k8s-data` (`cuvara` only).

**Deploy consequences.** The two k8s targets declare the hub, so on a cluster where
`k8s/hub` was never applied the check **FAILs**; CD's `dev-up.sh` applies it (the
admission policy first, then the Roles) before this suite runs, so **a cluster serving
only the default game needs no manual step**. `dev-up.sh` does not apply the per-game
pair, so **a cluster whose `gateway-config` names a non-default game must have that
game re-rendered and applied before this change is deployed**
(`python backend/deploy/k8s/games/render.py --game <game> --nakama-tls <on|off> | kubectl apply -f -`;
read `k8s/games/README.md` first). `dev-up.sh` now stops in a preflight, before the data
and app tiers change, for a listed game without its Role and for an API that cannot serve
the policy; this check is the backstop. CD runs this suite after `dev-up.sh`.

The decision is shown **offline**, with fixtures and without a cluster:

```bash
bash backend/deploy/k8s/verify/tests/hub_rbac_test.sh
```

It runs the check's own function against a fake `kubectl` that answers only `get`
reads, with fixtures that `tests/hub_rbac_fixture.py` writes from the contract's own
tables. It shows PASS for the exact state (with and without the node ClusterRole, and
for rendered non-default games), FAIL for a missing ServiceAccount, an extra verb, an
extra resource, a missing rule, a wildcard, `resourceNames`, a missing Role or binding
in a game namespace, a wrong subject, a `roleRef` to `cluster-admin`, a foreign
RoleBinding or ClusterRoleBinding, each way the admission policy or its binding can be
wrong (absent, unreadable, an edited expression, `matchConditions` removed, `failurePolicy:
Ignore`, a wrong operation or resource, an exclusion, Warn/Audit instead of Deny, a
`namespaceSelector`), a binding that names the hub in `kube-system`, `rpg-k8s-hub` or an
unlisted game, a legacy token Secret, and each way the node ClusterRole can be wrong, and
SKIP for a target that declares no hub. It has not been run against a live cluster by
this change. `bash backend/deploy/k8s/verify/tests/dev_up_hub_test.sh` is the offline
test of the two Studio hub blocks of `dev-up.sh` (fake `kubectl`; the apply block applies
exactly the four files by name, the policy before the Role, never `optional/`, and stops
on a failed policy apply; the preflight reads only and stops before anything is applied).

## Adding a target

Copy `targets/k8s-dev.env` and fill it in. Every value is deliberately explicit
rather than defaulted, so an unfinished migration surfaces as a failing check
instead of a silent default. The data-tier checks take **exec prefixes** rather
than DSNs:

```bash
VERIFY_REDIS_EXEC="docker exec rpg-redis"                                  # compose
VERIFY_REDIS_EXEC="kubectl --context k3d-rpg-dev exec -n rpg-data sts/redis --"  # in-cluster
```

Only the prefix changes between deployments; the assertions do not.
