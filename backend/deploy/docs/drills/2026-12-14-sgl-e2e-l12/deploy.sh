#!/bin/bash
# usage: deploy.sh <image-ref> <label>  (VM; exports smoke keys from the tenant env file, never prints them)
cd ~/l12-drill/base/backend/deploy
E=tenant/state/env/l12test.env
val() { local v; v=$(grep -E "^$1=" $E | tail -1 | cut -d= -f2-); v=${v%\"}; v=${v#\"}; printf '%s' "$v"; }
export NAKAMA_SERVER_KEY="$(val NAKAMA_SERVER_KEY)" TRANSPORT_KEY="$(val TRANSPORT_KEY)" JWT_SECRET="$(val JWT_SECRET)"
export PATH="$HOME/l12-drill/go/bin:$PATH"
s=$(date -u +%s.%N); echo "DEPLOY $2 start $(date -u +%FT%T.%3NZ) image=$1"
./tenant/tenant.sh deploy l12test --image "$1" --apply > ~/l12-drill/deploy-$2.log 2>&1; rc=$?
e=$(date -u +%s.%N); echo "DEPLOY $2 end $(date -u +%FT%T.%3NZ) rc=$rc secs=$(echo "$e - $s" | bc)"
grep -n -E "^\+ |APPLIED|ROLLED|ROLLBACK|NO CHANGE|health|PASS|FAIL|smoke" ~/l12-drill/deploy-$2.log | grep -v -i -E "key|secret|password" | tail -40
