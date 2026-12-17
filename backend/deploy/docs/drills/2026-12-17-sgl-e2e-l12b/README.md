# SGL E2E L12B drill probe

This directory is drill-only and is never product code. `l12bprobe.go.txt` is copied from the 2026-12-14 L12 probe and fixes damage attribution: after every successful `SnapshotState.Apply`, it clears the local handle table on a full keyframe and binds each nonzero handle with an explicit entity ID. Damage source and target handles are resolved against that surrounding snapshot; the resolved source ID is compared with the join user ID. This prevents stale handles from attributing another entity's event. The probe logs handle changes, per-event raw and resolved IDs, and prints `L12B_DAMAGE_DEALT`, `L12B_TARGETS`, `L12B_SELF_HANDLE_CHANGES`, and `L12B_UNRESOLVED_SOURCE`. It retains `-sgl-id`, `-hits`, `L12B_JOIN_REFUSED`, and refusal exit code 3.

`probe.sh` runs the binary while redacting credentials. `deploy.sh` runs the tenant deploy and prefixes every deploy output line with a UTC millisecond timestamp, plus start/end and duration; credentials are redacted.

SHA-256 (LF) of `l12bprobe.go.txt`: `93A652F4113D9CF639051B482C54FE0DDE076008449D45AC10B51065A27B0FAB`.

Checks completed: `bash -n probe.sh` exit 0; `bash -n deploy.sh` exit 0; `gofmt -l l12bprobe.go.txt` produced no output (exit 0). The requested temporary `go vet`, Linux build, and optional attribution test are **NOT_RUN** in this implementation session because the task spec permits syntax checks only; the verify session should run them by copying the probe to `backend/smoketest/cmd/l12bprobe/main.go` and deleting that temporary directory afterward.
