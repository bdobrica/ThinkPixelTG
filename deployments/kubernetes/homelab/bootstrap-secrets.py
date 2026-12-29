"""Generate first-install Secrets. Pipe stdout directly to kubectl create."""

import json
import secrets


def secret(name, values):
    return {
        "apiVersion": "v1",
        "kind": "Secret",
        "metadata": {"name": name, "namespace": "thinkpixel-tg"},
        "stringData": values,
    }


def database_url(role, password):
    return f"postgresql://{role}:{password}@postgres:5432/thinkpixeltg?sslmode=disable"


def main():
    migration_password = secrets.token_hex(32)
    runtime_password = secrets.token_hex(32)
    items = [
        secret("postgres-bootstrap", {
            "admin-password": secrets.token_hex(32),
            "migration-password": migration_password,
            "runtime-password": runtime_password,
        }),
        secret("tg-migration-db", {"url": database_url("tg_migrator", migration_password)}),
        secret("tg-runtime-db", {"url": database_url("tg_runtime", runtime_password)}),
    ]
    print(json.dumps({"apiVersion": "v1", "kind": "List", "items": items}))


if __name__ == "__main__":
    main()
