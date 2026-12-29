# Runtime configuration

The gateway, migration command, and MCP bridge read configuration at startup.
Use `--config /absolute/path/config.json` or `TPTG_CONFIG_FILE`. Precedence is
defaults, JSON, environment, then supported command-line flags. Start a new
process or roll the Deployment after editing configuration. Reuse the same
binary or image. Keep the file and process environment operator-controlled.
Store database URLs and key material in the deployment's secret store.

The standard gateway command is `thinkpixeltg`. To serve Run-bound MCP, install
the trusted Run's `run_gateway` configuration and listen on HTTPS. Omit
`run_gateway` for installations without a bound Run. `TPTG_RUN_GATEWAY` accepts
the entire JSON object as a replacement. See the [MCP configuration example](github-mcp-demo.md)
for Run binding, authorized tools, connector destination, and TLS files.
Only the projected credential path and the MCP bearer digest go in TG's configuration.

All durations are Go duration strings such as `250ms` and `25s`.

| JSON field | Environment variable | Default |
| --- | --- | --- |
| `http.address` | `TPTG_HTTP_ADDRESS` | `127.0.0.1:8080` for the binary, `:8080` in the image |
| `http.read_header_timeout` | `TPTG_HTTP_READ_HEADER_TIMEOUT` | `5s` |
| `http.read_timeout` | `TPTG_HTTP_READ_TIMEOUT` | `15s` |
| `http.write_timeout` | `TPTG_HTTP_WRITE_TIMEOUT` | `30s` |
| `http.idle_timeout` | `TPTG_HTTP_IDLE_TIMEOUT` | `60s` |
| `http.shutdown_timeout` | `TPTG_HTTP_SHUTDOWN_TIMEOUT` | `15s` |
| `http.max_header_bytes` | `TPTG_HTTP_MAX_HEADER_BYTES` | `1048576` |
| `http.max_body_bytes` | `TPTG_HTTP_MAX_BODY_BYTES` | `1048576` |
| `database.connect_timeout` | `TPTG_DATABASE_CONNECT_TIMEOUT` | `5s` |
| `database.readiness_timeout` | `TPTG_DATABASE_READINESS_TIMEOUT` | `2s` |
| `database.statement_timeout` | `TPTG_DATABASE_STATEMENT_TIMEOUT` | `5s` |
| `database.lock_timeout` | `TPTG_DATABASE_LOCK_TIMEOUT` | `2s` |
| `database.idle_transaction_timeout` | `TPTG_DATABASE_IDLE_TRANSACTION_TIMEOUT` | `15s` |
| `database.transaction_timeout` | `TPTG_DATABASE_TRANSACTION_TIMEOUT` | `10s` |
| `database.shutdown_timeout` | `TPTG_DATABASE_SHUTDOWN_TIMEOUT` | `5s` |
| `database.migration_readiness_timeout` | `TPTG_DATABASE_MIGRATION_READINESS_TIMEOUT` | `15s` |
| `authorization.timeout` | `TPTG_AUTHORIZATION_TIMEOUT` | `5s` |
| `downstream.request_timeout` | `TPTG_DOWNSTREAM_REQUEST_TIMEOUT` | `5s` |
| `downstream.connect_timeout` | `TPTG_DOWNSTREAM_CONNECT_TIMEOUT` | `2s` |
| `downstream.response_header_timeout` | `TPTG_DOWNSTREAM_RESPONSE_HEADER_TIMEOUT` | `4s` |
| `mcp.request_timeout` | `TPTG_MCP_REQUEST_TIMEOUT` | `10s` |
| `mcp.framing_timeout` | `TPTG_MCP_FRAMING_TIMEOUT` | `5s` |
| `mcp.setup_timeout` | `TPTG_MCP_SETUP_TIMEOUT` | `5s` |

The Run gateway's request budget must cover its authorization and downstream
request budgets. Size it for PostgreSQL commits and response delivery too.
Set the bridge and gateway to the same MCP request and framing budgets. The
bridge also allows setup time for its complete exchange. The REST write
timeout remains bounded at 30 seconds.

Seam B waits at most its configured timeout and the published tool deadline.
The invocation's caller context, Run expiry, and current AG decision expiry
continue to bound execution. A reviewed tool deadline belongs to the immutable
catalog version. Publish and authorize a new version to change it. Tune
deployment wait times independently of tool publication.
