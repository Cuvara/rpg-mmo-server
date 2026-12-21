## Problem

`testlab preflight-soak` on an external stack fails **P6** with `remote scratch stack not up: rpgs-gameserver missing; rpgs-gateway missing` while both scratch containers are running and have been up for more than 600 s.

Seen in G3 option C attempt 4 (rpg-mmo-server `backend/docs/measurements/2026-12-20-g3-owner-ws-soak.md` section 9.8), 2026-12-21T17:59:59Z-18:02:52Z, testlab rpg-factory `main` at `4f42c023`, stack host Docker server 29.10.1 (API 1.57).

## Cause

`testlab/lab/runner.py` `stack_uptime` runs

```
docker inspect --format '{{.Id}}|{{.Name}}|{{.State.Status}}|{{.State.StartedAt}}|{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}|{{.RestartCount}}' <ids> 2>/dev/null; true
```

On this Docker, for a container without a healthcheck (the scratch game server and gateway have none), the template fails:

```
template parsing error: template: :1:68: executing "" at <.State.Health>: map has no entry for key "Health"
```

stderr is discarded and the command ends with `true`, so no row is parsed and both containers are reported `found: false`. P6 then fails closed. The same fields with `{{with .State.Health}}{{.Status}}{{else}}none{{end}}` print `running|<StartedAt>|none|0` for both containers.

The same format was already in `f96b28fe`, where attempt 3's P6 passed with `health: none` (2026-12-21T08:15Z, same Docker 29.10.1, installed 2026-12-08). Why the template fails now and did not then is not established.

## Expected

P6 reads the uptime of a running container without a healthcheck (`health: none`) and passes when it is up at least 600 s. A template error should be visible as an error, not read as "container missing".

## Impact

Every external-stack `preflight-soak` and every `--require-clean-host` run (S09) on this stack host fails P6, so the G3 rendered-client soak cannot start.
