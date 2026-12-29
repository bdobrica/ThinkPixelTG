BEGIN;
GRANT SELECT ON tenant_tool_exposures, tool_versions, execution_results TO tg_runtime;
GRANT SELECT, INSERT, UPDATE ON invocations, idempotency_records TO tg_runtime;
GRANT INSERT ON authorization_decisions, audit_events, outbox_messages TO tg_runtime;
COMMIT;
