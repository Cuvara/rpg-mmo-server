# S12 owner demo walkthrough (2026-12-23)

Screenshots of the StudioHub customer console and public site for the S12 owner demo, one section per step (01-15).
Where a step could not be captured on the live VM, its section says so and has no image.

## What was captured, and from where

- **Live VM** (`<vm-host>`): the console and public site, run 2026-12-23 05:53-06:07Z. StudioHub `main` at `a3c75a8f`
  (hub, console, site) and control plane `main` at `872ec028`.
- **Local preview, not the live VM**: steps 09, 10, 14 and 15 come from a local run of the **unmerged** StudioHub S11
  branch `feat/agents/s11-ai-agent-kit` at `bfef7b6`, with its own test servers on localhost and a fake hosting platform.
  The worktree was temporary and removed afterwards, and no StudioHub file changed. These four images are in
  `screenshots/local-s11/` and each carries the burnt-in caption "UNMERGED S11 branch, local preview, not the live VM".
- **Local preview from StudioHub e2e fakes, not the live VM**: steps 03-08 (stack create, status, logs, metrics, release,
  rollback). They cannot be captured live: the demo organization has no active plan (choosing one is a price gate) and
  there is no operator login (a secrets gate). The images come from a local run of StudioHub `main` at `a3c75a8` (the
  build the live VM runs) against its e2e fakes (fake billing provider, fake hosting platform, test servers on
  localhost). The worktree was temporary and removed afterwards, and no StudioHub file changed. These six images are in
  `screenshots/local-fakes/` and each carries the burnt-in caption "local preview from StudioHub e2e fakes, not the live VM".
- **Live VM, second round** (2026-12-23 ~08:59Z, same build): after vm-deploy gave the demo organization a complimentary
  entitlement (concierge override, no plan and no price) and linked a test tenant, the console accepted a stack create,
  but the hosting runner failed it at its tenant isolation preflight ("Tenant isolation preflight failed"). Two live
  images show that state: the stack list and the failed stack's status page, in `screenshots/live/`, each with the
  caption "live VM; stack create failed at the runner isolation preflight, recorded as a gap". Logs, metrics, release
  and rollback of a running stack stay unreachable live. The operator console (release, rollback) was not captured
  live either: the staff account has MFA enrolled and no authenticator code was available unattended.
- Screenshots are 1440x900 (full page for the site pages), with sensitive values masked or redacted by the suite.
  How the suite works, its masking and its text scan: [capture/README.md](capture/README.md).

## Command

```bash
export DEMO_CONSOLE_URL=...  DEMO_SITE_URL=...  DEMO_USER=...  DEMO_PASSWORD=...
export DEMO_SIGNUP_EMAIL=...  DEMO_STACK_NAME=...
node docs/demo/2026-12-23/walkthrough/capture/run.mjs
```

`DEMO_HOSTING_STACK_PATH` was not set. The local preview also used `DEMO_ALLOW_LOCAL`, `DEMO_SHOT_DIR` and
`DEMO_SHOT_LABEL` (see the capture README).

## Results

Live run, final: exit 0, **15 tests: 5 passed, 0 failed, 10 skipped**
(passed: 01, 02, 11, 12, 13; skipped: 03-10, 14, 15). Step 03 is recorded as skipped, but the refusal page is captured.

An earlier live run was exit 1 (4 passed, 1 failed, 10 skipped): step 02 failed because the customer console shows a
"Sign out" button, not an account menu. That was fixed in `020fe6e5` and the whole suite was re-run.

Local-fakes preview (steps 03-08, StudioHub `main` `a3c75a8`, e2e runner with its lock): exit 0, **2 tests, 2 passed,
0 failed** (one test covers 03-06 as the customer, one covers 07-08 as the operator). Not part of the live counts above.

Live second round (steps 04a and 04, temporary spec outside the repo that imports `capture/lib.ts`, same masks and text
scan): exit 0, **5 tests: 2 passed, 0 failed, 3 skipped** (passed: 04a stack list, 04 failed stack status; skipped: the
three operator steps, not run because of the MFA blocker above).

Local S11 preview: 3 tests, 3 passed (an earlier attempt failed 1 of 3 on a cold Vite start and passed after a
warm-up). Those results are not part of the live counts above.

`capture/results.json` holds the live result and is gitignored.

## Steps

### 01 Sign up (live)

![01 signup](screenshots/01-signup.png)

Public site `/signup`, after the form was submitted with a fresh address. The page shows "Check your inbox for the next
step." The mail link was not followed, so the account stays unverified. Click: Sign up, fill the form, submit.

### 02 Log in (live)

![02 login](screenshots/02-login.png)

Console sign-in lands on the Customer portal: organization card, "View hosting stacks" and the Sign out button. Click:
Sign in, then use the top bar (Usage, Team, Billing, Customer portal, Stacks). The organization slug under the name
was blacked out after capture (a rectangle drawn on the PNG); the suite does not mask it.

### 03 Create stack (live: refusal page; local preview from StudioHub e2e fakes, not the live VM)

![03 stack create](screenshots/03-stack-create.png)

The suite reports this step as skipped. The demo organization has no active plan, so the console refuses the create
with "Choose an active plan before creating a stack." and a Go to billing link. Choosing a plan touches prices (a human
gate), so it was not done. The image is the refusal page, not a created stack. Click: Stacks, then Create stack.
In the second live round the organization had a complimentary entitlement and the create was accepted, but the runner
failed the stack at its isolation preflight (see 04).

![03 stack create, local fakes](screenshots/local-fakes/03-stack-create.png)

Local preview from StudioHub e2e fakes, not the live VM. An organization with an active (fake) plan reaches the last
wizard step, "Review your stack": organization, tier and stack name, then Create stack. The organization name is the
generated e2e name. Click: Stacks, Create stack, pick a tier, Continue, enter a name, Continue, Create stack.

### 04 Stack status (live: not captured; local preview from StudioHub e2e fakes, not the live VM)

![04a stack list, live](screenshots/live/04a-stack-list.png)

Live VM, second round: the Stacks list of the demo organization with one stack, status `failed`. Click: Stacks.

![04 stack status, live](screenshots/live/04-stack-status-failed.png)

Live VM, second round: the failed stack's page. Status `failed`, service health `unknown`, Start and Stop disabled and
"The stack failed. Contact your Studio contact for help." The host-health value and the credentials area are masked.
The create was accepted by the console; the hosting runner failed it at its tenant isolation preflight, a host-side
check that could not be fixed safely in the demo timebox. This is recorded as a gap. Click: Stacks, then the stack name.

![04 stack status](screenshots/local-fakes/04-stack-status.png)

Local preview from StudioHub e2e fakes, not the live VM. The stack page of the new stack after provisioning reached
`running`: stack id, status badge, service health (Gateway, Nakama HTTP, Game UDP) and the Start and Stop buttons. The
host-health value and the credentials area are masked (dark bars). Click: Stacks, then the stack name.

### 05 Stack logs (live: not captured; local preview from StudioHub e2e fakes, not the live VM)

![05 stack logs](screenshots/local-fakes/05-stack-logs.png)

Live: not captured; the only live stack failed at the runner preflight (see 04). Local preview from StudioHub e2e fakes, not the live VM. The Logs page of the
stack: 24-hour window, a service filter, Refresh and Download, and three log lines that the fake platform returns. The
log lines are made-up sample text. Click: the stack, then Logs; pick a service, Refresh or Download.

### 06 Stack metrics (live: not captured; local preview from StudioHub e2e fakes, not the live VM)

![06 stack metrics](screenshots/local-fakes/06-stack-metrics.png)

Live: not captured; the only live stack failed at the runner preflight (see 04). Local preview from StudioHub e2e fakes, not the live VM. The Metrics page with
its four groups: Players online, Tick time, Errors and Egress, with a range selector. The data is generated by the fake.
The "Tick overruns" and "Errors" charts are covered by dark boxes: the capture suite's text masks over-matched the
chart blocks, so those two charts are hidden, not wrong. Click: the stack, then Metrics; change the Range.

### 07 Release (live: not captured; local preview from StudioHub e2e fakes, not the live VM)

![07 release](screenshots/local-fakes/07-release.png)

Live: not captured. Release exists only in the operator hosting console. The staff login has MFA enrolled and no
authenticator code was available unattended, and the only live stack failed (see 04). Local preview from StudioHub e2e fakes, not the live VM. The operator Hosting stack page after a build
was started on the Deploy page and promoted to the stack: the "Game logic" section shows the new deployed build, its
versions and commit, and the SGL pin line is masked (dark bar). Release history is below the first screen. Click:
Hosting, Deploy game logic, Start build (type the tenant id), Promote build (type the stack id), then open the stack.

### 08 Rollback (live: not captured; local preview from StudioHub e2e fakes, not the live VM)

![08 rollback](screenshots/local-fakes/08-rollback.png)

Live: not captured, same reason as 07. Local preview from StudioHub e2e fakes, not the live VM. The same stack page after
"Roll back stack" (typed stack id confirmation): the release history has a rollback row, the "request accepted" panel
shows kind `rollback` with the earlier build id, and the toast confirms it. The view is scrolled to the history. Click:
the stack page, Preview rollback (sends nothing) or Roll back stack.

### 09 Agent tokens, issue (local preview of unmerged S11, not the live VM)

![09 agent tokens issue](screenshots/local-s11/09-agent-tokens-issue.png)

UNMERGED S11 branch, local preview, not the live VM. On the live VM this step skipped because the page returns 404 there
(S11 is not merged or deployed). The image shows the "Agent token created" dialog with the one-time secret masked
(dark bar). The `tok_...` id in the table behind it is the public token id from the local fake, not a secret. Click:
Agent tokens, enter a name, pick a preset (`agent-read`), Create token, copy the secret, "I have stored it".

### 10 Agent tokens, list (local preview of unmerged S11, not the live VM)

![10 agent tokens list](screenshots/local-s11/10-agent-tokens-list.png)

UNMERGED S11 branch, local preview, not the live VM. Live: skipped, same reason as 09. The token table shows preset,
access, expiry, last used, rate limit, status, and the Calls and Revoke actions. Click: Agent tokens, then Calls or
Revoke on a row.

### 11 Terms of service (live)

![11 terms](screenshots/11-terms.png)

Public site `/terms`, a long page marked as a draft not reviewed by a lawyer. Scroll to read it, or use the footer link.

### 12 Privacy policy (live)

![12 privacy](screenshots/12-privacy.png)

Public site `/privacy`, also marked as a draft. Footer link.

### 13 Data processing agreement (live)

![13 dpa](screenshots/13-dpa.png)

Public site `/dpa`, a draft template. Footer link.

### 14 Docs: AI agents (local preview of unmerged S11, not the live VM)

![14 docs ai-agents](screenshots/local-s11/14-docs-ai-agents.png)

UNMERGED S11 branch, local preview, not the live VM. Live: skipped, the page is not deployed on the VM. The page
"Use Cuvara with AI agents" covers the plugin, the MCP server, creating a token, presets, install and security rules.
The suite redaction masked token, environment variable and config-snippet text, so some blocks are dark bars. Click:
the Docs menu, then AI agents (`/docs/ai-agents`).

### 15 llms.txt (local preview of unmerged S11, not the live VM)

![15 llms.txt](screenshots/local-s11/15-llms-txt.png)

UNMERGED S11 branch, local preview, not the live VM. Live: skipped, not deployed on the VM. Plain-text index for agents
at `/llms.txt`. The DOM redaction over-redacted: it also blanked some `cuvara_*` tool-name prefixes, which are not
secrets. Open `/llms.txt` directly (it is linked from the AI agents page).
