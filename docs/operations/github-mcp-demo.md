# Scratch GitHub PR qualification

Run the standard gateway with a tenant, a live governed AG Run, and reviewed
tool versions. Supply the scratch repository, PR number, and any approved
canary body as fixture data outside TG. The workflow uses stateless MCP over
HTTPS and the standard Codex stdio bridge.

## Prepare the fixture

Run `migrate` with the deployment's PostgreSQL migration role. Publish reviewed
GitHub tool versions and expose them to the qualification tenant. The external
[fixture catalog script](../../test/fixtures/github/catalog.py) prepares those
records in a disposable database or tenant. Its output is a single PostgreSQL
transaction and asserts that any existing published version matches the fixture.
Use a fresh reviewed version when the definition differs. The runtime
principal needs [these grants](../../deployments/kubernetes/homelab/runtime-grants.sql).

```sh
set -o pipefail
python3 test/fixtures/github/catalog.py --tenant "$tenant_id" --selector primary \
  --read-version 1.1.0 --read-deadline-ms 25000 \
  --write-version 1.1.0 --write-deadline-ms 5000 |
  psql -v ON_ERROR_STOP=1 "$migration_connection"
```

Give AG policy the exact Run, tool version, worker, normalized resource, and
allowed action. For a live comment, authorize the canonical argument digest
and use an explicitly approved scratch-only credential at the egress endpoint.
TG uses the Kubernetes projected credential provider. Since GitHub does not
accept Kubernetes service-account tokens, an external HTTPS egress endpoint
authenticates the projected workload token and supplies its own GitHub credential.
Pin its audience to the connector host. See the [homelab fixture](homelab.md#connect-a-governed-ar-attempt).

## Configure the gateway

The trusted launcher fills the Run identity and access fields. Bind the TLS
certificate to the configured host. Substitute the actual trust paths, issuer
and catalog records. The bearer expiry must fall within the Run deadline and
within five minutes. Omit `side_effect_call_id` and list only non-side-effecting
tools for read-only access.

```json
{
  "http": {"address": ":8443", "read_timeout": "5s"},
  "mcp": {"request_timeout": "40s"},
  "authorization": {"timeout": "25s"},
  "downstream": {"request_timeout": "8s", "response_header_timeout": "8s"},
  "run_gateway": {
    "tenant_id": "<tenant UUID>",
    "subject": "<Run initiator UUID>",
    "agent_id": "<approved agent UUID>",
    "agent_version": "sha256:<approved manifest digest>",
    "run_id": "<Run UUID>",
    "workload_id": "<worker principal UUID>",
    "tools": [
      {"id": "github.pull.get", "version": "1.1.0"},
      {"id": "github.pull.comment", "version": "1.1.0"}
    ],
    "access": {
      "host": "tg.example.internal:8443",
      "cert_file": "/run/tg/tls.crt",
      "key_file": "/run/tg/tls.key",
      "token_sha256": "<SHA-256 of the opaque Run bearer>",
      "expires_at": "<RFC3339 Run bearer expiry>",
      "read_call_id": "qualification-read-01",
      "side_effect_call_id": "qualification-comment-01"
    },
    "seam_b": {
      "endpoint": "https://ag.example.internal:8443/v1/trusted/tools/authorize",
      "ca_file": "/run/ag/ca.crt",
      "client_cert_file": "/run/ag/client.crt",
      "client_key_file": "/run/ag/client.key",
      "policy_profile": "stable",
      "policy_version": "<active policy activation number>"
    },
    "github": {
      "endpoint": "https://10.10.10.10:54466",
      "ca_file": "/run/egress/ca.crt",
      "allow_private_address": true,
      "owner": "<scratch owner>",
      "instance_selector": "primary",
      "credential_selector": "primary",
      "projected_token_path": "/run/egress/token",
      "trusted_token_issuers": ["<Kubernetes service account issuer>"],
      "repositories": ["<owner>/<scratch repository>"]
    }
  }
}
```

```sh
thinkpixeltg --config /protected/tg.json
```

Provide `TPTG_DATABASE_URL` using the runtime secret store. Use
[the runtime settings](configuration.md) to tune deployment limits without a rebuild.

## Verify the user-visible workflow

Configure `thinkpixeltg-mcp --endpoint HTTPS_URL` for Codex if the harness
requires the stdio bridge. Give the bridge the Run bearer and public CA via its
private environment and the same MCP request and framing budgets as TG. List
the tools, invoke the exact get version on the scratch PR, and confirm the
provider receipt and the Codex response. If the run authorizes a comment, call
the exact comment version once and verify its expected body and count in the
PR. Preserve the logical call ID for the same intended action. An ambiguous
result requires independent provider inspection before issuing another write.

The current MCP result is bounded status. For a provider-confirmed response,
expect `state: post_tool`. The open-world GitHub payload stays behind the
post-tool processing boundary. Correlate TG's invocation, the AG decision and
the provider response separately. Retire the Run's endpoint and credential
after verification.
