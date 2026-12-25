# Container inventory before and after (P6 dry run, 2026-12-25)

Names grouped by compose project on `<vm-host>`. Snapshot before: 2026-12-25T10:16:46Z. Snapshot after:
2026-12-25T10:25:29Z (after stack delete, volume removal and token revoke). Only status text changes
(uptime). The test project `rpg-t-p6dry1225` appears in neither snapshot: it was created at 10:20:28Z and
fully removed by 10:25:00Z. No container of another project was stopped, started or recreated by this drill.

| Compose project | Containers (same set before and after) |
|---|---|
| hp-control-plane | hp-control-plane-control-plane-1, hp-control-plane-db-1 |
| rpg-mmo-meta | rpg-alertmanager, rpg-alloy, rpg-docker-proxy, rpg-gameserver, rpg-gameserver-map02, rpg-gateway, rpg-lgtm, rpg-mmo-meta-postgres-game-roles-1 (exited 0), rpg-nakama, rpg-node-exporter, rpg-postgres, rpg-postgres-exporter-game, rpg-postgres-exporter-meta, rpg-postgres-game, rpg-redis, rpg-redis-exporter, rpg-status-page, rpg-tenant-scrape, rpg-tenant-watch |
| rpg-mmo-test-cloud | rpg-mmo-test-cloud-postgres-game-roles-1 (exited 0), rpg-tc-gameserver, rpg-tc-gateway, rpg-tc-nakama, rpg-tc-postgres, rpg-tc-postgres-game, rpg-tc-redis |
| rpg-t-bklaunch | rpg-t-bklaunch-postgres-game-roles-1 (exited 0), rpgt-bklaunch-gameserver, rpgt-bklaunch-gateway, rpgt-bklaunch-nakama, rpgt-bklaunch-postgres, rpgt-bklaunch-postgres-game, rpgt-bklaunch-redis |
| studio-hub | studio-hub-api-1, studio-hub-console-1, studio-hub-db-1, studio-hub-migrate-1 (exited 0), studio-hub-proxy-1, studio-hub-site-1 |

Observation: `rpg-gameserver`, `rpg-gameserver-map02`, `rpg-gateway` (project `rpg-mmo-meta`) and the
`rpg-tc-gameserver` / `rpg-tc-gateway` pair showed uptimes of 6 to 7 minutes at the first snapshot, so they
were recreated by someone else shortly before the window (before the deploy hold of 10:15:52Z). This drill did
not touch them.

Test project artefacts after cleanup: containers 0, volumes 0 (`docker volume ls --filter name=rpg-t-p6dry1225`),
networks 0, tmpfs directory removed.

Host numbers: before RAM available 5145 MiB, after 5109 MiB; root filesystem 83% before, 82% after (8.6 GiB free).
Lowest `available` memory seen during the run: 4926 MiB (stack running). The 1024 MiB stop line was never near.
