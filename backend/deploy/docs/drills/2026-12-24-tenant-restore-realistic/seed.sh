#!/usr/bin/env bash
# Drill-only: seed, measure or purge synthetic data in one throwaway tenant.
# Synthetic data only: every id is derived from md5('bkl-...'); no customer data.
# Run as root on the VM (docker access), from anywhere.
#   seed.sh seed <tenant> <first> <last> [chunk]   insert accounts first..last in chunks
#   seed.sh measure <tenant>                       database sizes and pg_dump -Fc byte counts
#   seed.sh purge <tenant>                         remove the seeded rows and return the space
# Seeding stops before a chunk when root free space is below SEED_MIN_FREE_KB
# (default 2.2 GB) and prints the last account written.
set -euo pipefail

mode=${1:?mode}; id=${2:?tenant id}
game=rpgt-$id-postgres-game meta=rpgt-$id-postgres
min_free_kb=${SEED_MIN_FREE_KB:-2306867}

psql_in() { # <container> [psql args...]; SQL on stdin; credentials stay inside the container
    local c=$1; shift
    docker exec -i "$c" sh -c 'exec psql -X -q -tA -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" "$@"' sh "$@"
}
free_kb() { df --output=avail -k / | tail -1 | tr -d ' '; }
now() { date -u +%FT%T.%3NZ; }

game_sql() {
cat <<'SQL'
BEGIN;
INSERT INTO player_states(user_id,map_id,x,y,hp,max_hp,updated_at)
SELECT md5('bkl-u'||a)::uuid::text, CASE WHEN a%2=0 THEN 'map_01' ELSE 'map_02' END,
       (a%1000)/10.0, (a%777)/7.0, 50+a%50, 100, timestamptz '2026-01-01 00:00:00+00' + a*interval '37 minutes'
FROM generate_series(:a0,:a1) a;
INSERT INTO character_state(character_id,user_id,map_id,x,y,z,yaw,hp,max_hp,level,xp,updated_at)
SELECT md5('bkl-c'||a||'-'||c)::uuid::text, md5('bkl-u'||a)::uuid::text,
       CASE WHEN (a+c)%2=0 THEN 'map_01' ELSE 'map_02' END,
       ((a*7+c)%1000)/10.0, ((a*3+c)%777)/7.0, 0, (a+c)%360, 50+(a+c)%150, 200, 1+(a+c)%60,
       ((a::bigint*131+c*17)%5000000), timestamptz '2026-01-01 00:00:00+00' + a*interval '37 minutes' + c*interval '1 minute'
FROM generate_series(:a0,:a1) a, generate_series(1,2) c;
INSERT INTO character_items(instance_id,character_id,item_id,quantity,container,slot,bag_index,granted_by,updated_at)
SELECT md5('bkl-i'||a||'-'||c||'-'||n)::uuid::text, md5('bkl-c'||a||'-'||c)::uuid::text,
       'item_'||lpad(((a*31+c*7+n*13)%400)::text,4,'0'), 1+(a+n)%20,
       CASE WHEN n<=4 THEN 'equipped' ELSE 'bag' END,
       CASE n WHEN 1 THEN 'head' WHEN 2 THEN 'chest' WHEN 3 THEN 'legs' WHEN 4 THEN 'weapon' END,
       CASE WHEN n>4 THEN n-5 END, md5('bkl-g'||a||'-'||c||'-'||n)::uuid::text,
       timestamptz '2026-01-01 00:00:00+00' + a*interval '37 minutes' + n*interval '13 seconds'
FROM generate_series(:a0,:a1) a, generate_series(1,2) c, generate_series(1,24) n;
INSERT INTO character_currencies(character_id,currency_id,amount,updated_at)
SELECT md5('bkl-c'||a||'-'||c)::uuid::text, cur, ((a::bigint*977+c*31+length(cur)*7)%10000000),
       timestamptz '2026-01-01 00:00:00+00' + a*interval '37 minutes'
FROM generate_series(:a0,:a1) a, generate_series(1,2) c, unnest(ARRAY['gold','gems','experience']) cur;
INSERT INTO item_grants(grant_id,character_id,kind,instance_id,applied_at)
SELECT md5('bkl-h'||a||'-'||c||'-'||n)::uuid::text, md5('bkl-c'||a||'-'||c)::uuid::text,
       CASE WHEN n%5=0 THEN 'consume' ELSE 'grant' END, md5('bkl-i'||a||'-'||c||'-'||((n-1)%24+1))::uuid::text,
       timestamptz '2026-01-01 00:00:00+00' + a*interval '37 minutes' + n*interval '3 hours'
FROM generate_series(:a0,:a1) a, generate_series(1,2) c, generate_series(1,60) n;
INSERT INTO character_changesets(operation_id,character_id,reason,catalog_version,entries,result,created_at)
SELECT md5('bkl-o'||a||'-'||c||'-'||n)::uuid::text, md5('bkl-c'||a||'-'||c)::uuid::text,
       (ARRAY['quest_reward','loot','shop_buy','craft','mail_claim'])[1+n%5], 3+n%4,
       jsonb_build_array(
         jsonb_build_object('item_id','item_'||lpad(((a+n)%400)::text,4,'0'),'delta',1+n%3,'instance_id',md5('bkl-i'||a||'-'||c||'-'||((n-1)%24+1))::uuid),
         jsonb_build_object('currency_id','gold','delta',(a*n)%5000-2500),
         jsonb_build_object('currency_id','experience','delta',10+(a+n)%990)),
       jsonb_build_object('applied',true,'balances',jsonb_build_object('gold',(a*n*7)%100000,'gems',(a+n)%500,'experience',(a::bigint*n*13)%5000000),
                          'items_after',1+n%24,'trace',md5('bkl-t'||a||'-'||c||'-'||n)),
       timestamptz '2026-01-01 00:00:00+00' + a*interval '37 minutes' + n*interval '5 hours'
FROM generate_series(:a0,:a1) a, generate_series(1,2) c, generate_series(1,30) n;
INSERT INTO economy_ops(operation_id,character_id,user_id,reason,catalog_version,changeset,state,first_side,attempts,last_error,compensated,lease_until,created_at,updated_at)
SELECT md5('bkl-e'||a||'-'||c||'-'||n)::uuid::text, md5('bkl-c'||a||'-'||c)::uuid::text, md5('bkl-u'||a)::uuid::text,
       (ARRAY['shop_buy','trade','repair','auction_fee','mail_send'])[1+n%5], 3+n%4,
       jsonb_build_object('account',jsonb_build_array(jsonb_build_object('currency_id','gems','delta',-(1+(a+n)%50))),
                          'character',jsonb_build_array(jsonb_build_object('item_id','item_'||lpad(((a*3+n)%400)::text,4,'0'),'delta',1),
                                                        jsonb_build_object('currency_id','gold','delta',-((a*n)%900))),
                          'idempotency_key',md5('bkl-k'||a||'-'||c||'-'||n)),
       'done', CASE WHEN n%2=0 THEN 'account' ELSE 'character' END, 1, NULL, false, NULL,
       timestamptz '2026-01-01 00:00:00+00' + a*interval '37 minutes' + n*interval '11 hours',
       timestamptz '2026-01-01 00:00:00+00' + a*interval '37 minutes' + n*interval '11 hours' + interval '2 seconds'
FROM generate_series(:a0,:a1) a, generate_series(1,2) c, generate_series(1,10) n;
COMMIT;
CHECKPOINT;
SQL
}

meta_sql() {
cat <<'SQL'
BEGIN;
INSERT INTO users(id,username,display_name,create_time,update_time)
SELECT md5('bkl-u'||a)::uuid, 'bkl_'||a, 'Player '||a,
       timestamptz '2026-01-01 00:00:00+00' + a*interval '37 minutes', timestamptz '2026-01-01 00:00:00+00' + a*interval '41 minutes'
FROM generate_series(:a0,:a1) a;
INSERT INTO storage(collection,key,user_id,value,version,read,write,create_time,update_time)
SELECT 'player', k, md5('bkl-u'||a)::uuid,
       jsonb_build_object('schema',1,'key',k,'level',1+a%60,'flags',jsonb_build_array(a%2=0,a%3=0,a%7=0),
         'entries',(SELECT jsonb_agg(jsonb_build_object('id',md5(a||'/'||k||'/'||i),'n',i,'t',(a::bigint*i*97)%100000))
                    FROM generate_series(1, 3+length(k)%5) i)),
       md5('bkl-v'||a||'-'||k), 1, 1,
       timestamptz '2026-01-01 00:00:00+00' + a*interval '37 minutes', timestamptz '2026-01-01 00:00:00+00' + a*interval '43 minutes'
FROM generate_series(:a0,:a1) a, unnest(ARRAY['profile','inventory','quests','settings','achievements','mail']) k;
COMMIT;
CHECKPOINT;
SQL
}

case $mode in
seed)
    first=${3:?first}; last=${4:?last}; chunk=${5:-500}
    a=$first
    while ((a <= last)); do
        b=$((a + chunk - 1)); ((b <= last)) || b=$last
        f=$(free_kb)
        if ((f < min_free_kb)); then
            echo "STOP free_kb=$f below $min_free_kb before accounts $a..$b; last_written=$((a - 1))"
            exit 3
        fi
        game_sql | psql_in "$game" -v a0="$a" -v a1="$b"
        meta_sql | psql_in "$meta" -v a0="$a" -v a1="$b"
        echo "chunk $a..$b done $(now) free_kb=$(free_kb)"
        a=$((b + 1))
    done
    echo "LAST_WRITE $(now) accounts=$first..$last"
    ;;
measure)
    for c in "$meta" "$game"; do
        size=$(echo 'SELECT pg_database_size(current_database());' | psql_in "$c")
        dump=$(docker exec "$c" sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' | wc -c)
        echo "$c db_bytes=$size dump_bytes=$dump"
    done
    echo "free_kb=$(free_kb)"
    ;;
purge)
    # The game-state tables held no row before the seed (section 1.1), so TRUNCATE
    # removes only seeded rows and returns their files at once.
    psql_in "$game" <<'SQL'
TRUNCATE character_items, character_currencies, character_state, item_grants, character_changesets, economy_ops, player_states;
CHECKPOINT;
SQL
    psql_in "$meta" <<'SQL'
DELETE FROM storage WHERE collection = 'player' AND user_id IN (SELECT id FROM users WHERE username LIKE 'bkl\_%');
DELETE FROM users WHERE username LIKE 'bkl\_%';
VACUUM FULL storage;
VACUUM FULL users;
CHECKPOINT;
SQL
    echo "purged $(now) free_kb=$(free_kb)"
    ;;
*) echo "unknown mode $mode" >&2; exit 2 ;;
esac
