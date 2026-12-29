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

## Suite integration preflight

The native bridge preflight used `quay.io/bdobrica/thinkpixeltg:homelab-741b838f5746`,
index digest `sha256:2cb74b965048e82a336b645dc87d0a95b1cbf96340c5f7e86abfb667eac9c56e`.
Cert-manager issued the private MCP endpoint certificate. The compiled Codex
stdio-to-HTTPS bridge discovered both tools against that endpoint and a comment
with an unexpected logical ID was denied at the transport boundary.

In the timed provider preflight, AG Run
`01a2c122-833b-769a-b083-eece85a12dfa` used policy activation 2 and the AR
worker identity in an operator session. TG reached the private GitHub PR and
returned `post_tool`. AG denied the comment before downstream execution.
Both decision IDs matched TG's ledger and AG's audit and outbox records.

| Tool | TG invocation | AG decision |
|---|---|---|
| Pull request read | `01a2c124-65e1-7541-a0f3-74996339fe60` | `01a2c124-66c2-70cd-9e57-86449d7971e0` |
| Pull request comment denied | `01a2c124-69d0-77ad-bccb-f66e6cc12c76` | `01a2c124-69e0-765a-a2fe-9f6f879be86a` |

TG used the exact-route HTTPS relay with a separate projected bearer. The
GitHub CLI token stayed on the operator workstation. The relay rejected an
unauthenticated call and an authenticated request for a different repository.

Focused MCP, downstream TLS and GitHub connector race tests passed. The clean
checkout's `make verify` passed through lint, vet, unit and race tests,
PostgreSQL integration and migrations, security, MCP conformance and license
checks. The reachable vulnerability IDs matched the same 22 from the
pre-demo baseline. The ARM64 image built, pulled and rolled out separately.

The first two Kata attempts reached TG with the exact canonical read arguments
from the successful provider preflight. Both stopped before sending a GitHub
request. AR reproduced the event-stream break on pinned Codex 0.180.0 using
a synthetic model turn and MCP tool: the two known item metadata fields
`environmentId` and `mcpAppUi` were missing from its closed field allowlist.
The AR fix retained suppression of tool payloads.

A separate native bridge diagnostic reached AG and hit TG's three-second
timeout as AG committed allow decision
`01a2c140-975f-7fad-84b1-9b7d7d603cda`. An authorization-only probe on the same
diagnostic Run returned allow decision
`01a2c141-b5a1-76da-8490-1194fe406cb7` in 67 ms. TG raised the demo transport
timeout to the existing five-second tool deadline. It also placed the one-Run
pod with TG's PostgreSQL and verified Seam B mTLS before accepting Codex.

The fixed guest reached AG from a native Kata tool call on Run
`01a2c148-7722-775b-98ef-0cf82fed9667`. Decision
`01a2c14a-0e9a-79f7-a58b-e361f4f0b72d` denied the exact comment under activation
7. The reviewed policy initially matched the catalog's canonicalization name
instead of the invocation's `tg-cjson-v1` normalization profile. The operator
confirmed zero GitHub effects before AG staged a corrected rule for a fresh Run.
The same attempt exposed AG heartbeat delays during a PostgreSQL checkpoint.

## Governed Kata write

The final TG rollout used `quay.io/bdobrica/thinkpixeltg:homelab-7de56a62c845`
at `sha256:7c326d77c36e5ce79b5b9d261362338ef5c937673895383e7a46e49fb6cb139b`.
The Kata guest made the one approved comment through native Codex MCP on AG
Run `01a2c150-93b7-77b6-8355-185228058f06`. TG invocation
`01a2c152-2bdc-7cf4-a88b-1540d79f7771` recorded AG allow decision
`01a2c152-3b4c-77a5-b53a-ba793a9921ab` under activation 8. The AG audit and
outbox share that decision ID. GitHub returned 201 with request ID
`C497:B7E0A:1D7D4E4B:2D01D3D8:6B3389C9`. An independent GitHub query found
exactly one matching [canary comment](https://github.com/bdobrica/thinkpixel-tg-demo-scratch-20261229/pull/1#issuecomment-8182285115).

AR ran the write in Session `01a2c14b-c216-7210-a47d-f6297395b946` and
Execution `01a2c151-58d8-7fab-9a3a-a23273fed937`. LLMGW recorded four
successful Responses requests on the scoped model key. The key was disabled
after cleanup. The operator verified deletion of the Kata Sandbox
`9464afa0-cb5d-4298-b0f0-13a4530f3dd7` and Pod
`ce112abf-b5bb-4ade-a513-b6944ef48d72`.

The write Session ended degraded after the Run deadline. AG recorded the Run
as cancelled and retained the earlier tool decision. AR had no signed
checkpoint or retained vendor state for that Session. The verified GitHub
effect remains the write proof.
