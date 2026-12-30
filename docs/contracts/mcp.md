# MCP compatibility baseline

Status: Phase 0 normative baseline

ThinkPixelTG pins MCP protocol revision `2026-07-28`. The initial remote transport
is stateless Streamable HTTP; legacy HTTP+SSE is not supported. stdio is deferred
until a target harness requires it and can provide authenticated local workload/run context.
Protocol upgrades are explicit contract changes with conformance evidence, not an
automatic SDK dependency update.

The pinned revision removes the `initialize`/`initialized` handshake and
`Mcp-Session-Id`. Each request is self-contained and carries protocol version,
client identity, and capabilities in the revision-defined headers and `_meta`.
`server/discover` is optional. TG MUST NOT recreate hidden protocol session state.

## Mapping

`tools/list` maps the authenticated tenant's authorization-filtered TG catalog in
stable `(tool_id, version)` order. MCP name maps deterministically to exact TG
identity/version; descriptions and input/output schemas come from immutable
reviewed metadata. Compatibility annotations are derived from TG risk,
side-effect, approval, retry, and open-world fields. They are never consumed as
authorization, credential, approval, resource, destination, or idempotency facts.
List responses supply revision-defined `ttlMs` and `cacheScope`; cache scope is
derived from authenticated tenant/principal visibility and never broadens access.

`tools/call` validates the MCP envelope then invokes the same canonical application
service as `POST /v1/tool-calls`. It supplies/derives an explicit stable logical
`tool_call_id` under the negotiated TG extension. A JSON-RPC request ID identifies
one transport exchange and MUST NOT be treated as the logical idempotency key.
Absent stable call identity on a side-effecting tool is rejected.

Streamable HTTP requests require `MCP-Protocol-Version`, `Mcp-Method`, and, where
defined by the revision, `Mcp-Name`. TG validates that routing headers match the
JSON-RPC body before authentication/authorization routing; headers are not security
authority and cannot override the body or immutable catalog.

TG states map deterministically: waiting approval and in-progress return safe
structured status; terminal results use MCP content/structured content after GR;
typed failures map to bounded MCP errors; ambiguity is explicit and never mapped
to a clean retryable failure. Credentials and internal provider details are absent.

## Authentication and transport posture

- HTTPS only; bearer/resource authorization is audience-bound to TG and never
  forwarded downstream. Protected-resource metadata follows the pinned revision.
- Validate `Origin` against an exact configured allowlist for browser-capable
  clients; absent/invalid Origin follows explicit deployment policy and defaults
  deny for remote browser contexts. Bind locally only to loopback when local.
- Validate RFC 9207 authorization issuer responses where applicable, bind client
  credentials to their issuer, and prefer Client ID Metadata Documents over the
  revision-deprecated Dynamic Client Registration.
- Enforce per-request protocol version/client identity/capability metadata, content
  types, request/response byte and method limits, per-principal/global concurrency,
  deadlines, cancellation, and bounded optional subscription streams. Reject
  conflicting header/body routing and cross-context replay.
- Multi Round-Trip Request `requestState` is opaque continuation data, not
  authentication, authorization, approval, or logical idempotency identity. TG
  platform approval remains action-scoped through ThinkPixelAG.
- DNS rebinding/Host and proxy-forwarded-header trust are controlled by deployment
  allowlists; do not infer public origin from arbitrary forwarded headers.

Conformance covers stateless per-request version/capability metadata, optional
`server/discover`, routing-header/body agreement, list schema/order/cache hints,
calls/replay, cancellation, Origin/Host/auth failures, malformed JSON-RPC,
cross-context continuation replay, size/concurrency limits, approval/ambiguity
mapping, and credential canaries.

## Run-bound gateway and Codex bridge

The standard TG executable accepts trusted Run configuration and exposes
stateless `POST /mcp` over HTTPS. The trusted launcher binds a short-lived
opaque bearer to a single gateway endpoint, admitted Run, and worker. TG
stores the bearer digest and never derives those identities from the MCP
caller. The launcher restricts ingress to the exact workload and retires the
endpoint when its Attempt ends. The credential expires within five minutes and
AG checks the live Run and worker lease on each new invocation.

Discovery intersects the Run's exact tool/version allowlist with current tenant
exposure. Tool descriptions, schemas, and invocation limits come from published
catalog definitions. The launcher supplies one logical read ID and optionally
one logical write ID. The adapter checks the stable ID by side-effect class
before calling the canonical invocation service. TG uses the existing
acquisition ledger for replay detection. A replay issues no new provider
request. The current connector response exposes bounded invocation status
and keeps the open-world provider payload behind post-tool controls.

The endpoint rejects browser Origin headers, checks the exact Host, validates
routing headers and metadata, limits messages to 1 MiB, admits one request at
a time and respects cancellation. Codex clients that need stdio use
`thinkpixeltg-mcp --endpoint HTTPS_URL` to translate framing and headers.
The bridge uses the same endpoint, bearer and TLS verification as MCP over HTTPS.

The gateway and bridge accept the same file or environment configuration for
MCP budgets. The default request budget is ten seconds. Configure enough
framing time for response delivery and setup time for the bridge to establish
TLS. The caller context, Run expiry, and current AG authorization still bound
execution. See [runtime settings](../operations/configuration.md).

### One-call budget receipt

A Run gateway configured with `access.bounded_tool_budget: true` requires one
pinned tool version. Set the applicable `read_call_id` or `side_effect_call_id`
to `bounded-run-call-v1`. This stable identity scopes the single acquisition to
the Run in PostgreSQL, including across gateway restarts. A different call ID
is refused before authorization or connector dispatch. An exact replay
returns the existing invocation, and a conflicting replay is refused. AG
authorization still applies before the connector may run.

Over the same TLS origin and with the same Run-bound MCP bearer,
`GET /mcp/tool-budget/v1` reports `schema_version: "1.0.0"`, `run_id`,
`tool_calls_limit: 1`, `expires_at`, and `closed`.
`POST /mcp/tool-budget/v1` closes the gateway instance to MCP admissions, waits
for any in-flight call to leave the dispatch boundary, and also reports
`tool_calls_used`. Both requests have empty bodies. The usage count is one if the
slot was acquired, even if a later decision or connector failed, and zero if
it was unused. The caller must keep the gateway isolated to the same Run and
retire the Run when it finishes. If the gateway process restarts, the durable
invocation keeps the slot from being allocated again. The old token also
expires at its configured cutoff.

## Recorded one-call budget receipt

A recording-only standing gateway accepts trusted Run bindings at
`POST /v1/trusted/run-bindings` with `replay_recording_digest`, the exact
`sha256:` digest of the configured XP 1.2.0 recording. The binding requires
the pinned tool, a finite Run deadline, and control authentication. A
gateway configured with a live connector rejects a replay digest.

The Run bearer authenticates `GET` and `POST /mcp/tool-budget/v2`.
The v2 response includes the v1 budget fields with
`schema_version: "2.0.0"` and the immutable `recording_digest`.
The open response omits `playback_status`. Closing the slot waits for
in-flight work, includes the durable `tool_calls_used` count, and
sets `playback_status` to one of the following values.

- `matched` means the authorized invocation consumed the exact interaction.
- `diverged` means the runtime attempted an uncovered call.
- `unconsumed` means the recording remains unused.

The existing call ID, immutable catalog, argument normalization, invocation
ledger, and AG authorization apply before serving a recorded response.
An uncovered call yields no recorded payload. A recording-only gateway
does not initialize live connector or credential dependencies.
