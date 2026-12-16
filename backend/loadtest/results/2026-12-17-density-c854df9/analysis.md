| Run | N | valid | stop | MemAvailable min / med (MiB) | headroom min (%) | host busy med / max (%) | steal max | worst tenant p99 (ms) | gen busy med (%) | disk free after (MiB) |
|---|---|---|---|---|---|---|---|---|---|---|
| `dens-20261217-c0-r1` | 0 | yes | - | 3160 / 3227 | 82.9 | 58 / 59 | 0 | - | 20 | 2804 |
| `dens-20261217-c0-r2` | 0 | yes | - | 3129 / 3202 | 82.1 | 58 / 59 | 0 | - | 14 | 2804 |
| `dens-20261217-c0-r3` | 0 | yes | - | 3243 / 3250 | 85.1 | 58 / 59 | 1 | - | 18 | 2804 |
| `dens-20261217-n01-idle-r1` | 1 | yes | - | 3056 / 3061 | 80.2 | 5 / 13 | 0 | 0.49 | 68 | 2709 |
| `dens-20261217-n01-idle-r2` | 1 | yes | - | 3050 / 3056 | 80.0 | 6 / 12 | 1 | 0.49 | 69 | 2677 |
| `dens-20261217-n01-idle-r3` | 1 | NO: generator CPU/steal | - | 3048 / 3055 | 80.0 | 6 / 11 | 0 | 0.49 | 72 | 2677 |
| `dens-20261217-n01-idle-r4` | 1 | yes | - | 3054 / 3059 | 80.1 | 5 / 11 | 1 | 0.49 | 8 | 2677 |
| `dens-20261217-n01-p025-r1` | 1 | yes | - | 3036 / 3046 | 79.6 | 10 / 21 | 1 | 0.94 | 13 | 2677 |
| `dens-20261217-n01-p025-r2` | 1 | yes | - | 3023 / 3029 | 79.3 | 11 / 21 | 1 | 0.98 | 13 | 2677 |
| `dens-20261217-n01-p025-r3` | 1 | yes | - | 3015 / 3026 | 79.1 | 10 / 19 | 1 | 0.98 | 14 | 2677 |
| `dens-20261217-n02-idle-r1` | 2 | yes | - | 2862 / 2876 | 75.1 | 9 / 23 | 1 | 0.50 | 9 | 2582 |
| `dens-20261217-n02-idle-r2` | 2 | yes | - | 2833 / 2851 | 74.3 | 9 / 22 | 1 | 0.49 | 9 | 2582 |
| `dens-20261217-n02-idle-r3` | 2 | yes | - | 2834 / 2846 | 74.4 | 9 / 23 | 1 | 0.49 | 6 | 2550 |
| `dens-20261217-n02-p025-r1` | 2 | yes | - | 2818 / 2835 | 73.9 | 19 / 47 | 1 | 1.59 | 18 | 2549 |
| `dens-20261217-n02-p025-r2` | 2 | yes | - | 2794 / 2805 | 73.3 | 20 / 38 | 1 | 1.51 | 19 | 2549 |
| `dens-20261217-n02-p025-r3` | 2 | yes | - | 2785 / 2796 | 73.1 | 21 / 41 | 1 | 1.30 | 20 | 2549 |
| `dens-20261217-n03-idle-r1` | 3 | yes | - | 2621 / 2638 | 68.7 | 13 / 27 | 1 | 0.49 | 10 | 2454 |
| `dens-20261217-n03-idle-r2` | 3 | yes | - | 2620 / 2628 | 68.7 | 13 / 29 | 1 | 0.49 | 9 | 2454 |
| `dens-20261217-n03-idle-r3` | 3 | yes | - | 2619 / 2628 | 68.7 | 14 / 27 | 1 | 0.50 | 10 | 2422 |
| `dens-20261217-n03-p025-r1` | 3 | yes | - | 2595 / 2604 | 68.1 | 33 / 61 | 1 | 2.26 | 24 | 2421 |
| `dens-20261217-n03-p025-r2` | 3 | yes | - | 2572 / 2585 | 67.5 | 30 / 57 | 1 | 2.15 | 26 | 2421 |
| `dens-20261217-n03-p025-r3` | 3 | yes | - | 2554 / 2570 | 67.0 | 31 / 47 | 1 | 2.12 | 26 | 2420 |
| `dens-20261217-n04-idle-r1` | 4 | yes | - | 2418 / 2431 | 63.4 | 16 / 32 | 1 | 0.50 | 9 | 2325 |
| `dens-20261217-n04-idle-r2` | 4 | yes | - | 2219 / 2411 | 58.2 | 17 / 68 | 1 | 0.49 | 9 | 2325 |
| `dens-20261217-n04-idle-r3` | 4 | yes | - | 2398 / 2408 | 62.9 | 16 / 35 | 1 | 0.50 | 8 | 2293 |
| `dens-20261217-n04-p025-r1` | 4 | yes | - | 2366 / 2376 | 62.1 | 40 / 90 | 1 | 2.47 | 34 | 2292 |
| `dens-20261217-n04-p025-r2` | 4 | yes | - | 2334 / 2348 | 61.2 | 40 / 70 | 1 | 2.30 | 34 | 2291 |
| `dens-20261217-n04-p025-r3` | 4 | yes | - | 2327 / 2351 | 61.0 | 42 / 71 | 1 | 2.45 | 33 | 2291 |
| `dens-20261217-n05-idle-r1` | 5 | yes | - | 2186 / 2199 | 57.3 | 20 / 44 | 1 | 0.50 | 10 | 2196 |
| `dens-20261217-n05-idle-r2` | 5 | yes | - | 2185 / 2204 | 57.3 | 19 / 37 | 1 | 0.50 | 12 | 2196 |
| `dens-20261217-n05-idle-r3` | 5 | yes | - | 2186 / 2194 | 57.3 | 20 / 36 | 1 | 0.50 | 10 | 2164 |
| `dens-20261217-n05-p025-r1` | 5 | yes | - | 2144 / 2164 | 56.2 | 52 / 97 | 1 | 3.48 | 36 | 2163 |
| `dens-20261217-n05-p025-r2` | 5 | yes | - | 2114 / 2124 | 55.5 | 52 / 87 | 1 | 2.63 | 40 | 2162 |
| `dens-20261217-n05-p025-r3` | 5 | yes | - | 2087 / 2104 | 54.7 | 52 / 92 | 1 | 3.30 | 41 | 2161 |
| `dens-20261217-n06-idle-r1` | 6 | yes | - | 1955 / 1972 | 51.3 | 25 / 42 | 1 | 0.50 | 11 | 2066 |
| `dens-20261217-n06-idle-r2` | 6 | yes | - | 1948 / 1962 | 51.1 | 24 / 42 | 1 | 0.50 | 10 | 2050 |
| `dens-20261217-n06-idle-r3` | 6 | yes | - | 1951 / 1962 | 51.2 | 25 / 45 | 1 | 0.50 | 12 | 2034 |
| `dens-20261217-n06-p025-r1` | 6 | yes | - | 1932 / 1957 | 50.7 | 60 / 100 | 1 | 4.75 | 45 | 2033 |
| `dens-20261217-n06-p025-r2` | 6 | yes | - | 1905 / 1922 | 50.0 | 66 / 100 | 1 | 3.76 | 44 | 2032 |
| `dens-20261217-n06-p025-r3` | 6 | yes | - | 1883 / 1905 | 49.4 | 69 / 96 | 1 | 4.34 | 44 | 2031 |
| `dens-20261217-n07-idle-r1` | 7 | yes | - | 1766 / 1777 | 46.3 | 29 / 48 | 1 | 0.50 | 12 | 1936 |
| `dens-20261217-n07-idle-r2` | 7 | yes | - | 1748 / 1758 | 45.8 | 27 / 53 | 1 | 0.50 | 12 | 1920 |
| `dens-20261217-n07-idle-r3` | 7 | yes | - | 1761 / 1770 | 46.2 | 28 / 48 | 1 | 0.49 | 11 | 1904 |
| `dens-20261217-n07-p025-r1` | 7 | yes | tick | 1643 / 1661 | 43.1 | 76 / 101 | 1 | 35.71 | 50 | 1903 |
| `dens-20261217-n08-idle-r1` | 8 | yes | - | 1493 / 1511 | 39.2 | 32 / 55 | 1 | 0.50 | 10 | 1808 |
| `dens-20261217-n08-idle-r2` | 8 | yes | - | 1488 / 1508 | 39.0 | 32 / 62 | 1 | 0.50 | 12 | 1792 |
| `dens-20261217-n08-idle-r3` | 8 | yes | - | 1499 / 1516 | 39.3 | 34 / 67 | 1 | 0.50 | 11 | 1776 |
| `dens-20261217-n09-idle-r1` | 9 | yes | - | 1345 / 1364 | 35.3 | 38 / 72 | 1 | 0.50 | 11 | 1681 |
| `dens-20261217-n09-idle-r2` | 9 | yes | - | 1321 / 1342 | 34.6 | 39 / 70 | 1 | 0.50 | 12 | 1665 |
| `dens-20261217-n09-idle-r3` | 9 | yes | - | 1311 / 1321 | 34.4 | 37 / 75 | 1 | 0.50 | 10 | 1649 |
| `dens-20261217-smoke-n01` | 1 | NO: dens-01: fewer than 50 tick samples in the window; fewer than 50 host samples in the window; generator CPU/steal | - | 3072 / 3079 | 80.6 | 9 / 15 | 1 | 0.50 | 72 | 2710 |

## Density (record 3.10 rules 1-3)

- idle: max tenants per host **9**, first failing N 10, binding tenant-start (bracketed); dens-10: tenant-up exit 5: ating
 Network rpg-t-dens-10_gameserver-edge  Created
 Network rpg-t-dens-10_default  Creating
 Network rpg-t-dens-10_default  Error
failed to create network rpg-t-dens-10_default: Error response from daemon: all predefined address pools have been fully subnetted
tenant: Docker compose start failed

- loaded: max tenants per host **6**, first failing N 7, binding tick (bracketed); dens-01 tick p99 19.95 ms >= 8.33 ms; dens-03 tick p99 8.94 ms >= 8.33 ms; dens-04 tick p99 25.60 ms >= 8.33 ms; dens-05 tick p99 13.80 ms >= 8.33 ms; dens-06 tick p99 16.16 ms >= 8.33 ms; dens-07 tick p99 35.71 ms >= 8.33 ms

## Per-tenant footprint (rule 4)

- idle: MemAvailable drop per tenant 215 MiB, docker stats sum per tenant 156 MiB, outside docker stats 59 MiB, host busy per tenant 0.89 points of 2 vCPU
- loaded: MemAvailable drop per tenant 221 MiB, docker stats sum per tenant 163 MiB, outside docker stats 59 MiB, host busy per tenant 5.18 points of 2 vCPU

## Other host sizes, loaded, by memory only: ESTIMATE (linear), not measured (rule 5)

- 4 GiB / 2 vCPU: about 12 tenants by memory (ESTIMATE (linear))
- 8 GiB / 2 vCPU: about 28 tenants by memory (ESTIMATE (linear))
- 16 GiB / 4 vCPU: about 59 tenants by memory (ESTIMATE (linear))
- 32 GiB / 8 vCPU: about 121 tenants by memory (ESTIMATE (linear))

