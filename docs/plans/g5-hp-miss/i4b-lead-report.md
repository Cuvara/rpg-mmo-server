# i4b-dc1-cells task-lead report / handoff (2026-12-22)

- Branch test/measure/s9-vm-measure-i4b-dc1-cells, HEAD fd864bd86ec923a6f47ebdd5e48047b7f4242a3b (merge of q2c-cohost-rerun d5c2300a). Orca Run run_b9c774cb58c9.
- Subtasks (subplan docs/plans/g5-hp-miss/dc1-cells-subplan.json):
  - prereg: 8554a223 (record sections 1-3 + helpers), addenda 0e8c375b (R8 burn-in window end 2026-12-24T02:33Z, planned load) and ce7ea4e5 (s8 tenant rpgt-* in cotenant check; no cell over 2026-12-23T04:45Z-05:05Z). Worker ctx_1029eae6b14d (claude-sonnet-5-5), released.
  - cells-run: 15f90da3. Worker ctx_0f24d7ad92cb (claude-opus-5-5), released. DC0 + DC1a-d all valid, 200 evaluated each, D=E=U=C=0, damage_during_hold 0, churnjudge PASS; combined DC1 after 2026-12-14 K=5 of M=5, N=1000, rule-of-three bound 0.30 % (2026-12-14 point rate 0.50 %); 00020 unattributed; no outcome (b), no issue draft. Server revision 358aad27 (descendant of 385edcf5; no hold/reattach/damage/targeting diff). Run window 2026-12-22T18:09:47.809Z to 19:20:10Z. Teardown verified: generator stopped, 2 temp SSH rules revoked (0 left), netem/ifb0 absent, hold cleared 19:19:05Z, stack health OK.
  - gate-docs: 8435a64c (READINESS-GATES/REVIEW G5, attribution.md, CHANGELOG). Worker ctx_529dc6d4469c (claude-sonnet-5-5), released.
- Checks: py_compile 3/3 and bash -n 2/2 on helpers (worker), driver.py + server-arm.sh re-checked by lead after addendum 2 (PASS); pre-registration commits precede results (8554a223 < 0e8c375b < ce7ea4e5 < 15f90da3); scrub of diff incl. 10 gz files: 0 IPv4 (except loopback), 0 host names, 0 key paths, 0 secrets; CI on PR: NOT_RUN (no PR yet).
- Review / QA: NOT_RUN. verify waits until q2c-cohost-rerun has a review PASS merged in. Codex disabled by owner: verify on claude-opus-5-5.
- Limitations: DC0 control host 85-99 % busy from unattributed cotenant load (DC0 tick p99 3.139 ms, hypothesis wrong; control-relative tick/CPU rows unclean, hp verdict on absolute bounds); one run per cell; server build differs from 2026-12-21; DC1b/DC1c 2 KCP ACK timeouts each at teardown; per-event observer multiplicity NOT_AVAILABLE.
- Out of scope / for run lead: R8 burn-in addendum must mark the run window above as planned load (burn-in pre-registration not edited).
- Open sessions: none.
- Next step (fresh lead): when status clears verify: dispatch --phase verify --sha <HEAD> --runner orca, verdict, sync --send, report --send, integrate.
