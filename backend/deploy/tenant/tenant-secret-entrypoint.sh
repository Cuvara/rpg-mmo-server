#!/bin/sh
# Runtime-only secret loader for tenant shell images. Compose supplies only the
# wrapper mode and file paths; secret bytes are read after the container starts.
set +x
set -eu

secret() {
    name=$1
    file=${TENANT_SECRET_DIR:?}/$name
    [ -f "$file" ] && [ ! -L "$file" ] && [ -r "$file" ] || {
        echo "tenant: missing runtime secret file: $name" >&2
        exit 1
    }
    value=$(cat -- "$file") || exit 1
    [ -n "$value" ] || {
        echo "tenant: empty runtime secret file: $name" >&2
        exit 1
    }
    printf '%s' "$value"
}

# Like secret, but empty content is a defined state (feature disabled) and
# returns an empty string. The file itself must still exist: the host always
# publishes it, so a missing file is a broken runtime directory.
optional_secret() {
    name=$1
    file=${TENANT_SECRET_DIR:?}/$name
    [ -f "$file" ] && [ ! -L "$file" ] && [ -r "$file" ] || {
        echo "tenant: missing runtime secret file: $name" >&2
        exit 1
    }
    value=$(cat -- "$file") || exit 1
    printf '%s' "$value"
}

# True only when the secret file is not mounted at all: no file, no directory and
# no symlink (a dangling symlink is not absent). A file that exists but is a
# symlink, unreadable or not a regular file is NOT absent and still fails closed
# in secret / optional_secret.
secret_absent() {
    file=${TENANT_SECRET_DIR:?}/$1
    [ ! -e "$file" ] && [ ! -L "$file" ]
}

# Analytics-only secrets (REDIS_PASSWORD and ANALYTICS_PLAYER_KEY for nakama,
# ANALYTICS_PLAYER_KEY for gameserver-dotnet) were added to the tenant mounts
# after some tenant containers were created. Such a container keeps its old
# mounts across a plain stop/start or a restart-policy restart while this
# bind-mounted entrypoint is already new. Tolerate only that case: warn once on
# stderr, naming the key and never a value, and let the caller run with
# analytics disabled. Every other secret stays fail-closed.
warn_old_mount() {
    echo "tenant: WARNING: runtime secret file not mounted: $1 (container predates the analytics mounts); analytics disabled; recreate with: tenant.sh start <id> --apply" >&2
}

case ${TENANT_SECRET_WRAPPER:-} in
nakama)
    # Offline-test seam only: lets the wrapper run against a fake binary. Compose
    # never sets it, and the container environment is trusted (no behaviour change).
    nakama_bin=${TENANT_NAKAMA_BIN:-/nakama/nakama}
    db_password=$(secret POSTGRES_PASSWORD)
    jwt_secret=$(secret JWT_SECRET)
    JWT_SECRET=$jwt_secret
    export JWT_SECRET
    console_password=$(secret NAKAMA_CONSOLE_PASSWORD)
    server_key=$(secret NAKAMA_SERVER_KEY)
    http_key=$(secret NAKAMA_HTTP_KEY)
    [ -n "${POSTGRES_USER:-}" ] || POSTGRES_USER=nakama
    [ -n "${POSTGRES_DB:-}" ] || POSTGRES_DB=nakama
    "$nakama_bin" migrate up \
        --database.address "$POSTGRES_USER:$db_password@postgres:5432/$POSTGRES_DB"
    set --
    if [ -n "${NAKAMA_TLS_CERT:-}" ] || [ -n "${NAKAMA_TLS_KEY:-}" ]; then
        if [ -z "${NAKAMA_TLS_CERT:-}" ] || [ -z "${NAKAMA_TLS_KEY:-}" ]; then
            echo 'NAKAMA_TLS_CERT and NAKAMA_TLS_KEY must be set together or not at all' >&2
            exit 1
        fi
        set -- --socket.ssl_certificate "$NAKAMA_TLS_CERT" \
            --socket.ssl_private_key "$NAKAMA_TLS_KEY"
        # Same line as the docker-compose.yml nakama entrypoint: one operator
        # check (grep "TLS ON") serves both stack kinds.
        echo "nakama: TLS ON for :7350 (console :7351 and metrics :9100 stay PLAINTEXT — ADR-24)"
    fi
    # Matchmaking knobs (ADR-37 decision 5): appended only when non-empty.
    # Mirrors docker-compose.yml so the tenant drift check holds.
    # UNVERIFIED on a running Nakama 3.40.0: whether a --runtime.env value
    # containing commas (the MATCHMAKING_CONTENT JSON) survives flag parsing.
    if [ -n "${MATCHMAKING_CONTENT:-}" ]; then
        set -- "$@" --runtime.env "MATCHMAKING_CONTENT=$MATCHMAKING_CONTENT"
    fi
    if [ -n "${MATCHMAKING_TICKET_TTL:-}" ]; then
        set -- "$@" --runtime.env "MATCHMAKING_TICKET_TTL=$MATCHMAKING_TICKET_TTL"
    fi
    if [ -n "${NAKAMA_MATCHMAKER_INTERVAL_SEC:-}" ]; then
        set -- "$@" --matchmaker.interval_sec "$NAKAMA_MATCHMAKER_INTERVAL_SEC"
    fi
    if [ -n "${NAKAMA_MATCHMAKER_MAX_INTERVALS:-}" ]; then
        set -- "$@" --matchmaker.max_intervals "$NAKAMA_MATCHMAKER_MAX_INTERVALS"
    fi
    # Analytics export (ADR 0004): runtime env only, same order as
    # docker-compose.yml. The password and the player key come from the
    # runtime secret files; the key is never echoed.
    # A container created before these two files were mounted runs with the
    # whole analytics export off: no half-configured Redis export starts.
    analytics_mounted=1
    for name in REDIS_PASSWORD ANALYTICS_PLAYER_KEY; do
        if secret_absent "$name"; then
            warn_old_mount "$name"
            analytics_mounted=0
        fi
    done
    if [ "$analytics_mounted" = 1 ]; then
        redis_password=$(secret REDIS_PASSWORD)
        analytics_player_key=$(optional_secret ANALYTICS_PLAYER_KEY)
        if [ -n "${REDIS_ADDR:-}" ]; then
            set -- "$@" --runtime.env "REDIS_ADDR=$REDIS_ADDR"
        fi
        if [ -n "$redis_password" ]; then
            set -- "$@" --runtime.env "REDIS_PASSWORD=$redis_password"
        fi
        if [ -n "$analytics_player_key" ]; then
            set -- "$@" --runtime.env "ANALYTICS_PLAYER_KEY=$analytics_player_key"
        fi
        if [ -n "${ANALYTICS_STREAM_MAXLEN:-}" ]; then
            set -- "$@" --runtime.env "ANALYTICS_STREAM_MAXLEN=$ANALYTICS_STREAM_MAXLEN"
        fi
    fi
    exec "$nakama_bin" "$@" \
        --name rpg-nakama-local \
        --database.address "$POSTGRES_USER:$db_password@postgres:5432/$POSTGRES_DB" \
        --logger.level DEBUG \
        --session.token_expiry_sec 7200 \
        --session.encryption_key "$jwt_secret" \
        --session.refresh_encryption_key "$jwt_secret-refresh" \
        --runtime.path /nakama/data/modules \
        --console.username "${NAKAMA_CONSOLE_USER:-admin}" \
        --console.password "$console_password" \
        --socket.server_key "$server_key" \
        --runtime.http_key "$http_key" \
        --metrics.prometheus_port 9100
    ;;
redis)
    password=$(secret REDIS_PASSWORD)
    set -- redis-server --appendonly yes --appendfsync everysec --save 60 1000 \
        --maxmemory-policy noeviction --maxmemory 128mb
    [ -z "$password" ] || set -- "$@" --requirepass "$password"
    exec "$@"
    ;;
postgres-game-roles)
    PGPASSWORD=$(secret POSTGRES_GAME_PASSWORD)
    GAMESTATE_ROLE_PASSWORD=$(secret POSTGRES_GAME_APP_PASSWORD)
    export PGPASSWORD GAMESTATE_ROLE_PASSWORD
    tr -d '\r' < /mnt/provision-default-role.sh > /tmp/provision-default-role.sh
    exec bash /tmp/provision-default-role.sh
    ;;
gameserver-dotnet)
    JOIN_TOKEN_SECRET=$(secret JOIN_TOKEN_SECRET)
    REDIS_PASSWORD=$(secret REDIS_PASSWORD)
    NAKAMA_HTTP_KEY=$(secret NAKAMA_HTTP_KEY)
    TRANSPORT_KEY=$(secret TRANSPORT_KEY)
    GAME_DB_URL=$(secret GAME_DB_URL)
    export JOIN_TOKEN_SECRET REDIS_PASSWORD NAKAMA_HTTP_KEY TRANSPORT_KEY GAME_DB_URL
    # Analytics pseudonym key (ADR 0004): empty file = analytics disabled, so
    # the variable is exported only when non-empty. Never echoed.
    # A container created before the mount existed has no file: warn, disable.
    if secret_absent ANALYTICS_PLAYER_KEY; then
        warn_old_mount ANALYTICS_PLAYER_KEY
        ANALYTICS_PLAYER_KEY=
    else
        ANALYTICS_PLAYER_KEY=$(optional_secret ANALYTICS_PLAYER_KEY)
    fi
    if [ -n "$ANALYTICS_PLAYER_KEY" ]; then
        export ANALYTICS_PLAYER_KEY
    else
        unset ANALYTICS_PLAYER_KEY
    fi
    exec ./GameServer "$@"
    ;;
lgtm)
    GF_SECURITY_ADMIN_PASSWORD=$(secret GRAFANA_ADMIN_PASSWORD)
    export GF_SECURITY_ADMIN_PASSWORD
    exec /otel-lgtm/run-all.sh "$@"
    ;;
minio-buckets)
    root_user=$(secret MINIO_ROOT_USER)
    root_password=$(secret MINIO_ROOT_PASSWORD)
    upload_user=$(secret MINIO_UPLOAD_ACCESS_KEY)
    upload_password=$(secret MINIO_UPLOAD_SECRET_KEY)
    # mc persists its alias credentials; keep its entire config in container tmpfs.
    MC_CONFIG_DIR=/tmp/tenant-mc
    export MC_CONFIG_DIR
    umask 077
    mc alias set local http://minio:9000 "$root_user" "$root_password" >/dev/null 2>&1 || {
        echo 'tenant: MinIO alias setup failed' >&2; exit 1;
    }
    mc mb --ignore-existing "local/$MINIO_BUCKET"
    printf '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":["*"]},"Action":["s3:GetObject"],"Resource":["arn:aws:s3:::%s/assets/*","arn:aws:s3:::%s/content/*"]}]}\n' "$MINIO_BUCKET" "$MINIO_BUCKET" > /tmp/public-read.json
    mc anonymous set-json /tmp/public-read.json "local/$MINIO_BUCKET"
    printf '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":["s3:PutObject","s3:GetObject","s3:DeleteObject"],"Resource":["arn:aws:s3:::%s/assets/*","arn:aws:s3:::%s/content/*"]},{"Effect":"Allow","Action":["s3:ListBucket"],"Resource":["arn:aws:s3:::%s"]}]}\n' "$MINIO_BUCKET" "$MINIO_BUCKET" "$MINIO_BUCKET" > /tmp/upload.json
    mc admin policy create local rpg-assets-upload /tmp/upload.json
    mc admin user add local "$upload_user" "$upload_password" >/dev/null 2>&1 || {
        echo 'tenant: MinIO uploader setup failed' >&2; exit 1;
    }
    mc admin policy attach local rpg-assets-upload --user "$upload_user" >/dev/null 2>&1 ||
        mc admin user info local "$upload_user" 2>/dev/null | grep -q rpg-assets-upload
    ;;
*)
    echo 'tenant: unknown runtime secret wrapper' >&2
    exit 2
    ;;
esac
