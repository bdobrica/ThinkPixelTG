// Package config loads and validates runtime configuration.
package config

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

type Mode string

const (
	ModeDevelopment Mode = "development"
	ModeProduction  Mode = "production"
)

type Config struct {
	Mode            Mode
	HTTP            HTTP
	Telemetry       Telemetry
	Database        Database
	MCP             MCP
	Authorization   Authorization
	Downstream      Downstream
	RunGateway      *RunGateway
	StandingGateway *StandingGateway
	ConfigFile      string
}

type HTTP struct {
	Address               string
	ReadHeaderTimeout     time.Duration
	ReadTimeout           time.Duration
	WriteTimeout          time.Duration
	IdleTimeout           time.Duration
	ShutdownTimeout       time.Duration
	MaxHeaderBytes        int
	MaxBodyBytes          int64
	MaxConcurrentRequests int
}

type Telemetry struct {
	Mode         string
	Endpoint     string
	OTLPInsecure bool
	ServiceName  string
	LogLevel     string
}

type Database struct {
	URL                       string
	MaxConnections            int32
	MinConnections            int32
	MaxConnectionLifetime     time.Duration
	MaxConnectionIdleTime     time.Duration
	HealthCheckPeriod         time.Duration
	ConnectTimeout            time.Duration
	ReadinessTimeout          time.Duration
	StatementTimeout          time.Duration
	LockTimeout               time.Duration
	IdleTransactionTimeout    time.Duration
	TransactionTimeout        time.Duration
	ShutdownTimeout           time.Duration
	MigrationReadinessTimeout Duration
}

type fileConfig struct {
	Mode            *Mode            `json:"mode"`
	HTTP            *fileHTTP        `json:"http"`
	Telemetry       *fileTelemetry   `json:"telemetry"`
	Database        *fileDatabase    `json:"database"`
	MCP             json.RawMessage  `json:"mcp"`
	Authorization   json.RawMessage  `json:"authorization"`
	Downstream      json.RawMessage  `json:"downstream"`
	RunGateway      *RunGateway      `json:"run_gateway"`
	StandingGateway *StandingGateway `json:"standing_gateway"`
}

type fileHTTP struct {
	Address               *string `json:"address"`
	ReadHeaderTimeout     *string `json:"read_header_timeout"`
	ReadTimeout           *string `json:"read_timeout"`
	WriteTimeout          *string `json:"write_timeout"`
	IdleTimeout           *string `json:"idle_timeout"`
	ShutdownTimeout       *string `json:"shutdown_timeout"`
	MaxHeaderBytes        *int    `json:"max_header_bytes"`
	MaxBodyBytes          *int64  `json:"max_body_bytes"`
	MaxConcurrentRequests *int    `json:"max_concurrent_requests"`
}

type fileTelemetry struct {
	Mode         *string `json:"mode"`
	Endpoint     *string `json:"endpoint"`
	OTLPInsecure *bool   `json:"otlp_insecure"`
	ServiceName  *string `json:"service_name"`
	LogLevel     *string `json:"log_level"`
}

type fileDatabase struct {
	URL                       *string   `json:"url"`
	MaxConnections            *int32    `json:"max_connections"`
	MinConnections            *int32    `json:"min_connections"`
	MaxConnectionLifetime     *string   `json:"max_connection_lifetime"`
	MaxConnectionIdleTime     *string   `json:"max_connection_idle_time"`
	HealthCheckPeriod         *string   `json:"health_check_period"`
	ConnectTimeout            *string   `json:"connect_timeout"`
	ReadinessTimeout          *string   `json:"readiness_timeout"`
	StatementTimeout          *string   `json:"statement_timeout"`
	LockTimeout               *string   `json:"lock_timeout"`
	IdleTransactionTimeout    *string   `json:"idle_transaction_timeout"`
	TransactionTimeout        *string   `json:"transaction_timeout"`
	ShutdownTimeout           *string   `json:"shutdown_timeout"`
	MigrationReadinessTimeout *Duration `json:"migration_readiness_timeout"`
}

func Default() Config {
	return Config{
		Mode:          ModeDevelopment,
		MCP:           MCP{RequestTimeout: Duration(10 * time.Second), FramingTimeout: Duration(5 * time.Second), SetupTimeout: Duration(5 * time.Second)},
		Authorization: Authorization{Timeout: Duration(5 * time.Second), MaxBodyBytes: 1 << 20},
		Downstream:    Downstream{RequestTimeout: Duration(5 * time.Second), ConnectTimeout: Duration(2 * time.Second), ResponseHeaderTimeout: Duration(4 * time.Second), MaxResponseBodyBytes: 64 << 10, MaxConnectionsPerHost: 2},
		HTTP: HTTP{
			Address:               "127.0.0.1:8080",
			ReadHeaderTimeout:     5 * time.Second,
			ReadTimeout:           15 * time.Second,
			WriteTimeout:          30 * time.Second,
			IdleTimeout:           60 * time.Second,
			ShutdownTimeout:       15 * time.Second,
			MaxHeaderBytes:        1 << 20,
			MaxBodyBytes:          1 << 20,
			MaxConcurrentRequests: 1000,
		},
		Telemetry: Telemetry{Mode: "noop", ServiceName: "thinkpixeltg", LogLevel: "info"},
		Database: Database{
			MaxConnections: 20, MinConnections: 0,
			MaxConnectionLifetime: time.Hour, MaxConnectionIdleTime: 30 * time.Minute,
			HealthCheckPeriod: time.Minute, ConnectTimeout: 5 * time.Second,
			ReadinessTimeout: 2 * time.Second, StatementTimeout: 5 * time.Second,
			LockTimeout: 2 * time.Second, IdleTransactionTimeout: 15 * time.Second,
			TransactionTimeout: 10 * time.Second, ShutdownTimeout: 5 * time.Second, MigrationReadinessTimeout: Duration(15 * time.Second),
		},
	}
}

// Load applies defaults, an optional JSON file, TPTG_ environment variables,
// and flags in that order. Callers pass os.Environ() explicitly for testability.
func Load(args, environ []string) (Config, error) {
	cfg := Default()
	fileName, err := configFileArg(args)
	if err != nil {
		return Config{}, err
	}
	if fileName == "" {
		for _, entry := range environ {
			if value, ok := strings.CutPrefix(entry, "TPTG_CONFIG_FILE="); ok {
				fileName = value
			}
		}
	}
	if fileName != "" {
		if err := applyFile(&cfg, fileName); err != nil {
			return Config{}, err
		}
		cfg.ConfigFile = fileName
	}
	if err := applyEnvironment(&cfg, environ); err != nil {
		return Config{}, err
	}
	if err := applyFlags(&cfg, args); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func configFileArg(args []string) (string, error) {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "--config" || arg == "-config" {
			if index+1 >= len(args) {
				return "", errors.New("flag --config requires a value")
			}
			return args[index+1], nil
		}
		if strings.HasPrefix(arg, "--config=") || strings.HasPrefix(arg, "-config=") {
			return strings.SplitN(arg, "=", 2)[1], nil
		}
	}
	return "", nil
}

func applyFile(cfg *Config, name string) error {
	file, err := os.Open(name)
	if err != nil {
		return fmt.Errorf("open config file: %w", err)
	}
	defer func() { _ = file.Close() }()
	const maxFileBytes = 1 << 20
	limited := &io.LimitedReader{R: file, N: maxFileBytes + 1}
	decoder := json.NewDecoder(limited)
	decoder.DisallowUnknownFields()
	var input fileConfig
	if err := decoder.Decode(&input); err != nil {
		return fmt.Errorf("decode config file: %w", err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return err
	}
	if limited.N == 0 {
		return errors.New("config file exceeds 1 MiB")
	}
	return input.apply(cfg)
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("decode config file: multiple JSON values")
		}
		return fmt.Errorf("decode config file: %w", err)
	}
	return nil
}

func (input fileConfig) apply(cfg *Config) error {
	if input.Mode != nil {
		cfg.Mode = *input.Mode
	}
	cfg.RunGateway = input.RunGateway
	cfg.StandingGateway = input.StandingGateway
	for _, section := range []struct {
		name   string
		data   json.RawMessage
		target any
	}{
		{"mcp", input.MCP, &cfg.MCP},
		{"authorization", input.Authorization, &cfg.Authorization},
		{"downstream", input.Downstream, &cfg.Downstream},
	} {
		if len(section.data) == 0 {
			continue
		}
		decoder := json.NewDecoder(strings.NewReader(string(section.data)))
		decoder.DisallowUnknownFields()
		if string(section.data) == "null" || decoder.Decode(section.target) != nil {
			return fmt.Errorf("invalid %s configuration", section.name)
		}
	}
	if input.HTTP != nil {
		if input.HTTP.Address != nil {
			cfg.HTTP.Address = *input.HTTP.Address
		}
		if input.HTTP.MaxHeaderBytes != nil {
			cfg.HTTP.MaxHeaderBytes = *input.HTTP.MaxHeaderBytes
		}
		if input.HTTP.MaxBodyBytes != nil {
			cfg.HTTP.MaxBodyBytes = *input.HTTP.MaxBodyBytes
		}
		if input.HTTP.MaxConcurrentRequests != nil {
			cfg.HTTP.MaxConcurrentRequests = *input.HTTP.MaxConcurrentRequests
		}
		for name, value := range map[string]*string{
			"read_header_timeout": input.HTTP.ReadHeaderTimeout, "read_timeout": input.HTTP.ReadTimeout,
			"write_timeout": input.HTTP.WriteTimeout, "idle_timeout": input.HTTP.IdleTimeout,
			"shutdown_timeout": input.HTTP.ShutdownTimeout,
		} {
			if value == nil {
				continue
			}
			duration, err := time.ParseDuration(*value)
			if err != nil {
				return fmt.Errorf("http.%s: %w", name, err)
			}
			switch name {
			case "read_header_timeout":
				cfg.HTTP.ReadHeaderTimeout = duration
			case "read_timeout":
				cfg.HTTP.ReadTimeout = duration
			case "write_timeout":
				cfg.HTTP.WriteTimeout = duration
			case "idle_timeout":
				cfg.HTTP.IdleTimeout = duration
			case "shutdown_timeout":
				cfg.HTTP.ShutdownTimeout = duration
			}
		}
	}
	if input.Telemetry != nil {
		if input.Telemetry.Mode != nil {
			cfg.Telemetry.Mode = *input.Telemetry.Mode
		}
		if input.Telemetry.Endpoint != nil {
			cfg.Telemetry.Endpoint = *input.Telemetry.Endpoint
		}
		if input.Telemetry.OTLPInsecure != nil {
			cfg.Telemetry.OTLPInsecure = *input.Telemetry.OTLPInsecure
		}
		if input.Telemetry.ServiceName != nil {
			cfg.Telemetry.ServiceName = *input.Telemetry.ServiceName
		}
		if input.Telemetry.LogLevel != nil {
			cfg.Telemetry.LogLevel = *input.Telemetry.LogLevel
		}
	}
	if input.Database != nil {
		if input.Database.MigrationReadinessTimeout != nil {
			cfg.Database.MigrationReadinessTimeout = *input.Database.MigrationReadinessTimeout
		}
		if input.Database.URL != nil {
			cfg.Database.URL = *input.Database.URL
		}
		if input.Database.MaxConnections != nil {
			cfg.Database.MaxConnections = *input.Database.MaxConnections
		}
		if input.Database.MinConnections != nil {
			cfg.Database.MinConnections = *input.Database.MinConnections
		}
		for name, value := range map[string]*string{
			"max_connection_lifetime": input.Database.MaxConnectionLifetime, "max_connection_idle_time": input.Database.MaxConnectionIdleTime,
			"health_check_period": input.Database.HealthCheckPeriod, "connect_timeout": input.Database.ConnectTimeout,
			"readiness_timeout": input.Database.ReadinessTimeout, "statement_timeout": input.Database.StatementTimeout,
			"lock_timeout": input.Database.LockTimeout, "idle_transaction_timeout": input.Database.IdleTransactionTimeout,
			"transaction_timeout": input.Database.TransactionTimeout, "shutdown_timeout": input.Database.ShutdownTimeout,
		} {
			if value == nil {
				continue
			}
			duration, err := time.ParseDuration(*value)
			if err != nil {
				return fmt.Errorf("database.%s: %w", name, err)
			}
			switch name {
			case "max_connection_lifetime":
				cfg.Database.MaxConnectionLifetime = duration
			case "max_connection_idle_time":
				cfg.Database.MaxConnectionIdleTime = duration
			case "health_check_period":
				cfg.Database.HealthCheckPeriod = duration
			case "connect_timeout":
				cfg.Database.ConnectTimeout = duration
			case "readiness_timeout":
				cfg.Database.ReadinessTimeout = duration
			case "statement_timeout":
				cfg.Database.StatementTimeout = duration
			case "lock_timeout":
				cfg.Database.LockTimeout = duration
			case "idle_transaction_timeout":
				cfg.Database.IdleTransactionTimeout = duration
			case "transaction_timeout":
				cfg.Database.TransactionTimeout = duration
			case "shutdown_timeout":
				cfg.Database.ShutdownTimeout = duration
			}
		}
	}
	return nil
}

var envSetters = map[string]func(*Config, string) error{
	"TPTG_MODE":               func(c *Config, v string) error { c.Mode = Mode(v); return nil },
	"TPTG_HTTP_ADDRESS":       func(c *Config, v string) error { c.HTTP.Address = v; return nil },
	"TPTG_DATABASE_URL":       func(c *Config, v string) error { c.Database.URL = v; return nil },
	"TPTG_TELEMETRY_MODE":     func(c *Config, v string) error { c.Telemetry.Mode = v; return nil },
	"TPTG_TELEMETRY_ENDPOINT": func(c *Config, v string) error { c.Telemetry.Endpoint = v; return nil },
	"TPTG_TELEMETRY_OTLP_INSECURE": func(c *Config, v string) error {
		parsed, err := strconv.ParseBool(v)
		c.Telemetry.OTLPInsecure = parsed
		return err
	},
	"TPTG_TELEMETRY_SERVICE_NAME": func(c *Config, v string) error { c.Telemetry.ServiceName = v; return nil },
	"TPTG_TELEMETRY_LOG_LEVEL":    func(c *Config, v string) error { c.Telemetry.LogLevel = v; return nil },
	"TPTG_CONFIG_FILE":            func(*Config, string) error { return nil },
	"TPTG_RUN_GATEWAY":            setRunGateway,
	"TPTG_STANDING_GATEWAY":       setStandingGateway,
	"TPTG_MCP_ENDPOINT":           func(c *Config, v string) error { c.MCP.Endpoint = v; return nil },
	"TPTG_MCP_CA_FILE":            func(c *Config, v string) error { c.MCP.CAFile = v; return nil },
	"TPTG_MCP_REQUEST_TIMEOUT":    runtimeDuration(func(c *Config) *Duration { return &c.MCP.RequestTimeout }),
	"TPTG_MCP_FRAMING_TIMEOUT":    runtimeDuration(func(c *Config) *Duration { return &c.MCP.FramingTimeout }),
	"TPTG_MCP_SETUP_TIMEOUT":      runtimeDuration(func(c *Config) *Duration { return &c.MCP.SetupTimeout }),
	"TPTG_AUTHORIZATION_TIMEOUT":  runtimeDuration(func(c *Config) *Duration { return &c.Authorization.Timeout }),
	"TPTG_AUTHORIZATION_MAX_BODY_BYTES": func(c *Config, v string) error {
		parsed, err := strconv.ParseInt(v, 10, 64)
		c.Authorization.MaxBodyBytes = parsed
		return err
	},
	"TPTG_DOWNSTREAM_REQUEST_TIMEOUT":         runtimeDuration(func(c *Config) *Duration { return &c.Downstream.RequestTimeout }),
	"TPTG_DOWNSTREAM_CONNECT_TIMEOUT":         runtimeDuration(func(c *Config) *Duration { return &c.Downstream.ConnectTimeout }),
	"TPTG_DOWNSTREAM_RESPONSE_HEADER_TIMEOUT": runtimeDuration(func(c *Config) *Duration { return &c.Downstream.ResponseHeaderTimeout }),
	"TPTG_DOWNSTREAM_MAX_RESPONSE_BODY_BYTES": func(c *Config, v string) error {
		parsed, err := strconv.ParseInt(v, 10, 64)
		c.Downstream.MaxResponseBodyBytes = parsed
		return err
	},
	"TPTG_DOWNSTREAM_MAX_CONNECTIONS_PER_HOST": func(c *Config, v string) error {
		parsed, err := strconv.Atoi(v)
		c.Downstream.MaxConnectionsPerHost = parsed
		return err
	},
	"TPTG_DATABASE_MIGRATION_READINESS_TIMEOUT": runtimeDuration(func(c *Config) *Duration { return &c.Database.MigrationReadinessTimeout }),
	"TPTG_HTTP_READ_HEADER_TIMEOUT":             durationSetter(func(c *Config, v time.Duration) { c.HTTP.ReadHeaderTimeout = v }),
	"TPTG_HTTP_READ_TIMEOUT":                    durationSetter(func(c *Config, v time.Duration) { c.HTTP.ReadTimeout = v }),
	"TPTG_HTTP_WRITE_TIMEOUT":                   durationSetter(func(c *Config, v time.Duration) { c.HTTP.WriteTimeout = v }),
	"TPTG_HTTP_IDLE_TIMEOUT":                    durationSetter(func(c *Config, v time.Duration) { c.HTTP.IdleTimeout = v }),
	"TPTG_HTTP_SHUTDOWN_TIMEOUT":                durationSetter(func(c *Config, v time.Duration) { c.HTTP.ShutdownTimeout = v }),
	"TPTG_HTTP_MAX_HEADER_BYTES": func(c *Config, v string) error {
		parsed, err := strconv.Atoi(v)
		c.HTTP.MaxHeaderBytes = parsed
		return err
	},
	"TPTG_HTTP_MAX_BODY_BYTES": func(c *Config, v string) error {
		parsed, err := strconv.ParseInt(v, 10, 64)
		c.HTTP.MaxBodyBytes = parsed
		return err
	},
	"TPTG_HTTP_MAX_CONCURRENT_REQUESTS": func(c *Config, v string) error {
		parsed, err := strconv.Atoi(v)
		c.HTTP.MaxConcurrentRequests = parsed
		return err
	},
	"TPTG_DATABASE_MAX_CONNECTIONS": func(c *Config, v string) error {
		parsed, err := strconv.ParseInt(v, 10, 32)
		c.Database.MaxConnections = int32(parsed)
		return err
	},
	"TPTG_DATABASE_MIN_CONNECTIONS": func(c *Config, v string) error {
		parsed, err := strconv.ParseInt(v, 10, 32)
		c.Database.MinConnections = int32(parsed)
		return err
	},
	"TPTG_DATABASE_MAX_CONNECTION_LIFETIME":  durationSetter(func(c *Config, v time.Duration) { c.Database.MaxConnectionLifetime = v }),
	"TPTG_DATABASE_MAX_CONNECTION_IDLE_TIME": durationSetter(func(c *Config, v time.Duration) { c.Database.MaxConnectionIdleTime = v }),
	"TPTG_DATABASE_HEALTH_CHECK_PERIOD":      durationSetter(func(c *Config, v time.Duration) { c.Database.HealthCheckPeriod = v }),
	"TPTG_DATABASE_CONNECT_TIMEOUT":          durationSetter(func(c *Config, v time.Duration) { c.Database.ConnectTimeout = v }),
	"TPTG_DATABASE_READINESS_TIMEOUT":        durationSetter(func(c *Config, v time.Duration) { c.Database.ReadinessTimeout = v }),
	"TPTG_DATABASE_STATEMENT_TIMEOUT":        durationSetter(func(c *Config, v time.Duration) { c.Database.StatementTimeout = v }),
	"TPTG_DATABASE_LOCK_TIMEOUT":             durationSetter(func(c *Config, v time.Duration) { c.Database.LockTimeout = v }),
	"TPTG_DATABASE_IDLE_TRANSACTION_TIMEOUT": durationSetter(func(c *Config, v time.Duration) { c.Database.IdleTransactionTimeout = v }),
	"TPTG_DATABASE_TRANSACTION_TIMEOUT":      durationSetter(func(c *Config, v time.Duration) { c.Database.TransactionTimeout = v }),
	"TPTG_DATABASE_SHUTDOWN_TIMEOUT":         durationSetter(func(c *Config, v time.Duration) { c.Database.ShutdownTimeout = v }),
}

func durationSetter(set func(*Config, time.Duration)) func(*Config, string) error {
	return func(cfg *Config, input string) error {
		value, err := time.ParseDuration(input)
		if err == nil {
			set(cfg, value)
		}
		return err
	}
}

func applyEnvironment(cfg *Config, environ []string) error {
	for _, entry := range environ {
		name, value, found := strings.Cut(entry, "=")
		if !found || !strings.HasPrefix(name, "TPTG_") {
			continue
		}
		setter, ok := envSetters[name]
		if !ok {
			return fmt.Errorf("unknown environment variable %s", name)
		}
		if err := setter(cfg, value); err != nil {
			return fmt.Errorf("invalid %s: %w", name, err)
		}
	}
	return nil
}

func applyFlags(cfg *Config, args []string) error {
	set := flag.NewFlagSet("thinkpixeltg", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.StringVar(&cfg.ConfigFile, "config", cfg.ConfigFile, "configuration file")
	set.Var((*modeValue)(&cfg.Mode), "mode", "development or production")
	set.StringVar(&cfg.HTTP.Address, "http-address", cfg.HTTP.Address, "HTTP listen address")
	set.StringVar(&cfg.Telemetry.Mode, "telemetry-mode", cfg.Telemetry.Mode, "noop, local, or otlp")
	set.StringVar(&cfg.Telemetry.Endpoint, "telemetry-endpoint", cfg.Telemetry.Endpoint, "OTLP endpoint")
	set.StringVar(&cfg.Database.URL, "database-url", cfg.Database.URL, "PostgreSQL URL")
	set.Var((*int64Value)(&cfg.Database.MaxConnections), "database-max-connections", "maximum PostgreSQL pool connections")
	set.Var((*int64Value)(&cfg.Database.MinConnections), "database-min-connections", "minimum PostgreSQL pool connections")
	set.DurationVar(&cfg.Database.MaxConnectionLifetime, "database-max-connection-lifetime", cfg.Database.MaxConnectionLifetime, "maximum PostgreSQL connection lifetime")
	set.DurationVar(&cfg.Database.MaxConnectionIdleTime, "database-max-connection-idle-time", cfg.Database.MaxConnectionIdleTime, "maximum PostgreSQL connection idle time")
	set.DurationVar(&cfg.Database.HealthCheckPeriod, "database-health-check-period", cfg.Database.HealthCheckPeriod, "PostgreSQL pool health check period")
	set.DurationVar(&cfg.Database.ConnectTimeout, "database-connect-timeout", cfg.Database.ConnectTimeout, "PostgreSQL connection timeout")
	set.DurationVar(&cfg.Database.ReadinessTimeout, "database-readiness-timeout", cfg.Database.ReadinessTimeout, "PostgreSQL readiness timeout")
	set.DurationVar(&cfg.Database.StatementTimeout, "database-statement-timeout", cfg.Database.StatementTimeout, "PostgreSQL statement timeout")
	set.DurationVar(&cfg.Database.LockTimeout, "database-lock-timeout", cfg.Database.LockTimeout, "PostgreSQL lock timeout")
	set.DurationVar(&cfg.Database.IdleTransactionTimeout, "database-idle-transaction-timeout", cfg.Database.IdleTransactionTimeout, "PostgreSQL idle transaction timeout")
	set.DurationVar(&cfg.Database.TransactionTimeout, "database-transaction-timeout", cfg.Database.TransactionTimeout, "application transaction timeout")
	set.DurationVar(&cfg.Database.ShutdownTimeout, "database-shutdown-timeout", cfg.Database.ShutdownTimeout, "PostgreSQL shutdown timeout")
	if err := set.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}
	if set.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(set.Args(), " "))
	}
	return nil
}

type modeValue Mode
type int64Value int32

func (value *int64Value) String() string { return strconv.FormatInt(int64(*value), 10) }
func (value *int64Value) Set(input string) error {
	parsed, err := strconv.ParseInt(input, 10, 32)
	*value = int64Value(parsed)
	return err
}

func (value *modeValue) String() string         { return string(*value) }
func (value *modeValue) Set(input string) error { *value = modeValue(input); return nil }

func (cfg Config) Validate() error {
	if cfg.Mode != ModeDevelopment && cfg.Mode != ModeProduction {
		return fmt.Errorf("invalid mode %q", cfg.Mode)
	}
	if strings.TrimSpace(cfg.HTTP.Address) == "" {
		return errors.New("http address is required")
	}
	for name, duration := range map[string]time.Duration{
		"read header": cfg.HTTP.ReadHeaderTimeout, "read": cfg.HTTP.ReadTimeout,
		"write": cfg.HTTP.WriteTimeout, "idle": cfg.HTTP.IdleTimeout, "shutdown": cfg.HTTP.ShutdownTimeout,
	} {
		if duration <= 0 {
			return fmt.Errorf("http %s timeout must be positive", name)
		}
	}
	if cfg.HTTP.MaxHeaderBytes < 1024 || cfg.HTTP.MaxBodyBytes < 1 || cfg.HTTP.MaxBodyBytes > 1<<20 || cfg.HTTP.WriteTimeout > 30*time.Second || cfg.HTTP.MaxConcurrentRequests < 1 || cfg.HTTP.MaxConcurrentRequests > 1000 {
		return errors.New("http limits must be positive and bounded")
	}
	if cfg.Telemetry.Mode != "noop" && cfg.Telemetry.Mode != "local" && cfg.Telemetry.Mode != "otlp" {
		return fmt.Errorf("invalid telemetry mode %q", cfg.Telemetry.Mode)
	}
	if cfg.Telemetry.Mode == "otlp" && strings.TrimSpace(cfg.Telemetry.Endpoint) == "" {
		return errors.New("OTLP telemetry requires an endpoint")
	}
	if strings.TrimSpace(cfg.Telemetry.ServiceName) == "" {
		return errors.New("telemetry service name is required")
	}
	switch strings.ToLower(cfg.Telemetry.LogLevel) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("invalid telemetry log level %q", cfg.Telemetry.LogLevel)
	}
	if cfg.Database.MinConnections < 0 || cfg.Database.MaxConnections < 1 || cfg.Database.MinConnections > cfg.Database.MaxConnections {
		return errors.New("database connection limits are invalid")
	}
	for name, duration := range map[string]time.Duration{
		"max connection lifetime": cfg.Database.MaxConnectionLifetime, "max connection idle time": cfg.Database.MaxConnectionIdleTime,
		"health check period": cfg.Database.HealthCheckPeriod, "connect": cfg.Database.ConnectTimeout,
		"readiness": cfg.Database.ReadinessTimeout, "statement": cfg.Database.StatementTimeout,
		"lock": cfg.Database.LockTimeout, "idle transaction": cfg.Database.IdleTransactionTimeout,
		"transaction": cfg.Database.TransactionTimeout, "shutdown": cfg.Database.ShutdownTimeout,
	} {
		if duration <= 0 {
			return fmt.Errorf("database %s timeout must be positive", name)
		}
	}
	if cfg.Mode == ModeProduction && strings.TrimSpace(cfg.Database.URL) == "" {
		return errors.New("database URL is required in production")
	}
	return cfg.validateBudgets()
}

// String deliberately omits secret values and is safe for startup diagnostics.
func (cfg Config) String() string {
	database := "unset"
	if cfg.Database.URL != "" {
		database = "[REDACTED]"
	}
	return fmt.Sprintf("mode=%s http_address=%s telemetry_mode=%s telemetry_endpoint=%s database_url=%s",
		cfg.Mode, cfg.HTTP.Address, cfg.Telemetry.Mode, cfg.Telemetry.Endpoint, database)
}
