# Nightly remote smoke

A GitHub Actions workflow that runs the headless smoke test against the hosted
cloud test stack once a night, so you know every morning whether the stack works
end to end. File: `.github/workflows/nightly-remote-smoke.yml`, name
"Nightly remote smoke".

The workflow is a client of the stack. It deploys nothing and changes nothing on
the host. It does not replace the post-deploy smoke step in `cd.yml`
(see [CICD.md](CICD.md)); it checks the same flow on a schedule, from a GitHub
runner on the public internet.

## What runs

The workflow builds `backend/smoketest` and runs it with `--skip-db --strict-addr`.
The binary is documented in `backend/smoketest/docs/README.md`. These steps run:

| Step | Proves |
|------|--------|
| `nakama_health` | Nakama HTTP is reachable |
| `device_auth` | Nakama accepts a new device login |
| `gateway_token_rpc` | The `gateway_token` RPC issues a JWT that `JWT_SECRET` verifies |
| `gateway_auth` | The gateway accepts the JWT and returns a game server address and join token |
| `gameserver_join` | A KCP/UDP join, snapshots, movement and a clean disconnect work |
| `nakama_account` | The login created a durable Nakama account |
| `nakama_profile` | The plugin wrote the player profile |

The three `gamestate_*` steps do not run. The runner cannot reach the remote
game-state database, so `--skip-db` skips them and they report `SKIP`, not `PASS`.

`--strict-addr` makes `gateway_auth` fail when the game server advertises a
listen-style address such as `:9000`. Without it the smoketest rewrites that
address to the runner's loopback, and the run would prove nothing about the
hosted stack.

## Schedule

- Cron `17 22 * * *`: 22:17 UTC every day, 05:17 in Vietnam (ICT). The minute is
  off the top of the hour because GitHub delays scheduled runs at `:00`.
- `workflow_dispatch` with no inputs, for a manual run.
- GitHub runs a schedule only from the default branch. Until this workflow is on
  the default branch, only a manual run on another ref works.
- A concurrency group `nightly-remote-smoke` (no cancel) keeps two runs from
  overlapping. The job has a 15 minute timeout.

## Configuration: Environment `remote-smoke`

Create one GitHub Environment named `remote-smoke` (Settings, Environments).
Add no required reviewers, so the nightly never waits for an approval. Do not reuse
`dev`, `staging` or `production`: their `GATEWAY_ADDR` and `NAKAMA_TLS_CERT`
variables hold server-side listen addresses and in-container paths, not client values.

### Variables

| Name | Required | Meaning | Example |
|------|----------|---------|---------|
| `SMOKE_HOST` | yes | Public DNS name or IP of the cloud test stack | `test.example.com` |
| `SMOKE_NAKAMA_PORT` | no, default `7350` | Published Nakama HTTP port | `7350` |
| `SMOKE_GATEWAY_PORT` | no, default `8000` | Published gateway TCP port | `8000` |
| `SMOKE_NAKAMA_TLS_CERT_PEM` | no | PEM of Nakama's leaf certificate. Set: the smoketest uses `https://HOST:PORT` and pins this certificate. Unset: plain `http` | `-----BEGIN CERTIFICATE-----`... |
| `SMOKE_GATEWAY_TLS_CERT_PEM` | no | PEM of the gateway's leaf certificate. Set: the gateway hop uses TLS pinned to it. Unset: plaintext TCP | `-----BEGIN CERTIFICATE-----`... |
| `SMOKE_ENCODING` | no, default `json` | Wire encoding the client sends: `json` or `proto` | `proto` |
| `SMOKE_SEALED` | no, default `0` | Sealed session on the gameplay hop. Takes `0` or `1` (not `off` or `require`). Must agree with the server's `GAMESERVER_SEALED`, see "SMOKE_SEALED and GAMESERVER_SEALED" below. Needs `SMOKE_ENCODING=proto` | `1` |
| `SMOKE_MAP_ID` | no, default `map_01` | Map to enter | `map_01` |

### SMOKE_SEALED and GAMESERVER_SEALED

The two settings name the same decision on two sides of the wire, but they use
different values:

| Server `GAMESERVER_SEALED` | Meaning | Smoketest `SMOKE_SEALED` | Smoketest `SMOKE_ENCODING` |
|----------------------------|---------|--------------------------|----------------------------|
| `off` | Sealed session not required | `0` | `json` or `proto` |
| `require` | Every join must seal | `1` | `proto` (JSON cannot seal) |

`GAMESERVER_SEALED` accepts only `off` and `require`; `SMOKE_SEALED` accepts only
`0` and `1`. Nothing converts one into the other on the remote stack: set
`SMOKE_SEALED` and `SMOKE_ENCODING` by hand to match what the stack runs. A
mismatch shows up as a `gameserver_join` failure. `stack.sh check` and
`tenant.sh deploy` do the conversion themselves for a local stack and a tenant: they
read `GAMESERVER_SEALED=require` and run the smoketest with `SMOKE_SEALED=1` and
`SMOKE_ENCODING=proto`, unless the operator exports other values.

A certificate PEM is public data, so it is a variable and not a secret. The
smoketest reads each pin from a file, so the workflow writes the PEM to a temp
file (`nakama-tls.pem` or `gateway-tls.pem` in `$RUNNER_TEMP`) and passes the path
(`NAKAMA_TLS_CERT`, `SMOKE_GATEWAY_TLS_CERT`). Put PEM text in the variable, not a path.

### Secrets

The names match `cd.yml`, except the Discord webhook.

| Name | Required | Meaning | Example |
|------|----------|---------|---------|
| `JWT_SECRET` | yes | Same value as the target stack's `JWT_SECRET` | 64 hex characters |
| `NAKAMA_SERVER_KEY` | no, smoketest default `defaultkey` | The stack's Nakama server key | 64 hex characters |
| `TRANSPORT_KEY` | no, empty means plaintext KCP | The game servers' KCP pre-shared key. Must match the servers | 64 hex characters |
| `SMOKE_DISCORD_WEBHOOK_URL` | no | Discord webhook for failure messages. Separate from `cd.yml`'s `DISCORD_WEBHOOK_URL`, so the nightly can post to its own channel | `https://discord.com/api/webhooks/...` |

Set these as Environment secrets and variables on `remote-smoke`. The workflow
does not create them.

## When it is not configured

The first step, "Check configuration", looks for `SMOKE_HOST` and `JWT_SECRET`.
If either is empty, the job prints a notice that names the missing items (names
only, never values), skips every other step and finishes green. A nightly stays
green until the owner sets both.

A green run is therefore **not** proof that the stack was tested. The seven-day burn-in
([`../../docs/measurements/2026-12-17-burn-in.md`](../../docs/measurements/2026-12-17-burn-in.md), rule R1)
counts the scheduled runs created inside its window and requires seven. A run counts only when the job
succeeded **and** its smoke step (a step whose name contains "smoke", not "Check configuration") ran and
succeeded. A run whose smoke step was skipped by the check above does not count.

## Run it by hand

```bash
gh workflow run nightly-remote-smoke.yml --ref develop
gh run list --workflow nightly-remote-smoke.yml --limit 3
gh run watch <run-id>
gh run download <run-id> --name nightly-remote-smoke-<run-id>
```

The workflow file must exist on the ref you pass. The artifact keeps the log for
7 days.

## Read a failure

The job stays red on any failure, and on a cancel or a timeout. If
`SMOKE_DISCORD_WEBHOOK_URL` is set, one Discord message arrives with:

- the run URL;
- the failing workflow step: `Build smoketest`, `Run smoketest`
  (`Run smoketest (cancelled or timed out)` after a cancel or the 15 minute
  timeout) or another step;
- the names of the smoketest steps that reported `FAIL`;
- the final `SMOKE=` line.

The message never contains a secret, a token, a host credential or the webhook
URL.

This repository is public. The run log and the 7-day artifact are visible to
anyone, not only to collaborators. They show the target host, the ports and the
game server address the stack advertises. These are not credentials: clients dial
them anyway. No key, token or webhook URL is ever in the log or the artifact.
Do not put a secret in `SMOKE_HOST` or in any variable.

For detail, open the run URL, or download the artifact and read
`smoketest.log`. Search it for `FAIL` and `SMOKE=`. Each line shows the step, its
latency and the error text.

Common causes by failing step:

| Failing step | Likely cause |
|--------------|--------------|
| `Build smoketest` | A code error on the ref, not the stack |
| `nakama_health` | Stack down, wrong `SMOKE_HOST` or `SMOKE_NAKAMA_PORT`, firewall, or an `https` and `http` mismatch. A certificate error means `SMOKE_NAKAMA_TLS_CERT_PEM` is stale after a certificate rotation |
| `device_auth` | `NAKAMA_SERVER_KEY` does not match the stack, or the Nakama plugin did not load |
| `gateway_token_rpc` | `JWT_SECRET` does not match the stack, or the Nakama plugin is missing |
| `gateway_auth` | The gateway port is closed; `SMOKE_GATEWAY_TLS_CERT_PEM` is wrong or stale; no game server is registered; or `strict address mode` appears, which means the game server advertises a listen-style address and needs `GAMESERVER_PUBLIC_ADDR` |
| `gameserver_join` | The game server UDP port is closed; `TRANSPORT_KEY` does not match (it shows as a join timeout); `SMOKE_SEALED` or `SMOKE_ENCODING` does not match the server; or fewer than 5 snapshots arrived |
| `nakama_account`, `nakama_profile` | The plugin hooks did not run, so the account or profile was not written |

A run that fails only once, with a timeout, can be a network blip. Run it again
by hand before you act.

## Not covered (follow-ups)

- A headless Unity client join. The smoketest is a Go client that speaks the wire
  protocol. It does not run the Unity client.
- Remote game-state database checks (`gamestate_migrations`,
  `gamestate_player_row`, `gamestate_reload`). They need a `GAME_DB_URL` that the
  runner can reach.
