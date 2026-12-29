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
retain the database for invocation evidence. AR needs its own authenticated
Run-bound transport before sandboxed Codex can invoke TG in the homelab.

See the [deployment evidence](../homelab-deployment-evidence.md) for the
verified image digest and installation results.
