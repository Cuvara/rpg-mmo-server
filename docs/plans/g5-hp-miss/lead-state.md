# g5-hp-miss task-lead state (2026-12-21)

- Branch test/measure/g5-hp-miss-g5-hp-miss; Orca Run run_6374cf8b7a6e.
- Commits: 293e3a7b subplan + attribution notes; d47f06a5 dc1-record (DC1 re-run pre-registration);
  4b55e984 unity-prereg; 68abba6e harness (events, coverage, churnjudge rule; go-test 613/613 PASS).
- Running: dc1-run, dispatch ctx_63b196fe2505 (codex xhigh), DC0 + DC1 on the cloud stack, results dir
  backend/loadtest/results/2026-12-21-test-measure-g5-hp-miss-dc1-rerun/ per subplan, record sections 4+.
- Retained (ownership_transferred) old harness dispatches: ctx_e3a2d02490a0, ctx_b5ca806bd2cb, ctx_56355febf24d.
- Next: commit dc1-run output (explicit paths), dispatch gate-docs, then one verify session on HEAD,
  verdict, report --send, integrate.
- Attribution so far: docs/plans/g5-hp-miss/attribution.md (strongly (a) combat after resume; not proven
  until the re-run shows events).
