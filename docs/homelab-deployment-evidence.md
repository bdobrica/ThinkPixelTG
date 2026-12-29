# TG homelab deployment evidence

Verified 2026-12-29 on ARM64 k3s in the `thinkpixel-tg` namespace. The installed
image was built from `852e74324e712337e348f2f9fe2d926e5a37af70` and the cluster
pulled it from Quay.

```text
quay.io/bdobrica/thinkpixeltg@sha256:5a1bcd22cef2dbb345b4cd07aecf51d9aa049de0b96e9717c11564c265de07c5
```

- PostgreSQL 18.6 became Ready with a bound 1 GiB `local-path` claim. The
  digest-pinned migration Job installed all six embedded versions. Early jobs
  failed to establish a PostgreSQL connection. The successful image waits for
  a database ping before applying any migrations.
- The TG Deployment rolled out with one Ready replica and a private ClusterIP
  endpoint. Through an operator port forward, `/livez` and `/readyz` returned
  HTTP 200, and `/metrics` exposed the live PostgreSQL pool gauge. PostgreSQL
  confirmed the runtime role lacks schema creation and migration table update
  privileges.
- A disposable pod outside the PostgreSQL client selectors received no response
  when it probed the PostgreSQL pod on TCP port 5432.
- The catalog preparation Job published and enabled the reviewed `1.0.0`
  versions of `github.pull.get` and `github.pull.comment` for the demo tenant.
  The operator Run Pod served MCP over its private socket on an active AG Run.
  Codex discovered both tools and called both through the compiled bridge over
  an authenticated operator session. AG Seam B returned an allow for the read
  and a deny for the comment over mTLS. TG persisted both decisions. Codex
  received `credential_unavailable` for the read and `authorization_denied`
  for the comment on the final pass. Initial calls failed closed while AG or
  TG could not complete authorization in time.
- The cluster smoke stopped at the credential boundary. A scratch-repository
  credential was absent. The [local canary](phase-9-evidence.md) covers the
  provider-confirmed read and comment. The cluster smoke used an operator
  session, so the AR sandbox path still requires integration.
- The repository gate passed OpenAPI, generation, lint, vet, unit, race,
  PostgreSQL integration and migration, security, MCP conformance, and license
  checks. `govulncheck` reported the same 22 reachable IDs as the pre-demo parent.
  The ARM64 OCI build and k3s installation were verified separately.

See the [homelab runbook](operations/homelab.md) for reproduction.
