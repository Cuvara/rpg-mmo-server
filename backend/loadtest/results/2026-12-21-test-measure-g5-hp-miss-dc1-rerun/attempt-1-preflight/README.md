# G5 DC1 rerun attempt: BLOCKED at SSH authentication

Neither DC0 nor DC1 ran. The authorized `~/.ssh/id_ed25519` key was rejected with
`Permission denied (publickey)` after the pre-registered temporary SSH `/32` rule made the
server reachable. No alternative key was tried. See measurement record
`backend/docs/measurements/2026-12-21-g5-dc1-rerun.md`, sections 4-7.

`driver.py` retains only the access/preflight/SSH-rule-cleanup subset adapted from
`../2026-12-14-docs-measure-downlink-g5-downlink-e6fbcc8-downlink-g5/driver.py`.
It is not a completed measurement driver. It keeps addresses in memory and redacts output.
The unused copies of the previous arm and analysis scripts were removed after the access blocker.

| Artifact | Meaning |
|---|---|
| `build-metadata.txt` | Both Linux binaries built before worker edits from `e3ce5aa9`; both `vcs.modified=false`; full revisions and SHA-256 |
| `initial-instances.json` | Server running; generator stopped |
| `cd-preflight.json` | 30 returned CD runs, all completed |
| `hold-path.txt` | Active repository-variable hold path; no hold was taken |
| `access-attempts.txt` | Redacted timeout and authorized-key rejection |
| `temporary-ssh-rule.json` | Created rule identifier, without its operator address |
| `cleanup-ssh-rule.json` | Revocation verified against populated security-group rule listing; 0 matching ids remain |
| `cleanup-state.json` | Final AWS states and explicit limits on host-side verification |
| `verification.json` | Final syntax / JSON-parse counts; no test suite ran |

Expected: two 600-second cells, accepted SSH key, deploy hold, complete host and netem evidence.
Observed: **0 cells**, key rejected, no remote script executed, temporary access rule revoked,
server running and generator stopped. Event counts, HP attribution, damage during hold, delayed
handshakes and image/health facts are **NOT_OBSERVED**, never zero or pass.

Final checks: Python syntax **1 file, 0 errors**; JSON parse **6 files, 0 errors** (including
`verification.json`). `bash -n`: NOT_RUN, no edited shell files remain. Test suites: NOT_RUN,
subtask explicitly delegates them to verification. `loadtest` and `churnjudge`: NOT_RUN for
both cells, SSH authentication blocked setup. Exact invocations are in `verification.json`.

The original 17-to-16 HP miss is still unexplained. A subsequent authorized attempt must keep this
blocked evidence, recheck CD, acquire the active hold and rerun the declared cells with fresh labels.
No generator runtime was added; monetary and assistant usage costs are NOT_AVAILABLE.
