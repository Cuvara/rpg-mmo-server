# Drill record: hosted-tenant build, release and rollback (s13, 2026-12-25)

- Date: 2026-12-25 (all times UTC)
- Run lead: `s13-platform-gaps`
- Kind: live drill on the shared cloud test VM, fresh test tenant `s13-vmw1`
- Source: the `s13-platform-gaps` run state, `vm-windows` (report summary, brief, window 1 log, window 2 logs). Raw logs stay outside git.
- Sanitized: no host names, addresses, network rule ids, URLs of hosts, filesystem paths, token values or ids, installation ids or key material. Only result lines are quoted.

## Overall result

| Window | Time | Result |
|--------|------|--------|
| 1: deploy control plane and builder | 02:39:07-02:49:09Z | PASS |
| 2: fresh tenant register, connect, build, release, rollback, teardown | 02:50:27-02:59:38Z | PASS (one stack-create attempt failed, retry PASS) |

## Window 1: what was deployed

| Item | Value |
|------|-------|
| Control plane | hosting-platform `main` merge `f5e0aea` (PR #44). It is an ancestor of hosting-platform `origin/main` `fedf3f8`, the ref the platform inventory read. |
| Control plane image | `hosting-platform/control-plane:s13-f5e0aea`, image id `fcb120f45b31`, build rc 0 |
| Builder | installed from `f5e0aea`, `VERSION=4` |
| Build contract | `BUILD_CONTRACT_VERSION` 1.0 changed to 0.2, equal to the engine checkout's `engine-contract-version` |
| Migrations | `schema_migrations` max version 39 (0038 setup states, 0039 setup-state attempts) |
| Scanner image | rebuilt, `hp-sgl-scan:local` id `816296727e31`, rc 0 |
| `rpg-lgtm` | recreated with the PR #660 healthcheck, `healthy` after about 20 s, image unchanged |
| Deploy hold | held 02:43:18Z, cleared 02:49:04Z |

Decisive result lines from window 1:

- `/readyz 200 after 2 tries`
- `POST .../stacks/{id}/retry-provision -> 422 urn:hosting-platform:problem:validation (route exists; unknown route -> 404 about:blank)`
- `GET /v0/tenants/l13hubtest/engine-versions 200 [dev-b53e2b534aa4, contract 0.2, buildable true]`
- `rpg-lgtm health=healthy`

## Window 2: per-step record

| # | Step | UTC time | Result | Decisive result line |
|---|------|----------|--------|----------------------|
| 1 | Register fresh test tenant `s13-vmw1` | 02:50:36 | PASS | `POST /v0/tenants` status 201 |
| 2 | Issue API token scoped to that tenant | 02:50:36 | PASS | `POST /v0/api-tokens` status 201, `tenant_ids: ["s13-vmw1"]`. Token value never shown (`<withheld>`). Revoked at step 15. |
| 3 | Connect repository `Cuvara/sgl-customer-drill` | 02:50:36-02:50:38 | PASS | `POST .../repository-connection` status 201, `"status": "active"` |
| 4 | List engine versions | 02:50:38 | PASS | `GET .../engine-versions` status 200, one item: `dev-b53e2b534aa4`, `contract_version 0.2`, `buildable true` |
| 5 | Request build of repository commit `d2bc0e3` | 02:50:39 | PASS (accepted) | `POST .../builds` status 202, build `bld_bb782833dca943b2a9a26e710f7c3d85`, operation `op_5bb4492135d94909b65c1b3860719691`, `queued` |
| 6 | Build completes | 02:50:39-02:55:49 | PASS | `200 succeeded commit d2bc0e3a73c1c3a7018c54f0906fd0fbdd94d4af contract 0.2` |
| 7 | Create stack | 02:51:10 | FAIL, then retry PASS | `POST .../stacks` status 202, stack `stk_2c03dc38134047428befd58840dc70cc`. First provision attempt FAIL: the provision script refused (per the run report summary). Then `retry-provision` PASS: `stack create FAIL script-refused then retry-provision PASS`. The logs do not record a separate timestamp for the retry. |
| 8 | Release | 02:56:27-02:56:47 | PASS | `release-poll ... state: succeeded`, release `rel_892993d58f1645fa8b54379a6e5b5966`, operation `op_541f6afbb9864446af7df22032b27cf6` |
| 9 | Rollback | 02:57:13-02:57:43 | PASS | `rollback-poll ... state: succeeded`, release `rel_e6dcbc8771a1484a9c6dec431849e329`, operation `op_8f21e748df5c43d29f0c39ed29bdff86`, build `bld_961db761d18a48c481fed891dfcfbe74` |
| 10 | Stack deprovision | 02:58:00-02:58:10 | PASS | `DELETE .../stacks/{id}` status 202, then `deprovision ... state: succeeded` (operation `op_9e3e71f92e004790878beb5807e1d565`) |
| 11 | Stack list empty | 02:58:10 | PASS | `GET .../stacks` status 200, `"items": []` |
| 12 | Repository disconnect | 02:58:10 | PASS | `DELETE .../repository-connection` status 204, then `GET` status 404 `urn:hosting-platform:problem:not-found` |
| 13 | Tenant backup directory and tenant image removed | 02:59:01 | PASS | `test tenant backup dir removed: yes`, `tenant images left 0` |
| 14 | Tenant purge plan and apply | 02:58:38 | PASS | `rc=0`, `containers 0 volumes 0 networks 0` |
| 15 | Token revoked | 02:59:01 | PASS | `DELETE /v0/api-tokens/{id}` status 204, later call `GET /v0/tenants/s13-vmw1` status 401 |
| 16 | Host budget and deploy holds | 02:51:09-02:59:26 | PASS | Hold set 02:51:09Z, cleared 02:59:25Z, both read back `absent`. Host budget raised 02:51:10Z, restored 02:58:10Z. End state: `readyz 200`, `rpg-lgtm ... (healthy)`. |

### Build steps (step 6)

| Builder step | State |
|--------------|-------|
| fetch | succeeded (`SGL and content paths fetched at the commit.`) |
| shape_check | succeeded |
| static_validation | succeeded |
| sgl_identity | succeeded |
| contract_check | succeeded |
| client_compile_check | succeeded |
| customer_tests | succeeded |
| content_validation | succeeded |
| native_aot_publish | succeeded |
| publish | skipped (no registry credential configured) |

Build output labels and size:

- `io.cuvara.sgl.version: 0.12.0`
- `io.cuvara.sgl.id: sgl1-sha256:c3025fe396c73827ff0fe8066e30bb57caace3a7539e38cbca366b8dcf8fdbc3`
- Image `sha256:f7f91f9dd1e7036a44821dd22a09748438030e7d1f05c1e67dc5e52746643a7a`, `bld_bb782833dca943b2a9a26e710f7c3d85 183MB`
- Repository commit `d2bc0e3` is the commit that hit a 503 in the 2026-12-23 attempt. It built here, so the GitHub commit cap fix in PR #44 is proven live.

### Release phases (step 8)

| Phase | State | Summary |
|-------|-------|---------|
| preflight | succeeded | `preflight: succeeded.` |
| backup | skipped | `backup: skipped; first release, no deployed game logic.` |
| graceful_stop | succeeded | `graceful_stop: succeeded.` |
| start | succeeded | `start: succeeded.` |
| health_check | succeeded | `health_check: succeeded.` |
| content_hash_check | skipped | `content_hash_check: skipped.` |
| join_smoke | succeeded | `join_smoke: succeeded.` |
| identity_check | succeeded | `identity_check: succeeded.` |
| record | succeeded | `record: succeeded.` |

End state: `stack running ok`, game server container `status=running` on the tenant build `bld_bb782833dca943b2a9a26e710f7c3d85`, `sgl_version 0.12.0`, `engine_version dev-b53e2b534aa4`, `repository_commit d2bc0e3a73c1c3a7018c54f0906fd0fbdd94d4af`.

### Rollback phases (step 9)

| Phase | State | Summary |
|-------|-------|---------|
| preflight | succeeded | `preflight: succeeded.` |
| backup | succeeded | `backup: succeeded; game-state schema 4.` (run through the sudo wrapper) |
| graceful_stop | succeeded | `graceful_stop: succeeded.` |
| start | succeeded | `start: succeeded.` |
| health_check | succeeded | `health_check: succeeded.` |
| content_hash_check | skipped | `content_hash_check: skipped.` |
| join_smoke | succeeded | `join_smoke: succeeded.` |
| identity_check | succeeded | `identity_check: succeeded.` |
| record | succeeded | `record: succeeded.` |

End state: `stack running ok`, game server container `status=running` on the previous deployment (`image=rpg-mmo/gameserver-dotnet:dev`). The rollback operation names previous build `bld_bb782833dca943b2a9a26e710f7c3d85`.

The backup set written by the rollback held meta, game-state, redis and logs dumps plus encrypted secrets. It was removed in step 13.

## Limitations

- The tenant record remains. There is no tenant delete API, so `s13-vmw1` stays registered with its repository connection, stack and token removed.
- Publish to a registry was not exercised: the builder `publish` step was skipped because no registry credential is configured.
- `content_hash_check` was skipped in both the release and the rollback.
- The first stack-create attempt failed (provision script refused). The cause is recorded only as a one-line summary in the run report. The retry route passed.
- One shared build host, one drill, one tenant. This is not a load or capacity result.
- The `rpg-lgtm` healthcheck runs through an interim override on the VM until PR #660 reaches `develop` there.
- Raw logs stay outside git, in the `s13-platform-gaps` run state, `vm-windows`.
