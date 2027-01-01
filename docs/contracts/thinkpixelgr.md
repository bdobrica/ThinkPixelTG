# ThinkPixelGR pre-tool and post-tool contract

Status: Phase 0 normative baseline; profile `tg.gr.tool/v1alpha1`

## Common envelope

Mutually authenticated TG requests contain evaluation ID, phase, tenant/run/agent
opaque context required by policy, exact tool/version and risk/open-world labels,
policy profile/version, bounded content projection, content digest/classification,
resource projection/digest where applicable, deadline, and trace/evidence
correlation. They never contain downstream credentials, inbound authorization,
credential binding/provider secret references, cookies, or private keys.

GR responses strictly contain matching evaluation/correlation and content digest,
decision (`allow`, `block`, `redact`, `transform`, or `observe` as phase/profile
permits), stable reasons, policy/profile/version, timestamps, evidence reference,
and a bounded structured replacement when required. Unknown decisions, textual
patches, mismatched digests, invalid transforms, or oversize responses are malformed.

## `pre_tool`

TG sends validated canonical arguments or an explicitly defined minimized
projection plus trusted action/resource context, after initial AG authorization
and before credentials. `allow` continues; `block` terminally blocks; `transform`
supplies a complete structured argument value. TG then repeats schema validation,
canonicalization, resource/risk projection, AG authorization, and approval matching.
GR cannot authorize, broaden AG constraints, select credentials, or change the
tool/version/connector. Repeated transforms are bounded to prevent loops.

## `post_tool`

TG sends a size/content-bounded result projection labeled `open_world` or
`trusted_closed_world`, provider metadata classification, and output schema ID.
This occurs before any result reaches the harness. `block` suppresses content;
`redact`/`transform` supplies a replacement that TG size-checks and validates
against output schema. Provider/model instructions in results are untrusted data.

## Profiles and failure

`mandatory` means timeout, outage, authentication failure, malformed response, or
invalid transform blocks/fails the protected path without credential/result
disclosure. `observational` records unavailable/observed status and may continue
only where the immutable tool version and policy allow; it never converts a block
or authorization denial to allow. Writes default mandatory pre-tool. Result
handling posture is explicit per tool/profile.

TG persists IDs, decisions, reason/policy codes, timing, input/output digests, and
transform classification—not unnecessary full content—and applies C2 retention.

## Mandatory pre-tool profile for a bounded standing Run

Set `standing_gateway.pre_tool_guardrail` with `endpoint` (the
ThinkPixelGR `/v1/evaluations` URL), `policy` (one canonical `id@version`),
`token_file` (an absolute path to the tenant-scoped GR bearer),
optional `ca_file`, and `timeout` (shorter than the MCP request timeout).
Use HTTPS or a literal loopback listener. Configure exactly one published
read-only live tool and set `control_auth_token_file`. The standing gateway
configuration is also replaceable through `TPTG_STANDING_GATEWAY`.

This profile uses the GR v1 JSON evaluation API. It projects the immutable tool
and version, the validated canonical arguments, and the tenant and request
identifiers. The selected policy must be the sole applied policy for this
stage. TG supports `allow` and `block` here. Outage, an evaluation failure,
an unexpected policy, or a malformed response fails the call closed. A block
commits the GR evaluation ID, canonical policy reference, stage, decision, and
argument digest together with the invocation's terminal `blocked` state.
No credential is resolved or connector dispatched on a block.

The authenticated `POST /v1/trusted/run-bindings` requires
`"tool_diagnostics":true` for this profile and returns
`"tool_diagnostics_version":"1.0.0"`. A Run must have a finite expiry no more
than five minutes away. It uses the standing publication and one fixed
logical slot. After `POST /mcp/tool-budget/v1` closes the slot, the control
bearer can read `GET /v1/trusted/run-bindings/{run_id}/tool-diagnostics`
while the binding is registered.

```json
{
  "schema_version": "1.0.0",
  "run_id": "01890f3e-7b6d-7cc0-98c4-dc0c0c07398f",
  "tool": {
    "tool_id": "github.pull.get",
    "tool_version": "1.0.1",
    "outcome": "denied",
    "guardrail": {
      "evaluation_id": "eval_a1b2c3",
      "policy": "application/ticket-tool@1",
      "stage": "pre_tool",
      "decision": "block"
    }
  }
}
```

The `tool` member is absent for an unused slot. A used slot has
`completed`, `denied`, or `failed` outcome. The optional `guardrail` member
comes from the persisted evaluation. A reported `completed` requires a
recorded `allow`. An AG denial or a GR transport failure can have no
guardrail decision. TG rejects the observation if the call is nonterminal
or the mandatory receipt is inconsistent. The control response contains no
arguments, findings, or provider result. The MCP bearer can read only the
existing budget receipt.
