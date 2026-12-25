# Control plane call timeline (P6 dry run, 2026-12-25, UTC)

Calls ran on the VM against the control plane loopback listener with one operator token (public id prefix
`hpt_tok_105367dea`), kept in a 0700 tmpfs directory and removed at the end. No token value, no credential
value, no host name appears here. Ids are shortened to prefixes.

| UTC | Call | Result |
|---|---|---|
| 10:17:37 | token issue (bootstrap CLI in the control plane container, scopes read, operate, admin, operator, granted on the existing tenant `l13bootstrap`) | token issued, value not recorded |
| 10:18:14 | `createTenant` id `p6dry1225` (Idempotency-Key A) | 201, Location `/v0/tenants/p6dry1225` |
| 10:18:1x | `createTenant` replay, same key and body | 201, same body |
| 10:18:1x | `createTenant` new key, same id | 409 `tenant-exists` |
| 10:18:1x | `createTenant` same key as first, different body | 422 `idempotency-key-reused` |
| 10:18:20 | `createStack` | 409 `no-host-capacity` (host budget cpu 6 / 3072 MiB, configured usage 10.5 / 5632, headroom 0) |
| 10:20:28 | `updateHostBudget` cpu 6 to 15.75, memory 3072 to 8448 MiB (run lead approved) | 200, headroom 5.25 / 2816 |
| 10:20:28 | `createStack` | 202, operation `op_857cb757...` kind `provision` |
| 10:20:54 | operation poll | `succeeded` (26 s); stack `running`, health `ok` |
| 10:21:06 | `getStack`, `getStackHealth`, `listStackEvents` | 200; health `healthy` with all three services `unknown`; 3 events queued, running, succeeded |
| 10:22:46 | `revealStackCredentials` (first with an empty JSON body: 422 validation; then no body) | 500 `credentials-unavailable`; cache-control no-store; no value released |
| 10:22:5x | `revealStackCredentials` replay | 500 `credentials-unavailable` (not 409 already-revealed) |
| 10:24:02 | `stopStack` | 202, operation `op_37107210...` `succeeded` at 10:24:10 |
| 10:24:20 | `deleteStack` | 202, operation `op_cc30d801...` kind `deprovision` `succeeded` at 10:24:24 |
| 10:24:2x | `listStacks`, `getStack` after delete | empty list; 404 |
| 10:24:33 | `updateHostBudget` cpu 6, memory 3072 MiB (restore) | 200; read back `{cpu: 6, memory_mib: 3072}`, state `active` |
| 10:25:29 | `revokeApiToken` | 204; next call with the token 401 on `listTenants` and on `listStacks` |
