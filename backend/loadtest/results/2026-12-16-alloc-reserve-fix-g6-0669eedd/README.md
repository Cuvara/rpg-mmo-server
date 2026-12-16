# Allocation-reservation fix G6 evidence

Candidate: `0669eedd5ebd38647fb2c4dc9b61835e9c95f4e6`. Plan committed before timing as
`ca28942a0741997340ee38d25c32c587e01071f6`; exact plan hash/mtime: `preflight/plan.json`.
Generator binary is unchanged from #612: `b48abfeb2a89fecf6ade146e0370afcc799d19a2d0da6fc4661bc8067bb264b7`.
The controller streams addresses/secrets only in memory. The primary instruments are
raw before/after histograms, independently rendered by `summarize.py`.

Result: **PASS** for the required 100-player G6 re-reading. Two repeats of each
required cell completed; invalid attempts remain visible below. The first ramp used
a loopback gameplay advertisement because the image swap omitted LOCAL_ADVERTISE_HOST;
it assigned all 100 users but joined none, and is excluded. The first control overlapped
real runner work and is excluded from latency. The lead authorized pausing runner services
after no Runner.Worker remained; both exact units are restarted before the hold is cleared.

## Auth and admission

| Run id | Joined | Auth n | Auth p50/p95/p99 ms | PR #606 p99 / 2x bound ms | <=5/<=10/<=100 ms | Non-ok | Validity |
|---|---|---|---|---|---|---|---|
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | 100/100 | 100 | 0.56/3.18/4.64 | 4.56/9.12 | 100/100/100 | 0 | VALID |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | 100/100 | 100 | 0.54/2.50/4.50 | 4.56/9.12 | 100/100/100 | 0 | VALID |
| ag6f-churn-p100-r1-20261216T113543Z | 100/100 | 339 | 0.71/4.36/4.90 | 4.91/9.82 | 338/338/339 | 0 | VALID |
| ag6f-churn-p100-r2-20261216T115405Z | 100/100 | 340 | 0.64/4.08/4.82 | 4.91/9.82 | 340/340/340 | 0 | VALID |
| ag6f-ctl-p5-r1-20261216T112305Z | 5/5 | 5 | 0.62/4.00/4.80 | -/- | 5/5/5 | 0 | INVALID: CI runner performed sustained real work on measured host |
| ag6f-ctl-p5-r2-20261216T112729Z | 5/5 | 5 | 0.62/4.00/4.80 | -/- | 5/5/5 | 0 | VALID |
| ag6f-ctl-p5-r3-20261216T115928Z | 5/5 | 5 | 0.50/0.95/0.99 | -/- | 5/5/5 | 0 | VALID |
| ag6f-ramp-p100-r1-20261216T111215Z | 0/100 | 100 | 0.72/4.71/10.00 | 4.56/9.12 | 97/99/100 | 0 | INVALID: CI runner performed sustained real work on measured host; INVALID: 100/100 players failed, so this level did not run at 100 players — rerun this level; operator omitted LOCAL_ADVERTISE_HOST while recreating maps; loopback gameplay address, corrected before later cells |
| ag6f-ramp-p100-r2-20261216T113128Z | 100/100 | 100 | 0.56/3.18/4.64 | 4.56/9.12 | 100/100/100 | 0 | VALID |
| ag6f-ramp-p100-r3-20261216T114954Z | 100/100 | 100 | 0.54/2.50/4.50 | 4.56/9.12 | 100/100/100 | 0 | VALID |

## Setup, churn and registry

| Run id | Setup p50/p95/p99 ms | Setup non-ok | Initial failures | Churn drop/rejoin-success/abort | Max registry/admitted | Count-set mismatch / above-capacity samples |
|---|---|---|---|---|---|---|
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | 3.17/7.14/10.00 | 0 | {} | 0/0/0 | 100/100 | 0/0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | 3.17/7.50/17.50 | 0 | {} | 0/0/0 | 100/100 | 0/0 |
| ag6f-churn-p100-r1-20261216T113543Z | 3.11/5.02/9.25 | 0 | {} | 239/239/0 | 100/100 | 0/0 |
| ag6f-churn-p100-r2-20261216T115405Z | 3.11/5.29/9.29 | 0 | {} | 240/240/0 | 100/100 | 0/0 |
| ag6f-ctl-p5-r1-20261216T112305Z | 3.00/4.80/4.96 | 0 | {} | 0/0/0 | -/- | -/- |
| ag6f-ctl-p5-r2-20261216T112729Z | 3.00/4.80/4.96 | 0 | {} | 0/0/0 | -/- | -/- |
| ag6f-ctl-p5-r3-20261216T115928Z | 3.00/4.80/4.96 | 0 | {} | 0/0/0 | -/- | -/- |
| ag6f-ramp-p100-r1-20261216T111215Z | 3.44/9.33/20.00 | 0 | {'join': 100} | 0/0/0 | 0/0 | 0/0 |
| ag6f-ramp-p100-r2-20261216T113128Z | 3.13/6.00/10.00 | 0 | {} | 0/0/0 | 100/100 | 0/0 |
| ag6f-ramp-p100-r3-20261216T114954Z | 3.11/5.00/10.00 | 0 | {} | 0/0/0 | 100/100 | 0/0 |

## Counter deltas

| Run id | Alloc/lock/retry/lease | Slot ok/existing/full/error | Kick/publish/duplicate | Limiter |
|---|---|---|---|---|
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | 0/0/0/0 | 100/0/0/0 | 0/0/0 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | 0/0/0/0 | 100/0/0/0 | 0/0/0 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | 0/0/0/0 | 339/0/0/0 | 0/0/0 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | 0/0/0/0 | 340/0/0/0 | 0/0/0 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | 0/0/0/0 | 5/0/0/0 | 0/0/0 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | 0/0/0/0 | 5/0/0/0 | 0/0/0 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | 0/0/0/0 | 5/0/0/0 | 0/0/0 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | 0/0/0/0 | 100/0/0/0 | 0/0/0 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | 0/0/0/0 | 100/0/0/0 | 0/0/0 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | 0/0/0/0 | 100/0/0/0 | 0/0/0 | 0 |

## Client lifecycle

| Run id | Arm | Phase | Count | p50/p95/p99 ms | Failures |
|---|---|---|---|---|---|
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | initial | gateway_dial | 100 | 3.76/6.48/9.32 | 0 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | initial | auth | 100 | 1.05/2.18/3.09 | 0 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | initial | enter_world | 100 | 1.78/4.42/7.32 | 0 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | initial | join | 100 | 5.44/13.18/20.07 | 0 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | initial | in_world | 100 | 40.37/72.56/78.19 | 0 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | initial | login_total | 100 | 48.24/82.42/90.40 | 0 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rejoin | gateway_dial | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rejoin | auth | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rejoin | enter_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rejoin | join | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rejoin | in_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rejoin | login_total | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | initial | gateway_dial | 100 | 3.49/6.96/9.17 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | initial | auth | 100 | 0.94/2.77/3.15 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | initial | enter_world | 100 | 1.68/4.21/9.21 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | initial | join | 100 | 5.28/11.25/39.42 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | initial | in_world | 100 | 38.78/69.76/81.06 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | initial | login_total | 100 | 47.71/77.99/87.40 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rejoin | gateway_dial | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rejoin | auth | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rejoin | enter_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rejoin | join | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rejoin | in_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rejoin | login_total | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | initial | gateway_dial | 100 | 2.60/7.64/9.96 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | initial | auth | 100 | 0.69/2.24/3.72 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | initial | enter_world | 100 | 1.47/3.58/4.14 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | initial | join | 100 | 5.60/19.32/22.15 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | initial | in_world | 100 | 42.18/73.12/88.58 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | initial | login_total | 100 | 47.12/79.28/99.25 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | rejoin | gateway_dial | 239 | 2.53/6.93/9.31 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | rejoin | auth | 239 | 0.90/2.49/3.86 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | rejoin | enter_world | 239 | 1.46/3.00/4.08 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | rejoin | join | 239 | 1.69/5.62/16.89 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | rejoin | in_world | 239 | 57.66/63.34/68.05 | 0 |
| ag6f-churn-p100-r1-20261216T113543Z | rejoin | login_total | 239 | 64.13/69.67/72.41 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | initial | gateway_dial | 100 | 2.47/5.12/7.60 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | initial | auth | 100 | 0.65/1.87/2.53 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | initial | enter_world | 100 | 1.43/3.89/4.91 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | initial | join | 100 | 5.42/14.60/16.41 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | initial | in_world | 100 | 40.66/69.89/78.95 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | initial | login_total | 100 | 48.05/75.17/85.45 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | rejoin | gateway_dial | 240 | 2.79/6.22/8.78 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | rejoin | auth | 240 | 0.92/2.40/3.29 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | rejoin | enter_world | 240 | 1.51/3.59/6.80 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | rejoin | join | 240 | 1.65/6.51/11.61 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | rejoin | in_world | 240 | 56.99/63.28/74.44 | 0 |
| ag6f-churn-p100-r2-20261216T115405Z | rejoin | login_total | 240 | 63.77/69.41/80.82 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | initial | gateway_dial | 5 | 2.53/6.33/6.33 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | initial | auth | 5 | 0.62/2.47/2.47 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | initial | enter_world | 5 | 1.27/2.37/2.37 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | initial | join | 5 | 5.48/9.59/9.59 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | initial | in_world | 5 | 48.00/55.25/55.25 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | initial | login_total | 5 | 58.49/59.54/59.54 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | rejoin | gateway_dial | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | rejoin | auth | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | rejoin | enter_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | rejoin | join | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | rejoin | in_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r1-20261216T112305Z | rejoin | login_total | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | initial | gateway_dial | 5 | 2.71/2.82/2.82 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | initial | auth | 5 | 0.64/1.59/1.59 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | initial | enter_world | 5 | 1.24/1.39/1.39 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | initial | join | 5 | 5.76/6.39/6.39 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | initial | in_world | 5 | 62.36/63.88/63.88 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | initial | login_total | 5 | 66.66/69.46/69.46 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | rejoin | gateway_dial | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | rejoin | auth | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | rejoin | enter_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | rejoin | join | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | rejoin | in_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r2-20261216T112729Z | rejoin | login_total | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | initial | gateway_dial | 5 | 2.62/3.06/3.06 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | initial | auth | 5 | 0.65/1.52/1.52 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | initial | enter_world | 5 | 1.48/1.89/1.89 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | initial | join | 5 | 6.87/6.93/6.93 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | initial | in_world | 5 | 67.11/69.31/69.31 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | initial | login_total | 5 | 72.99/75.53/75.53 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | rejoin | gateway_dial | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | rejoin | auth | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | rejoin | enter_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | rejoin | join | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | rejoin | in_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ctl-p5-r3-20261216T115928Z | rejoin | login_total | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | initial | gateway_dial | 100 | 3.67/7.30/9.82 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | initial | auth | 100 | 1.14/4.36/8.84 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | initial | enter_world | 100 | 2.19/5.44/6.96 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | initial | join | 0 | 0.00/0.00/0.00 | 100 |
| ag6f-ramp-p100-r1-20261216T111215Z | initial | in_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | initial | login_total | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | rejoin | gateway_dial | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | rejoin | auth | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | rejoin | enter_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | rejoin | join | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | rejoin | in_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r1-20261216T111215Z | rejoin | login_total | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | initial | gateway_dial | 100 | 2.52/5.28/6.98 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | initial | auth | 100 | 0.68/2.12/3.24 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | initial | enter_world | 100 | 1.50/3.88/5.45 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | initial | join | 100 | 5.59/14.24/17.86 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | initial | in_world | 100 | 41.32/73.70/76.72 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | initial | login_total | 100 | 46.68/81.04/85.42 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | rejoin | gateway_dial | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | rejoin | auth | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | rejoin | enter_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | rejoin | join | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | rejoin | in_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r2-20261216T113128Z | rejoin | login_total | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | initial | gateway_dial | 100 | 2.58/6.32/7.54 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | initial | auth | 100 | 0.68/2.19/4.02 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | initial | enter_world | 100 | 1.45/3.44/6.80 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | initial | join | 100 | 5.57/19.74/35.14 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | initial | in_world | 100 | 47.69/74.50/81.99 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | initial | login_total | 100 | 57.00/80.89/101.50 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | rejoin | gateway_dial | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | rejoin | auth | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | rejoin | enter_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | rejoin | join | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | rejoin | in_world | 0 | 0.00/0.00/0.00 | 0 |
| ag6f-ramp-p100-r3-20261216T114954Z | rejoin | login_total | 0 | 0.00/0.00/0.00 | 0 |

## Host and generator load

| Run id | Host busy median/max % | Generator busy median/max % | Valid |
|---|---|---|---|
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | 28.00/59.00 | 17.00/38.00 | True |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | 29.00/60.00 | 16.00/42.00 | True |
| ag6f-churn-p100-r1-20261216T113543Z | 29.00/66.00 | 13.50/31.00 | True |
| ag6f-churn-p100-r2-20261216T115405Z | 29.00/74.00 | 14.00/33.00 | True |
| ag6f-ctl-p5-r1-20261216T112305Z | 14.00/84.00 | 2.00/17.00 | False |
| ag6f-ctl-p5-r2-20261216T112729Z | 14.00/35.00 | 2.00/15.00 | True |
| ag6f-ctl-p5-r3-20261216T115928Z | 14.00/35.00 | 2.00/16.00 | True |
| ag6f-ramp-p100-r1-20261216T111215Z | 70.00/88.00 | 0.00/14.00 | False |
| ag6f-ramp-p100-r2-20261216T113128Z | 31.00/63.00 | 17.00/53.00 | True |
| ag6f-ramp-p100-r3-20261216T114954Z | 28.00/62.00 | 17.00/34.00 | True |

## Every host container's footprint in the generator window

100% CPU is one core; samples include all co-tenants without changing their configuration.

| Run id | Container | Samples | CPU median/max % | Memory median/max MiB | Limit MiB |
|---|---|---|---|---|---|
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-alertmanager | 31 | 0.00/0.06 | 17.1/17.1 | 128 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-alloy | 31 | 0.17/1.28 | 70.2/70.4 | 256 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-docker-proxy | 31 | 0.01/0.38 | 3.1/3.4 | 64 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-gameserver | 31 | 34.09/57.30 | 122.4/122.7 | 256 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-gameserver-map02 | 31 | 0.71/0.88 | 28.1/28.9 | 256 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-gateway | 31 | 0.19/1.49 | 31.5/32.9 | 128 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-gateway-ag6f | 31 | 0.20/2.06 | 8.2/8.4 | 128 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-lgtm | 31 | 1.86/6.40 | 330.9/336.8 | 2048 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-nakama | 31 | 0.01/5.51 | 26.9/27.0 | 1024 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-node-exporter | 31 | 0.00/2.85 | 14.3/15.3 | 64 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-postgres | 31 | 0.00/4.45 | 17.6/20.4 | 512 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-postgres-exporter-game | 31 | 0.00/1.29 | 11.0/11.7 | 64 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-postgres-exporter-meta | 31 | 0.00/1.55 | 11.8/12.4 | 64 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-postgres-game | 31 | 0.01/6.35 | 27.6/33.8 | 512 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-redis | 31 | 4.65/9.14 | 10.5/10.8 | 256 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-redis-exporter | 31 | 0.00/3.90 | 13.8/14.7 | 64 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-tc-gameserver | 31 | 0.76/0.92 | 34.2/34.4 | 256 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-tc-gateway | 31 | 0.06/0.10 | 4.9/5.4 | 128 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-tc-nakama | 31 | 0.01/5.69 | 18.1/21.3 | 1024 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-tc-postgres | 31 | 0.00/4.96 | 15.4/19.2 | 512 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-tc-postgres-game | 31 | 0.00/4.82 | 16.9/16.9 | 512 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | rpg-tc-redis | 31 | 0.54/4.79 | 5.2/8.9 | 256 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | studio-hub-api-1 | 31 | 0.04/19.96 | 90.3/90.6 | 768 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | studio-hub-console-1 | 31 | 0.00/4.13 | 1.8/1.8 | 64 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | studio-hub-db-1 | 31 | 0.01/4.27 | 7.8/8.3 | 256 |
| ag6f-2gw-ramp-p100-r1-20261216T114110Z | studio-hub-proxy-1 | 31 | 0.00/0.34 | 16.4/16.4 | 128 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-alertmanager | 31 | 0.00/0.48 | 17.1/17.1 | 128 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-alloy | 31 | 0.16/3.10 | 70.2/70.5 | 256 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-docker-proxy | 31 | 0.01/0.34 | 3.1/3.4 | 64 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-gameserver | 31 | 32.79/68.64 | 133.5/137.7 | 256 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-gameserver-map02 | 31 | 0.70/0.84 | 30.5/31.3 | 256 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-gateway | 31 | 0.21/1.45 | 30.6/31.1 | 128 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-gateway-ag6f | 31 | 0.22/1.42 | 9.4/9.9 | 128 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-lgtm | 31 | 1.80/7.42 | 345.2/349.7 | 2048 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-nakama | 31 | 0.01/5.28 | 27.0/27.0 | 1024 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-node-exporter | 31 | 0.00/2.40 | 14.5/15.1 | 64 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-postgres | 31 | 0.00/4.65 | 17.6/22.0 | 512 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-postgres-exporter-game | 31 | 0.00/1.14 | 11.4/12.3 | 64 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-postgres-exporter-meta | 31 | 0.00/1.61 | 12.4/13.2 | 64 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-postgres-game | 31 | 0.01/7.43 | 33.9/34.1 | 512 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-redis | 31 | 4.35/8.48 | 10.6/14.1 | 256 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-redis-exporter | 31 | 0.00/2.93 | 13.7/14.4 | 64 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-tc-gameserver | 31 | 0.72/0.85 | 34.2/34.4 | 256 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-tc-gateway | 31 | 0.06/0.33 | 4.9/5.2 | 128 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-tc-nakama | 31 | 0.01/5.32 | 18.4/18.4 | 1024 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-tc-postgres | 31 | 0.00/4.61 | 15.4/15.4 | 512 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-tc-postgres-game | 31 | 0.00/4.56 | 16.9/20.2 | 512 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | rpg-tc-redis | 31 | 0.50/4.78 | 5.2/8.6 | 256 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | studio-hub-api-1 | 31 | 0.04/18.71 | 90.3/90.6 | 768 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | studio-hub-console-1 | 31 | 0.00/3.52 | 1.8/1.8 | 64 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | studio-hub-db-1 | 31 | 0.01/0.35 | 7.8/7.8 | 256 |
| ag6f-2gw-ramp-p100-r2-20261216T114531Z | studio-hub-proxy-1 | 31 | 0.00/0.25 | 16.4/16.4 | 128 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-alertmanager | 44 | 0.00/0.09 | 17.1/17.1 | 128 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-alloy | 44 | 0.39/1.75 | 70.1/70.6 | 256 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-docker-proxy | 44 | 0.05/0.48 | 3.1/3.4 | 64 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-gameserver | 44 | 25.85/63.01 | 102.0/123.3 | 256 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-gameserver-map02 | 44 | 0.73/0.85 | 25.2/26.6 | 256 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-gateway | 44 | 0.71/3.52 | 33.0/35.0 | 128 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-lgtm | 44 | 1.85/6.25 | 331.3/334.0 | 2048 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-nakama | 44 | 0.10/7.25 | 26.4/27.0 | 1024 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-node-exporter | 44 | 0.00/3.08 | 14.4/15.2 | 64 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-postgres | 44 | 0.00/7.66 | 17.6/21.6 | 512 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-postgres-exporter-game | 44 | 0.00/1.42 | 11.2/12.2 | 64 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-postgres-exporter-meta | 44 | 0.00/1.50 | 12.0/12.9 | 64 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-postgres-game | 44 | 0.36/10.89 | 29.9/34.7 | 512 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-redis | 44 | 4.74/10.15 | 10.4/14.1 | 256 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-redis-exporter | 44 | 0.00/4.20 | 14.0/14.4 | 64 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-tc-gameserver | 44 | 0.74/0.91 | 34.1/34.4 | 256 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-tc-gateway | 44 | 0.06/0.12 | 4.9/5.2 | 128 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-tc-nakama | 44 | 0.02/5.20 | 18.1/18.1 | 1024 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-tc-postgres | 44 | 0.00/4.89 | 15.4/15.8 | 512 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-tc-postgres-game | 44 | 0.00/4.67 | 16.9/21.0 | 512 |
| ag6f-churn-p100-r1-20261216T113543Z | rpg-tc-redis | 44 | 0.51/4.76 | 5.2/9.4 | 256 |
| ag6f-churn-p100-r1-20261216T113543Z | studio-hub-api-1 | 44 | 0.06/18.74 | 90.4/90.6 | 768 |
| ag6f-churn-p100-r1-20261216T113543Z | studio-hub-console-1 | 44 | 0.00/3.50 | 1.8/6.2 | 64 |
| ag6f-churn-p100-r1-20261216T113543Z | studio-hub-db-1 | 44 | 0.01/4.25 | 7.8/8.0 | 256 |
| ag6f-churn-p100-r1-20261216T113543Z | studio-hub-proxy-1 | 44 | 0.00/0.26 | 16.4/16.4 | 128 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-alertmanager | 44 | 0.00/0.04 | 17.1/17.1 | 128 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-alloy | 44 | 0.34/3.23 | 70.3/70.5 | 256 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-docker-proxy | 44 | 0.05/0.53 | 3.1/3.4 | 64 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-gameserver | 44 | 27.20/65.65 | 110.9/136.9 | 256 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-gameserver-map02 | 44 | 0.72/0.88 | 34.5/34.7 | 256 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-gateway | 44 | 0.78/3.43 | 33.7/35.6 | 128 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-lgtm | 44 | 1.82/6.56 | 334.4/357.0 | 2048 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-nakama | 44 | 0.11/5.90 | 27.0/27.5 | 1024 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-node-exporter | 44 | 0.00/2.41 | 14.4/15.2 | 64 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-postgres | 44 | 0.00/7.09 | 17.6/17.6 | 512 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-postgres-exporter-game | 44 | 0.00/1.77 | 11.3/12.1 | 64 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-postgres-exporter-meta | 44 | 0.00/1.44 | 12.4/13.2 | 64 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-postgres-game | 44 | 0.28/7.26 | 34.1/34.5 | 512 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-redis | 44 | 4.69/8.96 | 10.5/14.8 | 256 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-redis-exporter | 44 | 0.00/4.12 | 14.0/14.8 | 64 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-tc-gameserver | 44 | 0.78/1.17 | 34.2/34.7 | 256 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-tc-gateway | 44 | 0.08/0.11 | 4.9/5.4 | 128 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-tc-nakama | 44 | 0.01/6.48 | 18.4/18.4 | 1024 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-tc-postgres | 44 | 0.00/5.16 | 15.4/17.4 | 512 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-tc-postgres-game | 44 | 0.00/4.28 | 16.9/20.0 | 512 |
| ag6f-churn-p100-r2-20261216T115405Z | rpg-tc-redis | 44 | 0.52/4.72 | 5.0/5.5 | 256 |
| ag6f-churn-p100-r2-20261216T115405Z | studio-hub-api-1 | 44 | 0.06/17.86 | 90.4/90.6 | 768 |
| ag6f-churn-p100-r2-20261216T115405Z | studio-hub-console-1 | 44 | 0.00/4.22 | 1.8/1.8 | 64 |
| ag6f-churn-p100-r2-20261216T115405Z | studio-hub-db-1 | 44 | 0.01/3.83 | 7.8/8.1 | 256 |
| ag6f-churn-p100-r2-20261216T115405Z | studio-hub-proxy-1 | 44 | 0.00/0.25 | 16.4/16.4 | 128 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-alertmanager | 30 | 0.00/0.03 | 17.1/17.1 | 128 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-alloy | 30 | 0.15/2.96 | 70.0/70.2 | 256 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-docker-proxy | 30 | 0.01/0.34 | 3.1/3.4 | 64 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-gameserver | 30 | 2.87/4.79 | 41.6/46.9 | 256 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-gameserver-map02 | 30 | 0.75/0.96 | 17.9/18.8 | 256 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-gateway | 30 | 0.09/0.26 | 26.1/26.7 | 128 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-lgtm | 30 | 1.69/5.48 | 326.0/326.7 | 2048 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-nakama | 30 | 0.01/6.18 | 23.7/23.8 | 1024 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-node-exporter | 30 | 0.00/2.86 | 14.4/15.2 | 64 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-postgres | 30 | 0.00/3.91 | 17.6/18.4 | 512 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-postgres-exporter-game | 30 | 0.00/1.40 | 11.5/12.1 | 64 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-postgres-exporter-meta | 30 | 0.00/1.58 | 13.0/13.4 | 64 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-postgres-game | 30 | 0.01/4.07 | 29.6/33.2 | 512 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-redis | 30 | 0.55/4.81 | 10.2/10.4 | 256 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-redis-exporter | 30 | 0.00/4.02 | 13.9/15.3 | 64 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-tc-gameserver | 30 | 0.79/0.96 | 34.0/34.3 | 256 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-tc-gateway | 30 | 0.06/0.14 | 5.0/5.2 | 128 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-tc-nakama | 30 | 0.01/5.11 | 18.1/18.1 | 1024 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-tc-postgres | 30 | 0.00/4.20 | 15.4/15.4 | 512 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-tc-postgres-game | 30 | 0.00/3.89 | 16.9/17.1 | 512 |
| ag6f-ctl-p5-r1-20261216T112305Z | rpg-tc-redis | 30 | 0.47/4.42 | 5.2/5.5 | 256 |
| ag6f-ctl-p5-r1-20261216T112305Z | studio-hub-api-1 | 30 | 0.04/14.45 | 90.3/90.6 | 768 |
| ag6f-ctl-p5-r1-20261216T112305Z | studio-hub-console-1 | 30 | 0.00/3.46 | 1.8/1.8 | 64 |
| ag6f-ctl-p5-r1-20261216T112305Z | studio-hub-db-1 | 30 | 0.01/0.31 | 7.8/8.0 | 256 |
| ag6f-ctl-p5-r1-20261216T112305Z | studio-hub-proxy-1 | 30 | 0.00/0.01 | 16.4/16.4 | 128 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-alertmanager | 30 | 0.00/0.07 | 17.1/17.1 | 128 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-alloy | 30 | 0.15/2.74 | 70.0/70.0 | 256 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-docker-proxy | 30 | 0.01/0.37 | 3.1/3.3 | 64 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-gameserver | 30 | 2.81/4.21 | 48.8/49.3 | 256 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-gameserver-map02 | 30 | 0.76/0.93 | 20.4/21.4 | 256 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-gateway | 30 | 0.09/0.42 | 27.0/27.5 | 128 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-lgtm | 30 | 1.69/6.00 | 323.0/326.8 | 2048 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-nakama | 30 | 0.02/6.17 | 24.4/24.7 | 1024 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-node-exporter | 30 | 0.00/3.23 | 14.4/15.2 | 64 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-postgres | 30 | 0.00/4.98 | 17.6/18.7 | 512 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-postgres-exporter-game | 30 | 0.00/1.28 | 10.8/11.5 | 64 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-postgres-exporter-meta | 30 | 0.00/1.36 | 11.7/12.8 | 64 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-postgres-game | 30 | 0.06/5.18 | 29.4/33.1 | 512 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-redis | 30 | 0.57/5.22 | 10.2/10.4 | 256 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-redis-exporter | 30 | 0.00/2.70 | 13.5/14.1 | 64 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-tc-gameserver | 30 | 0.79/1.06 | 34.1/34.3 | 256 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-tc-gateway | 30 | 0.06/0.12 | 4.9/5.2 | 128 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-tc-nakama | 30 | 0.02/6.41 | 18.1/24.4 | 1024 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-tc-postgres | 30 | 0.00/5.07 | 15.4/19.8 | 512 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-tc-postgres-game | 30 | 0.00/4.68 | 16.9/18.9 | 512 |
| ag6f-ctl-p5-r2-20261216T112729Z | rpg-tc-redis | 30 | 0.48/5.14 | 5.2/9.4 | 256 |
| ag6f-ctl-p5-r2-20261216T112729Z | studio-hub-api-1 | 30 | 0.04/14.79 | 90.3/90.8 | 768 |
| ag6f-ctl-p5-r2-20261216T112729Z | studio-hub-console-1 | 30 | 0.00/4.56 | 1.8/1.9 | 64 |
| ag6f-ctl-p5-r2-20261216T112729Z | studio-hub-db-1 | 30 | 0.01/3.49 | 7.8/7.8 | 256 |
| ag6f-ctl-p5-r2-20261216T112729Z | studio-hub-proxy-1 | 30 | 0.00/0.01 | 16.4/16.4 | 128 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-alertmanager | 30 | 0.00/0.06 | 17.1/17.1 | 128 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-alloy | 30 | 0.15/2.33 | 70.3/70.5 | 256 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-docker-proxy | 30 | 0.01/0.33 | 3.1/3.4 | 64 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-gameserver | 30 | 3.58/5.58 | 111.6/112.1 | 256 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-gameserver-map02 | 30 | 0.73/1.01 | 34.6/34.8 | 256 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-gateway | 30 | 0.09/0.48 | 31.2/32.7 | 128 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-lgtm | 30 | 1.71/7.31 | 341.5/357.6 | 2048 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-nakama | 30 | 0.03/5.27 | 27.0/27.6 | 1024 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-node-exporter | 30 | 0.00/3.04 | 14.5/15.1 | 64 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-postgres | 30 | 0.00/4.18 | 17.6/17.6 | 512 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-postgres-exporter-game | 30 | 0.00/0.98 | 11.5/12.5 | 64 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-postgres-exporter-meta | 30 | 0.00/1.47 | 11.9/12.9 | 64 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-postgres-game | 30 | 0.12/5.17 | 34.0/35.8 | 512 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-redis | 30 | 0.57/4.52 | 10.7/10.9 | 256 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-redis-exporter | 30 | 0.00/4.18 | 13.5/14.2 | 64 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-tc-gameserver | 30 | 0.78/0.89 | 34.3/34.8 | 256 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-tc-gateway | 30 | 0.08/0.11 | 5.0/5.2 | 128 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-tc-nakama | 30 | 0.02/4.94 | 18.9/19.1 | 1024 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-tc-postgres | 30 | 0.00/5.01 | 15.4/15.6 | 512 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-tc-postgres-game | 30 | 0.00/4.28 | 16.9/16.9 | 512 |
| ag6f-ctl-p5-r3-20261216T115928Z | rpg-tc-redis | 30 | 0.49/4.44 | 5.2/5.5 | 256 |
| ag6f-ctl-p5-r3-20261216T115928Z | studio-hub-api-1 | 30 | 0.05/15.82 | 90.4/90.8 | 768 |
| ag6f-ctl-p5-r3-20261216T115928Z | studio-hub-console-1 | 30 | 0.00/3.35 | 1.8/1.8 | 64 |
| ag6f-ctl-p5-r3-20261216T115928Z | studio-hub-db-1 | 30 | 0.01/3.76 | 7.8/8.3 | 256 |
| ag6f-ctl-p5-r3-20261216T115928Z | studio-hub-proxy-1 | 30 | 0.00/0.24 | 16.4/16.4 | 128 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-alertmanager | 31 | 0.00/0.11 | 17.1/17.1 | 128 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-alloy | 31 | 0.20/1.33 | 69.5/69.8 | 256 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-docker-proxy | 31 | 0.01/0.36 | 3.1/3.1 | 64 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-gameserver | 31 | 0.94/1.35 | 22.3/25.3 | 256 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-gameserver-map02 | 31 | 0.90/1.19 | 18.2/19.1 | 256 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-gateway | 31 | 0.07/3.75 | 27.0/27.6 | 128 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-lgtm | 31 | 1.92/6.79 | 324.0/339.0 | 2048 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-nakama | 31 | 0.01/6.63 | 23.7/23.7 | 1024 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-node-exporter | 31 | 0.00/2.47 | 14.4/15.3 | 64 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-postgres | 31 | 0.00/6.77 | 17.6/17.8 | 512 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-postgres-exporter-game | 31 | 0.00/1.52 | 11.7/12.4 | 64 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-postgres-exporter-meta | 31 | 0.00/1.81 | 12.5/13.4 | 64 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-postgres-game | 31 | 0.00/6.83 | 27.5/27.6 | 512 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-redis | 31 | 5.13/9.78 | 10.2/14.1 | 256 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-redis-exporter | 31 | 0.00/3.58 | 13.6/14.3 | 64 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-tc-gameserver | 31 | 0.93/1.16 | 34.0/34.3 | 256 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-tc-gateway | 31 | 0.06/0.13 | 4.9/5.4 | 128 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-tc-nakama | 31 | 0.01/6.29 | 18.1/18.1 | 1024 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-tc-postgres | 31 | 0.00/5.33 | 15.4/15.5 | 512 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-tc-postgres-game | 31 | 0.00/5.25 | 16.9/17.1 | 512 |
| ag6f-ramp-p100-r1-20261216T111215Z | rpg-tc-redis | 31 | 0.57/5.28 | 5.1/5.5 | 256 |
| ag6f-ramp-p100-r1-20261216T111215Z | studio-hub-api-1 | 31 | 0.06/16.68 | 90.3/90.6 | 768 |
| ag6f-ramp-p100-r1-20261216T111215Z | studio-hub-console-1 | 31 | 0.00/4.26 | 1.8/1.8 | 64 |
| ag6f-ramp-p100-r1-20261216T111215Z | studio-hub-db-1 | 31 | 0.02/4.45 | 7.8/8.0 | 256 |
| ag6f-ramp-p100-r1-20261216T111215Z | studio-hub-proxy-1 | 31 | 0.00/0.01 | 16.4/16.4 | 128 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-alertmanager | 31 | 0.00/0.72 | 17.1/17.3 | 128 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-alloy | 31 | 0.19/2.98 | 70.0/70.3 | 256 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-docker-proxy | 31 | 0.01/0.36 | 3.1/3.4 | 64 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-gameserver | 31 | 38.09/59.80 | 99.0/102.3 | 256 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-gameserver-map02 | 31 | 0.71/0.91 | 22.7/23.3 | 256 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-gateway | 31 | 0.37/3.59 | 29.5/30.0 | 128 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-lgtm | 31 | 1.96/6.00 | 324.0/325.9 | 2048 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-nakama | 31 | 0.01/5.57 | 25.8/26.3 | 1024 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-node-exporter | 31 | 0.00/3.10 | 14.3/14.6 | 64 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-postgres | 31 | 0.00/5.03 | 17.6/17.9 | 512 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-postgres-exporter-game | 31 | 0.00/1.38 | 11.7/12.3 | 64 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-postgres-exporter-meta | 31 | 0.00/1.73 | 12.4/12.9 | 64 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-postgres-game | 31 | 0.02/12.25 | 29.9/37.6 | 512 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-redis | 31 | 4.34/8.97 | 10.4/11.8 | 256 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-redis-exporter | 31 | 0.00/2.88 | 13.7/14.6 | 64 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-tc-gameserver | 31 | 0.74/1.17 | 34.1/34.4 | 256 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-tc-gateway | 31 | 0.06/0.16 | 4.9/5.2 | 128 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-tc-nakama | 31 | 0.01/5.16 | 18.1/18.1 | 1024 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-tc-postgres | 31 | 0.00/4.68 | 15.4/19.8 | 512 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-tc-postgres-game | 31 | 0.00/5.09 | 16.9/16.9 | 512 |
| ag6f-ramp-p100-r2-20261216T113128Z | rpg-tc-redis | 31 | 0.50/5.10 | 5.1/5.3 | 256 |
| ag6f-ramp-p100-r2-20261216T113128Z | studio-hub-api-1 | 31 | 0.05/20.04 | 90.4/90.6 | 768 |
| ag6f-ramp-p100-r2-20261216T113128Z | studio-hub-console-1 | 31 | 0.00/4.33 | 1.8/6.2 | 64 |
| ag6f-ramp-p100-r2-20261216T113128Z | studio-hub-db-1 | 31 | 0.01/4.64 | 7.8/8.0 | 256 |
| ag6f-ramp-p100-r2-20261216T113128Z | studio-hub-proxy-1 | 31 | 0.00/0.01 | 16.4/16.4 | 128 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-alertmanager | 31 | 0.00/0.00 | 17.1/17.1 | 128 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-alloy | 31 | 0.18/1.31 | 70.2/70.5 | 256 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-docker-proxy | 31 | 0.01/0.40 | 3.1/3.4 | 64 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-gameserver | 31 | 32.97/67.11 | 103.4/132.0 | 256 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-gameserver-map02 | 31 | 0.71/0.90 | 34.5/34.8 | 256 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-gateway | 31 | 0.33/3.26 | 31.8/32.3 | 128 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-lgtm | 31 | 1.72/6.83 | 350.9/359.2 | 2048 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-nakama | 31 | 0.02/5.62 | 25.9/26.8 | 1024 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-node-exporter | 31 | 0.00/2.72 | 14.2/15.1 | 64 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-postgres | 31 | 0.00/5.09 | 17.6/18.1 | 512 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-postgres-exporter-game | 31 | 0.00/1.62 | 11.6/12.6 | 64 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-postgres-exporter-meta | 31 | 0.00/1.38 | 12.1/12.8 | 64 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-postgres-game | 31 | 0.01/14.85 | 34.0/34.2 | 512 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-redis | 31 | 4.46/9.15 | 10.5/14.5 | 256 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-redis-exporter | 31 | 0.00/3.06 | 13.6/14.4 | 64 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-tc-gameserver | 31 | 0.78/0.89 | 34.2/34.5 | 256 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-tc-gateway | 31 | 0.07/0.11 | 4.9/5.1 | 128 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-tc-nakama | 31 | 0.01/5.44 | 18.4/18.4 | 1024 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-tc-postgres | 31 | 0.00/4.41 | 15.4/15.6 | 512 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-tc-postgres-game | 31 | 0.00/5.42 | 16.9/21.4 | 512 |
| ag6f-ramp-p100-r3-20261216T114954Z | rpg-tc-redis | 31 | 0.53/4.45 | 5.2/5.5 | 256 |
| ag6f-ramp-p100-r3-20261216T114954Z | studio-hub-api-1 | 31 | 0.05/18.48 | 90.4/90.6 | 768 |
| ag6f-ramp-p100-r3-20261216T114954Z | studio-hub-console-1 | 31 | 0.00/3.40 | 1.8/1.8 | 64 |
| ag6f-ramp-p100-r3-20261216T114954Z | studio-hub-db-1 | 31 | 0.01/4.02 | 7.8/8.1 | 256 |
| ag6f-ramp-p100-r3-20261216T114954Z | studio-hub-proxy-1 | 31 | 0.00/0.01 | 16.4/16.4 | 128 |

