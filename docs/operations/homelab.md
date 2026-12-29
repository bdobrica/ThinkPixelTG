# TG homelab deployment

This ARM64 installation uses the `thinkpixel-tg` namespace and a dedicated
PostgreSQL 18 instance with a 1 GiB `local-path` claim. The claim is local to one
node. PostgreSQL traffic uses the cluster network with TLS disabled. Network
policies limit access to the TG runtime and migration pods. The TG ClusterIP
service provides health and metrics for cluster operators.

## Publish and install

From a clean source revision, publish a multi-arch (`linux/amd64,linux/arm64`)
OCI image with SBOM and provenance attestations to `quay.io/bdobrica/thinkpixeltg`.
Use the resulting registry digest in all Kubernetes manifests.

**Via GitHub Actions (recommended for release candidates):** configure
`QUAY_USERNAME` and `QUAY_PASSWORD` repository secrets, then either push a
version tag (for example `git tag v0.1.0-rc.1 && git push origin v0.1.0-rc.1`)
or trigger the `Release Image` workflow via `workflow_dispatch`. The workflow
runs the full CI verification gate before publishing
`quay.io/bdobrica/thinkpixeltg:<version>` and `quay.io/bdobrica/thinkpixeltg:sha-<short-sha>`
and prints the immutable `@sha256:…` reference in the job summary.

**Locally with Docker Buildx:** log in with `docker login quay.io`, then run:

```sh
make image-push VERSION=v0.1.0-rc.1
```

For an ARM64-only homelab tag from the current commit:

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

## Connect a governed AR Attempt

Apply the provisions before starting a timed Run.

- Apply `mcp-https.yaml` for the HTTPS Service and its certificate, then export
  the public CA for Codex. Apply the ServiceAccount and AG egress policy from
  `run-gateway.yaml` before using its Pod template.
- Install TG's Seam B identity in Secret `tg-seam-b` and AG's server CA in
  ConfigMap `ag-server-ca`. Bind the client certificate's URI SAN to AG's
  trusted tool-authorizer role.
- Install the reviewed tool versions and tenant exposure using the
  [scratch qualification procedure](github-mcp-demo.md). Grant TG's database
  role the privileges in `runtime-grants.sql`.
- Start `github-relay.py` outside the TG image. Supply the exact scratch
  repository and PR, the private relay certificate, the pinned projected-token
  audience, and a Kubernetes context allowed to create TokenReviews. Mount the
  relay's public CA as ConfigMap `tg-github-relay-ca`. An operator with explicit
  write authorization can enable one exact body with a protected reservation.
- Give the trusted launcher `TPTG_HOMELAB_IMAGE`, the immutable TG image,
  and `TPTG_HOMELAB_FIXTURE`, a private operator JSON file. Its `tools` and
  `github` values use the Run gateway schema. Set `read_call_id` and, for an
  authorized write, `side_effect_call_id`. An optional `runtime` object supplies
  ordinary TG settings such as `mcp`, `authorization`, `downstream`, and `database`.

The launcher passes the AG Run, reserved Attempt, policy activation and deadline
as JSON on stdin to `run-mcp.py`. The script provisions the normal gateway
command with JSON configuration, applies an ingress policy for that exact
Attempt, and returns the short-lived bearer on protected stdout. When the
Attempt ends, run the same script with the same binding and `--cleanup`.
Store live-policy overrides in the operator-only file configured through
`TPTG_HOMELAB_POLICY_FILE`, bound to the exact Run.

Pass the bearer only to the bridge as `THINKPIXEL_TG_MCP_TOKEN` and its public
TLS trust path as `CODEX_CA_CERTIFICATE`. The bridge command is
`thinkpixeltg-mcp --endpoint https://thinkpixeltg-mcp.thinkpixel-tg.svc.cluster.local:8443/mcp`.
Give the sandbox only the DNS and TCP access it needs. Keep the egress
credential and AG client identity in the gateway's mounts.

Tune the [runtime settings](configuration.md) in the fixture JSON, or supply
environment overrides using the `tg-runtime-settings` ConfigMap. Keep the
bridge's request and framing budgets aligned. The same image handles these
settings on the next launch.
