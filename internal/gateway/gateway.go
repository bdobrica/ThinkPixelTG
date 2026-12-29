// Package gateway wires the deployed Run-bound service to its existing adapters.
package gateway

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/mcp"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/postgres"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/thinkpixelag"
	"github.com/bdobrica/ThinkPixelTG/internal/app"
	"github.com/bdobrica/ThinkPixelTG/internal/config"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
	"github.com/bdobrica/ThinkPixelTG/internal/schema"
)

var callID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{7,127}$`)

func NewRunHandler(ctx context.Context, cfg config.Config, pool *postgres.Pool) (http.Handler, *tls.Config, func(), error) {
	run := cfg.RunGateway
	identity := ports.InvocationIdentity{TenantID: run.TenantID, Subject: run.Subject, AgentID: run.AgentID,
		AgentVersion: run.AgentVersion, RunID: run.RunID, WorkloadID: run.WorkloadID}
	for _, value := range []string{run.TenantID, run.Subject, run.AgentID, run.RunID, run.WorkloadID} {
		id, err := domain.ParseUUID(value)
		if err != nil || id == (domain.UUID{}) || id.String() != value {
			return nil, nil, nil, errors.New("run identity fields must be canonical UUIDs")
		}
	}
	agentDigest, err := domain.ParseDigest(strings.TrimPrefix(run.AgentVersion, "sha256:"))
	if err != nil || run.AgentVersion != "sha256:"+agentDigest.String() {
		return nil, nil, nil, errors.New("run agent version must be a SHA-256 digest")
	}
	access := run.Access
	digest, err := domain.ParseDigest(access.TokenSHA256)
	host, hostErr := url.Parse("https://" + access.Host)
	now := time.Now()
	if err != nil || digest == (domain.Digest{}) || hostErr != nil || host.Hostname() == "" || host.User != nil ||
		host.String() != "https://"+host.Host || host.Host != access.Host ||
		!filepath.IsAbs(access.CertFile) || !filepath.IsAbs(access.KeyFile) || !access.ExpiresAt.After(now) ||
		access.ExpiresAt.After(now.Add(5*time.Minute)) || !callID.MatchString(access.ReadCallID) ||
		access.SideEffectCallID != "" && (!callID.MatchString(access.SideEffectCallID) || access.ReadCallID == access.SideEffectCallID) {
		return nil, nil, nil, errors.New("invalid MCP host, TLS files, Run token deadline or call identities")
	}
	cert, err := tls.LoadX509KeyPair(access.CertFile, access.KeyFile)
	if err != nil {
		return nil, nil, nil, errors.New("load MCP server identity")
	}
	repositories, err := postgres.NewTenantRepositories(pool, run.TenantID)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(run.Tools) == 0 || len(run.Tools) > 64 {
		return nil, nil, nil, errors.New("run requires 1 to 64 pinned tool versions")
	}
	validator := schema.NewValidator(schema.Limits{})
	catalog := runCatalog{ToolCatalogRepository: repositories.ToolCatalog, identity: identity, versions: make(map[string]string)}
	definitions := make([]domain.ToolVersionDefinition, 0, len(run.Tools))
	for _, tool := range run.Tools {
		if _, exists := catalog.versions[tool.ID]; exists || tool.Version == "" {
			return nil, nil, nil, errors.New("run tool IDs must be unique and versions explicit")
		}
		catalog.versions[tool.ID] = tool.Version
		resolved, err := catalog.ResolveInvocationTool(ctx, identity, tool.ID, tool.Version)
		if err != nil {
			return nil, nil, nil, err
		}
		if err := domain.ValidateToolPublication(resolved.Definition, validator); err != nil {
			return nil, nil, nil, err
		}
		if resolved.Definition.SideEffect && access.SideEffectCallID == "" {
			return nil, nil, nil, errors.New("a read-only Run cannot expose a side-effecting tool")
		}
		definitions = append(definitions, resolved.Definition)
	}

	discovery, err := app.NewDiscoveryService(catalog, catalog)
	if err != nil {
		return nil, nil, nil, err
	}
	acquirer, err := postgres.NewLogicalInvocationAcquirer(pool, identity.TenantID)
	if err != nil {
		return nil, nil, nil, err
	}
	clock := domain.SystemClock{}
	owner, err := domain.NewUUIDv7(clock)
	if err != nil {
		return nil, nil, nil, err
	}
	ledger, err := postgres.NewInvocationLedger(acquirer, repositories.Decisions, owner.String(), time.Duration(cfg.MCP.RequestTimeout), 0, clock)
	if err != nil {
		return nil, nil, nil, err
	}
	authorizer, closeAG, err := newAuthorizer(run.SeamB, cfg.Authorization)
	if err != nil {
		return nil, nil, nil, err
	}
	execution, closeGitHub, err := newGitHubExecution(cfg, identity, definitions, clock)
	if err != nil {
		closeAG()
		return nil, nil, nil, err
	}
	closeConnections := func() { closeGitHub(); closeAG() }
	calls, err := app.NewToolCallService(catalog, ledger, authorizer, execution, execution, validator, clock,
		func() (domain.UUID, error) { return domain.NewUUIDv7(clock) }, run.SeamB.PolicyProfile, run.SeamB.PolicyVersion)
	if err != nil {
		closeConnections()
		return nil, nil, nil, err
	}
	tools := mcp.Tools{Discovery: discovery, Calls: calls, Identity: identity}
	var budget []mcp.ToolBudget
	if access.BoundedToolBudget {
		if len(definitions) != 1 {
			closeConnections()
			return nil, nil, nil, errors.New("bounded tool budget requires exactly one pinned tool")
		}
		callID := access.ReadCallID
		if definitions[0].SideEffect {
			callID = access.SideEffectCallID
		}
		if callID != mcp.BoundedToolCallID {
			closeConnections()
			return nil, nil, nil, errors.New("bounded tool budget requires the reserved logical invocation identity")
		}
		budget = []mcp.ToolBudget{{CallID: callID, Query: ledger}}
	}
	handler := mcp.NewRunHTTP(tools, access.Host, digest, access.ExpiresAt, access.ReadCallID, access.SideEffectCallID, time.Duration(cfg.MCP.RequestTimeout), budget...)
	return handler, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}, closeConnections, nil
}

func newAuthorizer(cfg config.SeamB, auth config.Authorization) (ports.Authorizer, func(), error) {
	endpoint, err := url.Parse(cfg.Endpoint)
	policyVersion, versionErr := strconv.ParseUint(cfg.PolicyVersion, 10, 63)
	if err != nil || endpoint.EscapedPath() != thinkpixelag.SeamBPath || endpoint.ForceQuery ||
		versionErr != nil || policyVersion == 0 || strconv.FormatUint(policyVersion, 10) != cfg.PolicyVersion ||
		strings.TrimSpace(cfg.PolicyProfile) != cfg.PolicyProfile || cfg.PolicyProfile == "" ||
		!filepath.IsAbs(cfg.CAFile) || !filepath.IsAbs(cfg.CertFile) || !filepath.IsAbs(cfg.KeyFile) {
		return nil, nil, errors.New("invalid AG Seam B URL, trust files or policy activation")
	}
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, nil, errors.New("load Seam B client identity")
	}
	roots, err := readTrustRoot(cfg.CAFile)
	if err != nil {
		return nil, nil, err
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS12, RootCAs: roots, Certificates: []tls.Certificate{cert},
	}}
	client, err := thinkpixelag.NewAuthorizationClient(thinkpixelag.AuthorizationConfig{
		Endpoint: cfg.Endpoint, Client: &http.Client{Transport: transport}, Timeout: time.Duration(auth.Timeout), MaxBodyBytes: auth.MaxBodyBytes,
	})
	if err != nil {
		return nil, nil, err
	}
	return client, transport.CloseIdleConnections, nil
}

func readTrustRoot(path string) (*x509.CertPool, error) {
	pem, err := os.ReadFile(path)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("load TLS trust root")
	}
	return roots, nil
}
