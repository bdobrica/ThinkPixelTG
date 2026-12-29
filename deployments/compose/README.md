# Local Compose environment

From the repository root, start PostgreSQL with `make compose-up`. Add optional
services with `COMPOSE_PROFILES=cache,governance make compose-up`. Ports bind only
to loopback and can be overridden through a private `.env` copied from
`.env.example`; that file must not be committed.

The default passwords are deliberately local-only. Set replacements when the
host is shared. AG listens on `58081`, GR on `58082`, PostgreSQL on `55432`, and
Valkey on `56379` by default. The fakes validate bounded JSON and strict known
fields, echo contract correlation/digest fields, and return deterministic allow
semantics suitable only for local contract tests.

Stop services with `make compose-down`. Use `make compose-clean` to also delete
the project volumes and orphan containers; this destroys only the named
`thinkpixeltg-dev` local Compose data.

## Release candidate stack (`compose.rc.yaml`)

To run the published multi-arch RC image (`quay.io/bdobrica/thinkpixeltg:v0.1.0-rc.1`)
with PostgreSQL 18.6 and automatic schema migration:

```sh
TPTG_POSTGRES_PASSWORD="$(openssl rand -hex 16)" \
  docker compose -f deployments/compose/compose.rc.yaml up --detach --wait
```

Verify health and metrics on loopback (`http://127.0.0.1:8080/livez`,
`/readyz`, `/metrics`), and stop with:

```sh
docker compose -f deployments/compose/compose.rc.yaml down --volumes
```
