# TG homelab deployment

This ARM64 installation uses the `thinkpixel-tg` namespace and a dedicated
PostgreSQL 18 instance with a 1 GiB `local-path` claim. The claim is local to one
node. PostgreSQL traffic uses the cluster network with TLS disabled. Network
policies limit access to the TG runtime and migration pods. The TG ClusterIP
service provides health and metrics for cluster operators.

## Publish and install

From a clean source revision, publish the image with the authenticated Docker
client. Use the resulting registry digest in all Kubernetes manifests.

```sh
rev=$(git rev-parse HEAD)
tag="homelab-$(git rev-parse --short=12 HEAD)"
docker buildx build --platform linux/arm64 --push \
  --build-arg VCS_REF="$rev" --build-arg VERSION="$tag" \
  --tag "quay.io/bdobrica/thinkpixeltg:$tag" .
```

Run the following with a `kubectl` context that targets the homelab. Set `image`
to the full `quay.io/bdobrica/thinkpixeltg@sha256:…` reference from the build.
Create the bootstrap Secrets once. Keep them with the data volume because
PostgreSQL creates the roles during first initialization.

```sh
assets=deployments/kubernetes/homelab
digest=${image##*:}
job="tg-migrate-$(printf '%.12s' "$digest")"
awk '/^---/{exit} {print}' "$assets/database.yaml" | kubectl apply --server-side -f -
kubectl apply --server-side -f "$assets/network.yaml"
python3 "$assets/bootstrap-secrets.py" | kubectl create -f -
kubectl apply --server-side -f "$assets/database.yaml"
kubectl -n thinkpixel-tg rollout status statefulset/postgres --timeout=180s
sed -e "s|TG_IMAGE|$image|g" -e "s/tg-migrate-IMAGE_REVISION/$job/" \
  "$assets/migrate.yaml" | kubectl apply --server-side -f -
kubectl -n thinkpixel-tg wait --for=condition=complete "job/$job" --timeout=180s
sed "s|TG_IMAGE|$image|g" "$assets/gateway.yaml" | kubectl apply --server-side -f -
kubectl -n thinkpixel-tg rollout status deployment/thinkpixeltg --timeout=180s
```

For subsequent image rollouts, start at the migration Job. The migration Job
gets the schema owner credential. The HTTP process gets the limited runtime
credential. Verify `/livez` and `/readyz` over a port forward.

```sh
kubectl -n thinkpixel-tg port-forward svc/thinkpixeltg 18080:8080
```

## Run a governed MCP smoke test

The operator smoke uses a time-limited Pod and `kubectl exec` over an authenticated
operator session. Use the [scratch PR runbook](github-mcp-demo.md) for the settings
schema. Set the socket path to `/run/tg/socket/run.sock`, the credential reference
to `file:/var/run/tg-github/token`, and the AG endpoint to
`https://thinkpixelag.thinkpixel-ag.svc.cluster.local:8443/v1/trusted/tools/authorize`.
Use the Run’s active lease, resolved agent identity and current policy activation.
Provision the `tg-seam-b` Secret with `tls.crt` and `tls.key` and put the AG
server trust root in the `ag-server-ca` ConfigMap under `ca.crt`. Give the
client certificate a URI SAN mapped to AG’s `trusted-tool-authorizer` role. The
GitHub token is optional for the authorization smoke. A live provider check needs
the scratch-only `tg-scratch-github` Secret with key `token` and a network path to
`api.github.com:443` scoped to the demo pod.

```sh
kubectl -n thinkpixel-tg create configmap tg-demo-run --from-file=config.json
kubectl -n thinkpixel-tg exec -i postgres-0 -- sh -ec \
  'PGPASSWORD="$TG_MIGRATION_PASSWORD" psql -h 127.0.0.1 -U tg_migrator -d thinkpixeltg -v ON_ERROR_STOP=1' \
  < "$assets/demo-grants.sql"
sed -e "s|TG_IMAGE|$image|g" -e 's/RUN_REVISION/01/' \
  "$assets/demo-prepare.yaml" | kubectl apply --server-side -f -
kubectl -n thinkpixel-tg wait --for=condition=complete job/tg-demo-prepare-01 --timeout=120s
sed "s|TG_IMAGE|$image|g" "$assets/demo-run.yaml" | kubectl apply --server-side -f -
kubectl -n thinkpixel-tg wait --for=condition=ready pod/tg-demo-run --timeout=120s
```

Use this stdio command under the operator’s identity.

```sh
kubectl -n thinkpixel-tg exec -i tg-demo-run -- /thinkpixeltg-mcp /run/tg/socket/run.sock
```

The one-Run Pod has a 30-minute cap. Remove it at the end of the smoke test and
retain the database for invocation evidence.

## Connect a governed AR Attempt

Apply `mcp-https.yaml` and wait for certificate `tg-mcp-tls` to become Ready.
Export its public `ca.crt` for the pinned AR Codex trust bundle. The private key
stays in the TG namespace. The sandbox profile needs DNS and TCP 8443 access
to `thinkpixeltg-mcp.thinkpixel-tg.svc.cluster.local`.

The trusted AR launcher invokes `run-mcp.py` after claiming the AG Run and
reserving the Attempt. Pass the Run, Attempt, tenant, subject, agent, approved
version digest, worker, active policy version and deadline on standard input.
Set `TPTG_HOMELAB_IMAGE` to the immutable TG image reference. The hook installs
the Run configuration and exact Attempt ingress policy. It places the Run pod
on the TG database node and waits for verified mTLS to AG's trusted listener
before accepting Codex connections. The hook waits for TG readiness
and returns the bearer on its protected standard output. Give it only to Codex
in the fenced START as `THINKPIXEL_TG_MCP_TOKEN`. Include the compiled
`thinkpixeltg-mcp` binary in the pinned guest image and configure Codex using
the following stdio settings. The bridge reads the pinned CA bundle from
`CODEX_CA_CERTIFICATE`.

```toml
[mcp_servers.thinkpixeltg]
command = "/usr/local/bin/thinkpixeltg-mcp"
args = ["--endpoint", "https://thinkpixeltg-mcp.thinkpixel-tg.svc.cluster.local:8443/mcp"]
env_vars = ["THINKPIXEL_TG_MCP_TOKEN", "CODEX_CA_CERTIFICATE"]
required = true
```

Invoke the hook with `--cleanup` and the same Run and Attempt IDs when the
Attempt retires. Use `homelab-suite-read-01` and `homelab-suite-comment-01`
as the `thinkpixel_tool_call_id` for the two demo actions.

### Set the homelab timeout profile

The prepare Job and per-Run TG Pod read environment settings from the optional
`tg-demo-timeouts` ConfigMap. Set the same MCP dispatch value on the AR
controller so it passes that value to the bridge. Changes apply to new Pods
and Attempts. Existing images accept the new values at startup.

| Environment variable | Default | Slow homelab |
|---|---|---|
| `TPTG_MCP_REQUEST_TIMEOUT` | `10s` | `40s` |
| `TPTG_DEMO_AG_TIMEOUT` | `5s` | `20s` |
| `TPTG_DEMO_GITHUB_TIMEOUT` | `5s` | `8s` |
| `TPTG_DATABASE_STATEMENT_TIMEOUT` | `5s` | `12s` |
| `TPTG_DATABASE_LOCK_TIMEOUT` | `2s` | `5s` |
| `TPTG_DEMO_READ_VERSION` | `1.0.0` | `1.0.1` |
| `TPTG_DEMO_READ_DEADLINE` | `5s` | `25s` |

Use Go durations, such as `40s`. MCP, AG, GitHub and catalog read budgets
accept whole milliseconds from one second to two minutes. Choose an MCP
budget that covers the AG and GitHub waits plus database work. The bridge
derives its response and round-trip deadlines from the MCP setting.

An AG transport timeout above five seconds requires a corresponding published
read deadline. Configure both read version and read deadline before running
`demo prepare`, and have AG review that exact new version. Preparing a
different definition for a published version fails. The comment tool
continues to use its original published version and decision bounds.

If AG activates a Run-specific policy after admission, set
`TPTG_HOMELAB_POLICY_FILE` to an operator-owned mode `0600` JSON file with
`run_id` and the newer `policy_version`. The hook uses the override only for
that Run's Seam B calls. AR retains the policy version issued with the grant.

The operator can keep GitHub CLI credentials on the workstation by running
`github-relay.py` behind a temporary SSH reverse tunnel. Its HTTPS certificate
must validate for the configured control-plane IP. Put only its public CA in
`tg-github-relay-ca` (key `ca.crt`) and its separate random bearer in
`tg-scratch-github` (key `token`). Store exactly the 43 base64url bearer bytes
without a trailing newline. The development credential provider reads the
mounted file byte for byte. Set `TPTG_HOMELAB_RELAY=1` for the hook,
which permits egress to the relay on `10.10.10.10:54466`. The relay accepts
only the reviewed scratch PR read by default. For the approved comment proof,
use a protected, new `--write-marker` path to allow one POST of the exact demo
body. If the POST outcome is uncertain, check the PR before permitting a new
write. Stop the tunnel and relay and remove their projected resources after
the smoke test.

See the [deployment evidence](../homelab-deployment-evidence.md) for the
verified image digest and installation results.
