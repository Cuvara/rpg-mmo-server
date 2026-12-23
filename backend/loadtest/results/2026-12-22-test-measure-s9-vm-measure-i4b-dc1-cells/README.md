# G5 DC1 extra cells (2026-12-22)

Evidence for `backend/docs/measurements/2026-12-22-g5-dc1-cells.md` (record sections 4-7 hold the results).
Append-only. Addresses, host names and key paths are redacted.

| Run id | Cell | Evaluated | HP differences (D/E/U/C) | Damage during hold | Distinct DAMAGE events | Judge |
|---|---|---|---|---|---|---|
| `g5-dc1-cells-dc0-20261222T181023Z` | DC0 control | 200 | 0/0/0/0 | 0 | 11761 | PASS |
| `g5-dc1-cells-dc1a-20261222T182408Z` | DC1a, 5 % ingress loss | 200 | 0/0/0/0 | 0 | 12289 | PASS |
| `g5-dc1-cells-dc1b-20261222T183754Z` | DC1b, 5 % ingress loss | 200 | 0/0/0/0 | 0 | 11766 | PASS |
| `g5-dc1-cells-dc1c-20261222T185146Z` | DC1c, 5 % ingress loss | 200 | 0/0/0/0 | 0 | 11423 | PASS |
| `g5-dc1-cells-dc1d-20261222T190548Z` | DC1d, 5 % ingress loss | 200 | 0/0/0/0 | 0 | 11521 | PASS |

Combined count (record section 3.5): not reproduced in K = 5 of M = 5 valid DC1 runs after 2026-12-14
(1000 evaluated samples); rule-of-three 95 % upper bound 0.30 % per sample. The 2026-12-14 miss stays unattributed.

Run window 2026-12-22T18:09:47.809Z to 2026-12-22T19:20:10Z. Deploy hold cleared 19:19:05Z, generator verified
stopped, both temporary SSH rules revoked (`cleanup-*.json`, `cleanup-state.json`).

Files: `build-metadata.txt` (generator binaries), `image-revision-check.txt` (deployed revision versus 385edcf5),
`summary.json` and `tables.md` (`analyze.py`), per-run `result.json`, `churnjudge.json`, `hp-attribution.json`,
netem evidence and `server/` logs and samples.
