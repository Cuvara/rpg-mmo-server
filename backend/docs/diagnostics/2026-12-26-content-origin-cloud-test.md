# Content origin unreachable on the cloud-test Android build (2026-12-26)

## Summary

The cloud-test Android build never asks for the HTTPS content origin. It bakes no status URL
and no content URL, so the client falls back to its own loopback, `http://127.0.0.1:9101`.
The cloud test stack serves `/content` and `/status` correctly over HTTPS. Server and deploy
need no change. The fix is in the client repo `IndieRPGMMOAdventure` and needs one
owner-set repository variable. This task does not make that change.

## Symptom

Device UI check attempt 1 (`backend/docs/measurements/2026-12-26-android-device-ui-check.md`
on branch `test/measure/s36-j5-two-device`, commit `48498cc5`, evidence `logcat-hud.txt`) logs:

- `[Economy] initial catalog load failed: could not fetch http://<address>:9101/content: Cannot connect to destination host`
- `[Content] could not fetch ...`

HUD Level, Mana and the economy panels show placeholders. J5 attempt 3 follow-up
(`2026-12-26-j5-two-device.md` A3.7) already named this. The `<address>` in the log is the
phone's own loopback: the log redaction masks every address.

## Baked URL

Client repo `IndieRPGMMOAdventure`, read at `origin/develop` = `2a7932826b103febab3d854a16f32552dd806316` (read-only).

| Step | Location | Finding |
|------|----------|---------|
| Build profile | `BuildConfig/cloud-test.json` (metadata block) | No `backend.statusUrl` key. The profile has no content URL field at all. Only the `CLOUD_TEST_HOST` placeholder for hosts. |
| Baker | `Assets/BuildScripts/Editor/BackendProfileBaker.cs:60-61` | Env overrides exist only for the two hosts (`CUVARA_GATEWAY_HOST`, `CUVARA_NAKAMA_HOST`) and, at `:26-32`, the three secrets. |
| Baker mapping | `BackendProfileBaker.cs:79` | `backend.statusUrl` maps to `profile.statusUrl`. The key is absent, so the field stays empty. |
| Resolve | `Assets/Scripts/Session/BackendCommandLine.cs:304` | `ContentUrl` comes only from `-cuvara-content-url` / `CUVARA_CONTENT_URL`. No baked field. |
| Resolve | `BackendCommandLine.cs:313-315` | `StatusUrl` is `-cuvara-status-url` / `CUVARA_STATUS_URL`, else the caller default. |
| Default | `Assets/Scripts/DI/GameLifetimeScope.cs:20` | The caller default is `http://127.0.0.1:9101/status`. |
| Origin | `Assets/Scripts/Gameplay/Content/GameContentService.cs:72-91` | `ResolveOrigin(contentUrl, statusUrl)` uses the content URL if given, else the scheme, host and port of the status URL. |

Result: the cloud-test build resolves the content origin to `http://127.0.0.1:9101`, the
phone's own loopback.

Even with the VM address it would fail: 9101/tcp is closed to clients by design, and the
stock player refuses plain http (`backend/deploy/docs/RUNBOOK-CLOUD-VM.md` section 5 port
table, section 7 and section 13 "TLS content and status site"; #550).

## Served response

Read-only GETs by the task lead, 2026-12-26 about 18:10Z, from the owner PC over the public
internet. Port 443, `<content-host>` as SNI, public CA, no `-k`.

| Request | Result |
|---------|--------|
| `GET https://<content-host>/content` | 200, `application/json; charset=utf-8`, 3939 bytes, body starts `{"items":[{"id":"rusty_sword",...` |
| `GET https://<content-host>/status` | 200, `application/json`, 9356 bytes |
| `GET https://<content-host>/metrics` | 404, as `backend/deploy/tls/caddy/content.Caddyfile` intends |
| `GET http://<vm-ip>:9101/content` | Connection timed out after 8 s. Port closed, as intended. |

`<content-host>` follows the `content.Caddyfile` template naming
(`content.<ip-with-dashes>.sslip.io`) and resolves to the test VM. No repo variable stores
it: the client repo has only `CLOUD_TEST_GATEWAY_HOST` and `CLOUD_TEST_NAKAMA_HOST`, both the
VM IP.

## Gap

The server side is healthy. The gap is only in the client build: nothing bakes or supplies
`https://<content-host>/status` (or a content URL) for the cloud-test build.

## Fix

No server or deploy change. Change the client repo `IndieRPGMMOAdventure` (not done by this
task):

1. Owner action (shared-infra gate): set repo variable `CLOUD_TEST_CONTENT_HOST` to the
   content host name.
2. `Assets/BuildScripts/Editor/BackendProfileBaker.cs`: add a build-time override
   `StatusUrlEnv = "CUVARA_STATUS_URL"`, applied over `backend.statusUrl` in `Compose`
   after the overlays, like `ApplyHostEnv`. Validate it as an absolute `https` URL: refuse
   `http` and placeholders. Add EditMode tests in `Assets/Tests/Editor/BackendProfileTests.cs`.
3. `.github/workflows/10-build-development.yml`: add beside `CUVARA_GATEWAY_HOST` (`:173`):
   `${{ inputs.environment != 'cloud-test' && '# ' || '' }}CUVARA_STATUS_URL=https://${{ vars.CLOUD_TEST_CONTENT_HOST }}/status`.
   Toolkit v7.6.0 `BUILD_ENV.md` allows any non-reserved name, delivered on the game-ci lane
   through `.toolkit-build-env`.
4. Client `CHANGELOG.md` entry and the workflow header comment (`:27-30`).

With the status URL baked, `ResolveOrigin` derives `https://<content-host>` for `/content`,
so no separate content field is needed.

Alternatives rejected:

- Host name in `BuildConfig/cloud-test.json`: the file deliberately holds only the
  `CLOUD_TEST_HOST` placeholder. Host names stay out of the repo.
- Re-open 9101/tcp: the player refuses plain http, and 9101 exposes `/metrics`.

Operator note: no RUNBOOK step changes. `RUNBOOK-CLOUD-VM.md` section 7 (flag table) and
section 13 already document `https://<content-host>/content`.

## Verification

After the client change, on the next cloud-test build:

- The build log shows `[BuildEnv] CUVARA_STATUS_URL supplied`.
- On device, logcat has no `[Content] could not fetch` line.
- The HUD shows real Level and Mana values and the economy panels show catalog data.

## Redaction note

This record uses `<content-host>`, `<vm-ip>` and `<gateway-host>` for real names and
addresses. No host name, IP address or PEM appears here.
