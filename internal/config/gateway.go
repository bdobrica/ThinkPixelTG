package config

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Duration is a runtime budget expressed as a Go duration string in JSON.
type Duration time.Duration

func (duration *Duration) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return errors.New("duration must be a string")
	}
	value, err := time.ParseDuration(text)
	if err != nil {
		return errors.New("invalid duration")
	}
	*duration = Duration(value)
	return nil
}

type MCP struct {
	Endpoint       string   `json:"endpoint"`
	CAFile         string   `json:"ca_file"`
	RequestTimeout Duration `json:"request_timeout"`
	FramingTimeout Duration `json:"framing_timeout"`
	SetupTimeout   Duration `json:"setup_timeout"`
}

func (cfg MCP) ResponseTimeout() time.Duration {
	return time.Duration(cfg.RequestTimeout + cfg.FramingTimeout)
}

type Authorization struct {
	Timeout      Duration `json:"timeout"`
	MaxBodyBytes int64    `json:"max_body_bytes"`
}

type Downstream struct {
	RequestTimeout        Duration `json:"request_timeout"`
	ConnectTimeout        Duration `json:"connect_timeout"`
	ResponseHeaderTimeout Duration `json:"response_header_timeout"`
	MaxResponseBodyBytes  int64    `json:"max_response_body_bytes"`
	MaxConnectionsPerHost int      `json:"max_connections_per_host"`
}

// RunGateway binds an HTTPS gateway to the identity and limits installed by a
// trusted launcher. It contains references and metadata, not bearer plaintext.
type RunGateway struct {
	TenantID     string        `json:"tenant_id"`
	Subject      string        `json:"subject"`
	AgentID      string        `json:"agent_id"`
	AgentVersion string        `json:"agent_version"`
	RunID        string        `json:"run_id"`
	WorkloadID   string        `json:"workload_id"`
	Tools        []ToolVersion `json:"tools"`
	Access       RunAccess     `json:"access"`
	SeamB        SeamB         `json:"seam_b"`
	GitHub       GitHub        `json:"github"`
}

type ToolVersion struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type RunAccess struct {
	Host              string    `json:"host"`
	CertFile          string    `json:"cert_file"`
	KeyFile           string    `json:"key_file"`
	TokenSHA256       string    `json:"token_sha256"`
	ExpiresAt         time.Time `json:"expires_at"`
	ReadCallID        string    `json:"read_call_id"`
	SideEffectCallID  string    `json:"side_effect_call_id"`
	BoundedToolBudget bool      `json:"bounded_tool_budget,omitempty"`
}

type SeamB struct {
	Endpoint      string `json:"endpoint"`
	CAFile        string `json:"ca_file"`
	CertFile      string `json:"client_cert_file"`
	KeyFile       string `json:"client_key_file"`
	PolicyProfile string `json:"policy_profile"`
	PolicyVersion string `json:"policy_version"`
}

type GitHub struct {
	Endpoint             string   `json:"endpoint"`
	CAFile               string   `json:"ca_file"`
	AllowPrivateAddress  bool     `json:"allow_private_address"`
	Owner                string   `json:"owner"`
	InstanceSelector     string   `json:"instance_selector"`
	CredentialSelector   string   `json:"credential_selector"`
	ProjectedTokenPath   string   `json:"projected_token_path"`
	StaticTokenFile      string   `json:"static_token_file,omitempty"`
	TrustedTokenIssuers  []string `json:"trusted_token_issuers"`
	MaximumTokenLifetime Duration `json:"maximum_token_lifetime"`
	Repositories         []string `json:"repositories"`
}

// PreToolGuardrail pins the mandatory policy of a bounded standing Run.
type PreToolGuardrail struct {
	Endpoint  string   `json:"endpoint"`
	Policy    string   `json:"policy"`
	TokenFile string   `json:"token_file"`
	CAFile    string   `json:"ca_file,omitempty"`
	Timeout   Duration `json:"timeout"`
}

// StandingGateway configures a long-lived multi-Run TG deployment that accepts
// dynamic Run bindings on the control HTTP listener and serves MCP over HTTPS.
type StandingGateway struct {
	PreToolGuardrail     *PreToolGuardrail `json:"pre_tool_guardrail,omitempty"`
	ReplayRecordingFile  string            `json:"replay_recording_file,omitempty"`
	TenantID             string            `json:"tenant_id"`
	MCPAddress           string            `json:"mcp_address"`
	MCPHost              string            `json:"mcp_host"`
	MCPCertFile          string            `json:"mcp_cert_file"`
	MCPKeyFile           string            `json:"mcp_key_file"`
	ControlAuthTokenFile string            `json:"control_auth_token_file"`
	Tools                []ToolVersion     `json:"tools"`
	SeamB                SeamB             `json:"seam_b"`
	GitHub               GitHub            `json:"github"`
}

func setStandingGateway(cfg *Config, input string) error {
	decoder := json.NewDecoder(strings.NewReader(input))
	decoder.DisallowUnknownFields()
	var gateway *StandingGateway
	if decoder.Decode(&gateway) != nil || ensureJSONEOF(decoder) != nil {
		return errors.New("invalid standing_gateway object")
	}
	cfg.StandingGateway = gateway
	return nil
}

// setRunGateway accepts the same object as the file, with whole-object
// replacement so an identity from one Run cannot inherit another Run's limits.
func setRunGateway(cfg *Config, input string) error {
	decoder := json.NewDecoder(strings.NewReader(input))
	decoder.DisallowUnknownFields()
	var gateway *RunGateway
	if decoder.Decode(&gateway) != nil || ensureJSONEOF(decoder) != nil {
		return errors.New("invalid run_gateway object")
	}
	cfg.RunGateway = gateway
	return nil
}

func (cfg Config) validateBudgets() error {
	if cfg.MCP.RequestTimeout < Duration(time.Second) || cfg.MCP.RequestTimeout > Duration(10*time.Minute) || time.Duration(cfg.MCP.RequestTimeout)%time.Millisecond != 0 {
		return errors.New("MCP request timeout must be whole milliseconds between 1s and 10m")
	}
	for _, duration := range []Duration{cfg.MCP.FramingTimeout, cfg.MCP.SetupTimeout,
		cfg.Authorization.Timeout, cfg.Downstream.RequestTimeout, cfg.Downstream.ConnectTimeout, cfg.Downstream.ResponseHeaderTimeout,
		cfg.Database.MigrationReadinessTimeout} {
		if duration < Duration(time.Millisecond) || duration > Duration(2*time.Minute) || time.Duration(duration)%time.Millisecond != 0 {
			return errors.New("runtime budgets must be whole milliseconds between 1ms and 2m")
		}
	}
	if cfg.Downstream.ConnectTimeout > cfg.Downstream.RequestTimeout || cfg.Downstream.ResponseHeaderTimeout > cfg.Downstream.RequestTimeout {
		return errors.New("outbound connect and response header timeouts must fit the downstream request timeout")
	}
	if cfg.Authorization.MaxBodyBytes < 1024 || cfg.Authorization.MaxBodyBytes > 4<<20 {
		return errors.New("authorization max body bytes must be between 1024 and 4194304")
	}
	if cfg.Downstream.MaxResponseBodyBytes < 1024 || cfg.Downstream.MaxResponseBodyBytes > 4<<20 {
		return errors.New("downstream max response body bytes must be between 1024 and 4194304")
	}
	if cfg.Downstream.MaxConnectionsPerHost < 1 || cfg.Downstream.MaxConnectionsPerHost > 250 {
		return errors.New("downstream max connections per host must be between 1 and 250")
	}
	if (cfg.RunGateway != nil || cfg.StandingGateway != nil) && (strings.TrimSpace(cfg.Database.URL) == "" ||
		cfg.MCP.RequestTimeout < cfg.Authorization.Timeout+cfg.Downstream.RequestTimeout) {
		return errors.New("gateway requires PostgreSQL and an MCP request budget covering authorization and downstream requests")
	}
	return nil
}

func runtimeDuration(target func(*Config) *Duration) func(*Config, string) error {
	return func(cfg *Config, input string) error {
		value, err := time.ParseDuration(input)
		if err != nil {
			return errors.New("invalid duration")
		}
		*target(cfg) = Duration(value)
		return nil
	}
}
