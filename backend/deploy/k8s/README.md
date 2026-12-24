# Dev on k3s/Agones

> **Post-MVP, not on the MVP deploy path.** The MVP deploy path is docker compose (`DEPLOY_MODE=containers`). No k3d cluster runs this stack at develop `fe029dd4` (checked 2026-12-23). See [K3S.md](../docs/K3S.md#mvp-deploy-path-recorded-2026-12-23).

The dev environment runs **entirely** inside the k3d cluster `k3d-rpg-dev`: the
data tier, Nakama, the gateway and the Agones map fleet are all k8s workloads
that reach each other over cluster DNS. No docker compose container is in the
path and nothing is addressed by `host.k3d.internal`.

That last point is the whole reason this exists. Dev used to be a hybrid — game
servers under Agones, everything else in compose, reached from the pods by the
`host.k3d.internal` alias. ADR-15 decision 4 calls that the worst place to stop,
because the alias is exactly what makes the deployment work on one machine and
nowhere else.

| Namespace | What is in it |
|---|---|
| `rpg-k8s-data` | `postgres-meta`, `postgres-game`, `redis` (StatefulSets, one PVC each), `nakama` |
| `rpg-k8s-realtime` | `gateway` Deployment (1 replica, `hostPort` 7000, `strategy: Recreate`) + two ClusterIP Services, `map-servers-dotnet-k8s` Fleet |
| `rpg-k8s-logging` | The log collector: the `alloy` DaemonSet, its ServiceAccount `rpg-log-collector`, the ConfigMaps `alloy-config` and `alloy-env`, and the selector-less Service `loki` that leads to the compose Loki (see [Logs](#logs)) |
| `rpg-k8s-hub` | The Studio hub's identity: the ServiceAccount `studio-hub` and nothing else. **No workload ever runs here.** Its rights are Roles in the other namespaces (see "The Studio hub identity") |
| `rpg-realtime` | The **pre-cutover** fleet. Scaled to 0. Kept as the rollback target |

Manifests: `data/` (kustomize), `app/` (numbered, applied in order),
`logging/` (numbered, applied in order) and `hub/` (three numbered files applied in
order, plus the opt-in `hub/optional/node-access.yaml`). Read `app/README.md` for the
app tier's own design notes.

**Other games (ADR-33 leg 5).** `app/` is the default game, `cuvara`, and stays
as it is. A non-default game gets its own namespace `rpg-k8s-realtime-<game>`
with a ResourceQuota, fleets `<game>-map-servers-dotnet-<env>` and
`<game>-dungeon-servers-dotnet-<env>` (`GAMESERVER_GAME_ID` from the namespace's
own `gameserver-config` key `game-id`, no `JWT_SECRET`), a Secret template and
the gateway's allocate Role there, the log collector's read Role there
(`rpg-log-collector`) and the Studio hub's Role + RoleBinding there
(`studio-hub`) — all rendered from `app/` by
`games/render.py`, never hand-copied. Fleet names are capped at 51 characters
because Agones 1.59.0 names pods fleet + 12. Nothing is instantiated for a real
second game and `dev-up.sh` applies none of it. Read `games/README.md`.

`dev-up.sh` does **check** every game the gateway serves before it applies any
workload (MULTI-GAME-CROSS-REVIEW MG-02). Only the two namespaces
(`data/namespace.yaml`, `app/00-namespace.yaml`) are applied first, so the
Secrets have somewhere to live on a first deploy; the checks then run, read-only,
before the data tier, the app tier or any fleet is applied, so a refused deploy
leaves no new pod holding a shared key. It reads `gateway-config`'s `games` key,
parsed like the gateway's `GAMES` (blank, or a ConfigMap that does not exist yet,
means cuvara only; an invalid entry is refused), and refuses to continue when:

- `rpg-k8s-realtime/rpg-app-secrets` is absent, or its `jwt-secret` differs from
  `rpg-k8s-data/nakama`'s `JWT_SECRET`;
- any key of any game's join keyring (`join-token-secret` for cuvara, which is
  always checked, and `join-token-secret-<game>` in `rpg-k8s-realtime`'s
  `rpg-app-secrets` for every other game) equals any `jwt-secret` key;
- two games' join keyrings share a key;
- a listed non-default game has no `join-token-secret-<game>`, or one with no
  non-empty key (it is listed, so the deploy must serve it);
- `rpg-k8s-realtime-<game>/rpg-app-secrets` is absent (apply the game's Secret
  first: `games/render.py --game <game> --nakama-tls off --print secret-template`), or its
  `join-token-secret` is not the same ordered key list as the gateway's
  `join-token-secret-<game>`.

Keyrings are compared key by key after the gateway's parsing (split on `,`,
trim, drop empty entries). The trim is Go's `strings.TrimSpace` reproduced byte
for byte in any locale: ASCII whitespace plus U+0085, U+00A0, U+1680,
U+2000-U+200A, U+2028, U+2029, U+202F, U+205F and U+3000 at either end of an
entry, never inside one. `gateway-config`'s `games` entries are trimmed the same
way. Messages name games and Secret keys, never a value.
The block sits between the `# BEGIN app-secret and join-keyring checks` and
`# END app-secret and join-keyring checks` lines of `dev-up.sh`;
`verify/tests/secret_check_test.sh` extracts exactly that span, runs it against
a fake `kubectl` on a nonexistent context, and fails if the block ever moves
below the first workload apply.

## Bring dev up

```bash
cd backend/deploy/k8s
./dev-up.sh
```

Idempotent, and the same script CD runs in `DEPLOY_MODE=k8s`, so the box and CI
cannot drift apart. It imports images into the k3d node, applies both tiers,
pins the image tags, retires the legacy fleet and the compose stack, starts
the published host ports, and applies the log collector (see [Logs](#logs)).

The Secret is **not** in the repo. `app/30-secret-template.yaml` is a template;
fill a copy outside the tree and apply it before the first run (on a fresh
cluster, `kubectl apply -f app/00-namespace.yaml` first, or let `dev-up.sh`
create the namespace and stop at the check). Its `join-token-secret` must share
no key with its `jwt-secret`; with more than one game, see the per-game join
keyring checks under "Other games" above.

### Logs

The pod logs of every `rpg-k8s-*` namespace are shipped to the Loki that runs in
the compose `lgtm` container on the host. `dev-up.sh` applies `logging/` after the
data and app tiers exist and after the compose stack is retired and the ports are
checked. What the log collector is, how it reaches Loki and what it can and cannot
do is in [`../docs/MONITORING.md`](../docs/MONITORING.md), "Logs on k8s". In short:

| Piece | What it is |
|---|---|
| `logging/00-namespace.yaml` … `60-loki-service.yaml` | Namespace `rpg-k8s-logging` (Pod Security `restricted`, `warn` and `audit` only), ServiceAccount `rpg-log-collector`, the Roles, ConfigMaps `alloy-env` and `alloy-config`, the `alloy` DaemonSet, and the selector-less Service `loki` |
| `logging/20-rbac.yaml` | One Role and RoleBinding named `rpg-log-collector` in each of `rpg-k8s-realtime`, `rpg-k8s-data` and `rpg-k8s-logging`: `get`/`list`/`watch` on `pods` and `get` on `pods/log`, nothing else. **No ClusterRole, no hostPath.** The Role of a non-default game's namespace comes from `games/render.py` |
| `logging/config-k8s.alloy` + `logging/generate-config.py` | The Alloy config. `40-alloy-config.yaml` is **generated** from `config-k8s.alloy` and the `level` stage of `../monitoring/alloy/config.alloy`; do not edit it, run `python3 backend/deploy/k8s/logging/generate-config.py` (`--check` exits 1 on drift) |
| `logging/connect-loki.sh` | Attaches the `lgtm` container to the cluster's Docker network (`k3d-<cluster>`) and writes its address into the EndpointSlice `loki-lgtm` of the Service `loki`. Publishes no port. Idempotent; `--dry-run` changes nothing |

What `dev-up.sh` does for the collector, in order:

1. Before the first apply it resolves the environment name (the `env` label of
   every log line): `DEPLOY_ENVIRONMENT` if set, otherwise `dev` for context
   `k3d-rpg-dev` and `staging` for `k3d-rpg-stg`. Another context has to set
   `DEPLOY_ENVIRONMENT`, or the script stops before it applies anything.
2. Applies `00-namespace.yaml`, `10-serviceaccount.yaml` and `20-rbac.yaml`.
3. Applies `alloy-env` from `30-alloy-env.yaml` with two values replaced:
   `deploy-environment` (the name from step 1) and `log-namespaces` (the three
   fixed namespaces plus every game namespace, `rpg-k8s-realtime-<game>`, from the
   games the gateway serves). Then `40-alloy-config.yaml`, `50-daemonset.yaml` and
   `60-loki-service.yaml`.
4. Restarts `daemonset/alloy` only when `alloy-config` or `alloy-env` changed
   (Alloy does not reload a ConfigMap) and the DaemonSet already existed.
5. Warns (and goes on) for a game namespace that has no `rpg-log-collector` Role,
   and prints the `render.py` command that applies it.
6. Runs `logging/connect-loki.sh`. If docker answered and `lgtm` is not running it
   warns, deletes the EndpointSlice and exits 0, so a missing Loki does not fail
   the deploy. If docker could not be asked at all (missing, or no output with a
   non-zero status) it warns, leaves the existing EndpointSlice as it is and exits
   0. A non-zero exit is reported as a warning.
7. Waits for `daemonset/alloy` to roll out (`LOG_ROLLOUT_TIMEOUT`, default `180s`).
   A collector that does not become Ready **does not stop the script**: it prints a
   GitHub `::warning::` line and a WARN on stderr with the tail of the collector's
   log and the commands to look at it, and goes on. Logs are not in the client
   path; `verify`'s `cluster.log_collector` FAILs on a collector that is not Ready,
   and CD runs verify after `dev-up.sh`, so the deploy still fails there, after the
   rest of the stack is up and verified.

Offline tests of this (no cluster, fakes only): `verify/tests/dev_up_logging_test.sh`
(the two `dev-up.sh` blocks, including the not-Ready warning),
`logging/tests/test_connect_loki.py` (`connect-loki.sh`) and
`verify/tests/log_collector_test.sh` (the check).

Nothing of this has been run against a cluster yet; every run-time behaviour is
not yet observed (the list of what the first live run must show is in
`MONITORING.md`).

**Check.** `verify/` has the layer-1 check `cluster.log_collector`: it FAILs when
the `rpg-k8s-logging` namespace or the `alloy` DaemonSet is absent, when the
DaemonSet is scheduled on no node, or when ready is not equal to desired; it WARNs
when the collector is Ready but the Service `loki` has no EndpointSlice address
(Loki not attached); it PASSes otherwise. It does not prove that a line reached
Loki. Details in [`verify/README.md`](verify/README.md). `k8s-dev.env` and
`k8s-stg.env` declare it (`VERIFY_LOG_COLLECTOR="rpg-k8s-logging/alloy"`) and
list `rpg-k8s-logging` in `VERIFY_NAMESPACES`.

**Log keys in the ConfigMaps** (all `optional: true` in the workloads, so an older
ConfigMap keeps working):

| ConfigMap (namespace) | Key | Container env | Default |
|---|---|---|---|
| `gateway-config` (`rpg-k8s-realtime`) | `log-level` | `LOG_LEVEL` | `info` |
| `gameserver-config` (`rpg-k8s-realtime` and every rendered game namespace) | `log-level` | `GAMESERVER_LOG_LEVEL` | `Information` |
| `gameserver-config` (same) | `log-format` | `GAMESERVER_LOG_FORMAT` | `json` |

The game server logs JSON by default; `log-format: text` gives plain lines, which
ship with `level="unknown"`. Changing a
value needs a restart of the workload, see
[`../docs/RUNBOOK-local-dev.md`](../docs/RUNBOOK-local-dev.md), "Seeing logs from
the k8s cluster".

### The Studio hub identity

The Studio hub is an operator web tool that runs **outside** the cluster. It reaches
the Kubernetes API with the credentials of one ServiceAccount, `studio-hub`, and
everything it may do is a set of namespaced Roles plus **one admission policy that
narrows its `patch deployments` to a rollout restart**. The manifests are in `hub/`, the
single copy of the allow-list in code is `../k3s/hub_contract.py`, and the operator
procedures (mint, rotate and revoke the token, read the CA, the SSH forward, the node
file) are in [`../docs/RUNBOOK.md`](../docs/RUNBOOK.md), "Studio hub token".

| Piece | What it is |
|---|---|
| `hub/00-namespace.yaml` | Namespace `rpg-k8s-hub`. **Nothing ever runs in it**, and it holds no Service, no ConfigMap and no Secret manifest. |
| `hub/10-serviceaccount.yaml` | ServiceAccount `studio-hub`, `automountServiceAccountToken: false`. |
| `hub/15-admission-policy.yaml` | **Cluster-scoped.** `ValidatingAdmissionPolicy` + `ValidatingAdmissionPolicyBinding` `studio-hub-restart-only`: for the hub's username only, an update of a Deployment is allowed only when nothing but the pod template annotation `kubectl.kubernetes.io/restartedAt` changed. **This is what makes "restart only" true** (see "What the token can do"). Needs Kubernetes 1.30 or newer. |
| `hub/20-rbac.yaml` | Role + RoleBinding, both named `studio-hub`, in `rpg-k8s-realtime` and `rpg-k8s-data`. The subject is the ServiceAccount above and no other. |
| `games/render.py` | The same pair in every non-default game namespace `rpg-k8s-realtime-<game>`, with the realtime rules. |
| `hub/optional/node-access.yaml` | **Opt-in.** ClusterRole + ClusterRoleBinding `studio-hub-nodes`. `dev-up.sh` never applies it. |

**The cluster-scoped property, stated exactly.** It used to read "no cluster-scoped
object by default". It now reads: **no ClusterRole and no ClusterRoleBinding by default;
one admission policy (and its binding) that only restricts the hub.** A
ValidatingAdmissionPolicy has no namespaced form, so the policy is cluster-scoped; it
matches one username, can only deny, and grants nothing. The binding carries no
namespace selector on purpose: the hub has a Role in every game namespace `render.py`
creates later, no label is common to exactly those namespaces, and a selector that missed
a new one would fail open there. Outside `optional/` there is otherwise no ClusterRole
and no ClusterRoleBinding for the hub, no Role in `rpg-k8s-hub`, `rpg-k8s-logging`,
`agones-system` or `kube-system`, and no token anywhere in the repository.

**Why its own namespace, and not `rpg-k8s-realtime`.** A ServiceAccount can be
mounted by any pod created in its namespace. `rpg-k8s-realtime` runs workloads (the
gateway, the game-server fleets), and the hub itself may patch a Deployment there. If
the identity lived there, a pod the hub patched, or anyone able to create a pod in that
namespace, could mount the hub's rights and carry them out of the cluster. In
`rpg-k8s-hub` nothing runs, so the only way to act as the hub is a token an operator
minted by hand. Deleting the namespace deletes the ServiceAccount and with it every
token ever minted for it.

#### What the hub can do: the rule table

Rules are written and compared as (apiGroup, resource, verb) triples; `""` is the core
group. No rule has `resourceNames`, a `*` or a `nonResourceURLs`.

**Realtime shape**: `rpg-k8s-realtime` and every `rpg-k8s-realtime-<game>`.

| apiGroup | resources | verbs |
|---|---|---|
| `""` | `pods` | `get`, `list`, `watch`, `delete` |
| `""` | `pods/log` | `get` |
| `""` | `events`, `services` | `get`, `list`, `watch` |
| `events.k8s.io` | `events` | `get`, `list`, `watch` |
| `apps` | `deployments` | `get`, `list`, `watch`, `patch` |
| `apps` | `statefulsets`, `replicasets` | `get`, `list`, `watch` |
| `agones.dev` | `fleets`, `gameserversets` | `get`, `list`, `watch` |
| `agones.dev` | `fleets/scale` | `get`, `update`, `patch` |
| `agones.dev` | `gameservers` | `get`, `list`, `watch`, `delete` |
| `autoscaling.agones.dev` | `fleetautoscalers` | `get`, `list`, `watch`, `patch`, `update` |
| `allocation.agones.dev` | `gameserverallocations` | `create` |

**Data shape**: `rpg-k8s-data`. The first six rows only: no Agones group at all,
because no Agones object lives there. Its only writes are `delete pods` and
`patch deployments` (rollout restart of Nakama, **only while the admission policy
holds**).

**Node shape (opt-in)**: ClusterRole `studio-hub-nodes`, present only when an operator
has applied `hub/optional/node-access.yaml`.

| apiGroup | resources | verbs |
|---|---|---|
| `""` | `nodes` | `get`, `list`, `watch`, `patch` |
| `""` | `pods` | `list` |
| `""` | `pods/eviction` | `create` |

**Decision: the node ClusterRole grants no owner reads.** `kubectl drain` classifies each
pod by looking up its owner (`get` on DaemonSets, and on whatever else owns a pod), and the
node file deliberately has no `apps/daemonsets` get nor any other owner read. So a
kubectl-style drain that looks owners up is **not supported** with this identity; it
answers Forbidden. The hub's drain is its own loop: list the pods on the node
(`pods list`, filtered by `spec.nodeName`) and create an eviction for each one
(`pods/eviction create`). Deciding which pods to skip (DaemonSet or mirror pods) then
rests on what the pod object itself says (its `ownerReferences` and annotations), not on
a second read. No rule was added for this.

In operator terms: the hub can read what runs and what the cluster says about it (pods,
logs, events, services, Deployments, StatefulSets, ReplicaSets and the Agones Fleets,
GameServers, GameServerSets and FleetAutoscalers); restart a pod and remove a
GameServer by deleting it; rollout-restart a Deployment (and, through the policy,
only restart it); scale a Fleet; change a FleetAutoscaler's policy; allocate a game server by hand; and, with the node file, list
nodes, cordon and drain.

#### What it cannot do

- **No Secret access, in any namespace, with any verb.** No ConfigMap access either: no
  listed hub feature needs one.
- No `pods/exec`, `pods/attach`, `pods/portforward`, no namespaced `pods/eviction`, and
  no create, update or patch on pods. The hub can read and delete a pod; it cannot run
  anything in a pod **directly**. Whether it can change a pod's spec **through a
  Deployment** depends on the admission policy: with it, no (restart only); without it,
  yes. The next section says exactly what the token can and cannot do either way.
- No write on StatefulSets, ReplicaSets, Services, Events or GameServerSets. No
  `patch`, `update`, `create` or `delete` on Fleets; no `create`, `patch` or `update` on
  GameServers; no verb but `create` on GameServerAllocations.
- No `namespaces`, no ClusterRole and no ClusterRoleBinding by default (the one
  cluster-scoped object is the admission policy, which only restricts). Nothing in
  `rpg-k8s-logging`, `agones-system` or `kube-system`, or in the namespace of any other
  stack.
- In `rpg-k8s-data`, nothing beyond reading, deleting a pod and patching a Deployment:
  no way to create or alter a database object, a StatefulSet, a Service or a ConfigMap.

#### Decisions inside the table

| Decision | Why |
|---|---|
| Fleet scaling is `fleets/scale`, **not** `patch fleets` | A patch on the Fleet would let the hub rewrite its whole template: image, env, ports, the Secret references. The scale subresource can only move `spec.replicas`. `get` lets a client read the subresource before writing; `update` and `patch` are the two ways a client writes it. |
| **No StatefulSet restart** (no write on StatefulSets) | `postgres-game`, `postgres-meta` and `redis` each have one replica, so `delete pod` already is the restart. `patch statefulsets` would add the power to rewrite a database's pod spec for nothing. |
| **No ConfigMaps** | No listed feature needs them. Add them only with a feature that does, as a change to `hub_contract.py` first. |
| **No Secrets** | See "What the token can do" for what remains (container logs). |
| `delete` on `pods` and `gameservers` | How the hub restarts a pod and removes a stuck or unwanted GameServer. A pod owned by a Deployment, StatefulSet or Fleet is recreated by its controller. |
| `create` on `gameserverallocations` | Takes a game server out of a Fleet's Ready pool by hand. Create-only: allocations are not stored objects. |
| `events` in both `""` and `events.k8s.io` | The same data; clients differ on which API they read. |
| FleetAutoscaler `patch` **and** `update` | Change the buffer policy, pause it. |
| `patch deployments` **plus the admission policy** | A rollout restart is a `patch`, and RBAC cannot narrow `patch` to one annotation. The policy does: it is what makes the grant a restart and nothing else. Offered together or not at all. |

#### What the token can do, with and without the admission policy

`patch` on a Deployment is a write to the **pod template**, and the pods are created by
the Deployment controller, not by the caller. So a token holding only `patch
deployments` needs no `create pods` to run a pod it designed.

| Write | With the policy (as deployed) | Without it (deleted, never applied, or a cluster that does not enforce it) |
|---|---|---|
| `patch deployments` (gateway and every game namespace's Deployments in `rpg-k8s-realtime*`, Nakama in `rpg-k8s-data`) | A rollout restart only: the policy allows an update by the hub only when nothing changed but the pod template annotation `kubectl.kubernetes.io/restartedAt`. Image, env, command, `securityContext`, volumes (hostPath), `replicas`, labels, every other annotation and the Deployment's own `ownerReferences`, `finalizers`, `name` and `generateName` are **refused**. | **Any pod template change.** None of our namespaces carries a Pod Security label (only `rpg-k8s-logging` does) and k3s/k3d enforce no level by default, so a template with `privileged: true`, `hostPID` and a `hostPath: /` mount is admitted and runs as root on the node. On a single-node k3s that reaches the node's credentials, which is **cluster-admin: the token is node-root-equivalent**. |

**It is the policy that makes "restart only" true.** The RBAC rule alone does not. The
policy exists only in the cluster: anyone with cluster-admin can delete it, which is why
`cluster.hub_rbac` FAILs when it, or its binding, is absent, is not `Deny`, or differs
from `../k3s/hub_contract.py`. `failurePolicy: Fail`: if the policy cannot be evaluated,
the hub's patch is refused, never allowed.

**The rest of a Deployment's object, field by field.** `patch deployments` writes the whole
object, not only `spec`, so the policy compares every field of the object that a client can
set. A Deployment's `metadata.ownerReferences` was missed at first: a reference to an owner
that does not exist makes the garbage collector delete the Deployment, a delete the Role
does not grant (found by the live QA of this branch; the first eight validations never
looked at it, and `finalizers` of the Deployment itself had the same gap).

| Field of the object | Can the hub change it? | What decides, and what follows |
|---|---|---|
| `spec.template` (pod spec, labels, finalizers, annotations) and the sibling `spec` fields | no, except the `restartedAt` template annotation | validations 1 to 7 |
| `metadata.labels`, `metadata.annotations` | no | validation 8 (the Deployment controller records its revision annotation through its own request, another username, which the policy does not see) |
| `metadata.ownerReferences` | **no** | validation 9: a fake owner would make the garbage collector delete the Deployment |
| `metadata.finalizers` | **no** | validation 10: a finalizer would make every delete of it, and of its namespace, wait until an admin removes it |
| `metadata.name`, `namespace`, `generateName` | no | validation 11 (the API refuses a change of the first two anyway; `generateName` is not validated on update) |
| `metadata.uid`, `creationTimestamp`, `deletionTimestamp`, `deletionGracePeriodSeconds` | no | the API server: immutable on update; a client cannot start a deletion by writing them. Not re-checked by the policy |
| `metadata.generation`, `resourceVersion`, `selfLink` | no effect | the API server resets or ignores them (a wrong `resourceVersion` is a conflict, never a change) |
| `metadata.managedFields` | **yes, and the policy does not compare it** | the field manager rewrites it on every patch, the legitimate restart included, so an equality check would deny the restart. It is bookkeeping of which manager owns which field: it carries no owner, finalizer or pod field and cannot start a deletion or change a spec. What the hub can do: drop or add manager entries, so a later `kubectl apply --server-side` by an operator re-takes the fields without a conflict. Accepted |
| `status` | no | an update of the main resource replaces it with the stored one; `deployments/status` is not granted |

The rows decided "by the API server" rest on how the API server behaves, which this
repository cannot prove offline; the live check in the runbook runs a dry-run for the two
that were found (`ownerReferences`, `finalizers`) and for the identity fields.

**Real powers that remain with the policy in place** (none needs a Secret):

- **Delete pods.** Any pod in the hub's namespaces: gateway (downtime on a single
  replica), Nakama, **PostgreSQL and Redis** (a restart of a database), game servers
  (players in them are disconnected). The owner recreates the pod.
- **Delete GameServers.** The same for a single game server.
- **Scale a Fleet** through `fleets/scale`: down to zero (no game servers), or up
  (bounded by the namespace quota where one exists).
- **Edit a FleetAutoscaler** (`patch`/`update`): the buffer size, pause it, and also any
  other field of its spec: the target `fleetName` and the policy type. A `Webhook` policy
  makes the Agones controller send an HTTP request to a URL the hub names: an outbound
  call from the controller's network position, carrying the fleet's status (no Secret).
- **Delete or wedge a FleetAutoscaler through its metadata (accepted).** The same hole as
  the Deployment's, left open here on purpose: a FleetAutoscaler `patch`/`update` can set
  `metadata.ownerReferences` to an owner that does not exist, and the garbage collector
  deletes the autoscaler; a `metadata.finalizers` entry makes its delete (and its
  namespace's) wait until an admin removes it. **Why no second policy:** the hub may
  already edit the autoscaler's whole `spec` (point it at another fleet, a buffer of zero, or a
  `minReplicas` that equals `maxReplicas`), which stops autoscaling just as well as deleting
  it, and it can already scale the fleet by hand; so the delete adds no capability, only
  loses the object, which the manifests in `k8s/app/` re-create (`dev-up.sh`, or `kubectl
  apply`). It touches availability of the dungeon fleet's buffer only: no pod template, no
  Secret, no node. A second policy would be one more cluster-scoped object whose
  expressions this repository cannot evaluate offline, for no capability removed. If that
  trade changes (the autoscaler starts to matter more than the spec edit), add a policy on
  `fleetautoscalers` with `ownerReferences`, `finalizers`, `name`, `namespace` and
  `generateName` equal, the same shape as validations 9 to 11, and extend `hub_contract.py`.
  `fleets/scale` cannot carry this: it is the CRD scale subresource, whose update writes
  back `spec.replicas` only (a `template` field is refused: `unknown field "spec.template"`,
  seen live); by the same handler it takes no `metadata` from the scale object but the
  `resourceVersion`, which the live check confirms with an `ownerReferences` patch on it.
- **Create GameServerAllocations**: take game servers out of the Ready pool by hand, and
  set labels and annotations on the allocated GameServer.
- **Read** pod logs, events, Services and the specs of workloads. Logs are the **mild**
  indirect path to a Secret value: whatever a process prints (a connection string in an
  error message) is readable. Pod specs show literal env values (a value taken from a
  Secret shows only the Secret's name and key).

**Does any other write rule carry a pod template the hub can set?** Checked against every
write in the table, and pinned by `test_hub_contract.py` (`WriteSurface`): **no**.
`pods` only `delete`. `statefulsets`, `replicasets` and `daemonsets`: no write at all
(there is no StatefulSet `patch`; StatefulSets have one replica each, so `delete pod` is
their restart). `fleets` only through the `fleets/scale` subresource, which a
CustomResourceDefinition's scale subresource limits to `spec.replicas` (the Fleet's pod
template is not reachable; **confirm on the live cluster that `fleets/scale` is served**,
step 0 of the live check in the runbook). `fleetautoscalers` and `gameserverallocations`
have no pod template. `gameservers` only `delete`. The node file (opt-in) writes nodes
(labels, taints) and creates evictions, not pod specs. `deployments/scale` and
`deployments/status` are **not** granted, so the policy's `deployments` rule covers
everything the Role can write there.

#### The stated costs

Read these before widening anything or handing out a token.

1. **`patch deployments` is a restart only because of the admission policy.** See the
   previous section. The token is still an **operator credential**: it can delete pods
   (including the databases') and scale fleets to zero, so mint it for a person or
   machine you would trust with that, short-lived and revocable. Keep the policy: a
   cluster without it, or older than Kubernetes 1.30 (which cannot serve it), must not
   be handed a hub token. `dev-up.sh` stops, before changing anything, on a cluster
   whose API does not serve `ValidatingAdmissionPolicy`.
2. **The node file is cluster-wide.** `pods list` there covers every namespace,
   `kube-system` and other stacks' namespaces included: pod specs with images, commands
   and **literal** env values (a value taken from a Secret shows only the Secret's name
   and key). `pods/eviction create` there can evict **any** pod in the cluster
   (PodDisruptionBudgets are respected; a pod without one simply goes). `patch nodes`
   covers labels, annotations and taints, not only `spec.unschedulable`, and those steer
   scheduling. The namespaced Roles give none of this reach. Without the file the hub
   shows node features as **not granted**.

#### SelfSubjectRulesReview needs no extra grant

The hub discovers its rights with a `SelfSubjectRulesReview`. No Role here grants it,
and none needs to: Kubernetes' default ClusterRoleBinding `system:basic-user` gives
`create` on `selfsubjectrulesreviews` and `selfsubjectaccessreviews` to
`system:authenticated`, which includes every ServiceAccount. This is stated from
upstream Kubernetes defaults; this change did not observe it on a running cluster.

The review is **per namespace**, and the hub has no `list namespaces`. So the hub must
be **configured with its namespaces**: `rpg-k8s-realtime`, `rpg-k8s-data` and one
`rpg-k8s-realtime-<game>` for every non-default game. It cannot discover a game
namespace on its own, and a namespace that is not on its list is not shown, even when a
Role exists there.

#### How it is applied

- `dev-up.sh` applies exactly `hub/00-namespace.yaml`, `10-serviceaccount.yaml`,
  `15-admission-policy.yaml` and `20-rbac.yaml`, by name and in that order (**the policy
  before the Role that grants `patch deployments`**), after the app and data tiers (and
  the log collector) exist. It never applies `optional/`, never a ClusterRole, and never
  mints or prints a token. The Roles live in namespaces other manifests create, which is
  why `hub/` comes after `app/` and `data/`. If the policy cannot be applied the script
  **stops with an error** (it does not warn and does not apply the Role).
- **A preflight stops the deploy before anything is applied** when the API server does
  not serve `admissionregistration.k8s.io/v1` `ValidatingAdmissionPolicy` (Kubernetes
  older than 1.30: the clusters this repository documents run k3s v1.31.5 on k3d and
  v1.34.1 on docker-desktop, and a VPS k3s is installed unpinned, so none of them is
  older), and when a non-default game listed in `gateway-config` has no Role `studio-hub`.
- **The per-game pair is not applied by `dev-up.sh`.** Every `rpg-k8s-realtime-<game>`
  gets its Role + RoleBinding from `games/render.py`, as part of that game's
  manifests, and the operator applies it with the existing game path
  (`python backend/deploy/k8s/games/render.py --game <game> --nakama-tls <on|off> | kubectl apply -f -`;
  read [`games/README.md`](games/README.md) first). A listed game without its Role now
  stops `dev-up.sh` in its preflight, before the data and app tiers change (the check at
  the end only warns, and is the backstop for a Role removed in between).

**`verify` now fails where the hub is not applied.** `verify/targets/k8s-dev.env` and
`k8s-stg.env` declare `VERIFY_HUB_RBAC="rpg-k8s-hub/studio-hub"`, so the layer-1 check
`cluster.hub_rbac` **FAILs** on a cluster where `k8s/hub` was never applied, where the
admission policy or its binding is missing or differs from the repository's, and on a
cluster where a game namespace was not rendered again after this change.

#### Deploying this change to an existing cluster

- **A cluster that serves only the default game (`cuvara`) needs no manual step.** CD's
  `dev-up.sh` applies `k8s/hub` (the policy, then the Roles) before `verify` runs, and
  `cluster.hub_rbac` then passes.
- **A cluster whose `gateway-config` key `games` names a non-default game must have that
  game's namespace re-rendered and applied BEFORE this change is deployed** (before the
  merge that triggers the deploy). The per-game Role + RoleBinding is not applied by
  `dev-up.sh`. Without it `dev-up.sh`'s preflight now **stops the run before the data and
  app tiers are touched** (the run is red, the stack is as it was); before the preflight
  existed the same state failed `verify` after the stack had been updated. For each
  such game (the apply also re-applies the game's fleet and quota: read
  [`games/README.md`](games/README.md) first):

```bash
python backend/deploy/k8s/games/render.py --game <game> --nakama-tls <on|off> \
  | kubectl --context <ctx> apply -f -
backend/deploy/k8s/dev-up.sh        # the identity, the admission policy, the two static Roles
```

- A game namespace that holds a hub RoleBinding but is **not** in `gateway-config`'s
  `games` is reported by `cluster.hub_rbac` (a binding naming the hub outside the
  expected namespaces): add the game to `games` in the same change that applies it.

What the check does and does not see is in [`verify/README.md`](verify/README.md),
"The Studio hub check". It is not the only guard: `../k3s/validate-manifests.py` and
the offline tests compare the Roles with `../k3s/hub_contract.py` triple for triple, so
this table, the manifests and that file cannot drift apart without a failing run.

### Ports

k3d's serverlb publishes `7000-7100` (per port) and `6550->6443`, and nothing
in the default NodePort range `30000-32767`. **Protocols:** `7000-7009` is TCP
(gateway, Nakama) and `7010-7100` must be **UDP** — realtime gameplay is
KCP/UDP only, and the fleets' `game` port is `protocol: UDP`. The k3d flags are
`--port "7000-7009:7000-7009@loadbalancer" --port "7010-7100:7010-7100/udp@loadbalancer"`
(staging: `7200-7209:7000-7009` and `7210-7300:7210-7300/udp`); `dev-up.sh`
refuses to continue when the serverlb does not publish `$AGONES_MIN_PORT/udp`.
A cluster created with the old TCP-only `7000-7100` mapping must get the UDP
range added (`k3d cluster edit <name> --port-add ...`) or be recreated. So the client-facing ports are
**hostPorts inside the published range** — the same mechanism Agones already
uses to make a GameServer dialable at `127.0.0.1:<port>`, which means one
exposure mechanism in this deployment rather than two.

The range is **split**, not borrowed from:

| Host port | Protocol | Reaches | How |
|---|---|---|---|
| 7000 | TCP | gateway | `hostPort` on the gateway pod |
| 7001 | TCP | Nakama HTTP | `hostPort` on the Nakama pod |
| 7010-7100 | **UDP** | Agones GameServers (KCP) | Agones dynamic allocation |
| 15433 | TCP | postgres-game | port-forward, **test runner only** |

`dev-up.sh` pins the Agones controller to `MIN_PORT=7010`, reserving
`7000-7009` for infrastructure so the allocator can never hand a GameServer the
gateway's port. It establishes that floor rather than assuming it, and refuses
to continue without it — changing one without the other brings the collision
back as an intermittent unschedulable GameServer.

Only Nakama's **HTTP** port is published. `NetworkBootstrapConfig.cs` in the
netcode package reads `CUVARA_NAKAMA_HOST`, `CUVARA_NAKAMA_PORT` and
`CUVARA_NAKAMA_SCHEME` and dials HTTP; gRPC (7349) and the console (7351) stay
cluster-internal, and the console especially should not be on the host.

**Nothing supervises the client path.** There is no forward to keep alive and
no shell to keep open — that is the point. The one remaining `kubectl
port-forward`, for `postgres-game` on 15433, exists so the verification suite's
persistence assertions can run *from this host*; no client uses it and the
deployment does not depend on it.

**What a hostPort costs.** It pins the pod to a node and allows one replica per
node. On this single-node k3d that costs nothing. On a multi-node cluster it is
the same "works only here" trap as a loopback advertise-host — the gateway
would be reachable only on whichever node scheduled it. The real-cluster answer
is a LoadBalancer Service or an Ingress, at which point the hostPorts go away
and the `gateway` Service becomes what clients actually reach.

### Why the advertised address is `127.0.0.1`

The gateway hands `ServerAddr` to the client verbatim (ADR-3), and under
`portPolicy: Dynamic` the server composes `GAMESERVER_ADVERTISE_HOST` with the
Agones-assigned port. Here that host is `127.0.0.1`, and that is correct rather
than a shortcut: `status.address` is the node address `172.20.0.3`, which is on
the k3d docker network and is **not** dialable from WSL2 or from Windows —
measured, not assumed — while `127.0.0.1:<agones port>` is, because the serverlb
publishes the whole range onto the host.

On any cluster where the client is not on the node this must change, and
`VERIFY_ADDR_ALLOW_LOOPBACK` in the verify target must go back to `0`.

## Verify

```bash
cd backend/deploy/k8s/verify
JWT_SECRET="$(kubectl --context k3d-rpg-dev get secret -n rpg-k8s-realtime \
  rpg-app-secrets -o jsonpath='{.data.jwt-secret}' | base64 -d)" \
  ./verify.sh --target k8s-dev
```

Running it by hand needs `go` on PATH, because `probe/` and `backend/smoketest`
are built from source when `VERIFY_PROBE_BIN` / `VERIFY_SMOKETEST_BIN` are unset.
CD does not: it exports both at binaries built on `ubuntu-latest` and shipped in
the deployment bundle, because the deploy runner has no Go toolchain and should
not need one. See `verify/README.md`.

`./verify.sh --list` explains what each check proves *and what it cannot*. Two
checks do not run on this deployment and both are deliberate:

* **`client.playmode`** needs a Unity PlayMode NUnit XML. The suite never
  launches Unity; pass `--unity-results <abs path>` after a run.
* **`refusal.unknown_map`** costs one GameServer that is never reclaimed, and on
  a `replicas: 1` fleet that consumes the fleet. See the ADR-2 note below for why
  the fleet cannot simply be made larger.

### Why the fleet is `replicas: 1`

The C# server self-registers at **startup**, not on allocation, and every
replica in this fleet carries the same `GAMESERVER_MAP_ID`. A second replica is
therefore a second live server for `map_01` — ADR-2's split world.

Measured on k3d, 2026-08-18: scaling this fleet `1 -> 2` put the new pod into
`Ready` after **5.38 s**, and `servers:map:map_01` held **two** members within a
second of that, with **no allocation involved**. `registry.FindServer` then
returns the *least loaded* of the two — the unallocated spare — so live players
are handed a pod Agones may delete on the next scale-down. The single replica is
load-bearing for ADR-2, not a capacity dial.

The consequence is that a fleet whose one pod is Allocated reports `ready=0`.
That is the **correct** steady state here, and `cluster.fleet` says so rather
than warning about it; `cluster.autoscaler` **fails** if a `FleetAutoscaler`
ever appears on this fleet. Scaling the fleet needs per-replica map assignment
first, which does not exist yet — see **ADR-18**.

**The dungeon fleet is the exception, and it is not a softening of this rule.**
`dungeon-servers-dotnet-k8s` pins no `GAMESERVER_MAP_ID` and its pods register
nothing into `servers:map:` (ADR-26 decision 8), so a spare Ready pod there is an
idle instance waiting for a party rather than a second live server for a world.
It runs `replicas: 2` and, since 2026-09-13, a Buffer `FleetAutoscaler`
(`app/70-fleetautoscaler-dungeon.yaml`, 2 / 2-6, 30s sync — ADR-14 stage 7).
Everything above still applies, unchanged, to the map fleet.

### Why `EnterWorld` waits on one branch and refuses on the others

The five conditions, the message each one sends the client and the `file:line`
for every path are tabulated in **"What `EnterWorld` does when no server is
ready, and what the client is told"** in this file. Two things that table
records but does not argue, kept here because the autoscaler decision (ADR-18)
turns on both:

**Waiting, not refusing, is the right answer when a pod has been allocated and
has not registered yet.** Allocation is single-flight per `map_id`
(`allocateOnce`), so a hundred clients arriving at one unserved map produce one
pod and one wait, not a hundred allocations — which matters because Agones has
no un-allocate and this gateway has no `Deallocate`, so every surplus allocation
is a pod leaked for good. The 15 s bound is what makes the wait safe rather than
merely kind: it sits below `server.MaxHandlerBlockingWait`, past which the wait
starves the connection's own heartbeat and the gateway drops the very client it
is waiting for. That ceiling is **derived, not a constant** —
`pongTimeout - pingInterval` (`connection.go:148`), 20 s at today's 30 s/10 s —
so changing the ping cadence moves it, and `cmd/gateway` refuses to start above
it rather than letting the two drift apart silently.

**The one refusal that was wrong has been fixed, and not here.** When the fleet
has no `Ready` GameServer at all the allocation used to fail into the *terminal*
`no server available for map`, even though a replacement pod is typically
seconds from `Ready` — the only branch whose disposition did not match its
condition. #157 gives that case its own retryable message,
`all servers busy, retry shortly`. It was a gateway change, not a deploy-time
one, and the deploy side is unchanged by it: nothing here needs a buffer, a
longer wait or an autoscaler as a result.

The reason the terminal answer existed at all was that every retry allocates and
Agones has no un-allocate, so a retry loop leaks a pod per attempt. That reason
does not apply to this one branch, which is why it could be changed alone: the
allocation API's `UnAllocated` answer is a decoded 2xx body stating that **no**
GameServer was handed out. The retry costs one allocation POST and no pod, and
the retry that finally succeeds usually costs neither, because a `Ready` pod
self-registers into Redis before any allocation (ADR-18) — so the next
`EnterWorld` resolves it on the registry path with no allocator call. The fix is
deliberately keyed on that sentinel alone (`registry.ErrNoCapacity`); every other
allocation failure may have allocated a pod whose response was lost, and those
keep the terminal answer. The other refusals earn theirs unchanged: *all servers
full* under ADR-2, since allocating there would register a second live server for
one `map_id` and split the world, and *no fleet serves this map* since no number
of retries makes a fleet host a different map.

**Note what none of this is.** No branch of `EnterWorld` waits on *pod startup* —
including the one #157 made retryable, which still refuses in milliseconds and
leaves the backoff to the client. The only wait `EnterWorld` performs begins
after an allocation has already succeeded. That is why a buffer of Ready pods
removes no wait from the join path, and why ADR-18 refuses one.

## Availability posture: one replica of everything, and what a rollout costs

Kubernetes is providing **scheduling and lifecycle** here, not redundancy. Every
workload in this deployment runs `replicas: 1`, and two of them cannot be given a
second replica without answering a question first. Read this before writing
"runs on k8s" anywhere that implies availability. The decision is recorded as
**ADR-17** in `backend/docs/ARCHITECTURE-DECISIONS.md`.

| Workload | Kind | Replicas | Owns | What a restart costs |
|---|---|---|---|---|
| `gateway` (`rpg-k8s-realtime`) | Deployment, `strategy: Recreate` | 1 | Nothing durable — sessions and the registry are in Redis | **No client can authenticate or `EnterWorld` until it is back.** In-progress sessions are unaffected (ADR-3) |
| `nakama` (`rpg-k8s-data`) | Deployment, `strategy: Recreate` | 1 | Accounts, economy, leaderboards, and the `gateway_token` RPC | **No new `gateway_token`, so no new joins.** JWTs already issued stay valid until expiry |
| `redis` (`rpg-k8s-data`) | StatefulSet, 1 PVC | 1 | Sessions (TTL), server registry `servers:*`, event stream `events:*` — **not a cache**, `noeviction` (ADR-4) | Joins fail while it is down; gameplay is untouched, and each game server repairs its own registry entry on the next heartbeat |
| `postgres-game` (`rpg-k8s-data`) | StatefulSet, 1 PVC | 1 | `player_states` — authoritative player position/HP, written only by the game server (ADR-1) | Gameplay continues and the 30s save sweep **fails silently into a log line and `gameserver.player.saves{status="error"}`**; new players cannot load saved state |
| `postgres-meta` (`rpg-k8s-data`) | StatefulSet, 1 PVC | 1 | Nakama's own database — accounts, storage, leaderboards. Migrated by Nakama, never by us | Nakama cannot authenticate |

> **Leaderboard migration on k3d staging/prod:** if `nakama` crash-loops with
> `leaderboard kills_alltime exists with authoritative=false`, follow
> `backend/nakama/docs/RUNBOOK.md` path **A** — `UPDATE leaderboard SET
> authoritative = true WHERE id = 'kills_alltime';` on `postgres-meta`, then
> restart the `nakama` Deployment. Do **not** set `LEADERBOARD_MIGRATE=recreate`
> (the dev compose file does); it discards every record on the board.
| `map-servers-dotnet-k8s` | Agones Fleet | 1 | The live server for `map_01` | Everyone on the map drops. The map is unjoinable, refused in milliseconds rather than queued. See [Why the fleet is `replicas: 1`](#why-the-fleet-is-replicas-1), and #151 for what would actually unlock more than one |

Blast radii per dependency, with measured RTO/RPO numbers, are in
[`../docs/DISASTER-RECOVERY.md`](../docs/DISASTER-RECOVERY.md). This section is
about the one failure mode that document does not cover, because it is not a
failure: it happens **on purpose, on every deploy**.

### Every gateway rollout is a full realtime-join outage

`strategy: Recreate` on the gateway is **correct and must not be changed on its
own.** The reason is written into `app/40-gateway.yaml` and is worth restating
because reversing it looks like a modernisation:

> The gateway binds `hostPort: 7000`, and a hostPort is a node-level resource. On
> this single-node cluster the replacement pod cannot be scheduled until the
> outgoing one releases the port, while RollingUpdate will not terminate the
> outgoing one until the replacement is Ready. `kubectl rollout status` sits on
> `1 old replicas are pending termination` while the new pod is `Pending` with
> `node(s) didn't have free ports for the requested pod ports`. It survives the
> **first** deploy — the old pod has no hostPort yet — and wedges every deploy
> after it.

`nakama` binds `hostPort: 7001` and carries the same `Recreate` for the same
reason, plus its own: it shares one database with its migration initContainer and
two versions running at once during a rollout is not something this stack has
been shown to survive.

So `Recreate` is not an oversight and not a rolling-update tuning gap. It is the
only strategy that terminates on a single node, and the price of it is stated
here rather than discovered:

- **During a `gateway` rollout, nothing can join.** `MsgAuth` and `MsgEnterWorld`
  have no listener on `127.0.0.1:7000`. A player whose TCP connection drops in
  that window also cannot reconnect, because reconnecting needs a fresh
  `gateway_token` and a fresh join token.
- **During a `nakama` rollout, nothing can obtain a `gateway_token`**, which is
  the first hop of the flow, so the effect on joins is the same.
- **In-progress gameplay survives both.** Under ADR-3 the gateway hands the
  client `{ServerAddr, JoinToken}` and leaves; the client dials the game server
  directly. The game server verifies the join token locally against
  `JOIN_TOKEN_SECRET` (`GameServer/Server/GameServer.cs`, HMAC + an in-process
  JTI replay tracker) and never calls the gateway, so a connected player does not
  notice. The blast radius is **joins, not gameplay.**

**The window is not measured.** It is bounded below by the old pod's termination
and the new pod's readiness (`readinessProbe` `initialDelaySeconds: 2`,
`periodSeconds: 5`) and above by the default 30s termination grace period, plus
an image pull if the tag is not already on the node. Nobody has timed it, and
`dev-up.sh` does not report it. To measure it, poll `127.0.0.1:7000` from the
host across a `kubectl rollout restart deployment/gateway -n rpg-k8s-realtime`;
do not infer it from `kubectl rollout status`, which reports the pod, not the
port.

### What has to be decided before any tier beyond dev

Do not inherit this shape by promoting the manifests. Each row is a real decision:

1. **A multi-replica gateway needs the hostPort question answered first.** The
   hostPort exists because k3d's serverlb publishes `7000-7100` and nothing in the
   default NodePort range; it also pins the pod to a node and caps the Deployment
   at one replica per node. The real-cluster answer is a LoadBalancer Service or an
   Ingress, at which point the hostPort and `Recreate` both go away. Note that
   removing the hostPort is **necessary but not sufficient**: ADR-16 records that
   single-flight per `map_id` is per gateway instance, so two replicas racing on a
   cold map can allocate one GameServer each and Agones has no un-allocate.
2. **Redis needs a persistence/replication decision.** ADR-4 rules out treating it
   as an evictable cache — it is the system of record for the server registry and
   the event stream — so "just add a replica" is not the answer either; a replica
   changes the durability and failover story, not just the replica count. The
   Sentinel upgrade path sketched in `../docs/DISASTER-RECOVERY.md` is the
   starting point, not the conclusion.
3. **The two PostgreSQL instances have one PVC each and no standby.** Recovery is
   restore-from-backup, at backup RPO. That is a stated position, not an
   omission — see `../docs/DATABASE.md`.
4. **The fleet cannot be scaled until map assignment is per-replica** (ADR-2), and
   there is no FleetAutoscaler — but a cold map does **not** make the first player
   *wait*: with no `Ready` pod the allocation fails in milliseconds and the client is
   refused, never held. Since #157 that refusal is the *retryable*
   `all servers busy, retry shortly` rather than a terminal one, which corrects what the
   player is told without putting any wait on the join path (#148, #152). Scaling it today
   does not add capacity, it splits the world: a second
   pod self-registers into `servers:map:map_01` on becoming Ready, without any
   allocation. The unlock is **#151** — register on `Allocated` rather than `Ready` — and it
   buys `replicas > 1` for **one map only**; a second map needs a per-pod `GAMESERVER_MAP_ID`,
   because allocation targets a fleet and every pod in one carries the same map. ADR-18 covers
   the autoscaler itself.

<!-- HEADING IS LOAD-BEARING. The section "Why EnterWorld waits on one branch and refuses on
     the others" (added by the #148 branch) quotes this heading verbatim to point readers at
     the table below it. Renaming this heading breaks that pointer SILENTLY: a wrong link text
     is not a merge conflict and no test sees it. If it must change, change the reference in
     the same commit. -->

### What `EnterWorld` does when no server is ready, and what the client is told

"No live server for this map" is **five** conditions with four different client messages,
and conflating them is how "add a buffer so the first player stops waiting" became a
plausible sentence. All five are decided in `FindServer`
(`gateway/registry/registry.go`) and mapped to client text by `clientSafeAssignError`
(`gateway/server/server.go:906`):

| Condition | Path | Client is told | Retryable? | Duration |
|---|---|---|---|---|
| Allocation **succeeds**, pod not yet registered | `awaitRegistration` blocks up to `--allocation-wait-timeout` (`DefaultAllocationWaitTimeout` = 15s, `registry.go:46`) -> `ErrServerStarting` (`registry.go:188`) | `server is starting, retry shortly` | **Yes** — the only retryable one | Up to 15s |
| Fleet has **no `Ready` pod** to allocate | The allocation API answers `UnAllocated` -> `ErrNoCapacity` (`agones_allocator.go:63`), wrapped alongside `ErrNoServerAvailable` by a two-verb `%w` (`registry.go:559`) | `all servers busy, retry shortly` | **Yes** — since #157 | Milliseconds to refuse. The condition itself clears in ~5.4s as the Fleet controller brings a replacement to `Ready` |
| Allocation fails for **any other reason** (transport error, non-2xx, undecodable body) | `AllocateServer` fails -> `ErrNoServerAvailable` only (`registry.go:559`) | `no server available for map` | No — terminal | Milliseconds |
| Map **has** live servers and every one is **full** | Refusal without allocating, because a second server for one `map_id` would split the world (ADR-2) -> `ErrNoServerAvailable` (`registry.go:408`) | `no server available for map` | No — terminal | Milliseconds |
| **No fleet serves the map** at all | `ErrFleetMapMismatch` (`registry.go:211`), and `rememberMismatch` suppresses re-allocation for `DefaultMapMismatchTTL` = 60s (`registry.go:60`, `:480`) | `map is not available` | No — terminal, and remembered 60s | Milliseconds |

Message strings are at `server.go:868`, `:876`, `:883` and `:901`. Two things the table is
meant to settle:

- **The deployment does wait on the first row, deliberately, and does not wait on any of the
  others.** #148 was about the second row — the fleet having no `Ready` pod — where there is
  nothing to wait *for*, so a buffer autoscaler removes a latency that was never on the
  player's path. Row two being *retryable* since #157 does not change that: the gateway still
  refuses in milliseconds and does not hold the client while the replacement pod boots.
- **Every row's disposition now matches its condition.** Row two used to be the exception —
  a self-correcting condition given a terminal answer — and #157 fixed it. What made that
  safe is that the row is keyed on `ErrNoCapacity` specifically: an `UnAllocated` answer is
  a decoded 2xx body stating that **no** GameServer was handed out, so the retry it invites
  leaks no pod, and the retry that succeeds usually costs no allocation at all because a
  `Ready` pod self-registers before any allocation (ADR-18). Row three is the *other* half of
  the old row two and stays terminal for exactly that reason: a lost response may have
  allocated a pod. Rows four and five earn their terminal answers under ADR-2 and from the
  fact that no retry changes which map a fleet serves.

Related issues: **#143** (k3d serverlb sits in the gameplay data path and
triples snapshot jitter), **#147** (a reported 54 Hz tick against an advertised 60 Hz base rate,
which the #147 investigation reports as a measurement artifact — the loop paces on
`CLOCK_MONOTONIC` while the observer timed it against a `CLOCK_REALTIME` running ~10%
fast on the WSL2 host — rather than a code defect; **closed** on that basis, with the host
clock itself filed as **#153**),
**#148** (no FleetAutoscaler and `replicas: 1` — premises corrected on the issue,
autoscaler refused in ADR-18).

## Roll back

```bash
cd backend/deploy/k8s
./rollback-to-compose.sh
```

Puts dev back on the pre-cutover hybrid stack in a couple of minutes and
**destroys nothing** — every PVC, every compose volume and every compose
container survives, so `dev-up.sh` reverses it. It drains the k8s fleet, scales
the in-cluster tiers to zero, restarts the compose containers and restores the
`rpg-realtime` fleet, then waits until a server has actually registered an
address for `map_01` before reporting success.

Verify the rolled-back stack with the *other* target:

```bash
JWT_SECRET=... ./verify/verify.sh --target dev-agones
```

Give it a minute first. Registration and the Redis heartbeat both lag the pod
becoming Ready, and a suite run started immediately after the rollback sees a
registry entry with an empty `addr` and reports a failure that cures itself.

## Two things that will bite

**Scaling a Fleet to 0 does not remove an `Allocated` GameServer.** Agones
treats allocated as in use. Scaling alone leaves the pod running *and* its
registry entry live, so "the fleet is retired" can be false while the old server
still serves the map — and an image change silently does not take, because the
old pod is never replaced. Both scripts use `drain_fleet`, which scales to zero
and then deletes the GameServers explicitly. The delete is a graceful pod
termination, so the server's SIGTERM path **deregisters** itself instead of
leaving an entry to expire on the 15s heartbeat TTL — the window in which the
gateway hands a client the address of a server that is gone (ADR-2).

**`:develop` is a moving tag and lags the branch.** It is retagged by hand; at
cutover the cluster ran `develop-307f1e8` while `develop` was at `b633aff`, so
the deployment under test was not the commit under test. `dev-up.sh` resolves
`rpg-mmo/*:${GIT_SHA}` instead, and CD asserts the running gateway carries the
commit it is deploying before it trusts the suite.

## CD

A push to `develop` deploys this, not the compose stack, when the dev GitHub
Environment sets `vars.DEPLOY_MODE=k8s`. The job builds the images on the
runner, tags them `${GITHUB_SHA}`, runs `dev-up.sh`, then runs
`verify.sh --target k8s-dev` as the healthcheck — a FAIL fails the deploy.

The verification step exports `VERIFY_SMOKETEST_BIN` and `VERIFY_PROBE_BIN` from
`dist/bin/` (the deployment bundle) and fails the step if either is missing. The
deploy job installs no Go: `build-smoketest` and `build-verify-probe` build them
on `ubuntu-latest` from the deployed commit. Without that, `data.nakama_plugin`
and `flow.smoke` fail with `go: command not found` and `flow.stack_identity`
skips behind them.

`cluster.restarts` fails on a container that restarted in the last
`VERIFY_RESTART_WINDOW` seconds (1800 in `targets/k8s-dev.env`) or that is not
running. If the WSL2 host or Docker restarted shortly before a deploy, every
container in the cluster carries a fresh restart and this check fails naming
them and identifying it as a node event; it clears once the event is older than
the window.

**Staging runs this path too, in its own cluster** (`k3d-rpg-stg`), since
2026-08-20. Production still selects `containers` through its own
`vars.DEPLOY_MODE` and does not enter it.

A second environment needs a second CLUSTER, not a second namespace: `dev-up.sh`
and the manifests under `{data,app,logging}` hardcode `rpg-k8s-data`,
`rpg-k8s-realtime` and `rpg-k8s-logging`. Pointing two environments at one cluster makes them one
deployment — the last CD run wins and both report success.

What differs per environment is the HOST side only; the manifests are shared
unchanged, hostPorts included:

| | context | gateway | nakama | agones range | verify target |
|---|---|---|---|---|---|
| dev | `k3d-rpg-dev` | host 7000 | host 7001 | 7010–7100 | `k8s-dev` |
| staging | `k3d-rpg-stg` | host 7200 → node 7000 | host 7201 → node 7001 | 7210–7300 | `k8s-stg` |

The infrastructure ports may be offset because clients dial them from explicit
configuration. **The Agones range may not**: the gameserver registers
`<advertise-host>:<agones-port>` and the client dials that verbatim, so it is
published 1:1 in both clusters.

## Container Registry

Dev and staging use **k3d image import** -- no registry is involved. Images are
built locally (or in CI) and piped into the k3d node's containerd store. This
is why every manifest says `imagePullPolicy: IfNotPresent` and not `Always`.

For multi-node clusters or any environment where k3d import is not possible,
push images to a real registry with `registry/push.sh`:

```bash
REGISTRY=ghcr.io/cuvara TAG=$(git rev-parse --short HEAD) ./registry/push.sh
```

All workload manifests (gateway, nakama, fleet) carry an `imagePullSecrets`
reference to `registry-creds`. The Secret is optional: when it does not exist
the kubelet uses anonymous pulls (fine for public registries or k3d import).
When it does exist, the kubelet authenticates. Create it per namespace:

```bash
kubectl -n rpg-k8s-data create secret docker-registry registry-creds \
  --docker-server=ghcr.io --docker-username=USER --docker-password=TOKEN
kubectl -n rpg-k8s-realtime create secret docker-registry registry-creds \
  --docker-server=ghcr.io --docker-username=USER --docker-password=TOKEN
```

See `registry/README.md` for the full workflow.

## The initdb ConfigMap

The `gamestate-initdb` ConfigMap is generated by `data/apply.sh` from
`deploy/db/init-gamestate.sql` -- not committed as a filled manifest. kustomize
refuses file sources above the kustomization root, and copying the SQL into
`data/` would create a third copy of a schema that two tests already pin to
two existing copies.

`data/configmap-init-gamestate.yaml` documents the manifest shape.
`data/job-init-gamestate.yaml` is a one-shot Job for applying the schema to an
existing database that missed the first-boot initdb (adopted PVC, restore).

On fresh deploys, `apply.sh` creates the ConfigMap before the StatefulSet, and
postgres runs `/docker-entrypoint-initdb.d/*` exactly once on an empty PGDATA.
The game server's built-in migrator is the authoritative schema path for
upgrades.

## Nakama Plugin Packaging

The Nakama image includes the Go runtime plugin **baked in**, not delivered via
an initContainer or a volume mount. The plugin is ABI-locked to the exact Go
toolchain and nakama-common version in the server binary, so the two must be
versioned as one artifact.

Build with `docker/Dockerfile.nakama` (or the equivalent
`nakama-plugin.Dockerfile` at the deploy root):

```bash
cd backend
docker build -f deploy/docker/Dockerfile.nakama \
  --build-arg GIT_REVISION=$(git rev-parse HEAD) \
  -t rpg-mmo/nakama:3.40.0 .
```

The `data/nakama.yaml` Deployment references `rpg-mmo/nakama:3.40.0` with
`imagePullPolicy: IfNotPresent`. For k3d, import the image after building.
For a real registry, push with `registry/push.sh`.

### Game namespace meta-hop TLS

`dev-up.sh` derives meta-hop TLS from `nakama-config` and repairs the URL and
pin in the default namespace and every rendered game namespace listed by the
gateway. When TLS is on it copies the public pin certificate into each game
namespace; its ADR-24 check verifies every game namespace against the same
TLS decision. Render each listed game before running the script.
