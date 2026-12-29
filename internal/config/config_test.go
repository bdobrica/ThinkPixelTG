package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadPrecedence(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "config.json")
	if err := os.WriteFile(name, []byte(`{"mode":"development","http":{"address":"file:1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load([]string{"--config", name, "--http-address=flag:3"}, []string{"TPTG_HTTP_ADDRESS=env:2"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTP.Address != "flag:3" {
		t.Fatalf("address = %q", cfg.HTTP.Address)
	}
}

func TestRejectsUnknownInputs(t *testing.T) {
	t.Run("file field", func(t *testing.T) {
		name := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(name, []byte(`{"surprise":true}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load([]string{"--config", name}, nil); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("environment", func(t *testing.T) {
		if _, err := Load(nil, []string{"TPTG_SURPRISE=true"}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("flag", func(t *testing.T) {
		if _, err := Load([]string{"--surprise"}, nil); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestProductionRejectsDevelopmentAuth(t *testing.T) {
	if _, err := Load([]string{"--mode=production", "--dev-auth"}, nil); err == nil {
		t.Fatal("expected error")
	}
}

func TestStringRedactsSecrets(t *testing.T) {
	const canary = "SECRET_CANARY_7f98"
	cfg := Default()
	cfg.Database.URL = "postgres://user:" + canary + "@db/service"
	rendered := cfg.String()
	if strings.Contains(rendered, canary) || strings.Contains(rendered, "postgres://") {
		t.Fatalf("secret leaked: %s", rendered)
	}
	if !strings.Contains(rendered, "[REDACTED]") {
		t.Fatalf("redaction marker missing: %s", rendered)
	}
}

func TestDatabaseConfigurationFromEnvironment(t *testing.T) {
	cfg, err := Load(nil, []string{"TPTG_DATABASE_MAX_CONNECTIONS=7", "TPTG_DATABASE_STATEMENT_TIMEOUT=3s"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database.MaxConnections != 7 || cfg.Database.StatementTimeout.String() != "3s" {
		t.Fatalf("database configuration not applied: %+v", cfg.Database)
	}
}

func TestRuntimeBudgetsUseFileAndEnvironment(t *testing.T) {
	file := filepath.Join(t.TempDir(), "runtime.json")
	body := `{"http":{"read_timeout":"8s"},"mcp":{"request_timeout":"40s","framing_timeout":"6s"},"authorization":{"timeout":"20s"},"downstream":{"request_timeout":"8s"},"database":{"transaction_timeout":"25s"},"run_gateway":{}}`
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(nil, []string{
		"TPTG_CONFIG_FILE=" + file, "TPTG_DATABASE_URL=postgres://db/gateway",
		"TPTG_AUTHORIZATION_TIMEOUT=25s", "TPTG_HTTP_READ_TIMEOUT=10s",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MCP.ResponseTimeout() != 46*time.Second || cfg.Authorization.Timeout != Duration(25*time.Second) ||
		cfg.HTTP.ReadTimeout != 10*time.Second || cfg.Database.TransactionTimeout != 25*time.Second {
		t.Fatal("configured budget or precedence was lost")
	}
	if _, err := Load([]string{"--config", file}, []string{
		"TPTG_DATABASE_URL=postgres://db/gateway", "TPTG_MCP_REQUEST_TIMEOUT=15s",
	}); err == nil {
		t.Fatal("accepted an MCP budget shorter than its dependencies")
	}
}

func TestAllParametersConfigurableViaFileOrEnvironment(t *testing.T) {
	file := filepath.Join(t.TempDir(), "full.json")
	body := `{
		"mode": "production",
		"http": {
			"address": ":9443",
			"read_header_timeout": "3s",
			"read_timeout": "12s",
			"write_timeout": "25s",
			"idle_timeout": "45s",
			"shutdown_timeout": "10s",
			"max_header_bytes": 65536,
			"max_body_bytes": 524288,
			"max_concurrent_requests": 250
		},
		"telemetry": {
			"mode": "otlp",
			"endpoint": "otel.internal:4318",
			"otlp_insecure": true,
			"service_name": "thinkpixeltg-rc",
			"log_level": "debug"
		},
		"database": {
			"url": "postgres://db.internal/tg",
			"max_connections": 12,
			"min_connections": 2,
			"max_connection_lifetime": "30m",
			"max_connection_idle_time": "10m",
			"health_check_period": "30s",
			"connect_timeout": "4s",
			"readiness_timeout": "3s",
			"statement_timeout": "6s",
			"lock_timeout": "3s",
			"idle_transaction_timeout": "20s",
			"transaction_timeout": "15s",
			"shutdown_timeout": "7s",
			"migration_readiness_timeout": "20s"
		},
		"mcp": {
			"endpoint": "https://tg.internal:8443/mcp",
			"ca_file": "/etc/tg/ca.crt",
			"request_timeout": "30s",
			"framing_timeout": "6s",
			"setup_timeout": "4s"
		},
		"authorization": {
			"timeout": "12s",
			"max_body_bytes": 262144
		},
		"downstream": {
			"request_timeout": "9s",
			"connect_timeout": "3s",
			"response_header_timeout": "7s",
			"max_response_body_bytes": 131072,
			"max_connections_per_host": 8
		}
	}`
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	fromFile, err := Load([]string{"--config", file}, nil)
	if err != nil {
		t.Fatalf("load from file: %v", err)
	}
	fromEnv, err := Load(nil, []string{
		"TPTG_MODE=production",
		"TPTG_HTTP_ADDRESS=:9443",
		"TPTG_HTTP_READ_HEADER_TIMEOUT=3s",
		"TPTG_HTTP_READ_TIMEOUT=12s",
		"TPTG_HTTP_WRITE_TIMEOUT=25s",
		"TPTG_HTTP_IDLE_TIMEOUT=45s",
		"TPTG_HTTP_SHUTDOWN_TIMEOUT=10s",
		"TPTG_HTTP_MAX_HEADER_BYTES=65536",
		"TPTG_HTTP_MAX_BODY_BYTES=524288",
		"TPTG_HTTP_MAX_CONCURRENT_REQUESTS=250",
		"TPTG_TELEMETRY_MODE=otlp",
		"TPTG_TELEMETRY_ENDPOINT=otel.internal:4318",
		"TPTG_TELEMETRY_OTLP_INSECURE=true",
		"TPTG_TELEMETRY_SERVICE_NAME=thinkpixeltg-rc",
		"TPTG_TELEMETRY_LOG_LEVEL=debug",
		"TPTG_DATABASE_URL=postgres://db.internal/tg",
		"TPTG_DATABASE_MAX_CONNECTIONS=12",
		"TPTG_DATABASE_MIN_CONNECTIONS=2",
		"TPTG_DATABASE_MAX_CONNECTION_LIFETIME=30m",
		"TPTG_DATABASE_MAX_CONNECTION_IDLE_TIME=10m",
		"TPTG_DATABASE_HEALTH_CHECK_PERIOD=30s",
		"TPTG_DATABASE_CONNECT_TIMEOUT=4s",
		"TPTG_DATABASE_READINESS_TIMEOUT=3s",
		"TPTG_DATABASE_STATEMENT_TIMEOUT=6s",
		"TPTG_DATABASE_LOCK_TIMEOUT=3s",
		"TPTG_DATABASE_IDLE_TRANSACTION_TIMEOUT=20s",
		"TPTG_DATABASE_TRANSACTION_TIMEOUT=15s",
		"TPTG_DATABASE_SHUTDOWN_TIMEOUT=7s",
		"TPTG_DATABASE_MIGRATION_READINESS_TIMEOUT=20s",
		"TPTG_MCP_ENDPOINT=https://tg.internal:8443/mcp",
		"TPTG_MCP_CA_FILE=/etc/tg/ca.crt",
		"TPTG_MCP_REQUEST_TIMEOUT=30s",
		"TPTG_MCP_FRAMING_TIMEOUT=6s",
		"TPTG_MCP_SETUP_TIMEOUT=4s",
		"TPTG_AUTHORIZATION_TIMEOUT=12s",
		"TPTG_AUTHORIZATION_MAX_BODY_BYTES=262144",
		"TPTG_DOWNSTREAM_REQUEST_TIMEOUT=9s",
		"TPTG_DOWNSTREAM_CONNECT_TIMEOUT=3s",
		"TPTG_DOWNSTREAM_RESPONSE_HEADER_TIMEOUT=7s",
		"TPTG_DOWNSTREAM_MAX_RESPONSE_BODY_BYTES=131072",
		"TPTG_DOWNSTREAM_MAX_CONNECTIONS_PER_HOST=8",
	})
	if err != nil {
		t.Fatalf("load from env: %v", err)
	}
	fromFile.ConfigFile = ""
	if fromFile != fromEnv {
		t.Fatalf("file and env configuration diverged:\nfile=%+v\nenv =%+v", fromFile, fromEnv)
	}
}

func TestRejectsInvalidExtendedLimits(t *testing.T) {
	cases := [][]string{
		{"TPTG_HTTP_MAX_CONCURRENT_REQUESTS=0"},
		{"TPTG_HTTP_MAX_CONCURRENT_REQUESTS=1001"},
		{"TPTG_TELEMETRY_LOG_LEVEL=verbose"},
		{"TPTG_TELEMETRY_SERVICE_NAME= "},
		{"TPTG_TELEMETRY_OTLP_INSECURE=notabool"},
		{"TPTG_AUTHORIZATION_MAX_BODY_BYTES=512"},
		{"TPTG_DOWNSTREAM_MAX_RESPONSE_BODY_BYTES=512"},
		{"TPTG_DOWNSTREAM_MAX_CONNECTIONS_PER_HOST=0"},
		{"TPTG_DOWNSTREAM_MAX_CONNECTIONS_PER_HOST=251"},
	}
	for _, env := range cases {
		if _, err := Load(nil, env); err == nil {
			t.Fatalf("expected validation error for %v", env)
		}
	}
}
