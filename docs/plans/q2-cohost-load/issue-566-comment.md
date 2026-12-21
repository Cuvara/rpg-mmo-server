The co-hosted load run for the Standard shape is done. It did not pass, so this issue stays open.

**Result: FAIL on P2 under 3.9 (B rule), INCONCLUSIVE under 3.9 (control invalid); not PASS on either reading** (record: `backend/docs/measurements/2026-12-21-q2-cohost-load.md`, section 10; raw results: `backend/loadtest/results/2026-12-21-q2co-fb78ea4/session4-2/`).

One throwaway Standard tenant (`map_01` and `map_02`, one stack) ran on the shared `m7i-flex.large` test VM, with 25 + 25 sealed bots and the generator on its own host. All ten timed runs were valid (`q2co-20261221-s4-c0-r1`, `s4-A-r1..r3`, `s4-B-r1..r3`, `s4-Ap-r1`, `s4-c0-r2`).

- **The failing cell.** `map_01` counted 3 tick overruns in one 60 s window with both containers loaded (`q2co-20261221-s4-B-r1`). P2 allows at most 2.
- **Everything else passed on both containers in all three valid B runs** (`q2co-20261221-s4-B-r1..r3`): base-tick p99 2.55-4.13 ms against the 8.33 ms gate, downstream 29.22-31.22 KiB/s against 48.83, max snapshot gap 96.66-206.96 ms against 250, 8 of 20 `gamestate` connections at peak, 0 failed players, no OOM, no restart.
- **No co-hosting effect is counted.** The control rule compares B with the control arm: +0.65 ms on both containers, below the 1.25 ms (`map_01`) and 1.59 ms (`map_02`) thresholds. So the P2 failure is not attributed to co-hosting.
- **The control is formally not valid.** The c0 drift check failed by 0.5 points of host busy (+3.5 against a limit of 3, `q2co-20261221-s4-c0-r2` against `q2co-20261221-s4-c0-r1`). Under the 3.9 control reading (section 10.4) the result is therefore INCONCLUSIVE; under the B rule it is FAIL. The cell does not pass on either reading.
- **The host was busy before any player.** It read 71.0% and 74.5% busy with no player (`q2co-20261221-s4-c0-r1`, `q2co-20261221-s4-c0-r2`), against 21% expected. A `top` snapshot shows `dockerd` at 91% of one core, serving the registered samplers (`docker stats` every about 4 s, a 1 Hz `psql` probe) and the co-tenants' collectors. The sampler share was not separated, so the record cannot say whether co-hosting, the instrument load or a co-tenant spike caused the 3 late ticks.

Teardown is complete: tenant purged with 0 containers, volumes, networks and registry rows left; temporary firewall rules revoked (0 remaining); deploy hold cleared; generator stopped; the 17 `rpg-mmo-meta` containers unchanged.

**What this does and does not say.** It is one shape, one VM and one day, with synthetic bots. It is not a capacity, a CCU figure or a price (ADR-7). It does not show that Standard fails in production, and it does not show that it passes.

**Status of the gates.** K1 condition 11 in `READINESS-REVIEW.md` and the two-container cell in `TIER-SIZING.md` 3.2 (closing run 2) stay **open**; each now carries a dated status line naming this result. #557 is measured, fixed and closed (2026-12-15).

**Next step (record section 10.8).** A new pre-registration, before any rerun, that first measures the sampler cost (for example a no-player control with the samplers off, and a per-run record of the samplers' CPU), and records what produces `attacks_received` on the server with a generator that ran without `-attack`. Then repeat the B arm for three valid runs under the same P1-P10. The P2 rule is not changed to fit this result. Closing this issue needs a valid control and three valid B runs that pass P1-P10 on both containers.
