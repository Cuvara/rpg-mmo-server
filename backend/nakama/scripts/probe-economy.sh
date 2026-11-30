#!/usr/bin/env bash
# Live probe of the economy RPC boundary after a deploy (audit 2026-09-07
# F01/F02/F06/F07, economy v1 / ADR-34). Dependency-free: bash + curl + python3.
#
# Creates a throwaway device account, then proves against the RUNNING Nakama:
#   F01  reward_kills / reward_kill / submit_kill reject a client session (403 server-only)
#   F06  http_key grant -> status=granted; replay of the same batch_id -> replayed=true,
#        wallet unchanged; kills=1001 -> code 11; missing batch_id -> rejected
#   F02  a client cannot write kills_alltime directly; the server-side score is 3
#   E0   every new server-only economy RPC rejects a client session (403 server-only)
#   E1   catalog_get (session + server, if_hash poll); admin_catalog_publish dry runs refuse an
#        unresolved reference and a stale expected_version, and (once something is published)
#        a removed resource and a holder change; PROBE_PUBLISH=1 really publishes probe content
#   E2   economy_apply grant, replay (wallet unchanged), operation id reuse, negative refusal
#   E3   admin_wallet_adjust (+ replay, missing actor) and admin_ledger_list showing each once
#   E4   admin_deliver: account currency -> wrong_holder; with a character-held resource in the
#        catalog: deliver, replay, delivery_list_pending, delivery_ack, ack replay
#   E5   reward_kills v2 (kills_by_type) grant + replay; kills + kills_by_type -> ambiguous_kills
#   E6   purchase_validate (fake store): grant, replay, admin_purchase_list; http_key caller refused
#   E7   client storage writes/deletes to system collections refused by the before-hooks
#
# Env:  NAKAMA_URL (default http://localhost:7350)
#       NAKAMA_SERVER_KEY (client socket.server_key, default defaultkey)
#       NAKAMA_HTTP_KEY (runtime.http_key, default defaulthttpkey)
#       NAKAMA_CONTAINER (optional; if set and docker is available, tails leaderboard log lines)
#       PROBE_GAME (optional; a non-default game id in Nakama's GAMES; default = cuvara)
#       PROBE_PUBLISH (optional; 1 = publish the probe catalog content for real. A published
#                      currency or item can never be removed again (ADR-34 decision 2), so use
#                      it only on a throwaway dev stack or a probe game, never on production)
# The fake-purchase round trip needs Nakama's runtime env ECONOMY_FAKE_PURCHASES=true (dev
# only) and a catalog bundle with a "fake" product (PROBE_PUBLISH=1 adds one); without either
# it is reported SKIP, not FAIL. Likewise the delivery round trip without a character-held
# resource in the catalog.
# Exit code 0 iff every check passed (SKIP lines do not fail). Leaves behind one probe account
# with its gold, a probe character and one acked delivery (delivery round trip), a purchase
# record (fake round trip), one probe_scratch storage object and, with PROBE_PUBLISH=1, the
# probe catalog content.
set -u
N=${NAKAMA_URL:-http://localhost:7350}
SKEY=${NAKAMA_SERVER_KEY:-defaultkey}
HKEY=${NAKAMA_HTTP_KEY:-defaulthttpkey}
TMP=$(mktemp -d); trap 'rm -rf "$TMP"' EXIT
OUT="$TMP/body"

pass=0; fail=0; skipped=0
ok(){ echo "  PASS  $1"; pass=$((pass+1)); }
ko(){ echo "  FAIL  $1"; fail=$((fail+1)); }
skip(){ echo "  SKIP  $1"; skipped=$((skipped+1)); }
# j EXPR: print a Python expression evaluated against the JSON on stdin as d.
j(){ python3 -c 'import sys,json
d=json.load(sys.stdin)
try: print(eval("d"+sys.argv[1]))
except Exception as e: print("ERR",e)' "$1"; }

# call RPC "Header: value" RAW_JSON -> prints http code; body in $OUT.
# Nakama's REST endpoint wants the payload as a JSON *string*.
call(){
  curl -s -o "$OUT" -w '%{http_code}' -H "$2" -H 'Content-Type: application/json' \
    -X POST "$N/v2/rpc/$1" \
    --data-binary "$(python3 -c 'import json,sys;print(json.dumps(sys.argv[1]))' "$3")"
}
# call_hk RPC RAW_JSON -> server-to-server call; &unwrap sends/receives the bare payload.
call_hk(){
  curl -s -o "$OUT" -w '%{http_code}' -H 'Content-Type: application/json' \
    -X POST "$N/v2/rpc/$1?http_key=$HKEY&unwrap" --data-binary "$2"
}
wallet(){ curl -s -H "Authorization: Bearer $TOK" "$N/v2/account" | j "['wallet']"; }
# py SCRIPT ARGS...: run a python3 snippet.
py(){ python3 -c "$@"; }
# bal RESOURCE: the probe user's wallet balance of RESOURCE in the probe game (0 if absent).
bal(){ curl -s -H "Authorization: Bearer $TOK" "$N/v2/account" | py 'import sys,json
w=json.loads(json.load(sys.stdin).get("wallet") or "{}")
k=sys.argv[2] if not sys.argv[1] else sys.argv[1]+"."+sys.argv[2]
print(w.get(k,0))' "$PG" "$1"; }
# has REASON: the last response body ($OUT) carries the machine-readable refusal REASON.
has(){ grep -q "$1" "$OUT"; }

# Game: PROBE_GAME selects a non-default game. GF is the payload fragment for http_key calls,
# PG the wallet/leaderboard prefix, VARS the authenticate vars.
PG=${PROBE_GAME:-}
if [ -n "$PG" ]; then GF="\"game_id\":\"$PG\","; VARS=",\"vars\":{\"game\":\"$PG\"}"; else GF=""; VARS=""; fi
TS=$(date +%s%N)

echo "== probe account"
DEV="probe-$(date +%s)"
curl -s -u "$SKEY:" -X POST "$N/v2/account/authenticate/device?create=true&username=probe$RANDOM" \
  -d "{\"id\":\"$DEV-xxxxxxxx\"$VARS}" > "$TMP/auth.json"
TOK=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get("token",""))' "$TMP/auth.json")
if [ -z "$TOK" ]; then ko "device auth: $(cat "$TMP/auth.json")"; echo "probe: $pass passed, $fail failed"; exit 1; fi
UID_=$(python3 -c 'import base64,json,sys
t=sys.argv[1].split(".")[1]; t+="="*(-len(t)%4)
print(json.loads(base64.urlsafe_b64decode(t))["uid"])' "$TOK")
ok "device auth, user=$UID_"

B1="probe-batch-$(date +%s%N)"
body="{$GF\"user_id\":\"$UID_\",\"kills\":3,\"map_id\":\"map_01\",\"batch_id\":\"$B1\"}"

echo "== F01 client session must be rejected"
c=$(call reward_kills "Authorization: Bearer $TOK" "$body")
[ "$c" = 403 ] && grep -q 'server-only' "$OUT" && ok "reward_kills via session -> 403 server-only" || ko "reward_kills via session -> $c $(cat "$OUT")"
c=$(call reward_kill "Authorization: Bearer $TOK" "{\"user_id\":\"$UID_\",\"map_id\":\"map_01\"}")
[ "$c" = 403 ] && ok "reward_kill via session -> 403" || ko "reward_kill via session -> $c $(cat "$OUT")"
c=$(call submit_kill "Authorization: Bearer $TOK" "{\"user_id\":\"$UID_\"}")
[ "$c" = 403 ] && ok "submit_kill via session -> 403" || ko "submit_kill via session -> $c $(cat "$OUT")"

echo "== F06 server grant, replay, wallet"
w0=$(wallet)
c=$(call_hk reward_kills "$body"); r1=$(cat "$OUT"); echo "     grant: $c $r1"
st=$(echo "$r1" | j "['status']"); rp=$(echo "$r1" | j "['replayed']"); g1=$(echo "$r1" | j "['gold']")
[ "$c" = 200 ] && [ "$st" = granted ] && [ "$rp" = False ] && ok "first grant status=granted replayed=false gold=$g1" || ko "first grant: $c $r1"
w1=$(wallet); echo "     wallet before=$w0 after=$w1"
c=$(call_hk reward_kills "$body"); r2=$(cat "$OUT"); echo "     replay: $c $r2"
rp=$(echo "$r2" | j "['replayed']"); g2=$(echo "$r2" | j "['gold']")
[ "$c" = 200 ] && [ "$rp" = True ] && [ "$g2" = "$g1" ] && ok "replay same batch_id -> replayed=true gold=$g2" || ko "replay: $c $r2"
w2=$(wallet)
[ "$w1" = "$w2" ] && ok "wallet unchanged by replay ($w2)" || ko "wallet moved on replay: $w1 -> $w2"
c=$(call_hk reward_kills "{$GF\"user_id\":\"$UID_\",\"kills\":1001,\"map_id\":\"map_01\",\"batch_id\":\"$B1-big\"}")
[ "$c" != 200 ] && grep -q '"code":11' "$OUT" && ok "kills=1001 rejected with code 11 ($c)" || ko "kills=1001: $c $(cat "$OUT")"
c=$(call_hk reward_kills "{$GF\"user_id\":\"$UID_\",\"kills\":1,\"map_id\":\"map_01\"}")
[ "$c" != 200 ] && ok "missing batch_id rejected ($c)" || ko "missing batch_id accepted: $(cat "$OUT")"

echo "== F02 leaderboard authoritative"
c=$(curl -s -o "$OUT" -w '%{http_code}' -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' \
  -X POST "$N/v2/leaderboard/${PG:+$PG.}kills_alltime" -d '{"score":"999"}')
[ "$c" != 200 ] && ok "client record write rejected ($c $(head -c 80 "$OUT"))" || ko "client wrote leaderboard directly: $(cat "$OUT")"
c=$(curl -s -o "$OUT" -w '%{http_code}' -H "Authorization: Bearer $TOK" "$N/v2/leaderboard/${PG:+$PG.}kills_alltime?owner_ids=$UID_")
sc=$(j "['owner_records'][0]['score']" < "$OUT")
[ "$sc" = 3 ] && ok "server-side score for probe user = 3" || ko "score = $sc ($c $(head -c 120 "$OUT"))"

# ---------------------------------------------------------------------------
# Economy v1 (ADR-34). Every http_key call carries $GF (game_id for PROBE_GAME).
# ---------------------------------------------------------------------------

echo "== E0 new server-only economy RPCs reject a client session"
for rpc in admin_catalog_publish economy_apply admin_wallet_adjust admin_deliver \
           delivery_list_pending delivery_ack admin_ledger_list admin_purchase_list; do
  c=$(call "$rpc" "Authorization: Bearer $TOK" "{\"user_id\":\"$UID_\"}")
  [ "$c" = 403 ] && has 'server-only' && ok "$rpc via session -> 403 server-only" || ko "$rpc via session -> $c $(cat "$OUT")"
done

echo "== E1 catalog"
c=$(call catalog_get "Authorization: Bearer $TOK" "{}")
[ "$c" = 200 ] && grep -q '"version"' "$OUT" && ok "catalog_get via session -> 200" || ko "catalog_get via session -> $c $(cat "$OUT")"
# catalog_cur: refresh $TMP/cat.json (server view, full catalog) and CV / CH.
catalog_cur(){
  c=$(call_hk catalog_get "{$GF\"version\":0}"); cp "$OUT" "$TMP/cat.json"
  CV=$(j "['version']" < "$TMP/cat.json"); CH=$(j ".get('hash','')" < "$TMP/cat.json")
}
catalog_cur
[ "$c" = 200 ] && ok "catalog_get via http_key -> version=$CV" || { ko "catalog_get via http_key -> $c $(cat "$TMP/cat.json")"; CV=0; CH=""; }
# base_catalog: the current catalog, or the built-in default (ADR-34) when nothing is published.
base_catalog(){ py 'import sys,json
d=json.load(open(sys.argv[1]))
c=d.get("catalog") or {"schema":"cuvara.economy-catalog/1","default_locale":"en",
  "currencies":[{"id":"gold","name":{"en":"Gold"},"holder":"account","kind":"soft","cap":0}],
  "items":[],"reward_tables":[{"id":"default","mob_types":["*"],"entries":[{"resource_id":"gold","delta":10}]}],
  "loot_tables":[],"vendors":[],"offers":[],"bundles":[]}
print(json.dumps(c))' "$TMP/cat.json"; }
# publish_req CATALOG_JSON EXPECTED_VERSION DRY_RUN -> admin_catalog_publish payload
publish_req(){ py 'import sys,json
r={"expected_version":int(sys.argv[2]),"actor":"probe@ops","reason":"probe-economy.sh","dry_run":sys.argv[3]=="true","catalog":json.loads(sys.argv[1])}
if sys.argv[4]: r["game_id"]=sys.argv[4]
print(json.dumps(r))' "$1" "$2" "$3" "$PG"; }

bad=$(base_catalog | py 'import sys,json
c=json.load(sys.stdin)
c.setdefault("offers",[]).append({"id":"probe_bad_offer","name":{"en":"x"},"cost":[{"resource_id":"gold","delta":1}],"give":[{"resource_id":"probe_missing","delta":1}],"level_requirement":0})
print(json.dumps(c))')
c=$(call_hk admin_catalog_publish "$(publish_req "$bad" "$CV" true)")
[ "$c" != 200 ] && has 'unresolved_reference' && ok "publish dry run with an unresolved reference -> unresolved_reference ($c)" || ko "unresolved reference: $c $(cat "$OUT")"
c=$(call_hk admin_catalog_publish "$(publish_req "$(base_catalog)" "$((CV+7))" true)")
[ "$c" != 200 ] && has 'catalog_version_conflict' && ok "publish dry run with a stale expected_version -> catalog_version_conflict ($c)" || ko "stale expected_version: $c $(cat "$OUT")"
if [ "$CV" != 0 ]; then
  # A valid document holding none of the published ids: every published id is "removed".
  removed='{"schema":"cuvara.economy-catalog/1","default_locale":"en","currencies":[{"id":"probe_only","name":{"en":"Probe"},"holder":"account","kind":"soft","cap":0}],"items":[],"reward_tables":[{"id":"default","mob_types":["*"],"entries":[{"resource_id":"probe_only","delta":1}]}],"loot_tables":[],"vendors":[],"offers":[],"bundles":[]}'
  c=$(call_hk admin_catalog_publish "$(publish_req "$removed" "$CV" true)")
  [ "$c" != 200 ] && has 'resource_removed' && ok "publish dry run removing a published currency -> resource_removed ($c)" || ko "resource_removed: $c $(cat "$OUT")"
  # Flip the holder of a currency the level curve does not name (keeps the document valid).
  flipped=$(base_catalog | py 'import sys,json
c=json.load(sys.stdin); lc=(c.get("level_curve") or {}).get("resource_id")
x=next(x for x in c["currencies"] if x["id"]!=lc)
x["holder"]="character" if x["holder"]=="account" else "account"
print(json.dumps(c))')
  c=$(call_hk admin_catalog_publish "$(publish_req "$flipped" "$CV" true)")
  [ "$c" != 200 ] && has 'holder_changed' && ok "publish dry run changing a currency holder -> holder_changed ($c)" || ko "holder_changed: $c $(cat "$OUT")"
else
  skip "resource_removed / holder_changed dry runs (nothing published yet)"
fi
if [ "${PROBE_PUBLISH:-}" = 1 ]; then
  merged=$(base_catalog | py 'import sys,json
c=json.load(sys.stdin)
cur={x["id"] for x in c["currencies"]}
if "probe_gem" not in cur: c["currencies"].append({"id":"probe_gem","name":{"en":"Probe Gem"},"holder":"account","kind":"premium","cap":0})
if "probe_token" not in cur: c["currencies"].append({"id":"probe_token","name":{"en":"Probe Token"},"holder":"character","kind":"soft","cap":0})
c["bundles"]=c.get("bundles") or []
if not any(b["id"]=="probe_gems" for b in c["bundles"]):
  c["bundles"].append({"id":"probe_gems","name":{"en":"Probe Gems"},"products":{"fake":"probe_gems"},"give":[{"resource_id":"probe_gem","delta":100},{"resource_id":"probe_token","delta":1}]})
print(json.dumps(c))')
  c=$(call_hk admin_catalog_publish "$(publish_req "$merged" "$CV" false)")
  nv=$(j "['version']" < "$OUT")
  [ "$c" = 200 ] && [ "$nv" = "$((CV+1))" ] && ok "admin_catalog_publish -> version $nv" || ko "publish: $c $(cat "$OUT")"
  catalog_cur
else
  skip "real publish (set PROBE_PUBLISH=1 on a throwaway stack)"
fi
if [ "$CV" != 0 ]; then
  c=$(call_hk catalog_get "{$GF\"if_hash\":\"$CH\"}")
  [ "$c" = 200 ] && [ "$(j ".get('not_modified')" < "$OUT")" = True ] && ok "catalog_get if_hash=current -> not_modified" || ko "if_hash poll: $c $(cat "$OUT")"
fi

echo "== E2 economy_apply"
OP1="probe.apply.$TS"
apply_body(){ echo "{$GF\"user_id\":\"$UID_\",\"operation_id\":\"$1\",\"reason\":\"probe grant\",\"catalog_version\":$CV,\"entries\":[{\"resource_id\":\"gold\",\"delta\":$2}]}"; }
g0=$(bal gold)
c=$(call_hk economy_apply "$(apply_body "$OP1" 25)"); r1=$(cat "$OUT"); echo "     apply: $c $r1"
[ "$c" = 200 ] && [ "$(echo "$r1" | j "['replayed']")" = False ] && [ "$(bal gold)" = "$((g0+25))" ] \
  && ok "economy_apply +25 gold -> applied, balance $((g0+25))" || ko "economy_apply: $c $r1 (gold $g0 -> $(bal gold))"
c=$(call_hk economy_apply "$(apply_body "$OP1" 25)")
[ "$c" = 200 ] && [ "$(j "['replayed']" < "$OUT")" = True ] && [ "$(bal gold)" = "$((g0+25))" ] \
  && ok "economy_apply replay -> replayed=true, wallet unchanged" || ko "economy_apply replay: $c $(cat "$OUT") (gold $(bal gold))"
c=$(call_hk economy_apply "$(apply_body "$OP1" 26)")
[ "$c" != 200 ] && has 'operation_id_reused' && ok "same operation_id, different entries -> operation_id_reused ($c)" || ko "operation id reuse: $c $(cat "$OUT")"
c=$(call_hk economy_apply "$(apply_body "$OP1-neg" -1000000000000)")
[ "$c" != 200 ] && has 'insufficient_balance' && [ "$(bal gold)" = "$((g0+25))" ] \
  && ok "negative result refused -> insufficient_balance, wallet unchanged ($c)" || ko "negative refusal: $c $(cat "$OUT")"

echo "== E3 admin_wallet_adjust + admin_ledger_list"
OP2="probe.adjust.$TS"
adj_body(){ echo "{$GF\"user_id\":\"$UID_\",\"operation_id\":\"$OP2\",$1\"reason\":\"probe adjust\",\"entries\":[{\"resource_id\":\"gold\",\"delta\":5}]}"; }
g1=$(bal gold)
c=$(call_hk admin_wallet_adjust "$(adj_body '"actor":"probe@ops",')")
[ "$c" = 200 ] && [ "$(j ".get('audit_key')" < "$OUT")" = "$OP2" ] && [ "$(bal gold)" = "$((g1+5))" ] \
  && ok "admin_wallet_adjust +5 gold -> audit_key=$OP2" || ko "admin_wallet_adjust: $c $(cat "$OUT")"
c=$(call_hk admin_wallet_adjust "$(adj_body '"actor":"probe@ops",')")
[ "$c" = 200 ] && [ "$(j "['replayed']" < "$OUT")" = True ] && [ "$(bal gold)" = "$((g1+5))" ] \
  && ok "admin_wallet_adjust replay -> replayed=true, wallet unchanged" || ko "adjust replay: $c $(cat "$OUT")"
c=$(call_hk admin_wallet_adjust "$(adj_body '')")
[ "$c" != 200 ] && has 'invalid_field' && ok "admin_wallet_adjust without actor -> invalid_field ($c)" || ko "missing actor: $c $(cat "$OUT")"
c=$(call_hk admin_ledger_list "{$GF\"user_id\":\"$UID_\",\"limit\":100}")
counts=$(py 'import sys,json
d=json.load(open(sys.argv[1])); it=d.get("items") or []
def n(op,actor=None): return sum(1 for i in it if (i.get("metadata") or {}).get("operation_id")==op and (actor is None or i["metadata"].get("actor")==actor))
print(n(sys.argv[2]), n(sys.argv[3],"probe@ops"))' "$OUT" "$OP1" "$OP2")
[ "$c" = 200 ] && [ "$counts" = "1 1" ] && ok "admin_ledger_list: apply and adjust each appear once (adjust with actor)" || ko "ledger list: $c counts=$counts $(head -c 300 "$OUT")"

echo "== E4 admin_deliver + delivery_list_pending + delivery_ack"
DEL="probe.deliver.$TS"
c=$(call_hk admin_deliver "{$GF\"user_id\":\"$UID_\",\"delivery_id\":\"$DEL-acct\",\"actor\":\"probe@ops\",\"reason\":\"probe\",\"entries\":[{\"resource_id\":\"gold\",\"delta\":1}]}")
[ "$c" != 200 ] && has 'wrong_holder' && ok "admin_deliver of an account currency -> wrong_holder ($c)" || ko "deliver gold: $c $(cat "$OUT")"
RES=$(py 'import sys,json
c=json.load(open(sys.argv[1])).get("catalog") or {}
ids=[x["id"] for x in c.get("currencies") or [] if x.get("holder")=="character" and not x.get("deprecated")]
ids+=[x["id"] for x in c.get("items") or [] if not x.get("deprecated")]
print(ids[0] if ids else "")' "$TMP/cat.json")
if [ -n "$RES" ]; then
  c=$(call character_create "Authorization: Bearer $TOK" "{\"name\":\"Probe$RANDOM\"}")
  CID=$(j "['character']['id']" < "$OUT")
  [ "$c" = 200 ] && ok "probe character $CID" || ko "character_create: $c $(cat "$OUT")"
  dl_body="{$GF\"user_id\":\"$UID_\",\"character_id\":\"$CID\",\"delivery_id\":\"$DEL\",\"actor\":\"probe@ops\",\"reason\":\"probe\",\"entries\":[{\"resource_id\":\"$RES\",\"delta\":1}]}"
  c=$(call_hk admin_deliver "$dl_body")
  [ "$c" = 200 ] && [ "$(j "['delivery']['state']" < "$OUT")" = pending ] && ok "admin_deliver 1 $RES -> pending" || ko "admin_deliver: $c $(cat "$OUT")"
  c=$(call_hk admin_deliver "$dl_body")
  [ "$c" = 200 ] && [ "$(j "['replayed']" < "$OUT")" = True ] && ok "admin_deliver replay -> replayed=true" || ko "deliver replay: $c $(cat "$OUT")"
  pending(){ c=$(call_hk delivery_list_pending "{$GF\"user_id\":\"$UID_\",\"character_id\":\"$CID\",\"limit\":100}")
    py 'import sys,json; print(sum(1 for d in json.load(open(sys.argv[1])).get("deliveries") or [] if d["delivery_id"]==sys.argv[2]))' "$OUT" "$DEL"; }
  n=$(pending)
  [ "$c" = 200 ] && [ "$n" = 1 ] && ok "delivery_list_pending lists it once" || ko "list pending: $c n=$n $(cat "$OUT")"
  ack_body="{$GF\"user_id\":\"$UID_\",\"delivery_id\":\"$DEL\",\"character_id\":\"$CID\"}"
  c=$(call_hk delivery_ack "$ack_body")
  [ "$c" = 200 ] && [ "$(j "['delivery']['state']" < "$OUT")" = acked ] && ok "delivery_ack -> acked" || ko "delivery_ack: $c $(cat "$OUT")"
  c=$(call_hk delivery_ack "$ack_body")
  [ "$c" = 200 ] && [ "$(j "['replayed']" < "$OUT")" = True ] && ok "delivery_ack replay -> replayed=true" || ko "ack replay: $c $(cat "$OUT")"
  n=$(pending)
  [ "$n" = 0 ] && ok "acked delivery no longer pending" || ko "still pending after ack: n=$n"
else
  skip "delivery round trip (no character-held resource in the catalog; PROBE_PUBLISH=1 adds probe_token)"
fi

echo "== E5 reward_kills v2"
B2="probe-batch-v2-$TS"
v2body="{$GF\"user_id\":\"$UID_\",\"kills_by_type\":{\"probe_mob\":2},\"catalog_version\":$CV,\"map_id\":\"map_01\",\"batch_id\":\"$B2\"}"
# Expected gold: the table listing probe_mob, else "*", else the built-in 10 per kill, times 2.
want=$(py 'import sys,json
c=json.load(open(sys.argv[1])).get("catalog")
if not c: print(20); raise SystemExit
ts=c.get("reward_tables") or []
t=next((t for t in ts if "probe_mob" in t["mob_types"]),None) or next((t for t in ts if "*" in t["mob_types"]),None)
print(20 if t is None else 2*sum(e["delta"] for e in t["entries"] if e["resource_id"]=="gold"))' "$TMP/cat.json")
g2=$(bal gold)
c=$(call_hk reward_kills "$v2body"); r=$(cat "$OUT"); echo "     v2 grant: $c $r"
[ "$c" = 200 ] && [ "$(echo "$r" | j "['status']")" = granted ] && [ "$(echo "$r" | j "['gold']")" = "$want" ] \
  && [ "$(bal gold)" = "$((g2+want))" ] && ok "reward_kills v2 {probe_mob:2} -> gold=$want (catalog v$CV)" || ko "reward v2: $c $r (want $want)"
c=$(call_hk reward_kills "$v2body")
[ "$c" = 200 ] && [ "$(j "['replayed']" < "$OUT")" = True ] && [ "$(bal gold)" = "$((g2+want))" ] \
  && ok "reward_kills v2 replay -> replayed=true, wallet unchanged" || ko "reward v2 replay: $c $(cat "$OUT")"
c=$(call_hk reward_kills "{$GF\"user_id\":\"$UID_\",\"kills\":1,\"kills_by_type\":{\"probe_mob\":1},\"map_id\":\"map_01\",\"batch_id\":\"$B2-amb\"}")
[ "$c" != 200 ] && has 'ambiguous_kills' && ok "kills + kills_by_type -> ambiguous_kills ($c)" || ko "ambiguous kills: $c $(cat "$OUT")"

echo "== E6 purchase_validate (fake store)"
c=$(call_hk purchase_validate "{$GF\"store\":\"fake\",\"receipt\":\"x\"}")
[ "$c" != 200 ] && has 'session_required' && ok "purchase_validate via http_key -> session_required ($c)" || ko "purchase via http_key: $c $(cat "$OUT")"
PID=$(py 'import sys,json
c=json.load(open(sys.argv[1])).get("catalog") or {}
print(next((b["products"]["fake"] for b in c.get("bundles") or [] if (b.get("products") or {}).get("fake")),"probe_gems"))' "$TMP/cat.json")
TX="probe-tx-$TS"
pbody=$(py 'import sys,json
r={"store":"fake","receipt":json.dumps({"transaction_id":sys.argv[1],"product_id":sys.argv[2]})}
print(json.dumps(r))' "$TX" "$PID")
c=$(call purchase_validate "Authorization: Bearer $TOK" "$pbody"); r=$(cat "$OUT"); echo "     purchase: $c $r"
if [ "$c" != 200 ] && has 'fake_purchases_disabled'; then
  skip "fake purchase round trip (ECONOMY_FAKE_PURCHASES is not true on this stack; dev only)"
elif [ "$c" != 200 ] && has 'unknown_product'; then
  skip "fake purchase round trip (no catalog bundle sells fake product $PID; PROBE_PUBLISH=1 adds one)"
else
  [ "$c" = 200 ] && [ "$(echo "$r" | j "['replayed']")" = False ] && ok "purchase_validate fake $TX -> granted" || ko "purchase: $c $r"
  w1=$(wallet)
  c=$(call purchase_validate "Authorization: Bearer $TOK" "$pbody")
  [ "$c" = 200 ] && [ "$(j "['replayed']" < "$OUT")" = True ] && [ "$(wallet)" = "$w1" ] \
    && ok "purchase_validate replay -> replayed=true, wallet unchanged" || ko "purchase replay: $c $(cat "$OUT")"
  found=0; cur=""
  for _ in $(seq 1 20); do
    c=$(call_hk admin_purchase_list "{$GF\"user_id\":\"$UID_\",\"limit\":100,\"cursor\":\"$cur\"}")
    found=$(py 'import sys,json; print(sum(1 for p in json.load(open(sys.argv[1])).get("purchases") or [] if p["transaction_id"]==sys.argv[2]))' "$OUT" "$TX")
    cur=$(j ".get('cursor','')" < "$OUT")
    [ "$found" != 0 ] || [ -z "$cur" ] && break
  done
  [ "$found" = 1 ] && ok "admin_purchase_list holds the purchase once" || ko "purchase list: found=$found $(head -c 300 "$OUT")"
fi

echo "== E7 storage before-hooks"
st_write(){ curl -s -o "$OUT" -w '%{http_code}' -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' \
  -X PUT "$N/v2/storage" -d "{\"objects\":[{\"collection\":\"$1\",\"key\":\"probe\",\"value\":\"{}\"}]}"; }
for col in economy_receipts economy_catalog admin_audit deliveries purchases economy_state reward_receipts probegame.economy_receipts; do
  c=$(st_write "$col")
  [ "$c" = 403 ] && has 'system_collection' && ok "client write to $col -> 403 system_collection" || ko "client write to $col -> $c $(cat "$OUT")"
done
c=$(curl -s -o "$OUT" -w '%{http_code}' -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' \
  -X PUT "$N/v2/storage/delete" -d '{"object_ids":[{"collection":"economy_receipts","key":"probe"}]}')
[ "$c" = 403 ] && has 'system_collection' && ok "client delete in economy_receipts -> 403 system_collection" || ko "client delete -> $c $(cat "$OUT")"
c=$(st_write probe_scratch)
[ "$c" = 200 ] && ok "client write to a non-system collection still allowed" || ko "probe_scratch write -> $c $(cat "$OUT")"

if [ -n "${NAKAMA_CONTAINER:-}" ] && command -v docker >/dev/null 2>&1; then
  echo "== nakama startup path ($NAKAMA_CONTAINER)"
  docker logs "$NAKAMA_CONTAINER" 2>&1 | grep -iE 'leaderboard|LEADERBOARD_MIGRATE|recreate|authoritative' | tail -4 | cut -c1-160
fi

echo; echo "probe: $pass passed, $fail failed, $skipped skipped"
[ "$fail" -eq 0 ]
