# Runtime configuration

The gateway (`thinkpixeltg`), migration command (`migrate`), and MCP bridge
(`thinkpixeltg-mcp`) read configuration at startup. Use
`--config /absolute/path/config.json` or `TPTG_CONFIG_FILE`. Every runtime
parameter is configurable through either the JSON configuration file or
`TPTG_*` environment variables. Precedence is defaults, JSON, environment,
then supported command-line flags. Start a new process or roll the Deployment
after editing configuration. Reuse the same binary or image. Keep the file and
process environment operator-controlled. Store database URLs and key material
in the deployment's secret store.

The standard gateway command is `thinkpixeltg`. To serve Run-bound MCP, install
the trusted Run's `run_gateway` configuration and listen on HTTPS. Omit
`run_gateway` for installations without a bound Run. `TPTG_RUN_GATEWAY` accepts
the entire JSON object as a replacement. See the [MCP configuration example](github-mcp-demo.md)
for Run binding, authorized tools, connector destination, and TLS files.
Only the projected credential path and the MCP bearer digest go in TG's configuration.

For `thinkpixeltg-mcp`, configure the target endpoint via `mcp.endpoint`,
`TPTG_MCP_ENDPOINT`, or `--endpoint`, and the server CA bundle path via
`mcp.ca_file` or `TPTG_MCP_CA_FILE` (falling back to `CODEX_CA_CERTIFICATE`
when unset). Supply the short-lived Run bearer strictly through the process
environment (`THINKPIXEL_TG_MCP_TOKEN`), never in JSON configuration files.

All durations are Go duration strings such as `250ms` and `25s`.

| JSON field | Environment variable | Default |
| --- | --- | --- |
| `mode` | `TPTG_MODE` | `development` (`production` requires `database.url`) |
| `http.address` | `TPTG_HTTP_ADDRESS` | `127.0.0.1:8080` for the binary, `:8080` in the image |
| `http.read_header_timeout` | `TPTG_HTTP_READ_HEADER_TIMEOUT` | `5s` |
| `http.read_timeout` | `TPTG_HTTP_READ_TIMEOUT` | `15s` |
| `http.write_timeout` | `TPTG_HTTP_WRITE_TIMEOUT` | `30s` |
| `http.idle_timeout` | `TPTG_HTTP_IDLE_TIMEOUT` | `60s` |
| `http.shutdown_timeout` | `TPTG_HTTP_SHUTDOWN_TIMEOUT` | `15s` |
| `http.max_header_bytes` | `TPTG_HTTP_MAX_HEADER_BYTES` | `1048576` |
| `http.max_body_bytes` | `TPTG_HTTP_MAX_BODY_BYTES` | `1048576` |
| `http.max_concurrent_requests` | `TPTG_HTTP_MAX_CONCURRENT_REQUESTS` | `1000` |
| `telemetry.mode` | `TPTG_TELEMETRY_MODE` | `noop` (`noop`, `local`, or `otlp`) |
| `telemetry.endpoint` | `TPTG_TELEMETRY_ENDPOINT` | empty (required when `telemetry.mode=otlp`) |
| `telemetry.otlp_insecure` | `TPTG_TELEMETRY_OTLP_INSECURE` | `false` |
| `telemetry.service_name` | `TPTG_TELEMETRY_SERVICE_NAME` | `thinkpixeltg` |
| `telemetry.log_level` | `TPTG_TELEMETRY_LOG_LEVEL` | `info` (`debug`, `info`, `warn`, or `error`) |
| `database.url` | `TPTG_DATABASE_URL` | empty (required in `production` or with `run_gateway`) |
| `database.max_connections` | `TPTG_DATABASE_MAX_CONNECTIONS` | `20` |
| `database.min_connections` | `TPTG_DATABASE_MIN_CONNECTIONS` | `0` |
| `database.max_connection_lifetime` | `TPTG_DATABASE_MAX_CONNECTION_LIFETIME` | `1h` |
| `database.max_connection_idle_time` | `TPTG_DATABASE_MAX_CONNECTION_IDLE_TIME` | `30m` |
| `database.health_check_period` | `TPTG_DATABASE_HEALTH_CHECK_PERIOD` | `1m` |
| `database.connect_timeout` | `TPTG_DATABASE_CONNECT_TIMEOUT` | `5s` |
| `database.readiness_timeout` | `TPTG_DATABASE_READINESS_TIMEOUT` | `2s` |
| `database.statement_timeout` | `TPTG_DATABASE_STATEMENT_TIMEOUT` | `5s` |
| `database.lock_timeout` | `TPTG_DATABASE_LOCK_TIMEOUT` | `2s` |
| `database.idle_transaction_timeout` | `TPTG_DATABASE_IDLE_TRANSACTION_TIMEOUT` | `15s` |
| `database.transaction_timeout` | `TPTG_DATABASE_TRANSACTION_TIMEOUT` | `10s` |
| `database.shutdown_timeout` | `TPTG_DATABASE_SHUTDOWN_TIMEOUT` | `5s` |
| `database.migration_readiness_timeout` | `TPTG_DATABASE_MIGRATION_READINESS_TIMEOUT` | `15s` |
| `authorization.timeout` | `TPTG_AUTHORIZATION_TIMEOUT` | `5s` |
| `authorization.max_body_bytes` | `TPTG_AUTHORIZATION_MAX_BODY_BYTES` | `1048576` |
| `downstream.request_timeout` | `TPTG_DOWNSTREAM_REQUEST_TIMEOUT` | `5s` |
| `downstream.connect_timeout` | `TPTG_DOWNSTREAM_CONNECT_TIMEOUT` | `2s` |
| `downstream.response_header_timeout` | `TPTG_DOWNSTREAM_RESPONSE_HEADER_TIMEOUT` | `4s` |
| `downstream.max_response_body_bytes` | `TPTG_DOWNSTREAM_MAX_RESPONSE_BODY_BYTES` | `65536` |
| `downstream.max_connections_per_host` | `TPTG_DOWNSTREAM_MAX_CONNECTIONS_PER_HOST` | `2` |
| `mcp.endpoint` | `TPTG_MCP_ENDPOINT` | empty (bridge target HTTPS URL) |
| `mcp.ca_file` | `TPTG_MCP_CA_FILE` | empty (falls back to `CODEX_CA_CERTIFICATE`) |
| `mcp.request_timeout` | `TPTG_MCP_REQUEST_TIMEOUT` | `10s` |
| `mcp.framing_timeout` | `TPTG_MCP_FRAMING_TIMEOUT` | `5s` |
| `mcp.setup_timeout` | `TPTG_MCP_SETUP_TIMEOUT` | `5s` |
| `run_gateway` | `TPTG_RUN_GATEWAY` | `null` (JSON object; replaces whole binding) |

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

### Recorded playback for a standing gateway

Set `standing_gateway.replay_recording_file` to an absolute path on a protected
mount. Use the exact bytes of an immutable XP 1.2.0 recording of up to 256 KiB
with one interaction for the standing gateway's single pinned read-only tool.
TG validates the input and output against that tool version at startup.

Set `control_auth_token_file` and provision the normal MCP TLS and AG Seam B
client identity. Omit the live GitHub endpoint and credential paths. Give the
gateway network access to AG and its database and restrict access to the
trusted control listener. See the [versioned receipt](../contracts/mcp.md#recorded-one-call-budget-receipt).
