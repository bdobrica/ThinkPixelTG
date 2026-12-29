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
  provider-confirmed read and comment from that stage. The initial cluster smoke
  used an operator session.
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

The demo agent had a 300-second Run deadline and a two-call logical tool
budget. LLMGW recorded token usage and used expiring, rate-limited keys scoped
to the approved model. The demo agent had no hard cumulative token cap.

The write Session ended degraded after the Run deadline. AG recorded the Run
as cancelled and retained the earlier tool decision. AR had no signed
checkpoint or retained vendor state for that Session. The verified GitHub
effect remains the write proof.

## Governed Kata read

Codex made a separate native read on AG Run
`01a2c160-f717-7c43-af05-c879df4ad747` under activation 9. TG invocation
`01a2c161-fb8b-7d78-bac8-33ab599040f1`, TG's decision record, and AG's
audit and outbox agree on allow decision
`01a2c162-0ac1-72f0-aad2-e8be2445bd6f`. GitHub returned 200 for the scratch
PR with request ID `C4C4:28DB1:1E31F09A:2E16A256:6B338DD5`.
Codex reported the `post_tool` state and the guest emitted a completion
observation. AR dispatched STOP and diagnosed a diagnostic output-drain
timeout during checkpoint export.

## Read-only continuation

The corrected AR guest finished the first turn in Session
`01a2c16a-e346-7dd4-8bbd-baf675e1d0f2`. AG Run
`01a2c16b-d342-7c53-baf5-7a2455a2d39f` completed and AR Execution
`01a2c16c-2653-7d5c-b001-e94e424b23a3` succeeded. From Kata, Codex read the
scratch PR and reported `post_tool`. GitHub returned 200 with request ID
`C47F:177B:5CA76D9:8E497C7:6B3390D9`. TG invocation
`01a2c16d-c075-7b82-b9f5-14502282b523` matched AG allow decision
`01a2c16d-d009-7a01-a6bd-5578c597bba3` under activation 10.

AR observed 26,430 input and 169 output tokens and confirmed its scoped LLMGW
key was disabled. The Session suspended at signed checkpoint
`01a2c16d-f718-7631-bb81-8066c4ef1e8c`, whose manifest digest was
`sha256:80d37726a2f3518cffb626e2824d32844de6e4a42eb63962d4b6d4cd7e3e108c`.
The original Sandbox UID `17cecd9b-b0cb-4868-b25f-308cbb118a01` and Pod UID
`26957556-2f14-4f8c-ba68-8682d43cbbd5` were physically removed. The checkpoint
binds Codex thread `01a2c16d-a0e1-7d30-82b4-8737d7609a42`.
AR's offline restore probe verified the checkpoint, preserved file and thread
under deny-all networking, then returned the same Session to `IDLE` at
generation 1. The probe Sandbox was removed before the next Run.

AG admitted continuation Run `01a2c170-4836-7be1-8834-4275b7223a15` under
activation 10. The AR API resumed the same Session at generation 2 as Execution
`01a2c170-d456-7c23-98fe-665e523ea8a0`. Kubernetes reported a new Sandbox UID
`b1570e38-5d11-4d4c-bf5b-0d93b5dd4167` and Pod UID
`1fc402eb-de82-4ad3-be33-c75cf45f8151` on Kata. The restored Codex thread
matched the checkpoint. The live Workspace SHA-256
`28830b24aa7d212fa2ba0aabd77ff693f1cdd654df7af3be39bc8145902b4d79` matched
the signed record, and LLMGW served two successful requests on the new
model key. The turn included a local command and AR observed no terminal
event from the guest. The resumed Execution and Run ended failed. AR verified
that the replacement Sandbox was released and the new model key was disabled.

A follow-up Run `01a2c177-3870-73c1-8143-13f25debc4bb` prompted Codex for a
native read and a marker to recall on the next turn. AG recorded allow
decision `01a2c178-5567-7125-abfe-132ec79353d2` for TG invocation
`01a2c178-3ac3-708a-9a3c-289f025bf790` under activation 10. PostgreSQL
cancelled TG's authorization audit insert after the call context expired, so
TG returned an internal error before contacting GitHub. LLMGW served three
successful requests. AR again had no terminal event or signed checkpoint for
this turn, so AG admitted no follow-up Run for marker recall.

## Cleanup

AR confirmed the demo Sandbox and Pod instances were absent and the scoped
model keys were disabled. TG removed the temporary relay Secret, CA
ConfigMap, operator policy override and SSH listeners. The standing TG
Deployment and PostgreSQL StatefulSet each reported one Ready replica. An
independent GitHub API query after cleanup found exactly one matching suite
canary, comment `8182285115`.
