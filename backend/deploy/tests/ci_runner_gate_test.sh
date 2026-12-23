#!/usr/bin/env bash
# Offline regression test for aws/bootstrap/host/ci-runner-gate and `deploy-hold.sh set`.
# Every external command is a stub in a temp dir (systemctl, pgrep, logger, sleep); nothing
# touches a real unit, process or /var/lib path. Runs without root.
#
#   bash backend/deploy/tests/ci_runner_gate_test.sh
set -u
here=$(cd -- "$(dirname -- "$0")" && pwd)
GATE="$here/../aws/bootstrap/host/ci-runner-gate"
HOLD_SH="$here/../deploy-hold.sh"
T=$(mktemp -d "${TMPDIR:-/tmp}/ci-runner-gate-test.XXXXXXXX")
case "$T" in "${TMPDIR:-/tmp}"/ci-runner-gate-test.*) ;; *) echo 'unexpected temp dir' >&2; exit 2 ;; esac
trap 'rm -rf -- "$T"' EXIT

fail_total=0
case_name=''
case_ok=0
case_fail=0
summary=()

# --- stubs ------------------------------------------------------------------------------
cat > "$T/systemctl" <<'EOF'
#!/usr/bin/env bash
# Fake systemctl. State lives in $FAKE_T: units (names), active/<name>, enabled.<name>,
# wd.<name>. Every call is appended to calls.
T=$FAKE_T
echo "systemctl $*" >> "$T/calls"
unit_name() { local n=${1#actions.runner.Cuvara.}; echo "${n%.service}"; }
case "$1" in
  list-unit-files)
    while read -r n; do [ -n "$n" ] && echo "actions.runner.Cuvara.$n.service enabled enabled"; done < "$T/units"
    ;;
  show)
    for a; do u=$a; done
    n=$(unit_name "$u")
    if [ -e "$T/wd.$n" ]; then cat "$T/wd.$n"; else echo "/home/ghrunner/runner-$n"; fi
    ;;
  is-active)
    for a; do u=$a; done
    # The exit status is the answer: return it, never fall through to `exit 0`.
    [ -e "$T/active/$(unit_name "$u")" ]
    exit $?
    ;;
  is-enabled)
    n=$(unit_name "$2")
    if [ -e "$T/enabled.$n" ]; then cat "$T/enabled.$n"; else echo enabled; fi
    ;;
  stop)
    n=$(unit_name "$2")
    wd=/home/ghrunner/runner-$n
    [ -e "$T/wd.$n" ] && wd=$(cat "$T/wd.$n")
    # Invariant: a runner is never stopped while its own Worker is listed.
    if [ -n "$wd" ] && grep -q " $wd/bin/Runner.Worker" "$T/workers" 2>/dev/null; then
      echo "VIOLATION stop $n while its Worker runs" >> "$T/calls"
    fi
    rm -f "$T/active/$n"
    ;;
  start)
    if [ "$2" = --no-block ]; then exit 0; fi
    n=$(unit_name "$2"); mkdir -p "$T/active"; : > "$T/active/$n"
    ;;
esac
exit 0
EOF
cat > "$T/pgrep" <<'EOF'
#!/usr/bin/env bash
T=$FAKE_T
echo "pgrep $*" >> "$T/calls"
if [ -e "$T/pgrep_rc" ]; then exit "$(cat "$T/pgrep_rc")"; fi
if [ -s "$T/workers" ]; then cat "$T/workers"; exit 0; fi
exit 1
EOF
cat > "$T/logger" <<'EOF'
#!/usr/bin/env bash
echo "logger $*" >> "$FAKE_T/log"
EOF
cat > "$T/sleep" <<'EOF'
#!/usr/bin/env bash
# Fake sleep: counts calls, logs "sleep N", then runs hook.N (a shell snippet) if present,
# so a test can change the world between two polls.
T=$FAKE_T
n=$(( $(cat "$T/sleeps" 2>/dev/null || echo 0) + 1 ))
echo "$n" > "$T/sleeps"
echo "sleep $n" >> "$T/calls"
if [ -e "$T/hook.$n" ]; then . "$T/hook.$n"; fi
exit 0
EOF
chmod +x "$T/systemctl" "$T/pgrep" "$T/logger" "$T/sleep"

# --- helpers ----------------------------------------------------------------------------
begin() { # case name, units that exist, units that are active
  case_name=$1
  case_ok=0
  case_fail=0
  rm -rf "$T/state" "$T/active" "$T"/enabled.* "$T"/wd.* "$T"/hook.* "$T/calls" "$T/log" \
    "$T/workers" "$T/pgrep_rc" "$T/sleeps" "$T/holds" "$T/out" "$T/err"
  mkdir -p "$T/state" "$T/active" "$T/holds"
  printf '%s\n' $2 > "$T/units"
  local n
  for n in $3; do : > "$T/active/$n"; done
  : > "$T/workers"
}
worker() { echo "$2 /home/ghrunner/runner-$1/bin/Runner.Worker spawnclient 5 6" >> "$T/workers"; }
hold_on() { : > "$T/holds/hold"; }
hold_off() { rm -f "$T/holds/hold"; }
run_gate() {
  FAKE_T=$T SYSTEMCTL=$T/systemctl PGREP=$T/pgrep LOGGER=$T/logger SLEEP=$T/sleep \
    CI_RUNNER_GATE_STATE=$T/state CI_RUNNER_GATE_HOLDS="$T/holds/hold $T/holds/hold2" \
    CI_RUNNER_GATE_MAX_WAIT=${MAX_WAIT:-900} CI_RUNNER_GATE_POLL=1 \
    bash "$GATE" > "$T/out" 2> "$T/err"
  GATE_RC=$?
}
check() { # description, command...
  local desc=$1
  shift
  if "$@"; then
    case_ok=$((case_ok + 1))
  else
    case_fail=$((case_fail + 1))
    echo "FAIL [$case_name] $desc" >&2
  fi
}
finish() {
  summary+=("$case_name: ok=$case_ok fail=$case_fail")
  fail_total=$((fail_total + case_fail))
}
called() { grep -qx -- "$1" "$T/calls"; }
not_called() { ! grep -qx -- "$1" "$T/calls"; }
line_of() { grep -nx -- "$1" "$T/calls" | head -1 | cut -d: -f1; }
no_violation() { ! grep -q VIOLATION "$T/calls"; }
no_stop() { ! grep -q '^systemctl stop ' "$T/calls"; }
out_has() { grep -qx -- "$1" "$T/out"; }
file_exists() { [ -e "$1" ]; }
file_missing() { [ ! -e "$1" ]; }
before() { # line of $1 is less than line of $2 (both must exist)
  local a b
  a=$(line_of "$1"); b=$(line_of "$2")
  [ -n "$a" ] && [ -n "$b" ] && [ "$a" -lt "$b" ]
}
eq() { [ "$1" = "$2" ]; }
U1=actions.runner.Cuvara.cuvara-vm-1.service
U2=actions.runner.Cuvara.cuvara-vm-2.service
U3=actions.runner.Cuvara.cuvara-vm-3.service

# (a) hold set, vm-1 busy with its own Worker, vm-2 idle ----------------------------------
begin a-busy-and-idle "cuvara-vm-1 cuvara-vm-2" "cuvara-vm-1 cuvara-vm-2"
worker cuvara-vm-1 111
hold_on
echo ': > "$FAKE_T/workers"' > "$T/hook.2"   # the Worker exits during the second poll
run_gate
check 'exit 0' eq "$GATE_RC" 0
check 'idle vm-2 stopped' called "systemctl stop $U2"
check 'vm-2 stopped before the first sleep' before "systemctl stop $U2" 'sleep 1'
check 'vm-1 stopped after the Worker exited (after sleep 2)' before 'sleep 2' "systemctl stop $U1"
check 'vm-1 stopped exactly once' eq "$(grep -cx "systemctl stop $U1" "$T/calls")" 1
check 'no stop while a Worker of that runner ran' no_violation
check 'two polls were needed' eq "$(cat "$T/sleeps")" 2
check 'vm-1 marker' file_exists "$T/state/cuvara-vm-1.paused"
check 'vm-2 marker' file_exists "$T/state/cuvara-vm-2.paused"
check 'status vm-1 paused' out_has 'ci-runner-gate: cuvara-vm-1 paused'
check 'status vm-2 paused' out_has 'ci-runner-gate: cuvara-vm-2 paused'
check 'no worker left' out_has 'runner_worker_running=no'
check 'nothing started' not_called "systemctl start $U1"
finish

# (a2) the other runner's Worker does not block an idle runner, and a busy one stays up ----
begin a2-other-worker "cuvara-vm-1 cuvara-vm-2" "cuvara-vm-1 cuvara-vm-2"
worker cuvara-vm-2 222
hold_on
MAX_WAIT=2 run_gate
check 'exit 0' eq "$GATE_RC" 0
check 'idle vm-1 stopped' called "systemctl stop $U1"
check 'busy vm-2 never stopped' not_called "systemctl stop $U2"
check 'vm-2 has no marker' file_missing "$T/state/cuvara-vm-2.paused"
check 'status vm-2 busy' out_has 'ci-runner-gate: cuvara-vm-2 busy'
check 'worker still reported' out_has 'runner_worker_running=yes'
check 'no violation' no_violation
finish

# (b) hold set, every runner idle ----------------------------------------------------------
begin b-all-idle "cuvara-vm-1 cuvara-vm-2 cuvara-vm-3" "cuvara-vm-1 cuvara-vm-2"
hold_on
run_gate
check 'exit 0' eq "$GATE_RC" 0
check 'vm-1 stopped' called "systemctl stop $U1"
check 'vm-2 stopped' called "systemctl stop $U2"
check 'inactive vm-3 untouched' not_called "systemctl stop $U3"
check 'vm-3 never started' not_called "systemctl start $U3"
check 'vm-1 marker' file_exists "$T/state/cuvara-vm-1.paused"
check 'vm-2 marker' file_exists "$T/state/cuvara-vm-2.paused"
check 'vm-3 no marker' file_missing "$T/state/cuvara-vm-3.paused"
check 'no sleep needed' file_missing "$T/sleeps"
check 'status vm-3 inactive' out_has 'ci-runner-gate: cuvara-vm-3 inactive'
check 'no worker' out_has 'runner_worker_running=no'
check 'pause logged' grep -q 'paused cuvara-vm-1 (deploy hold)' "$T/log"
finish

# (b2) the second hold path alone also holds ----------------------------------------------
begin b2-second-path "cuvara-vm-1" "cuvara-vm-1"
: > "$T/holds/hold2"
run_gate
check 'stopped by the second hold path' called "systemctl stop $U1"
finish

# (c) hold cleared: resume ----------------------------------------------------------------
begin c-resume "cuvara-vm-1 cuvara-vm-2 cuvara-vm-3" ""
: > "$T/state/cuvara-vm-1.paused"
: > "$T/state/cuvara-vm-2.paused"
echo disabled > "$T/enabled.cuvara-vm-2"
run_gate
check 'exit 0' eq "$GATE_RC" 0
check 'paused+enabled vm-1 started' called "systemctl start $U1"
check 'paused+disabled vm-2 not started' not_called "systemctl start $U2"
check 'unpaused vm-3 not started' not_called "systemctl start $U3"
check 'marker vm-1 removed' file_missing "$T/state/cuvara-vm-1.paused"
check 'marker vm-2 removed' file_missing "$T/state/cuvara-vm-2.paused"
check 'nothing stopped' no_stop
check 'status vm-1 resumed' out_has 'ci-runner-gate: cuvara-vm-1 resumed'
check 'resume logged' grep -q 'resumed cuvara-vm-1' "$T/log"
finish

# (d1) a Worker that belongs to no runner: every runner busy, nothing stopped --------------
begin d1-unattributed "cuvara-vm-1 cuvara-vm-2" "cuvara-vm-1 cuvara-vm-2"
echo '333 /opt/elsewhere/bin/Runner.Worker spawnclient 5 6' > "$T/workers"
hold_on
MAX_WAIT=2 run_gate
check 'exit 0' eq "$GATE_RC" 0
check 'nothing stopped' no_stop
check 'no marker' file_missing "$T/state/cuvara-vm-1.paused"
finish

# (d2) pgrep error ------------------------------------------------------------------------
begin d2-pgrep-error "cuvara-vm-1 cuvara-vm-2" "cuvara-vm-1 cuvara-vm-2"
echo 2 > "$T/pgrep_rc"
hold_on
MAX_WAIT=2 run_gate
check 'exit 0' eq "$GATE_RC" 0
check 'nothing stopped' no_stop
check 'fail closed worker line' out_has 'runner_worker_running=yes'
finish

# (d3) empty WorkingDirectory -------------------------------------------------------------
begin d3-empty-workdir "cuvara-vm-1 cuvara-vm-2" "cuvara-vm-1 cuvara-vm-2"
: > "$T/wd.cuvara-vm-2"
hold_on
MAX_WAIT=2 run_gate
check 'exit 0' eq "$GATE_RC" 0
check 'nothing stopped' no_stop
finish

# (e) MAX_WAIT reached, Worker never exits ------------------------------------------------
begin e-max-wait "cuvara-vm-1" "cuvara-vm-1"
worker cuvara-vm-1 444
hold_on
MAX_WAIT=3 run_gate
check 'exit 0' eq "$GATE_RC" 0
check 'unit not stopped' no_stop
check 'waited MAX_WAIT polls' eq "$(cat "$T/sleeps")" 3
check 'still busy logged' grep -q 'still busy' "$T/log"
check 'status busy' out_has 'ci-runner-gate: cuvara-vm-1 busy'
finish

# (f) hold removed while waiting ----------------------------------------------------------
begin f-hold-removed "cuvara-vm-1 cuvara-vm-2" "cuvara-vm-1 cuvara-vm-2"
worker cuvara-vm-1 555
hold_on
echo 'rm -f "$FAKE_T/holds/hold"' > "$T/hook.1"
run_gate
check 'exit 0' eq "$GATE_RC" 0
check 'wait ended after one poll' eq "$(cat "$T/sleeps")" 1
check 'busy vm-1 never stopped' not_called "systemctl stop $U1"
check 'idle vm-2 was stopped in round 1' called "systemctl stop $U2"
check 'resume logic restarted vm-2' called "systemctl start $U2"
check 'vm-2 marker removed' file_missing "$T/state/cuvara-vm-2.paused"
check 'vm-1 never started' not_called "systemctl start $U1"
check 'status vm-2 resumed' out_has 'ci-runner-gate: cuvara-vm-2 resumed'
finish

# (g) deploy-hold.sh set ------------------------------------------------------------------
future=$(date -u -d '+1 day' +%Y-%m-%dT%H:%M:%SZ)
run_hold() { # args...
  FAKE_T=$T HOME=$T/home DEPLOY_HOLD_SUDO=${DEPLOY_HOLD_SUDO:-false} DEPLOY_HOLD_FILE=$T/dh DEPLOY_HOLD_SYSTEMCTL=${HOLD_SYSTEMCTL:-$T/systemctl} \
    DEPLOY_HOLD_PGREP=$T/pgrep bash "$HOLD_SH" "$@" > "$T/out" 2> "$T/err"
  HOLD_RC=$?
}
mkdir -p "$T/home"

begin g1-set-no-worker "cuvara-vm-1" "cuvara-vm-1"
rm -f "$T/dh"
run_hold set --owner measure --task g1 --expires "$future" --note 'a note'
check 'exit 0' eq "$HOLD_RC" 0
check 'hold file written' file_exists "$T/dh"
check 'owner line' grep -qx 'owner=measure' "$T/dh"
check 'task line' grep -qx 'task=g1' "$T/dh"
check 'expires line' grep -qx "expires=$future" "$T/dh"
check 'note line' grep -qx 'note=a note' "$T/dh"
check 'file mode 640' eq "$(stat -c %a "$T/dh")" 640
check 'gate triggered with --no-block' called 'systemctl start --no-block ci-runner-gate.service'
check 'no worker reported' out_has 'runner_worker_running=no'
check 'no warning without a worker' eq "$(grep -c 'warning' "$T/err")" 0
check 'check mode sees the hold' bash -c "FAKE_T=$T HOME=$T/home DEPLOY_HOLD_FILE=$T/dh bash '$HOLD_SH' | grep -qx held=true"
finish

begin g2-set-worker "cuvara-vm-1" "cuvara-vm-1"
rm -f "$T/dh"
worker cuvara-vm-1 666
run_hold set --owner measure --task g1 --expires "$future"
check 'exit 0' eq "$HOLD_RC" 0
check 'worker reported' out_has 'runner_worker_running=yes'
check 'warning printed' grep -q 'warning: a CI job may still be running' "$T/err"
check 'gate triggered' called 'systemctl start --no-block ci-runner-gate.service'
check 'no note line without --note' eq "$(grep -c '^note=' "$T/dh")" 0
finish

begin g3-refuse-existing "cuvara-vm-1" "cuvara-vm-1"
printf 'owner=other\n' > "$T/dh"
run_hold set --owner measure --task g1 --expires "$future"
check 'refused' eq "$HOLD_RC" 1
check 'file unchanged' eq "$(cat "$T/dh")" 'owner=other'
check 'gate not triggered' not_called 'systemctl start --no-block ci-runner-gate.service'
finish

begin g4-refuse-past-expires "cuvara-vm-1" "cuvara-vm-1"
rm -f "$T/dh"
run_hold set --owner measure --task g1 --expires 2000-01-01T00:00:00Z
check 'refused' eq "$HOLD_RC" 2
check 'no file' file_missing "$T/dh"
run_hold set --owner measure --task g1 --expires not-a-date
check 'garbage expires refused' eq "$HOLD_RC" 2
check 'still no file' file_missing "$T/dh"
run_hold set --owner measure --task g1
check 'missing expires refused' eq "$HOLD_RC" 2
check 'gate never triggered' file_missing "$T/calls"
finish

begin g5-trigger-fails "cuvara-vm-1" "cuvara-vm-1"
rm -f "$T/dh"
HOLD_SYSTEMCTL=false run_hold set --owner measure --task g1 --expires "$future"
check 'failed trigger is not a failure' eq "$HOLD_RC" 0
check 'hold still written' file_exists "$T/dh"
check 'warning printed' grep -q 'could not trigger ci-runner-gate.service' "$T/err"
check 'worker line still printed' out_has 'runner_worker_running=no'
finish

begin g7-set-as-user "cuvara-vm-1" "cuvara-vm-1"
rm -f "$T/dh"
# Fake sudo: records `-n -u <user>` and runs the rest as the current user.
cat > "$T/sudo" <<'EOF'
#!/usr/bin/env bash
echo "sudo $1 $2 $3" >> "$FAKE_T/calls"
shift 3
exec "$@"
EOF
chmod +x "$T/sudo"
DEPLOY_HOLD_SUDO=$T/sudo run_hold set --as gha-runner --owner measure --task g1 --expires "$future"
check 'exit 0' eq "$HOLD_RC" 0
check 'written through sudo -n -u gha-runner' called 'sudo -n -u gha-runner'
check 'hold file written' grep -qx 'owner=measure' "$T/dh"
check 'file mode 640' eq "$(stat -c %a "$T/dh")" 640
check 'gate triggered' called 'systemctl start --no-block ci-runner-gate.service'
DEPLOY_HOLD_SUDO=$T/sudo run_hold set --as gha-runner --owner measure --task g1 --expires "$future"
check 'second set refused' eq "$HOLD_RC" 1
run_hold set --as 'bad user' --owner measure --task g1 --expires "$future"
check 'invalid --as refused' eq "$HOLD_RC" 2
finish

begin g6-no-arg-unchanged "cuvara-vm-1" "cuvara-vm-1"
rm -f "$T/dh"
run_hold
check 'exit 0' eq "$HOLD_RC" 0
check 'no-arg output' eq "$(cat "$T/out")" "$(printf 'held=false\nhold_reason=no deploy hold')"
check 'no-arg never triggers the gate' file_missing "$T/calls"
finish

# --- result -----------------------------------------------------------------------------
printf '%s\n' "${summary[@]}"
if [ "$fail_total" -eq 0 ]; then
  echo 'RESULT=PASS'
  exit 0
fi
echo "RESULT=FAIL failures=$fail_total"
exit 1
