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

### 03 Create stack (live, refusal page)

![03 stack create](screenshots/03-stack-create.png)

The suite reports this step as skipped. The demo organization has no active plan, so the console refuses the create
with "Choose an active plan before creating a stack." and a Go to billing link. Choosing a plan touches prices (a human
gate), so it was not done. The image is the refusal page, not a created stack. Click: Stacks, then Create stack.

### 04 Stack status: not captured

Skipped: the demo account has no stack, because stack creation needs an active plan (see 03). No image.

### 05 Stack logs: not captured

Skipped, same reason as 04. No image.

### 06 Stack metrics: not captured

Skipped, same reason as 04. No image.

### 07 Release: not captured

Skipped: release exists only in the operator hosting console, and `DEMO_HOSTING_STACK_PATH` was not set. No image.

### 08 Rollback: not captured

Skipped, same reason as 07. No image.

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
