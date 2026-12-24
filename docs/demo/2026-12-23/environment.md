# Owner demo 2026-12-23: live environment on the cloud test VM

Task `s12-owner-demo/vm-deploy`. This record covers what was deployed on the cloud test VM for the owner demo,
how it was checked, and the deploy holds used. It contains no secret, address, host name or key path: the VM is
`<vm-host>`, and its public HTTPS names are `<vm-host>` (console), `site.<vm-host>` (public site),
`content.<vm-host>` and `status.<vm-host>`. Connection values and the demo credentials are held only on the VM and
in the run lead's private state, never in this repository.

All times are UTC on 2026-12-23.

## Versions

| System | Source | Commit | Image tag on the VM | State |
|---|---|---|---|---|
| Game stack (gateway, game servers map_01 and map02, Nakama plugin) | rpg-mmo-server `origin/develop` | `fe029dd4cba4` | `rpg-mmo/*:dev` (manual stack) and `rpg-mmo/*:fe029dd4cba450170b63102b1afff2760839e8bb` (CD stack, full 40-character sha) | Already current at task start; **not redeployed** |
| Nakama | upstream | `heroiclabs/nakama:3.40.0` | same | unchanged |
| StudioHub API and console | StudioHub `origin/main` | `a3c75a8f4d57` | `studio-os/api:s12-a3c75a8f4d57`, `studio-os/console:s12-a3c75a8f4d57` | Redeployed (was a 2026-12-20 build `l13-6d05ac6f1605`) |
| StudioHub public site | StudioHub `origin/main` | `a3c75a8f4d57` | `studio-os/site:s12-a3c75a8f4d57` | **New**: first deployment of the site on this VM |
| Hosting-platform control plane | hosting-platform `origin/main` | `872ec028635d` | `hosting-platform/control-plane:s12-872ec028635d` | Redeployed (was `fe2ab3292c7c`, 121 commits behind `main`) |

The game server reports Shared.GameLogic `0.12.0`, SGL id `sgl1-sha256:c3025fe3…`. `GAMESERVER_SGL_MISMATCH` is
unset, so the default applies: a join that names a different SGL id is refused, and a join with no SGL id is
admitted and counted. A client pinned to an older SGL release that sends its id is refused by this server.

### S11 AI agent kit: not deployed

The task plan asked for the S11 branches (`feat/agents/s11-ai-agent-kit`) on the VM. They were not deployed, by
decision of the parent run lead `run_0e6af5fc4cc9` at about 05:23Z: "S11 will not be merged by 06:00Z: use
main+main and S11 branch screenshots labelled UNMERGED".

- Deploying both S11 branches was rejected. At decision time they lacked 43 (StudioHub) and 83 (hosting-platform)
  commits of `main`, among them the `/privacy` and `/dpa` pages.
- Merging `main` into StudioHub's S11 branch conflicts in the hosting contract. That merge was in progress in the
  S11 lane and not ready by the 06:00Z cut-off.
- The hub and the control plane share that contract, so both run `main`; they were not mixed across branches. The S11 pages are therefore **not
deployed: S11 branch not yet reconciled with main**. `/docs/ai-agents`, `/llms.txt` and the console agent-token
page are absent on the VM. The walkthrough shows them from a local or preview run labelled UNMERGED.

Images were built on the operator workstation from `git archive` of each commit. They were moved to the VM with
`docker save | gzip | ssh docker load` and started with `--no-build --pull never`, as described in StudioHub
`docs/operations/studiohub-aws-vm.md`.

## What runs where

All systems run on one VM, `<vm-host>`, under Docker Compose.

| Compose project | Services | Public entry |
|---|---|---|
| Game stack, manual (`~/rpg-mmo-server/backend/deploy`, `stack.sh`) | Nakama, gateway (TCP+TLS), game server `map_01`, game server `map02`, PostgreSQL meta and game, Redis, monitoring | Nakama HTTPS and gateway TCP on `<vm-host>`; game servers KCP/UDP, sealed |
| Game stack, CD (`rpg-mmo-test-cloud`) | the same services, deployed by `cd.yml` environment `test-cloud` | its own ports on `<vm-host>` |
| `studio-hub` | libSQL, migrate (one shot), API, console, **site**, Caddy | `https://<vm-host>/` (console and `/api`), `https://site.<vm-host>/` (site) |
| `hp-control-plane` | PostgreSQL 17, control plane | loopback only; the hub reaches it on the internal hub network |

Changes made on the VM for this demo:

- `studio-hub/compose.yaml`: the API, console and site images now use the `s12-a3c75a8f4d57` tags.
- `studio-hub/compose.vm.yaml`: the site leaves the `site` profile. It gets `STUDIO_SITE_URL=https://site.<vm-host>`
  and limits of 0.50 CPU and 384M memory.
- The Caddyfile gets a `site.<vm-host>` block, `reverse_proxy site:4300`. Caddy reloaded it without a restart, and
  Let's Encrypt issued the certificate.
- `control-plane/compose.yaml`: the image now uses the `s12-872ec028635d` tag. Migrations run at start.

Each edited file has a `.bak-s12-20261223` copy next to it.

Backups were taken before the recreate. The hub database went to `studio-hub/backups`, file
`studio-2026-12-23T05-35-28-172Z.db`, mode 600. The control-plane database got a `pg_dump -Fc` (90 KB, mode 600)
in its deploy directory.

The VM disk was 96% full at task start. `docker builder prune -f` freed 2.7 GB of build cache. No image was removed.
After the images were loaded, 4.4 GB was free, which meets the 3 GB minimum.

## Health

`./stack.sh health` (game stack, manual project), run twice:

| Time | Result |
|---|---|
| 03:27:47Z (before any change) | 5 OK lines: `nakama OK (https)`, `gateway OK`, `game server OK`, `redis OK`, `registry OK (gs-dotnet-map_01 serves map map_01)`; exit 0 |
| 05:39Z (after the hub and control-plane recreate) | the same 5 OK lines; exit 0 |

StudioHub after the recreate: `docker compose up --wait` returned 0. API, console, site, proxy and db were healthy,
and migrate exited after it ran. Control plane: `/healthz` returned 200, three seconds after the start.

External HTTP checks, run from outside the VM (the operator workstation) after the recreate:

| URL | Status |
|---|---|
| `https://<vm-host>/login` (console) | 200 |
| `https://<vm-host>/healthz` (API) | 200 |
| `https://site.<vm-host>/` | 200 |
| `https://site.<vm-host>/terms` | 200 |
| `https://site.<vm-host>/privacy` | 200 |
| `https://site.<vm-host>/dpa` | 200 |
| `https://site.<vm-host>/docs/ai-agents`, `/llms.txt` | 404: S11 pages, not deployed (see above) |
| `https://site.<vm-host>/docs` | 404: no `/docs` index route exists on `main` or on the S11 branch |

## Remote smoke

Each run was `nightly-remote-smoke.yml`, started by `workflow_dispatch` on `develop`.

| Run id | Time | Commit | Conclusion | PASS | FAIL | SKIP |
|---|---|---|---|---|---|---|
| 51237827662 | 03:28Z (before the recreate) | `fe029dd4` | success | 5 | 0 | 5 |
| 51259879964 | 05:50Z (after the recreate) | `fe029dd4` | success | 5 | 0 | 5 |

The PASS steps are `nakama_health`, `device_auth`, `gateway_token_rpc`, `gateway_auth` and `gameserver_join`.
`gameserver_join` is the KCP join with sealed transport: 16 snapshots in each run (run 51237827662: 2 keyframes and 14 deltas; run 51259879964: 1
keyframe and 15 deltas). The SKIP steps
are `nakama_account`, `nakama_profile`, `gamestate_migrations`, `gamestate_player_row` and `gamestate_reload`.
They need database access, which the remote smoke turns off with `SMOKE_SKIP_DB`.

## Demo customer account

A customer organisation was created for the walkthrough with the staff concierge capability
`studio.org.provision`. It ran once as the system actor in a one-off API container on the VM, because the staff
login requires MFA.

- Organisation slug `s12-demo` ("S12 Demo Studio"), tenant link `s12-demo`, terms and DPA versions
  `draft-2026-12`.
- One owner account, role `org_owner` (its login name is in the run lead's private state), customer account with no staff role and no MFA. The generated temporary
  password was replaced at first sign-in, so the password-change gate is cleared.
- The credentials are kept only in a mode-600 file in the hub's secrets directory on the VM and in the run lead's
  private state. They are not in this repository.

At first, the tenant link named a tenant that the control plane did not have. Round 2 created that tenant.

### Round 2: subscription, tenant and stack (08:33Z to 08:53Z)

The parent run lead `run_0e6af5fc4cc9` decided at 08:20Z to make the demo org live on the VM, with a 30 minute
timebox. All steps ran as the system actor or the demo owner. No hold was set, because no deploy ran.

- **Subscription:** the org has the hub's concierge (complimentary) override, `billing.org.override.set` with
  `concierge=true`. It ran at about 08:44Z. No hub capability assigns a catalogue plan without a provider
  subscription, so the entitlement has no plan id. It reads: state `none`, `concierge: true`, `canCreate` and
  `canStart` true, reason `entitled`. No price, plan amount or payment-provider object was read or changed.
- **Tenant:** the control plane has a new tenant `s12-demo`, created with `201`. An org-scoped API token for that
  tenant (scopes `read`, `operate`, `admin`) is set on the demo org with `integration-hosting.org.token.set`. Its
  value is stored only in the hub database, encrypted.
- **Operator token:** the tenant and the org token were created with a short-lived operator-scope token. The
  control-plane CLI `token:issue-operator` issued it twice, for principal `s12_demo_operator`. Nobody keeps its
  value. Both operator tokens were revoked at 09:03:28Z, by decision of the parent run lead. The first org token
  (scopes `read`, `operate`, superseded) is also revoked.
- **Revocation slip:** that revocation also revoked the live org token (`read`, `operate`, `admin`), because the
  same principal issued it. It was restored at 09:04:11Z. Hosting calls of the demo org could fail in that 43 s
  window. The control-plane log does not show request paths, so it cannot tell whether any failed. Afterwards
  `customer.stack.list` answered `200` again.
- **Writes:** the integration setting `allowProductionWrites` was set to `true`. Without it the hub refuses
  hosting writes when it runs with `NODE_ENV=production`. The hub API was restarted to load it.
- **Kept on purpose:** the parent run lead decided to keep `allowProductionWrites=true` and the concierge override
  on this test VM after the demo. The s13 lane needs both to verify the preflight fix live. Do not reset them
  until s13 is done.
- **Stack:** as the demo owner, `customer.stack.list` answers `200`. `customer.stack.create` was accepted, but the
  runner failed the provision with `urn:hosting-platform:problem:preflight-failed` ("Tenant isolation preflight
  failed"). That is a host-side isolation check on the runner host. The timebox ended before the cause was found.
  The parent run lead routed this gap to the s13 `s13-platform-gaps` lane.
- **Result:** the console's stack pages show one stack in state `failed`, with its status and events. Starting a
  stack, releases, rollback, logs and metrics of a running stack are **not available on the VM**. The walkthrough
  shows them from the labelled local preview.

Operator view: the walkthrough signs in as the existing staff owner account. Its password is a mode-600 file in
the hub's secrets directory on the VM; the walkthrough lead has the read command. The account has MFA enrolled
and no authenticator secret is stored on the VM. Signing in therefore needs the owner's authenticator code.

## Deploy holds

The hold mechanics are in `backend/deploy/docs/RUNBOOK-CLOUD-VM.md`, "Measurement deploy hold". The path comes from
the repository variable `DEPLOY_HOLD_FILE`.

| Hold | Owner | Task | Expires | Set | Cleared, read back absent |
|---|---|---|---|---|---|
| 1 | `run_0e6af5fc4cc9` | `s12-owner-demo/vm-deploy` | 2026-12-24T02:00:00Z | 03:25:48Z | 03:33:50Z |
| 2 | `run_0e6af5fc4cc9` | `s12-owner-demo/vm-deploy` | 2026-12-23T06:15:00Z | 05:31:43Z | 05:40:03Z |

- At 02:54Z the VM was held by another lane (`s8-k3-eng-gaps/backup-launch-host`). This task waited until that
  hold was cleared, at about 03:24Z.
- The plan asked for a hold that stays in place through the demo. The parent run lead `run_0e6af5fc4cc9` waived
  that at about 03:35Z ("URGENT: release the VM hold while idle"). A standing hold pauses the self-hosted CI
  runners through `ci-runner-gate`, so it blocks CI for every lane. Hold 1 was cleared at once, and hold 2 was
  taken only for the recreate.
- Hold 2 covered only the hub and control-plane recreate.
- No CD run was in flight at either hold. The last `cd.yml` run was 51217660333, success, on `fe029dd4`.
- **No hold is in place now.**

To protect the VM again, follow the runbook's Set and Check commands with a short `expires`. Clear the hold with
the runbook's Clear commands as soon as the protected step ends. While a hold is in place, CD deploys and the
self-hosted CI runners pause.

## Burn-in R8 note

Use these windows as planned load and planned downtime in the R8 addendum.

| Window (UTC, 2026-12-23) | Kind | Systems | Notes |
|---|---|---|---|
| 05:37:24Z to 05:37:50Z | Redeploy downtime | StudioHub API, console, site | API and console recreated; the site started for the first time; Caddy reloaded its configuration |
| 05:38:31Z to 05:38:34Z | Redeploy downtime | Hosting-platform control plane | container recreated; its database was not restarted |
| 08:43:28Z to 08:43:41Z | Restart downtime | StudioHub API | API container restarted to load `allowProductionWrites` (round 2); console and site stayed up |
| 08:44Z | Failed tenant provision | Runner host | one tenant stack provision, refused at the isolation preflight; the host Docker lists no `s12` container afterwards |
| none | Redeploy downtime | Game stack (both projects) | not redeployed; game servers, gateway, Nakama, PostgreSQL and Redis kept running |
| 04:45Z to 06:30Z | Planned demo load | Game stack, StudioHub, site | client capture, console walkthrough and smoke runs; light and interactive, not a load test |
| 06:30Z to 08:30Z | Quiet, no demo load | whole VM | the s14 `g1-cpu-shapes` lane has the VM: no demo load and no deploy |
| 08:30Z to 12:00Z | Planned demo load | Game stack, StudioHub, site | as 04:45Z to 06:30Z, including the owner demo |

The two smoke runs (03:28Z and 05:50Z) are each under one minute of single-client traffic.
