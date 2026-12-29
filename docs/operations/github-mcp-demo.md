# Scratch GitHub PR and Codex MCP demo

The compiled TG demo runs the real GitHub adapters for one operator-selected
scratch PR. Use a dedicated TG PostgreSQL database and retain it across
restarts. The database holds the invocation claims that prevent a second
provider write with the same logical call ID.

## Prepare the gateway

On Linux, build with `make build`. Set `TPTG_DATABASE_URL` in the trusted TG
process environment. Create a private operator settings file. The identifiers in
this example stand for values supplied by the deployment.

```json
{
  "tenant_id": "<AG tenant UUID>",
  "subject": "<AG Run initiator UUID>",
  "agent_id": "<AG agent UUID>",
  "agent_version": "sha256:<resolved agent digest>",
  "run_id": "<AG Run UUID>",
  "workload_id": "<AG worker principal UUID>",
  "github_owner": "<scratch owner>",
  "github_repository": "<scratch repository name>",
  "github_pull_number": 1,
  "github_credential_ref": "env:TPTG_DEV_GITHUB_TOKEN",
  "socket": "/run/thinkpixeltg/demo/run.sock",
  "seam_b": {
    "endpoint": "https://ag-trusted.example:8443/v1/trusted/tools/authorize",
    "ca_file": "/protected/ag-server-ca.pem",
    "client_cert_file": "/protected/tg-client.pem",
    "client_key_file": "/protected/tg-client.key",
    "policy_profile": "stable",
    "policy_version": "1"
  }
}
```

Set the credential in TG's development provider, using
`env:TPTG_DEV_GITHUB_TOKEN` or `file:/protected/github-token`. A file must
contain only the token bytes. Use a credential scoped to the scratch repository
with read access to pull requests and permission to add an issue comment.
Keep the credential, private mTLS key, settings and database connection under
TG's OS identity. Give Codex access only to the bridge and its socket.

```sh
build/thinkpixeltg demo prepare /protected/tg-demo.json
```

Preparation applies the existing TG migrations and publishes the two compiled
tool versions using the configured database. Existing disabled exposures stay
disabled. The command can be run again on the same demo database.

## Run the live canary

```sh
build/thinkpixeltg demo canary /protected/tg-demo.json scratch-check-0001
```

This reads the scratch PR and posts the fixed comment `ThinkPixelTG live demo
canary.` The supplied prefix identifies the two intended calls. The command
prints their invocation IDs and provider receipt IDs on confirmed responses.
Check the comment in GitHub before choosing a new prefix after an uncertain
response. For a standalone operator canary, omit `seam_b` and use UUIDs
and an agent digest dedicated to that local run. The explicit operator command
then grants just the configured scratch tuple. MCP serving requires AG.

## Connect Codex to the governed Run

Give TG's client certificate a URI SAN that AG maps to a tenant principal with
the `trusted-tool-authorizer` role. Supply the currently running AG Run and its
worker principal. Use an AG policy that permits the required tool/version and
exact resource list. For the settings above, the list is
`["pull_number:1","repository:\"<scratch owner>/<scratch repository name>\""]`.
TG also pins the owner in the connector configuration and credential scope. AG authorizes every new call against the active Run and lease.
Calls requiring approval are blocked.

Create the socket directory as the TG service user in a service-owned path.
Set its group to the dedicated Codex bridge group and use mode `2750` so the
socket inherits that group. The resulting `0660` socket authenticates the
local channel by OS permissions. Give each Run a separate directory or socket
and stop the listener at the end of the demo.

```sh
build/thinkpixeltg demo serve /protected/tg-demo.json
```

Register the stdio process in the Codex configuration for this Run.

```toml
[mcp_servers.thinkpixeltg]
command = "/opt/thinkpixeltg/bin/thinkpixeltg-mcp"
args = ["/run/thinkpixeltg/demo/run.sock"]
```

Codex discovers `github.pull.get__1.0.0` and
`github.pull.comment__1.0.0`. A comment supplies `repository` as `owner/repo`,
plus `pull_number`, `body` and `thinkpixel_tool_call_id`. TG returns status such as `post_tool`
after a provider-confirmed response. Check the visible comment on the scratch PR.
See the [MCP contract](../contracts/mcp.md) and
[AG authorization contract](../contracts/thinkpixelag-authorization.md).
