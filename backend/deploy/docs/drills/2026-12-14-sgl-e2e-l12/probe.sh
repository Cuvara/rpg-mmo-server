#!/bin/bash
# usage: probe.sh <sgl-id> <label>   (runs on the VM, reads keys from the tenant env file, never prints them)
cd ~/l12-drill/base/backend/deploy
E=tenant/state/env/l12test.env
key=$(grep -E '^NAKAMA_SERVER_KEY=' $E | tail -1 | cut -d= -f2-); key=${key%\"}; key=${key#\"}
tk=$(grep -E '^TRANSPORT_KEY=' $E | tail -1 | cut -d= -f2-); tk=${tk%\"}; tk=${tk#\"}
echo "PROBE $2 start $(date -u +%FT%T.%3NZ) sgl=$1"
TRANSPORT_KEY="$tk" timeout 150 ~/l12-drill/l12probe -nakama http://127.0.0.1:20008 -server-key "$key" -gateway 127.0.0.1:20000 -map map_01 -budget 120s -hits 4 -sgl-id "$1" 2>&1 | grep -E "L12|joined|sealed|enter world|target|fail|FAIL|error|REWARDED" | head -40
echo "PROBE $2 rc=${PIPESTATUS[0]} end $(date -u +%FT%T.%3NZ)"
