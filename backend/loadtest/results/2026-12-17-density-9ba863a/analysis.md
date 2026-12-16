| Run | N | valid | stop | MemAvailable min / med (MiB) | headroom min (%) | host busy med / max (%) | steal max | worst tenant p99 (ms) | gen busy med (%) | disk free after (MiB) |
|---|---|---|---|---|---|---|---|---|---|---|

## Density (record 3.10 rules 1-3)

- idle: max tenants per host **0**, first failing N not reached, binding none observed; 
- loaded: max tenants per host **0**, first failing N not reached, binding none observed; 

## Per-tenant footprint (rule 4)

- idle: MemAvailable drop per tenant - MiB, docker stats sum per tenant - MiB, outside docker stats - MiB, host busy per tenant - points of 2 vCPU
- loaded: MemAvailable drop per tenant - MiB, docker stats sum per tenant - MiB, outside docker stats - MiB, host busy per tenant - points of 2 vCPU

