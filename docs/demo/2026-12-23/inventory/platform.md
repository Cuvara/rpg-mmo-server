# Platform feature inventory (StudioHub, hosting-platform, S11 AI agent plugin)

Date: 2026-12-23. Source for the owner demo page. Every row is read from a git ref, never from a working tree.

## Refs and method

| Repo | Ref | Commit | Meaning |
|------|-----|--------|---------|
| StudioHub | `origin/main` | `a3c75a8f` | Merged |
| hosting-platform | `origin/main` | `872ec028` | Merged. Includes PR #34 (`feat/sdk/s9-dx-sdk`, the SDK) |
| hosting-platform | `origin/feat/agents/s11-ai-agent-kit` | `4335cd32` | **Unmerged branch** `feat/agents/s11-ai-agent-kit` (S11, no PR merged yet) |
| StudioHub | `origin/feat/agents/s11-ai-agent-kit` | `bfef7b60` | **Unmerged branch** `feat/agents/s11-ai-agent-kit` (S11, no PR merged yet) |

The task named `feat/sdk/s9-dx-sdk` as a local unmerged branch. It is not. hosting-platform PR #34 merged it into `origin/main` (merge commit `872ec028`, branch tip `622c08b3` is an ancestor of `origin/main`) and no local branch of that name exists. The SDK rows are therefore marked merged.

How the rows were read: `git ls-tree`, `git show <ref>:<path>`, `git grep <ref>`. CI facts come from `gh run view`, read on 2026-12-23.

Status values (the sibling `inventory/game.md` was not yet present, so the fixed list from the task was used):

- `works and verified`: a named passing test file or a CI run id is in the Evidence cell.
- `implemented, not verified`: code exists, no passing test or CI run is named for this ref.
- `partial`: part of the feature exists.
- `planned`: a decision or design exists, no implementation at the ref.
- `not started`.

CI runs used as evidence:

| Run id | Repo | Workflow | Commit | Result |
|--------|------|----------|--------|--------|
| 51200880487 | StudioHub | CI (jobs: typecheck and unit tests, site/api/console images, Playwright journeys) | `a3c75a8f` = `origin/main` | all 5 jobs success |
| 51224010609 | hosting-platform | API contract (jobs: lint, server, sgl-scan) | `964fc22d` (main before PR #34 merged) | all 3 jobs success |
| 51225492775 | hosting-platform | sdk (build, codegen-check, spec-lint, unit, aot) | `622c08b3` (tip of PR #34) | all 5 jobs success |
| 51225492801 | hosting-platform | sdk-contract (contract, aot-mock) | `622c08b3` | both jobs success |
| 51225492932 | hosting-platform | SGL scan image | `622c08b3` | success |
| 51230330447 | hosting-platform | Agent skills | `4335cd32` (S11 branch) | success |
| 51230330325 | hosting-platform | Agent evals (job `mcp-offline` success, job `skill-evals` skipped) | `4335cd32` (S11 branch) | success |
| 50612042405 | StudioHub | Billing sandbox (journey U, Paddle sandbox) | `e848f370` | success, 1 of 1 passed |

At the time of reading, the runs for the merge commit `872ec028` (51230681306, 51230681315, 51230681436, 51230681491) were still `queued`, and for `4335cd32` the workflows `MCP server` (51230330431) was `in_progress` and `API contract` (51230330407) was `queued`. No CI run exists for StudioHub `bfef7b60`. Those facts are not counted as passing.

## OpenAPI operationId count

Command (run from the `hosting-platform` clone, read from the git object, not the working tree):

```bash
git show origin/main:api/openapi.yaml | grep -c 'operationId:'
```

Output at `origin/main` (`872ec028`, contract `info.version` 0.20.0): **42**. `... | grep 'operationId:' | sort -u | wc -l` also prints 42, so there are no duplicates. A count of the HTTP method lines (`grep -c "^    \(get\|post\|put\|patch\|delete\):"`) is also 42.

Same command at `origin/feat/agents/s11-ai-agent-kit` (`4335cd32`, contract 0.21.0): **43**. That branch adds `getCurrentApiToken` and `listApiTokenCalls` but was cut before `getStackMetrics` landed on main, so it has 43, not 44. The union of both operationId sets is **44** (`getStackMetrics` is on main, the two token operations are on the branch). That is what main will have once the S11 PR merges.

Scopes in the contract: `read`, `operate`, `admin` and `operator`, independent grants with no implicit hierarchy (header of `api/openapi.yaml`). Each operation declares its scope in `x-required-scopes`.

## 1. StudioHub (`StudioHub@a3c75a8f` unless the Where cell says otherwise)

Evidence for all rows marked with run 51200880487: the "Typecheck and unit tests" job and the "Playwright journeys" job passed on this commit. The journeys run against the fake hosting platform and fake billing provider unless the Evidence cell says otherwise.

| Feature | Where (path@ref) | Status | Evidence |
|---------|------------------|--------|----------|
| Public site: home, about, careers, games, news, sitemap, robots | `apps/site/src/app/**`, `apps/site/src/components/**` @main | works and verified | CI run 51200880487; `apps/site/src/lib/content.test.ts`, `sitemap-paths.test.ts`; `e2e/journeys/a-public-site.spec.ts` |
| Contact form with forwarding | `apps/site/src/app/contact/` @main | works and verified | CI run 51200880487; `contact-logic.test.ts`, `forwarding.test.ts` |
| Sign-up, email verification, forgot and reset password (public pages) | `apps/site/src/app/signup`, `verify-email`, `forgot-password`, `reset-password`, `_accounts/` @main | partial | CI run 51200880487; `_accounts/account-logic.test.ts`, `signup-email.test.ts`, `e2e/journeys/n-signup-reset.spec.ts`. Works with the fake and dev-outbox mail transports. No production mail adapter ships, so production mail stays queued (CHANGELOG) |
| Login, session, MFA enrolment, forced password change | `apps/console/src/pages/core/` @main | works and verified | CI run 51200880487; `pages/core/profile.test.tsx`, `lib/session.test.tsx`, `e2e/journeys/b-auth.spec.ts` |
| Customer portal home and navigation shell | `apps/console/src/pages/customer/CustomerHomePage.tsx`, `shell/CustomerShell.tsx` @main | works and verified | CI run 51200880487; `app/customer-shell.test.tsx` |
| Stacks: list, create wizard, detail, start, stop | `pages/customer/CustomerStacksPage.tsx`, `CustomerCreateStackPage.tsx`, `CustomerStackDetailPage.tsx` @main | works and verified | CI run 51200880487; `customer-stacks.test.tsx`, `customer-create-stack.test.tsx`, `apps/api/src/customer-stack-create.test.ts`, `e2e/journeys/r-create-stack.spec.ts`, `m-portal-real.spec.ts` (hosting-platform server with a fake tenant host) |
| Stack logs page | `pages/customer/CustomerStackLogsPage.tsx` @main | works and verified | CI run 51200880487; `customer-stack-logs.test.tsx`, `e2e/journeys/v-stack-logs.spec.ts` (fake platform; no live host read is named in the sources read) |
| Stack metrics page (CCU, tick time, errors, egress) | `pages/customer/CustomerStackMetricsPage.tsx` @main | works and verified | CI run 51200880487; `customer-stack-metrics.test.tsx`, `e2e/journeys/w-stack-metrics.spec.ts`. Against the fake platform only: the live Prometheus query is NOT_RUN (hosting-platform CHANGELOG) |
| Usage page (daily meter records with coverage, no price) | `modules/integration-hosting/UsagePage.tsx` @main | works and verified | CI run 51200880487; `modules/integration-hosting/usage.test.tsx`, `usage-logic.test.ts` |
| Billing self-service: choose a plan, subscription state, cancel at period end, refunds and credits | `pages/customer/CustomerBillingPage.tsx`, `modules/billing/src/` @main | works and verified | CI run 51200880487; `customer-billing.test.tsx`, `modules/billing/src/checkout.test.ts`, `selfservice-records.test.ts`, `e2e/journeys/s-selfservice.spec.ts`, `t-billing-states.spec.ts`. Fake provider. Paddle sandbox: run 50612042405 passed 1 of 1 (journey U). No live production payment run is named |
| Invoices and receipt links | `pages/customer/CustomerBillingPage.tsx`, `modules/billing/src/invoices.ts` @main | works and verified | CI run 51200880487; `apps/api/src/billing-invoice-routes.test.ts`, `e2e/journeys/p-billing-invoices.spec.ts` |
| Failed-payment grace period (dunning), suspension, recovery | `modules/billing/src/dunning.ts`, `apps/api/src/billing-dunning.ts` @main | works and verified | CI run 51200880487; `modules/billing/src/dunning.test.ts`, `apps/api/src/billing-dunning.test.ts`, `e2e/journeys/q-billing-dunning.spec.ts`. Grace period 14 days (owner decision, CHANGELOG) |
| Entitlement gate on stack create and start | `modules/billing/src/entitlement.ts`, `apps/api/src/billing-entitlement.ts` @main | works and verified | CI run 51200880487; `entitlement.test.ts`, `billing-entitlement.test.ts` |
| Team: members, roles, invitations | `pages/customer/CustomerTeamPage.tsx`, `CustomerInvitePage.tsx` @main | works and verified | CI run 51200880487; `customer-team.test.tsx`, `apps/api/src/team-invites.test.ts`, `e2e/journeys/o-team-invites.spec.ts` |
| Account deletion (self-service, with preview) | `pages/customer/AccountDeletionPage.tsx` @main | works and verified | CI run 51200880487; `account-deletion.test.tsx`, `apps/api/src/account-deletion.test.ts` |
| Agent tokens page (create, list, revoke, per-call list; presets `agent-read`, `agent-deploy`) | `apps/console/src/pages/customer/AgentTokensPage.tsx`, `modules/integration-hosting/src/agent-tokens.ts` @feat/agents/s11-ai-agent-kit (`bfef7b60`) | implemented, not verified | unmerged branch feat/agents/s11-ai-agent-kit. Tests exist (`AgentTokensPage.test.tsx`, `agent-tokens.test.ts`, `e2e/journeys/x-agent-tokens.spec.ts`) but no CI run exists for `bfef7b60`. Needs hosting-platform contract 0.21.0, also unmerged |
| Legal draft pages: terms, privacy, DPA, English and Vietnamese | `apps/site/src/app/terms`, `privacy`, `dpa`, `vi/*`, `_legal/`; text in `docs/legal/` @main | works and verified | CI run 51200880487; `_legal/legal-content.test.ts`, `legal-pages.test.ts`, `legal-nav.test.ts`. Every page is marked "Draft - not reviewed by a lawyer", version `draft-2026-12` |
| Docs: operator and customer guides as repo markdown | `docs/guides/*.md` (21 guides, incl. `create-stack.md`, `customer-stack-logs.md`, `customer-stack-metrics.md`, `billing-dunning.md`, `mcp.md`) @main | partial | Files exist at `a3c75a8f`. No docs section is served by the site at main: the site has no `/docs` route until `/docs/ai-agents` (unmerged, see section 3) |
| Studio OS MCP (`@studio/mcp`): staff capability registry as MCP tools, stdio `studio-mcp` and HTTP `/mcp` | `packages/mcp/src/` @main | works and verified | CI run 51200880487; `packages/mcp/src/mcp.test.ts`, `tools.test.ts`, `target.test.ts`, `config.test.ts`. Internal staff tool. It is not the customer MCP server `@cuvara/mcp` of section 3 |
| Staff console modules (fleet, economy, game data, level design, liveops, players, servers, releases, monitoring, Loki, Grafana, k8s) | `apps/console/src/modules/**`, `modules/**` @main | not inventoried | Out of scope for this file (staff tools, not customer pages). Present at main with tests; not read row by row |

## 2. hosting-platform (`hosting-platform@872ec028` unless the Where cell says otherwise)

The control plane API has **42 operations at origin/main** (see the command above). The rows below cover all 42 once. Server tests run in the `server` job of the API contract workflow.

| Feature | Where (path@ref) | Status | Evidence |
|---------|------------------|--------|----------|
| API contract `api/openapi.yaml` 0.20.0, every operation with a scenario test | `api/openapi.yaml`, `server/test/contract/openapi-contract.test.ts` @main | works and verified | `openapi-contract.test.ts` has no exclusion list (CHANGELOG, contract 0.17.0); CI run 51224010609 (lint, server, sgl-scan success on `964fc22d`). The re-run on merge commit `872ec028` was queued when read |
| Host operations (6): `registerHost`, `listHosts`, `getHost`, `updateHostBudget`, `cordonHost`, `uncordonHost` (scope `operator`) | `server/src/http/hosts.ts` @main | works and verified | `server/test/http/hosts.test.ts`, `server/test/runner/hosts.test.ts`; CI run 51224010609 |
| Multi-host placement, per-host workers and routing, host health prober | `server/src/fleet/`, `server/src/runner/` @main | works and verified | `server/test/fleet/fleet.test.ts`, `host-health.test.ts`, `server/test/unit/host-workers.test.ts`; CI run 51224010609; acceptance record `docs/acceptance/2026-12-16-multi-host.md` |
| Tokens and scopes (3 operations): `issueApiToken`, `listApiTokens`, `revokeApiToken`; scopes `read`, `operate`, `admin`, `operator`; grants narrowing; idempotency keys on every POST and DELETE | `server/src/tokens/`, `server/src/http/authz.ts` @main | works and verified | `server/test/http/api-tokens.test.ts`, `authz-contract.test.ts`, `server/test/unit/api-token.test.ts`; CI run 51224010609 |
| Tenants (3): `createTenant`, `listTenants`, `getTenant` | `server/src/tenancy/`, `server/src/http/index.ts` @main | works and verified | `server/test/http/create-tenant.test.ts`, `server/test/stores/tenants.test.ts`; CI run 51224010609 |
| Stack lifecycle (8 of the 10 stack operations): `createStack`, `getStack`, `listStacks`, `deleteStack`, `startStack`, `stopStack`, `getStackHealth`, `listStackEvents` | `server/src/http/stacks.ts`, `stack-health.ts`, `server/src/runner/` @main | works and verified | `server/test/http/stacks.test.ts`, `stack-health.test.ts`, `events-audit.test.ts`, `server/test/runner/tenant/executor.test.ts`; CI run 51224010609; live acceptance `docs/acceptance/2026-12-15-control-plane-vm.md` |
| Credential reveal (1): `revealStackCredentials` (scope `admin`, secret shown once) | `server/src/http/stacks.ts` @main | works and verified | `server/test/http/reveal-credentials.test.ts`, `server/test/secrets/no-secret-leak.test.ts`; CI run 51224010609 |
| Stack data export (3): `exportStack`, `listStackExports`, `getStackExport` | `server/src/http/exports.ts`, `server/src/runner/exports.ts` @main | works and verified | `server/test/http/exports.test.ts`, `server/test/runner/tenant/export.test.ts`; CI run 51224010609; hand-off runbook `docs/operations/tenant-export-handoff.md` |
| Tenant logs (1): `getStackLogs`, 1 to 24 hours, line and byte caps, per-principal rate limit | `server/src/http/stack-logs.ts`, `server/src/runner/tenant/logs.ts` @main | works and verified | `server/test/http/stack-logs.test.ts`, `server/test/runner/tenant/logs.test.ts`, `server/test/unit/logs-rate-limit.test.ts`; CI run 51224010609; redaction is pattern based, not a guarantee (CHANGELOG) |
| Tenant metrics (1): `getStackMetrics` (CCU, tick time, errors, egress) | `server/src/http/stack-metrics.ts` @main | partial | `server/test/http/stack-metrics.test.ts`, `server/test/runner/tenant/host-reads.test.ts`; CI run 51224010609. A live Prometheus query on a host is NOT_RUN (CHANGELOG) |
| Audit and operations (2): `listAuditEvents`, `getOperation` | `server/src/http/operations.ts`, `server/src/stores/audit.ts` @main | works and verified | `server/test/http/events-audit.test.ts`, `server/test/stores/events-audit.test.ts`; CI run 51224010609 |
| Repository connection (3): `getRepositoryConnection`, `connectRepository`, `disconnectRepository` (read-only GitHub App installation token) | `server/src/runner/github/`, `server/src/http/build-release-requests.ts` @main | partial | `server/test/runner/github.test.ts`, `server/test/stores/repository-connections.test.ts`; CI run 51224010609. Without `setup_state` only an `operator` token may connect (no issuer exists yet, contract 0.17.0). GitHub App installation not yet restricted to one repository (hub drill record) |
| Builder (5 operations: `createBuild`, `listBuilds`, `getBuild`, `cancelBuild`, `listEngineVersions`) and build worker | `server/builder/build-sgl.sh`, `server/src/runner/build/`, `server/src/http/builds.ts` @main | partial | `server/test/http/builds.test.ts`, `server/test/runner/build.test.ts`, `server/builder/test/test_cases.py`, `server/test/builder/build-sgl.test.ts`; CI run 51224010609. Live: `docs/acceptance/2026-12-20-build-release-hub.md` (fourth drill passed; first three stopped at builder defects, since fixed). v0 limits: the steps `contract_check`, `client_compile_check`, `customer_tests`, `content_validation` and `publish` are recorded `skipped`; images stay local on one shared build host (CHANGELOG) |
| `sgl-scan`: static scan of customer Shared.GameLogic (rules SGL001 to SGL025) | `builder/sgl-scan/src/SglScan/`, `builder/sgl-scan/action/` @main | works and verified | `builder/sgl-scan/tests/SglScan.Tests/CaseTests.cs`, `EngineFixtureTests.cs`, `CliTests.cs`; CI run 51225492932 (SGL scan image) and the `sgl-scan` job of run 51224010609. The scanner image is not published (publication is a workflow dispatch plus owner steps) |
| Release runner (3): `createRelease`, `listReleases`, `getRelease`; phases graceful stop, start, health check, join smoke; automatic rollback; engine-change backup guard | `server/src/runner/release/executor.ts`, `server/src/http/releases.ts` @main | works and verified | `server/test/http/releases.test.ts`, `server/test/runner/release.test.ts`, `server/test/runner/tenant/release-guard.test.ts`; CI run 51224010609; live hub drill `docs/acceptance/2026-12-20-build-release-hub.md` (new and old damage rule observed through the StudioHub) |
| Rollback (1): `rollbackRelease` to the previous succeeded deployment or a named build; refused when an older engine would meet newer game-state migrations | `server/src/runner/release/executor.ts`, `server/src/runner/tenant/release-guard.ts` @main | works and verified | `server/test/runner/release.test.ts`, `release-guard.test.ts`; CI run 51224010609; explicit rollback in the hub drill record |
| Metering: CCU minutes, egress bytes, storage, build minutes; daily rollup, no price in any type | `server/src/metering/` @main | works and verified | `server/test/metering/ccu.test.ts`, `collector.test.ts`, `rollup.test.ts`, `byte-sources.test.ts`, `build-minutes.test.ts`, `build-records.test.ts`; CI run 51224010609 |
| Usage API (2): `listUsage`, `exportUsage` (daily records with coverage) | `server/src/http/index.ts`, `server/src/http/operations.ts`, `server/src/metering/export.ts` @main | works and verified | `server/test/http/usage-api.test.ts`; CI run 51224010609 |
| Analytics events export (customer analytics webhook) | ADR `docs/decisions/0004-analytics-events-export.md` @main | planned | At main only the ADR exists (status Accepted 2026-12-23, follow-up tasks F1 to F6 may start). Code exists on local, unmerged branches `feat/analytics/s10-analytics-export-f5a-sink-api` (`8d25837`) and `-f5b-delivery` (`b43d262`, contract 0.22.0). Those branches were not read for this file |
| Operator runbooks (build host, adding a host, logs, metrics, incident, host-down alerts, export hand-off, support) | `docs/operations/*.md` @main | works and verified | 10 files at `872ec028`. Docs only: the live drills they cite are `docs/acceptance/2026-12-15-control-plane-vm.md`, `2026-12-16-multi-host.md` and `2026-12-20-build-release-hub.md` |
| Unity SDK `com.cuvara.hosting` 0.1.0: generated `HostingClient` for all 42 operations, retry, idempotency keys, problem mapping, operation poller | `sdk/com.cuvara.hosting/Runtime/`, `sdk/codegen/`, `sdk/mock/` @main (merged by PR #34) | works and verified | CI runs 51225492775 (sdk: build, codegen-check, spec-lint, unit, aot) and 51225492801 (sdk-contract: contract, aot-mock) on `622c08b3`; `sdk/contract-tests/Tests/OperationCoverageTests.cs`, `sdk/com.cuvara.hosting/Tests~/Unit/Contract/OperationCountTests.cs`, `HostingClientContractTests.cs`. Staged in this repo; the public package repository is not created (owner step in `sdk/README.md`) |
| Unity SDK editor window (`Window > Cuvara > Hosting`): token, tenant, stack, repository, build, release, rollback, connection profile; OS keychain token store | `sdk/com.cuvara.hosting/Editor/` @main | implemented, not verified | EditMode tests exist (`sdk/com.cuvara.hosting/Tests/Editor/HostingWindowTests.cs`, `HostingSessionTests.cs`, `TokenStoreTests.cs`, `ConnectionProfileWriterTests.cs`) but the sdk workflows named above run no Unity Editor; no passing Editor run is named. Contract-level coverage: `sdk/contract-tests/Tests/EditorWindowOperationTests.cs` (in run 51225492801) |
| Agent token operations (2): `getCurrentApiToken`, `listApiTokenCalls`; token presets, per-token rate limit, per-call audit, migration `0036_agent_tokens.sql` | `server/src/http/api-tokens.ts`, `server/src/tokens/presets.ts`, `server/src/stores/api-token-calls.ts` @feat/agents/s11-ai-agent-kit (`4335cd32`) | implemented, not verified | unmerged branch feat/agents/s11-ai-agent-kit. Tests exist (`server/test/http/agent-tokens.test.ts`, `server/test/tokens/agent-token-store.test.ts`, `rate-limit-tokens.test.ts`); the branch run of the `API contract` workflow (51230330407) was queued when read, so no passing server run is named |

## 3. S11 AI agent plugin (all rows: unmerged branch feat/agents/s11-ai-agent-kit)

Refs: hosting-platform `origin/feat/agents/s11-ai-agent-kit@4335cd32`, StudioHub `origin/feat/agents/s11-ai-agent-kit@bfef7b60`. Nothing is published to npm or to a plugin directory. `agent-skills/README.md` calls the plugin "private staging"; the move to a public repository is an owner gate. There is no public API URL yet, so the plugin has no default `api_url`.

| Feature | Where (path@ref) | Status | Evidence |
|---------|------------------|--------|----------|
| Plugin marketplace `cuvara` with three plugins (Claude Code and Codex manifests) | `agent-skills/.claude-plugin/marketplace.json`, `.agents/plugins/marketplace.json`, `plugins/*/plugin.json` @s11 | works and verified | unmerged branch feat/agents/s11-ai-agent-kit. CI run 51230330447 (Agent skills, success on `4335cd32`); report records `claude plugin validate --strict` pass for all three (`docs/plans/s11-ai-agent-kit/report.md`) |
| Plugin `cuvara` (default): router skill plus 10 job skills: `cuvara-project-setup`, `-netcode`, `-gamelogic`, `-custom-commands` (preview), `-hosting-sdk` (preview), `-build`, `-release`, `-rollback`, `-operate`, `-debug-join` | `agent-skills/plugins/cuvara/skills/` @s11 | works and verified | unmerged branch feat/agents/s11-ai-agent-kit. CI run 51230330447; `agent-skills/tools/test/` (report: 104 tests, 103 pass, 1 skipped, 0 fail, local run) |
| Plugin `cuvara-dots` (optional add-on, skill `cuvara-dots`) | `agent-skills/plugins/cuvara-dots/` @s11 | works and verified | unmerged branch feat/agents/s11-ai-agent-kit. CI run 51230330447. Installed only after the user answers `yes` to the router banner |
| Plugin `cuvara-uitoolkit` (optional add-on, skills `cuvara-uitoolkit`, `cuvara-figma-import`) | `agent-skills/plugins/cuvara-uitoolkit/` @s11 | works and verified | unmerged branch feat/agents/s11-ai-agent-kit. CI run 51230330447 |
| MCP server `@cuvara/mcp` (server name `cuvara`, tool prefix `cuvara_`): 22 live tools plus 1 tool marked `pending_contract` (`cuvara_metrics`); stdio and Streamable HTTP; destructive tools need a confirm argument | `mcp/src/core/tools.ts`, `mcp/src/tool-map.json`, `mcp/src/transports/` @s11 | implemented, not verified | unmerged branch feat/agents/s11-ai-agent-kit. Tests exist (`mcp/test/core/tools.test.ts`, `confirm.test.ts`, `server.test.ts`, `mcp/test/transports/*.test.ts`) and the report records 9 files, 177 tests passed locally, but the `MCP server` workflow run 51230330431 was `in_progress` when read. The offline eval job below does start the real server |
| MCP tools (23 mapped): `cuvara_whoami`, `cuvara_token_calls`, `cuvara_tenants_list`, `cuvara_tenant_get`, `cuvara_usage_list`, `cuvara_repository_get`, `cuvara_builds_list`, `cuvara_build_create`, `cuvara_build_get`, `cuvara_build_cancel`, `cuvara_engine_versions_list`, `cuvara_stacks_list`, `cuvara_stack_get`, `cuvara_stack_health`, `cuvara_logs`, `cuvara_stack_events`, `cuvara_releases_list`, `cuvara_deploy`, `cuvara_release_get`, `cuvara_rollback`, `cuvara_audit_list`, `cuvara_operation_get`, `cuvara_metrics` | `mcp/src/tool-map.json` @s11 | implemented, not verified | unmerged branch feat/agents/s11-ai-agent-kit. Map gate `mcp/test/core/tool-map.test.ts`, drift check `mcp/scripts/drift-check.mjs`. 21 operations are excluded on purpose (host, tenant create, billing export, stack create and delete, credentials, token issue and revoke): agents never get admin operations |
| Agent tokens: format `cuvara_agt_...`, presets `agent-read` (default) and `agent-deploy`, 30-day default expiry, 60 calls per minute default, an agent cannot mint a token | `mcp/src/core/token.ts`, platform `server/src/tokens/presets.ts` @s11 | implemented, not verified | unmerged branch feat/agents/s11-ai-agent-kit. `mcp/test/core/token.test.ts`; platform side `server/test/http/agent-tokens.test.ts` (see section 2). Eval scenarios `token-refusal.mjs`, `presets.mjs`, `rate-limit.mjs`, `no-token-leak.mjs` in the offline run below |
| Evals, offline MCP tool evals: 8 scenario files, 40 scenarios, plus a negative control | `evals/offline/`, `evals/test/` @s11 | works and verified | unmerged branch feat/agents/s11-ai-agent-kit. CI run 51230330325, job `mcp-offline` success on `4335cd32`; report: `node offline/run.mjs` 40 scenarios, 40 PASS; `--broken` run 39 PASS, 1 FAIL as asserted |
| Evals, skill evals (`claude plugin eval` suites): 55 cases (`cuvara` 41, `cuvara-dots` 5, `cuvara-uitoolkit` 9) | `agent-skills/plugins/*/evals/cases/` @s11 | partial | unmerged branch feat/agents/s11-ai-agent-kit. In CI run 51230330325 the job `skill-evals` was skipped. Report: only samples ran (`cuvara` 2 of 41 cases at 1.00, add-ons 14 of 14 at 1.00); the full suites need model calls and an owner budget (open question Q-11) |
| Evals, live mode against a scratch tenant | `evals/live/`, `.github/workflows/agent-evals-live.yml` @s11 | partial | unmerged branch feat/agents/s11-ai-agent-kit. `evals/live/test/live.test.mjs` runs against a fake platform. A run against a real scratch tenant is NOT_RUN: owner gate, secrets not set (report section 5). Without secrets it prints `NOT_AVAILABLE` and exits 3 |
| Customer docs page `/docs/ai-agents` | `apps/site/src/app/docs/ai-agents/page.tsx` @s11 (StudioHub `bfef7b60`) | implemented, not verified | unmerged branch feat/agents/s11-ai-agent-kit. `apps/site/src/app/docs/ai-agents/page.test.ts` (9 cases, e.g. no invented control-plane URL, separates the customer MCP from the internal Studio OS MCP) exists; no CI run for `bfef7b60` |
| `/llms.txt` and `/llms-full.txt` on the site | `apps/site/public/llms.txt`, `llms-full.txt`, `apps/site/src/app/llms.test.ts` @s11 (StudioHub `bfef7b60`); generator `agent-skills/docs/llms/build.mjs` (hosting-platform `4335cd32`) | implemented, not verified | unmerged branch feat/agents/s11-ai-agent-kit. `build.test.mjs` (report: 9 pass) and `llms.test.ts` exist; CI run 51230330447 covers the plugin tools. No CI run for StudioHub `bfef7b60` |
| Agent docs: `AGENTS.md` template, quickstart prompts | `agent-skills/templates/AGENTS.md`, `agent-skills/docs/quickstart-prompts.md` @s11 | implemented, not verified | unmerged branch feat/agents/s11-ai-agent-kit. Files exist; no test asserts their wording beyond the plugin validators in run 51230330447 |

## Merged vs unmerged

Needs only merged code (`origin/main` of each repo):

- Everything in the StudioHub table except the agent tokens page and the S11 site pages.
- Everything in the hosting-platform table except the two agent token operations and the analytics export.
- The Unity SDK `com.cuvara.hosting` (merged by PR #34). The branch name `feat/sdk/s9-dx-sdk` is gone as a local branch, so a demo page must not call the SDK unmerged.
- The 42 control plane operations, builder, release runner, rollback, tokens and scopes (`read`, `operate`, `admin`, `operator`), metering, tenant logs and metrics, stack export.

Needs the unmerged branch `feat/agents/s11-ai-agent-kit` (hosting-platform `4335cd32` and StudioHub `bfef7b60`):

- The whole S11 AI agent plugin: the three plugins, the MCP server `@cuvara/mcp` and its `cuvara_*` tools, the evals, `/docs/ai-agents` and `/llms.txt`.
- Agent tokens: the customer console page `/agent-tokens` (StudioHub branch) and the operations `getCurrentApiToken` and `listApiTokenCalls` with contract 0.21.0 (hosting-platform branch). The console page cannot create a token until the platform side is deployed.
- Operation count: 42 at main, 43 on the branch as cut, 44 once both merge.

Not on any ref read (planned): analytics events export. Only ADR 0004 is merged. Local branches `feat/analytics/s10-analytics-export-f5a-sink-api` and `-f5b-delivery` hold code and were not inspected.

## Limits of this inventory

- Statuses reflect what a test or CI run on the named ref shows. The journeys and contract tests run against a fake hosting platform, a fake billing provider (one Paddle sandbox run) and Prism mocks. No row claims a production deployment, a live payment run or a capacity figure.
- CI runs for `872ec028` and the S11 `MCP server` and `API contract` workflows were not finished when read. Re-read them before the demo page says "green".
- Legal pages are drafts, not reviewed by a lawyer. The plugin and the MCP server are private staging; nothing is published.
- No secret, address, host name or price appears here. Billing rows describe the flow only.
