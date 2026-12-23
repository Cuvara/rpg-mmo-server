#!/usr/bin/env python3
"""Audit the real, merged tenant Compose model without printing secret values."""
import json
import os
import sys


def main():
    with open(sys.argv[1], encoding="utf-8") as stream:
        services = json.load(stream)["services"]
    values = [line.split("=", 1)[1] for line in os.environ["TENANT_AUDIT_SECRETS"].splitlines() if "=" in line]
    def strings(value):
        if isinstance(value, str):
            yield value
        elif isinstance(value, dict):
            for item in value.values():
                yield from strings(item)
        elif isinstance(value, list):
            for item in value:
                yield from strings(item)

    for name, service in services.items():
        for field in ("environment", "command", "entrypoint", "healthcheck"):
            assert not any(value and value in item for item in strings(service.get(field)) for value in values), (name, field, "secret value found")
    expected = {
        "postgres": {"POSTGRES_PASSWORD"},
        "postgres-game": {"POSTGRES_GAME_PASSWORD"},
        "postgres-game-roles": {"POSTGRES_GAME_PASSWORD", "POSTGRES_GAME_APP_PASSWORD"},
        "nakama": {"POSTGRES_PASSWORD", "JWT_SECRET", "NAKAMA_CONSOLE_PASSWORD", "NAKAMA_SERVER_KEY", "NAKAMA_HTTP_KEY",
                   "REDIS_PASSWORD", "ANALYTICS_PLAYER_KEY"},
        "redis": {"REDIS_PASSWORD"},
        "gateway": {"JWT_SECRET", "JOIN_TOKEN_SECRET", "REDIS_PASSWORD"},
        "gameserver-dotnet": {"JOIN_TOKEN_SECRET", "REDIS_PASSWORD", "NAKAMA_HTTP_KEY", "TRANSPORT_KEY", "GAME_DB_URL",
                              "ANALYTICS_PLAYER_KEY"},
        "minio": {"MINIO_ROOT_USER", "MINIO_ROOT_PASSWORD"},
        "minio-buckets": {"MINIO_ROOT_USER", "MINIO_ROOT_PASSWORD", "MINIO_UPLOAD_ACCESS_KEY", "MINIO_UPLOAD_SECRET_KEY"},
        "lgtm": {"GRAFANA_ADMIN_PASSWORD"},
        "redis-exporter": {"REDIS_EXPORTER_PASSWORDS"},
        "postgres-exporter-meta": {"POSTGRES_PASSWORD"},
        "postgres-exporter-game": {"POSTGRES_GAME_PASSWORD"},
    }
    # The second map server exists only in tenants provisioned with map_02.
    if "gameserver-dotnet-map02" in services:
        expected["gameserver-dotnet-map02"] = set(expected["gameserver-dotnet"])
    secret_names = {line.split("=", 1)[0] for line in os.environ["TENANT_AUDIT_SECRETS"].splitlines() if "=" in line}
    secret_names |= {"PGPASSWORD", "GAMESTATE_ROLE_PASSWORD", "DATA_SOURCE_PASS", "GF_SECURITY_ADMIN_PASSWORD"}
    root = os.environ["TENANT_RUNTIME_SECRETS_DIR"]
    for name, keys in expected.items():
        service = services[name]
        assert not secret_names.intersection(service.get("environment", {})), (name, "plaintext environment key")
        mounts = [mount for mount in service.get("volumes", []) if mount["target"].startswith("/run/tenant-secrets/")]
        assert {mount["target"].rsplit("/", 1)[-1] for mount in mounts} == keys, (name, "unexpected key access")
        assert len(mounts) == len(keys), (name, "duplicate secret mount")
        for mount in mounts:
            key = mount["target"].rsplit("/", 1)[-1]
            assert mount["type"] == "bind" and mount["read_only"], (name, "writable secret mount")
            assert mount["bind"]["create_host_path"] is False, (name, "unsafe missing source")
            assert mount["source"] == root + "/" + key, (name, "secret source outside tmpfs")
    print(f"audited {len(services)} services: 0 secret values; {len(expected)} services have restricted file mounts")


if __name__ == "__main__":
    main()
