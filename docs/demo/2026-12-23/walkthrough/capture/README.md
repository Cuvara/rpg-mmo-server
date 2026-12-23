# Walkthrough capture suite

Standalone Playwright suite that screenshots the StudioHub console and public site on a **live** deployment for the
S12 owner demo. It saves `../screenshots/NN-<step>.png` (full page, 1440x900, no URL bar) and nothing else in the repo.
No StudioHub file is changed, nothing is installed here, and there is no `node_modules` in this directory.

## Run

```bash
export DEMO_CONSOLE_URL=...   # console origin of the live deployment
export DEMO_SITE_URL=...      # public site origin (optional; site steps skip without it)
export DEMO_USER=...          # existing demo account
export DEMO_PASSWORD=...
export DEMO_SIGNUP_EMAIL=...  # optional: fresh address for step 01 (step is skipped without it)
node docs/demo/2026-12-23/walkthrough/capture/run.mjs
```

`run.mjs` borrows an installed `@playwright/test` (1.65.0 in the StudioHub checkout) through `NODE_PATH`, so the CLI,
the config and the spec load the same single copy. It looks, in order, at `PLAYWRIGHT_NODE_MODULES`,
`$STUDIOHUB_DIR/node_modules`, then the `feat-deploy-k3-eng-gaps` and `StudioHub` worktrees. Extra arguments go to
`playwright test`, for example `node run.mjs -g 05-stack-logs`. `node run.mjs --list` lists the 15 tests and needs no
environment. The hardcoded `C:/Workspaces/UnityIndie/...` fallback paths in `run.mjs` are local conveniences for the
owner's machine; set `PLAYWRIGHT_NODE_MODULES` or `STUDIOHUB_DIR` elsewhere.

## Environment variables

| Variable | Required | Meaning |
|----------|----------|---------|
| `DEMO_CONSOLE_URL` | yes | Console origin. A localhost URL is refused unless `DEMO_ALLOW_LOCAL=1`. |
| `DEMO_USER`, `DEMO_PASSWORD` | yes | Existing demo account (steps 02-10). |
| `DEMO_SITE_URL` | no | Public site origin. Without it steps 01 and 11-15 are skipped. |
| `DEMO_SIGNUP_EMAIL` | no | Fresh address for step 01. Without it step 01 is skipped. Creates a real unverified account; the mail link is not followed. |
| `DEMO_SIGNUP_PASSWORD` | no | Password for step 01 (random when unset). |
| `DEMO_STACK_NAME` | no | Name used when step 03 creates the stack, and the stack steps 04-06 pick first. |
| `DEMO_STACK_TIER` | no | Tier radio label in the create wizard (default `Starter`). |
| `DEMO_PROVISION_TIMEOUT_S` | no | How long step 04 waits for status `running` (default 300). |
| `DEMO_HOSTING_STACK_PATH` | no | Operator console path `integrations/hosting/<tenant>/<stack>`. Steps 07 and 08 need it: release and rollback live in the operator hosting console, not in the customer console. |
| `DEMO_RUN_RELEASE`, `DEMO_RUN_ROLLBACK` | no | `1` sends the real release or rollback. Default is read-only: the typed-confirmation dry-run preview. |
| `PLAYWRIGHT_NODE_MODULES`, `STUDIOHUB_DIR` | no | Where to find `@playwright/test`. |
| `DEMO_SHOT_DIR` | no | Where the PNGs go (default `../screenshots`). The local S11 preview uses `../screenshots/local-s11`. |
| `DEMO_SHOT_LABEL` | no | Caption burnt into the top of every screenshot, e.g. `UNMERGED S11 branch, local preview, not the live VM`. |
| `DEMO_ALLOW_LOCAL` | no | `1` allows a localhost URL (local preview or dry run only). |

All values come from the environment. None is written to a title, annotation, log or `results.json`.

## Steps

One test each, run in order on one worker, no retries. A failure does not skip later steps: each step logs in from a
session cached in a temp directory that `run.mjs` deletes afterwards.

| # | Step | Where | Notes |
|---|------|-------|-------|
| 01 | signup | site `/signup` | Skips without `DEMO_SIGNUP_EMAIL`, `DEMO_SITE_URL` or a signup form. |
| 02 | login | console `/login` | Captures the signed-in landing page. |
| 03 | stack create | console `/stacks/new` | Captures the review step, then creates the stack. A refused create (no plan) is captured and the step is skipped. |
| 04 | stack status | stack page | Waits for `running`; fails if it never gets there. |
| 05 | stack logs | `/stacks/<org>/<id>/logs` | |
| 06 | stack metrics | `/stacks/<org>/<id>/metrics` | |
| 07 | release | operator `.../deploy` | Dry-run preview unless `DEMO_RUN_RELEASE=1`. |
| 08 | rollback | operator stack page | Dry-run preview unless `DEMO_RUN_ROLLBACK=1`. |
| 09 | agent tokens issue | console `/agent-tokens` | Issues a real `agent-read` token (7 days). The secret is masked and never read. |
| 10 | agent tokens list | console `/agent-tokens` | |
| 11-13 | terms, privacy, dpa | site `/terms` `/privacy` `/dpa` | Skipped on HTTP 4xx (not deployed). |
| 14 | docs ai-agents | site `/docs/ai-agents` | Skipped on HTTP 4xx. |
| 15 | llms.txt | site `/llms.txt` | Plain text: sensitive substrings are replaced in the live DOM, because a mask would hide the whole page. |

A step whose page or feature is not deployed (HTTP error, missing heading, site unreachable) is skipped with
`test.skip(true, reason)`; it is never faked.

## Masking and the text scan

Every screenshot passes Playwright `mask` locators for: email, password and username inputs and any input whose value
looks sensitive; the account menu; the organization name and slug in the customer portal's "Your organization" card; the one-time agent token box; the stack credentials section; the value next to
labels such as Address, Host, Endpoint and IP; `pre`/`code` blocks and any element whose text matches an IPv4 address,
`sslip.io`/`nip.io`, `http(s)://`, an email, a host name, the deployment host, a `cuvara_*_` token, `Bearer ...` or a
price (`$ € £`, `USD`).

Before each screenshot a scan walks the visible text **outside** the masked elements. A match fails the step and no
picture is saved; the failure names only the category and count (for example `ipv4x1`), never the text.

## Output and exit codes

The built-in `list` and `json` reporters print raw errors, which can carry the deployment URL, so the suite uses its
own `reporter.ts`: one line per step, a `SUMMARY passed=N failed=N skipped=N total=N` line, and `results.json` (git
ignored) with hosts, IPs, emails and tokens redacted.

| Code | Meaning |
|------|---------|
| 0 | No step failed (skips are allowed; read the `skip` lines). |
| 1 | At least one step failed. |
| 2 | Bad configuration: a required variable is missing or a URL is invalid or local. |
| 3 | No usable `@playwright/test` found. |
