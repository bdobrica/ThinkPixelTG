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

## Codex demo stdio profile

The local demo uses revision `2026-07-28`. Install the connector process and
the `thinkpixeltg-mcp` bridge under separate operating-system identities and
give the bridge group access to the run-specific Unix socket. The trusted
launcher binds the socket to the admitted Run and its worker. Client metadata
carries protocol details only. `server/discover` advertises the pinned version
and tools capability. The adapter limits messages to 1 MiB and processes one
request at a time with a ten-second request deadline.

The demo publishes its reviewed tool version as an MCP name such as
`github.pull.comment__1.0.0`. The catalog comes from TG's enabled tenant
exposures filtered to the two compiled demo tools and the socket's authorized
discovery identity. Lists are private with `ttlMs: 0`. The local input schema
adds `thinkpixel_tool_call_id` as a required transport extension. The adapter
removes this field before canonical argument validation. Reuse its value for
the same intended action, even across a new JSON-RPC exchange.

The demo returns bounded invocation status. A provider-confirmed response
enters `post_tool`. Provider content stays inside TG pending post-tool controls.
Replays use the existing invocation acquisition record with recovery disabled.
`existing: true` means TG reused the existing claim and made no new request to
GitHub. An ambiguous write requires provider-side inspection before a new
logical call. The [operator runbook](../operations/github-mcp-demo.md) describes
the trust boundary and the settings.

## Homelab AR transport

The homelab also accepts stateless Streamable HTTP on a private HTTPS endpoint.
The trusted AR launcher provisions a TG pod for the current Run and reserved
Attempt, sets a hard deadline, and delivers a random 256-bit bearer to the Codex
process in its fenced START. Only the bearer digest is installed in the TG
configuration. The issuer is the trusted homelab launcher and the audience is
the single TG pod whose configuration binds the Run, workload and scratch PR.
TG never takes those identities from the MCP caller. The Kubernetes ingress
policy matches the exact AR Attempt pod label. The launcher retires the endpoint
when the Attempt ends. The credential expires within five minutes and cannot
authorize tool execution after AG stops accepting the Run's live worker lease.

The endpoint accepts only `POST /mcp`, rejects browser Origin headers, and checks
the exact HTTP Host and routing metadata against the JSON-RPC envelope. It uses
request-scoped cancellation, admits one request at a time, and issues no MCP
session. The existing `tools/list` and `tools/call` implementation serves both
transports. The launcher installs one logical read ID and one logical write ID
for the Run. AG evaluates every new operation and binds the approved demo comment
to the configured Run, resource and argument digest. The provider credential
is a separate gateway-only capability.

Codex 0.180.0 uses an older revision on its native HTTP transport. The homelab
guest uses the pinned stdio transport to `thinkpixeltg-mcp --endpoint HTTPS_URL`.
The bridge translates framing and routing headers, validates the configured
TLS trust root, and cancels in-flight HTTP requests when Codex cancels them.
The deployment supplies the same `TPTG_MCP_REQUEST_TIMEOUT` to the HTTPS
server and bridge. The default dispatch budget is ten seconds. The server
also budgets five seconds for HTTP framing. The bridge allows that full
response window after sending its request and adds five seconds for transport
setup to bound the complete exchange. Local Unix stdio retains its ten-second
dispatch budget. Run expiry and caller cancellation still take precedence
over the server budget.
