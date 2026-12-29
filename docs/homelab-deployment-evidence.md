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

## Rerun after the AR completion fix

The rerun used the existing pinned TG and Kata guest images and the rebuilt
AR controller at `53074b5`. AR change `b5cec4e` preserves line breaks and
tabs in visible assistant text. Both turns were asked for multiline results.

The first rerun, AG Run `01a2c1a5-f6eb-71a0-8786-e4ef362cf70b`, returned
multiline assistant output, completed, and produced signed AR checkpoint
`01a2c1a7-8389-7c03-a714-8b29e17da0d8`. Its GitHub read reached AG and TG
persisted allow decision `01a2c1a7-51d9-7240-b6b5-0a16350f8dad`, but Codex
reported that the MCP transport was unavailable. The relay recorded no
GitHub request for that invocation. GitHub and the relay reservation confirmed zero
continuation canary effects. A disposable pod on TG's node then verified the
same relay transport and scratch GitHub read in 0.59 seconds.

The next Run `01a2c1aa-d11d-7646-94c7-ece60bd47fe2` completed and produced
signed checkpoint `01a2c1ac-43b8-764e-a72b-09f4a1af1812`. TG invocation
`01a2c1ac-14e6-74c7-97f9-315a64acb93e` and AG decision
`01a2c1ac-2457-7d64-a1a1-1d4a27847438` recorded the allowed canary attempt,
which Codex reported as ambiguous. The independent GitHub count remained zero
and the relay's mandatory pre-dispatch reservation was absent. The refreshed
Kubernetes Secret contained a trailing line feed. Go rejected the resulting
authorization header before sending a request. The operator reproduced the
failure with the pinned Go toolchain, received 200 using the raw credential
through the same relay, and corrected the Secret to contain exactly 43 bytes.
An in-cluster probe verified those exact bytes from the mounted Secret and
received GitHub HTTP 200. Run `01a2c1af-a72a-79dc-aa35-6569f8ddc3e4`
then stopped before sandbox creation when AR lost the LLMGW key mint response.
AR found the persisted, unused key and revoked it. A scoped mint and revoke
probe succeeded before the next admission.

Run `01a2c1b3-81df-7bbb-865f-f4f67fe4f2bf` then reached Kata and recorded
two successful LLMGW responses, but Codex reported failure after starting the
local review. TG and AG recorded no tool invocation or tool authorization,
and GitHub still had zero matching continuation canaries. AR revoked the
scoped model key and released the sandbox.

### Write, checkpoint and restore

The successful write ran in AR Session `01a2c1b6-7752-789d-a909-36b2f57dcaf9`
under AG Run `01a2c1b7-7709-7428-9a2f-8462246bd841`. Both the AR Execution
`01a2c1b8-0797-76fa-8e80-489632324aaa` and the AG Run completed. TG invocation
`01a2c1b8-bc7e-7ec5-98d3-7ea4f35b7a32` matched AG allow decision
`01a2c1b8-cbee-7f6d-bd47-4128ebe0a2b0` under activation 16. GitHub returned
201 with request ID `C4A6:17D1:1D76746A:2CF83726:6B33A40B`. The independent
GitHub API query found exactly one [continuation canary](https://github.com/bdobrica/thinkpixel-tg-demo-scratch-20261229/pull/1#issuecomment-8185104789).
The relay returned to read-only mode before the continuation.

Codex delivered the comment status and marker `MAPLE-BRIDGE-4830` on separate
lines. LLMGW served three responses, with 26,578 input and 396 output tokens.
AR disabled the scoped model key and signed checkpoint
`01a2c1b8-f1b5-7877-83e3-3cdaa6e84e39` with manifest digest
`sha256:7b5d5ca7541cc610c639ae92ee08601ac85047f199ccc37a3a1f52050ab113cd`.
The checkpoint binds Codex thread `01a2c1b8-943c-7da0-833d-7423f0015bb8`.
AR confirmed the original Sandbox `01a2c1b8-0b2c-7867-ab65-88d27a941798` and
Pod UID `e4823fed-78a6-4d8f-968f-960fd8729beb` were absent before starting
offline restore.

The offline restore verified the signed checkpoint, Codex thread and workspace
under deny-all networking. Its probe Sandbox was removed and the same Session
returned to `IDLE`. The first continuation admission
`01a2c1bb-a898-7c26-aba6-5393dc94e207` stopped before Kata materialization
when AR lost another LLMGW key mint response. The checkpoint and write receipt
remained available. AR revoked the persisted unused model key. The Session
entered `DEGRADED` at generation 2 before creating any replacement Pod.
The resume contract requires `SUSPENDED` and binds this checkpoint's handoff
to generation 2, which prevents a supported retry as generation 3.

### Closure after the key-mint fix

AR change `717ccbb` gives the single key-mint request up to 25 seconds to
receive an acknowledgment, bounded by the enclosing Run context. A delayed
11-second test succeeded with one request and a five-second caller deadline
still cancelled it. A live scoped mint and revoke succeeded, and the revoked key
received HTTP 401. The operator approved one additional, distinct closure
canary for a fresh paired Run.

The first closure admission `01a2c1c3-7d9b-71a5-a350-81fb1b7f35be` timed
out receiving the AG claim response. AR created no Execution and AG cancelled
the expired claim. TG recorded no invocation or relay reservation and GitHub
showed zero matching closure canaries. Before the next admission, a worker
using AR's identity claimed and started AG Run
`01a2c1c6-8a58-7a2e-96d7-0ab36f219c2d`, renewed its lease, and completed it.

The closure write ran in AR Session `01a2c1c2-4b95-7e23-8c00-f361f27fb189`
under AG Run `01a2c1c7-c1e4-7034-944b-410b989b4a84`. AR Execution
`01a2c1c8-5bdf-75d7-b415-d9c4b6c6c894` and the AG Run completed. TG invocation
`01a2c1c9-10bb-7e0a-8469-7e0be3b089e1` matched AG allow decision
`01a2c1c9-203e-7e0a-b846-69f9cfe0b739` under activation 19 and AG's outbox.
GitHub returned 201 with request ID `C4CA:17AE:17E4109E:2482B653:6B33A83D`.
An independent GitHub API query confirmed exactly one [closure canary](https://github.com/bdobrica/thinkpixel-tg-demo-scratch-20261229/pull/1#issuecomment-8185565297)
and one earlier continuation canary. The relay returned to read-only mode.

Codex reported the confirmed comment and marker `MAPLE-BRIDGE-4832` in
multiline output. AR signed checkpoint `01a2c1c9-6328-783b-979f-7dbbca927a7b`
and removed Sandbox `01a2c1c8-5feb-70ef-8342-7a1c4830f1d1` and Pod UID
`e864618f-d0ef-4f8a-a8f2-0725bdaabb4d` before offline restore.

The offline restore verified the signed checkpoint, Codex thread
`01a2c1c8-f13b-7500-a244-1bda2d6dada0` and Workspace file, then retired its
probe. AG admitted continuation Run `01a2c1cb-b53b-756b-8653-31955bcc3c06`
under read-only activation 20. AR launched generation 2 in the same Session
as Execution `01a2c1cc-2ac8-7cf5-8554-01a35c808e29`. The replacement Kata
Sandbox `01a2c1cc-2d66-7b75-99b8-a475c8437b1f` used Pod UID
`eabcec2d-fd8f-4d68-9035-eda67802933f`. The mounted file matched the signed
Workspace SHA-256 `28830b24aa7d212fa2ba0aabd77ff693f1cdd654df7af3be39bc8145902b4d79`.

The resumed Execution observed `CODEX_COMPLETED` and succeeded. AG recorded
the second Run as completed. Codex recalled the prior closure marker and
confirmed comment result in separate lines. The resumed prompt supplied
neither result. LLMGW served three responses at 28,575 input and 250 output
tokens. AR disabled the second scoped key and removed the replacement Sandbox
and Pod. The optional GitHub read in that turn reported MCP transport
unavailable after TG acquired invocation
`01a2c1cc-d528-7bef-b771-403c94308276`; no matching GitHub read receipt was
observed for the resumed turn.

### Supplemental GitHub read and cleanup

A separate Kata Run `01a2c1d0-7ba7-7b93-9fe1-3f5b57a1bcc4` used native
Codex MCP to call `github.pull.get`. TG invocation
`01a2c1d1-d263-7e19-9b38-c42fe9f5fbf9` matched AG allow decision
`01a2c1d1-e476-76cc-a67f-6967bf639015` under activation 20. The relay
received GitHub HTTP 200 with request ID
`C4D8:17AE:1800AEF1:24AE668F:6B33AA7B` for PR object `6115648769`. Codex
reported transport unavailable and TG logged a connector error about nine
seconds after invocation acquisition. The provider receipt confirms the live
read reached GitHub. Result delivery to Codex did not complete.

A one-call operator check over direct Streamable HTTP used Run
`01a2c1d3-6f6c-72e3-ae17-11f15c327cb9`. AG recorded allow decision
`01a2c1d4-11ea-7131-b079-39d6af05c4f8` for invocation
`01a2c1d4-0281-7330-826b-3a58eae5df7f`, but returned HTTP 503 at the
authorization deadline. TG returned a typed service-unavailable result
before contacting GitHub. AG cancelled the disposable Run after its lease
expired.

AR released the demo sandboxes and disabled their scoped model keys. TG
retired the temporary relay, tunnel, Kubernetes Secret and CA projection, and
the exact Run override. The standing TG and PostgreSQL workloads remained
Ready. AG restored its five-minute PostgreSQL checkpoint interval with
durability enabled. The final GitHub API queries found one closure canary and
one earlier continuation canary, each under its own exact body.

## Standard gateway qualification with external fixtures

The same compiled `thinkpixeltg` command loaded the Run binding, PostgreSQL
catalog and runtime budgets from JSON and environment. The compiled
`thinkpixeltg-mcp` bridge listed the two published tools and received
`post_tool` for the read and comment. An external Seam B fixture verified the
client certificate and intentionally held its first allow response for eleven
seconds. The configured wait carried the response through TG to the bridge.

A disposable PostgreSQL 17 instance ran the normal migrations and retained two
invocations, authorization decisions, audit events and outbox messages. The
external connector fixture received one GET and one POST and returned HTTP
200 and 201. Repeating the same comment call returned `existing: true` with
no second POST. AG and GitHub were external fixtures for this qualification.

## Standard candidate live read

The amd64 and arm64 OCI index published from TG `af3784b` is
`quay.io/bdobrica/thinkpixeltg@sha256:25a47b079ea84982f225b76f4bf3fe4cba39b840d0437687836aeff36c836560`.
The homelab used the standard `thinkpixeltg` command with Run configuration and
the bundled bridge in the standard AR Kata guest. Kubernetes recovered from an
initial refusal by restarting the same image. The gateway loaded a 50-second
MCP dispatch budget and a 25-second Seam B transport budget at startup.

- AG Run `01a2c217-b5fd-74d9-9ee3-2c675665259c` completed under signed
  read-only activation 21.
- TG invocation `01a2c219-1724-7348-a8d7-9a045f84ba52` called
  `github.pull.get@1.0.1`. AG allow `01a2c219-26b2-738f-b122-ed8000c38638`
  returned in 8.539 seconds. Both services retained matching decision evidence
  and outbox records.
- The provider relay authenticated TG's projected Kubernetes identity and
  recorded GitHub GET HTTP 200, request `C4C5:1803:1B017F87:293F3BA0:6B33BCC8`,
  PR object `6115648769`.
- Codex received `post_tool` through the MCP bridge. AR Execution
  `01a2c218-2b64-7743-8cb7-613f5b1eb86f` reported `CODEX_COMPLETED / SUCCEEDED`.
  The live qualification was read-only.

TG returned its MCP HTTP response about 22.522 seconds after creating the
invocation. The Run gateway resources, Kata Sandbox and Pod, and temporary
relay had been removed at closeout. AR verified the scoped LLMGW key was
disabled. The standing TG Deployment continued serving its existing image
while the new candidate ran in the scoped qualification Pod.

In a clean checkout, lint, vet, generation checks, Go tests, race tests,
and conformance checks passed. The aggregate gate failed at the vulnerability
scan on advisories for the existing toolchain and dependency versions.

## Full suite qualification on the standard candidate

On 2026-12-29, two governed Runs completed in the same artifact-backed AR
Session `01a2c22e-9dc7-7731-b3b6-5d65152aea94` on ARM64 Kata. Both used the
standard TG OCI image above and the same approved AR manifest
`sha256:918ce9f4d571fcc90ccd1fca84751d1cf3d228ad5b95630e55fe1506cd29ccc3`.
The guest used the bundled MCP bridge and scoped LLMGW credentials.
The external relay verified TG's projected Kubernetes identity and held the
GitHub credential on the operator workstation.

TG used a 50-second MCP budget, a 25-second Seam B transport budget, and
two published GitHub tool versions with 25-second requested deadlines.
AG retained the five-second write-decision validity. A direct Kubernetes
TokenReview through the same authenticated operator connection reduced
relay credential verification from about 3.1 seconds to 0.31 seconds.
A read-only TLS relay preflight then completed in 0.95 seconds.
The qualification used the existing local-path claims. AG admitted the
continuation after its scheduled PostgreSQL checkpoint completed.
TG temporarily spaced its disk checkpoints with all durability settings
enabled and restored the original five-minute interval after the pair.

| Operation | AG Run | AR Execution | TG invocation | AG decision |
|---|---|---|---|---|
| `github.pull.comment@1.0.1` | `01a2c230-b370-7083-aee2-1f93a94707a0` | `01a2c231-390b-71cb-88fe-8b48a5e12858` | `01a2c232-02c9-774d-8a11-17e646282514` | `01a2c232-2518-7098-931b-e6c7ea812f29` |
| `github.pull.get@1.0.1` | `01a2c236-132b-772d-9585-f667eb22f1a3` | `01a2c236-6fd7-72ed-a2c7-ab53c5e4658c` | `01a2c237-6e18-7552-871b-081c0a7ebd5d` | `01a2c237-83d5-7e70-8ad1-7bac624f01a8` |

AG authorized the comment under exact Run-scoped signed policy epoch 23,
then activated read-only epoch 24 before admitting the continuation.
TG and AG stored matching authorization evidence and outbox records for both
invocations. The relay recorded GitHub HTTP 201, request
`C4AA:132FBA:1FEC1066:30B30202:6B33C31C`, and the operator independently
confirmed exactly one instance of the newly authorized canary body.
[GitHub comment](https://github.com/bdobrica/thinkpixel-tg-demo-scratch-20261229/pull/1#issuecomment-8188709025)

AR persisted signed checkpoint `01a2c232-4d02-7572-b809-7fec318b7df9` and
verified that the original Kata Pod `b24f37de-1c12-4dcc-8a02-f5f5b984a8d3`
was gone. It restored the checkpoint offline and launched the next Execution
on new Pod `c2858c62-66f6-40f9-9829-676775f3ed5f` in the same Session.
The continuation's relay observed GitHub HTTP 200, request
`C4D4:1ECFC:1FA461E7:3062BEE2:6B33C480`, for PR object `6115648769`.

Codex received `post_tool` with `isError: false` for both operations.
Both Executions terminated `CODEX_COMPLETED / SUCCEEDED` and both AG Runs
recorded `COMPLETED`. Seven scoped `gpt-6-luna` Responses requests returned
HTTP 200 through LLMGW. The continuation recalled the comment result and
exact prior marker without receiving the marker again, on the same Codex thread
`01a2c231-dda5-7243-980d-c2f2a0ae46b2`. AR independently matched the restored
Workspace file digest in the checkpoint and both live Kata Pods. The Workspace
was a single vetted artifact, and the final reply omitted the optional
repository finding.

The operator verified that both Run gateways and all disposable Kata compute
were gone, both scoped model keys were disabled, and the final exact canary
count was still one. The write reservation was consumed. The Run-specific
policy override, temporary relay, and write tool exposure were retired. TG restored the previous
relay trust and PostgreSQL checkpoint interval. The scoped candidate served
both Runs, and the standing TG deployment remained Ready on its prior image.

Use the [homelab procedure](operations/homelab.md#connect-a-governed-ar-attempt)
and the [scratch PR qualification](operations/github-mcp-demo.md) to reproduce
the TG side of the scenario.
