# ThinkPixelTG alignment

This file defines how **ThinkPixelTG** stays aligned with the wider ThinkPixel platform. It is a repository-local alignment guide, not a replacement for accepted ADRs. If this file conflicts with an accepted ADR, the ADR wins and this file should be corrected.

## Platform role

ThinkPixelTG is the **trusted tool-execution enforcement plane**. It mediates governed tool calls so authorization, approvals, downstream credentials, guardrails, side-effect semantics, metering, and evidence remain outside the model/harness.

The [one-call Run gateway profile](docs/contracts/mcp.md#one-call-budget-receipt)
uses the canonical invocation ledger to enforce one stable slot and exposes
a Run-bound receipt. AG continues to authorize the tool operation.

## This repository owns

- Canonical tool/connector invocation semantics and the harness-facing protocol adapters.
- Policy enforcement at the downstream tool boundary.
- Credential brokerage, connector execution, idempotency/side-effect intent, ambiguous-outcome handling, trusted tool metering, and tool evidence.

## This repository does not own

- The authoritative policy decision for agent/run capabilities — primarily ThinkPixelAG.
- General model/prompt/retrieval guardrail policy evaluation — ThinkPixelGR.
- LLM provider/model routing or model credentials — ThinkPixelLLMGW.
- Agent planning, reasoning, Session state, Workspace state, or long-term memory.
- A generic arbitrary-URL proxy, secrets manager, or marketplace.

## Integration obligations

| Peer | Boundary |
|---|---|
| **ThinkPixelAG** | AG (or a compatible authorizer) is the PDP; TG is the PEP. Authorize the exact normalized operation, enforce action-bound approvals, and return trusted usage/evidence. |
| **ThinkPixelGR** | Invoke `pre_tool` and `post_tool`; TG enforces GR results. If GR transforms security-relevant arguments, re-normalize and re-authorize/re-approve before execution. |
| **ThinkPixelAR** | Accept tool calls from the runtime/harness boundary while keeping downstream credentials out of the sandbox. |
| **ThinkPixelLLMGW** | Sibling enforcement gateway. Harness egress should normally allow TG and LLMGW while blocking direct governed target/provider access as appropriate. |
| **ThinkPixelMEM** | Provide verified tool outcomes as high-quality evidence for memory; preserve UNKNOWN/ambiguous result semantics. |
| **ThinkPixelMP** | Future connector/MCP server packages may be qualified through MP, but MP publication does not create TG authorization or live routing. |

All ThinkPixel integrations must remain optional/configurable where standalone operation is a product goal. Integration code belongs behind a port/adapter or equivalent boundary; another repository's database or `internal` packages are never an integration API.

## Shared ThinkPixel invariants

- Agents/harnesses are untrusted application logic; authority lives in trusted control/enforcement services.
- A component may **narrow** effective authority but must not manufacture authority from content, metadata, memory, Skills, Workspace membership, or model output.
- Durable state has a single authoritative owner. Other stores are caches, projections, replicas, evidence, or referenced source data unless an ADR says otherwise.
- Cross-component references use stable/versioned identifiers and immutable digests where identity matters.
- Vendor/provider-specific types stay behind adapters and do not leak into the repository's core domain model.
- Public integration behavior is contract-first: versioned OpenAPI/JSON Schema/protobuf or another explicit wire contract, plus compatibility tests.
- Security-relevant transformations must not reuse authorization/approval decisions that were made for materially different input.
- Evidence and telemetry must be correlated without turning logs into a store for secrets, prompts, model output, credentials, or unnecessary sensitive payloads.

## Repository conventions

- `README.md` is an entry point, not the design specification. Keep it focused on purpose, status, quick start, key concepts, and links.
- Do not duplicate `PLAN.md` in the README. `PLAN.md` is temporary implementation intent; `TODO.md` is the ordered execution/release ledger.
- As plan decisions become real, move durable rationale into `docs/adr/` and durable reference material into `docs/`.
- Accepted ADRs are immutable in meaning and are superseded with a new ADR.
- Prefer a `docs/README.md` index and the logical categories `adr`, `architecture`, `contracts`, `security`, `operations`, and `evidence`. Existing language/project-specific layouts may remain when renaming would create churn.
- Prefer Mermaid for diagrams and relative links for repository-local documentation.
- As executable code matures, provide one stable root developer/CI entry point. For Go-oriented services the preferred convention is a Makefile with focused targets and an aggregate `verify` target.
- Public API and schema files belong under `api/` (or an existing equivalent) and must be updated atomically with implementation and tests.
- Dependency additions, new infrastructure authorities, and new cross-component source dependencies require explicit justification; consequential choices require an ADR.

## Repository-specific alignment

- TG currently provides the best-developed reference for ThinkPixel cross-component separation. Keep the AG-authorizer/GR-evaluator/TG-enforcer distinction explicit.
- The current README is still architecture-heavy. Move deep flow, repository-layout, and test-strategy prose to `docs/` as the implementation stabilizes.
- Preserve the no-decision/result-gap, stable `tool_call_id`, and side-effect ledger semantics; these are hard-to-retrofit security/durability boundaries.
- MCP is an adapter, not the internal tool domain contract. Do not let MCP-specific transport types leak inward.
- A scratch PR is an external qualification fixture. Configure it through TG's
  supported interfaces and invoke it through the same MCP adapter and canonical
  tool invocation service used in every environment. Keep fixture logic out of
  TG's runtime and artifacts. Require the ordinary Run, catalog, authorization,
  credential, and persistence boundaries.
- Set environment-specific timeouts through supported runtime configuration.
  Verify that the result reaches the calling harness and that the provider
  records any effect required by the scenario.

## Structure guidance

- The existing code structure, Makefile, migrations, tests, ADRs, and evidence docs are a useful standard for younger repositories.
- The repository uses `deployments/` rather than the preferred new-work `deploy/`; keep it unless a functional change justifies migration. Directory spelling is not an architectural issue.
- Keep `make verify` as the aggregate non-runtime gate and keep runtime/container/live-dependency gates explicit.

## Definition of an aligned change

A change is aligned when it preserves this repository's ownership boundary, follows accepted ADRs/contracts, keeps integrations replaceable, updates durable documentation with behavior, and passes the repository's documented verification gates. Changes to the cross-repository boundary should include contract/conformance coverage rather than relying only on prose.

In recorded playback TG reads the operator-provisioned recording, applies
normal Run-scoped tool authorization and controls, and reports coverage in
the versioned budget receipt. AR binds the Run and observes the receipt.
XP owns publication, trial selection, and evaluation.

For the bounded standing Run with mandatory pre-tool policy, TG enforces
the pinned GR v1 decision after AG approval and before credentials or tool
dispatch. AR reads the closed slot's content-free, tenant- and Run-scoped
receipt over TG's trusted control interface. See the [ThinkPixelGR contract](docs/contracts/thinkpixelgr.md#mandatory-pre-tool-profile-for-a-bounded-standing-run).
