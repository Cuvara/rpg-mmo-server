# Caddy site for game content and status over TLS

`content.Caddyfile` is a template site block that publishes the game server's
`/content` and `/status` over https through an existing Caddy, so the stock
Unity player (which refuses plain-http content, #550) can load them.

It is not wired into any compose file: it is appended to the Caddyfile of a
Caddy the operator already runs. Steps, verification and rollback:
`docs/RUNBOOK-CLOUD-VM.md` section 13, "TLS content and status site".

The file holds placeholders only; no certificate, key or secret belongs here.
