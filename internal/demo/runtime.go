// Package demo composes TG's existing services for one disposable GitHub PR.
package demo

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/connectors/github"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/credentials/development"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/postgres"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/postgres/migrations"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/thinkpixelag"
	"github.com/bdobrica/ThinkPixelTG/internal/app"
	"github.com/bdobrica/ThinkPixelTG/internal/config"
	"github.com/bdobrica/ThinkPixelTG/internal/connectors/downstreamhttp"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
	"github.com/bdobrica/ThinkPixelTG/internal/schema"
	"github.com/jackc/pgx/v5/stdlib"
)

type settings struct {
	TenantID      string `json:"tenant_id"`
	Subject       string `json:"subject"`
	AgentID       string `json:"agent_id"`
	AgentVersion  string `json:"agent_version"`
	RunID         string `json:"run_id"`
	WorkloadID    string `json:"workload_id"`
	Owner         string `json:"github_owner"`
	Repository    string `json:"github_repository"`
	PullNumber    int64  `json:"github_pull_number"`
	CredentialRef string `json:"github_credential_ref"`
	Socket        string `json:"socket"`
	SeamB         *struct {
		Endpoint      string `json:"endpoint"`
		CA            string `json:"ca_file"`
		Cert          string `json:"client_cert_file"`
		Key           string `json:"client_key_file"`
		PolicyProfile string `json:"policy_profile"`
		PolicyVersion string `json:"policy_version"`
	} `json:"seam_b"`
}

var repoPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)

func readSettings(path string) (settings, error) {
	var cfg settings
	file, err := os.Open(path)
	if err != nil {
		return cfg, errors.New("open demo configuration")
	}
	defer func() { _ = file.Close() }()
	decoder := json.NewDecoder(io.LimitReader(file, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil || decoder.Decode(new(any)) != io.EOF {
		return cfg, errors.New("invalid demo configuration")
	}
	for _, value := range []string{cfg.TenantID, cfg.Subject, cfg.AgentID, cfg.RunID, cfg.WorkloadID} {
		id, err := domain.ParseUUID(value)
		if err != nil || id == (domain.UUID{}) || id.String() != value {
			return cfg, errors.New("demo identity fields must be canonical UUIDs")
		}
	}
	digest, err := domain.ParseDigest(strings.TrimPrefix(cfg.AgentVersion, "sha256:"))
	if err != nil || cfg.AgentVersion != "sha256:"+digest.String() {
		return cfg, errors.New("demo agent version must be a SHA-256 digest")
	}
	if !repoPattern.MatchString(cfg.Repository) || cfg.Repository == "." || cfg.Repository == ".." ||
		cfg.PullNumber < 1 || cfg.PullNumber > 2147483647 ||
		!strings.HasPrefix(cfg.CredentialRef, "env:") && !strings.HasPrefix(cfg.CredentialRef, "file:") {
		return cfg, errors.New("invalid scratch PR or development credential reference")
	}
	return cfg, nil
}

func (cfg settings) qualifiedRepository() string {
	return cfg.Owner + "/" + cfg.Repository
}

func (cfg settings) identity() ports.InvocationIdentity {
	return ports.InvocationIdentity{TenantID: cfg.TenantID, Subject: cfg.Subject, AgentID: cfg.AgentID,
		AgentVersion: cfg.AgentVersion, RunID: cfg.RunID, WorkloadID: cfg.WorkloadID}
}

func (cfg settings) authorizer() (ports.Authorizer, string, string, error) {
	seam := cfg.SeamB
	if seam == nil {
		return operatorAuthorization{}, "scratch-canary", "1", nil
	}
	endpoint, err := url.Parse(seam.Endpoint)
	policyVersion, versionErr := strconv.ParseUint(seam.PolicyVersion, 10, 63)
	if err != nil || endpoint.EscapedPath() != thinkpixelag.SeamBPath || versionErr != nil ||
		policyVersion == 0 || strconv.FormatUint(policyVersion, 10) != seam.PolicyVersion || seam.PolicyProfile == "" {
		return nil, "", "", errors.New("invalid AG Seam B URL, policy profile or activation number")
	}
	cert, err := tls.LoadX509KeyPair(seam.Cert, seam.Key)
	if err != nil {
		return nil, "", "", errors.New("load Seam B client identity")
	}
	pem, err := os.ReadFile(seam.CA)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, "", "", errors.New("load Seam B server trust")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS12, RootCAs: roots, Certificates: []tls.Certificate{cert},
	}}
	client, err := thinkpixelag.NewAuthorizationClient(thinkpixelag.AuthorizationConfig{
		Endpoint: seam.Endpoint, Client: &http.Client{Transport: transport}, Timeout: 3 * time.Second,
	})
	return client, seam.PolicyProfile, seam.PolicyVersion, err
}

type scratchAuthorization struct {
	next      ports.Authorizer
	resources []string
}

func (auth scratchAuthorization) AuthorizeToolInvocation(ctx context.Context, request ports.AuthorizationRequest) (ports.AuthorizationDecision, error) {
	if !slices.Equal(request.Resources, auth.resources) {
		return ports.AuthorizationDecision{}, errors.New("operation is outside the configured scratch PR")
	}
	decision, err := auth.next.AuthorizeToolInvocation(ctx, request)
	if err != nil || decision.Outcome != ports.AuthorizationAllow {
		return decision, err
	}
	now := time.Now().UTC()
	if now.Before(decision.NotBefore) || !now.Before(decision.ExpiresAt) || decision.Approval.Required ||
		decision.Approval.Mode != "none" || !slices.Equal(decision.Constraints.Resources, request.Resources) ||
		!slices.Equal(decision.Constraints.Actions, request.Actions) {
		return ports.AuthorizationDecision{}, errors.New("authorization does not permit the complete scratch action")
	}
	return decision, nil
}

// operatorAuthorization is used only by the explicit one-shot canary. The
// configured scratch tuple is enforced by scratchAuthorization before this port.
type operatorAuthorization struct{}

func (operatorAuthorization) AuthorizeToolInvocation(_ context.Context, request ports.AuthorizationRequest) (ports.AuthorizationDecision, error) {
	now := time.Now().UTC()
	digest, _ := json.Marshal([]string{request.TenantID, request.Subject, request.AgentID, request.AgentVersion, request.RunID, request.WorkloadID})
	return ports.AuthorizationDecision{
		DecisionID: request.RequestID, RequestID: request.RequestID, ContextDigest: domain.DigestBytes(digest).String(),
		PolicyID: request.PolicyProfile, PolicyVersion: request.PolicyVersion, Outcome: ports.AuthorizationAllow,
		Reasons: []ports.AuthorizationReason{ports.ReasonAllowed}, IssuedAt: now, NotBefore: now,
		ExpiresAt: now.Add(request.RequestedDeadline), RevocationCheckpoint: "scratch-canary",
		Constraints: ports.AuthorizationConstraints{Resources: request.Resources, Actions: request.Actions, MaxDuration: request.RequestedDeadline},
		Approval:    ports.ApprovalRequirement{Mode: "none"}, EvidenceRef: request.RequestID,
	}, nil
}

type githubExecution struct {
	provider  ports.CredentialProvider
	binding   domain.CredentialBinding
	executors map[string]ports.ConnectorExecutor
	evidence  func(ports.ConnectorEvidence)
}

func (execution githubExecution) Resolve(ctx context.Context, identity ports.InvocationIdentity, tool domain.ToolVersionDefinition, decision ports.AuthorizationDecision) (ports.CredentialCapability, error) {
	if !time.Now().Before(decision.ExpiresAt) {
		return nil, errors.New("demo authorization expired")
	}
	bound := execution.binding.Definition()
	binding, err := app.SelectCredentialBinding(app.CredentialSelectionContext{
		TenantID: bound.TenantID, ConnectorInstanceID: bound.ConnectorInstanceID, Tool: tool,
	}, []domain.CredentialBinding{execution.binding})
	if err != nil {
		return nil, err
	}
	return execution.provider.Resolve(ctx, binding, ports.CredentialProviderContext{Subject: identity.Subject, RunID: identity.RunID})
}

func (execution githubExecution) Execute(ctx context.Context, request ports.ConnectorRequest) (ports.ConnectorResult, error) {
	ctx, cancel := context.WithDeadline(ctx, request.Decision.ExpiresAt)
	defer cancel()
	executor := execution.executors[request.Tool.Connector.Operation]
	if executor == nil {
		return ports.ConnectorResult{}, errors.New("unknown demo operation")
	}
	output, err := executor.Execute(ctx, request)
	if err == nil && output.Classification == "confirmed_success" && execution.evidence != nil {
		execution.evidence(output.Evidence)
	}
	return output, err
}

func newGitHubExecution(cfg settings, tools map[ports.ToolVersionKey]domain.ToolVersionDefinition, clock domain.Clock) (githubExecution, error) {
	var execution githubExecution
	tenant, _ := domain.ParseUUID(cfg.TenantID)
	instanceID, err := domain.NewUUIDv7(clock)
	if err != nil {
		return execution, err
	}
	bindingID, err := domain.NewUUIDv7(clock)
	if err != nil {
		return execution, err
	}
	destination, _ := json.Marshal(map[string]string{"base_url": "https://api.github.com", "owner": cfg.Owner})
	instance, err := domain.NewConnectorInstance(domain.ConnectorInstanceDefinition{
		ID: instanceID, TenantID: tenant, Selector: "demo", ConnectorType: github.ConnectorType, Enabled: true,
		DestinationConfig: destination, ConfigDigest: domain.DigestBytes(destination),
	})
	if err != nil {
		return execution, err
	}
	downstream, err := downstreamhttp.NewClient(downstreamhttp.Policy{
		AllowedSchemes: []string{"https"}, AllowedHosts: []string{"api.github.com"}, AllowedPorts: []uint16{443},
		AllowedRequestHeaders: []string{"Authorization", "Accept", "Content-Type", "User-Agent"},
		RequestTimeout:        5 * time.Second, ConnectTimeout: 2 * time.Second, ResponseHeaderTimeout: 4 * time.Second,
		MaxResponseBodyBytes: 64 << 10, MaxConnectionsPerHost: 2,
	}, downstreamhttp.Options{})
	if err != nil {
		return execution, err
	}
	reader, err := github.NewPullReader(instance, downstream)
	if err != nil {
		return execution, err
	}
	writer, err := github.NewCommentWriter(instance, downstream)
	if err != nil {
		return execution, err
	}
	execution.executors = map[string]ports.ConnectorExecutor{github.PullGet: reader, github.PullComment: writer}
	var selectors []domain.CredentialToolSelector
	for _, tool := range tools {
		selectors = append(selectors, domain.CredentialToolSelector{
			ToolID: tool.ToolID, Version: tool.Version, CredentialSelector: tool.CredentialSelector,
		})
	}
	execution.binding, err = domain.NewCredentialBinding(domain.CredentialBindingDefinition{
		ID: bindingID, TenantID: tenant, ConnectorInstanceID: instanceID, ToolSelectors: selectors, Enabled: true,
		Provider: domain.CredentialProviderBinding{ProviderType: "development", ProviderRef: cfg.CredentialRef, Capability: domain.CapabilityAPIToken,
			Audiences: []string{"api.github.com"}, Resources: []string{"repository:" + cfg.qualifiedRepository()}},
		Delegation: domain.SubjectDelegationPolicy{Mode: domain.DelegationNone},
	})
	if err != nil {
		return execution, err
	}
	execution.provider, err = development.New(development.Config{Mode: config.ModeDevelopment, Clock: clock})
	return execution, err
}

func openDatabase(ctx context.Context, url string) (*postgres.Pool, error) {
	cfg := config.Default().Database
	pool, err := postgres.Open(ctx, postgres.PoolConfig{
		URL: url, MaxConnections: 4, MaxConnectionLifetime: cfg.MaxConnectionLifetime, MaxConnectionIdleTime: cfg.MaxConnectionIdleTime,
		HealthCheckPeriod: cfg.HealthCheckPeriod, ConnectTimeout: cfg.ConnectTimeout, ReadinessTimeout: cfg.ReadinessTimeout,
		StatementTimeout: cfg.StatementTimeout, LockTimeout: cfg.LockTimeout, IdleTransactionTimeout: cfg.IdleTransactionTimeout,
		TransactionTimeout: cfg.TransactionTimeout, ShutdownTimeout: cfg.ShutdownTimeout,
	}, nil)
	if err != nil {
		return nil, errors.New("connect to demo PostgreSQL using TPTG_DATABASE_URL")
	}
	return pool, nil
}

func prepare(ctx context.Context, pool *postgres.Pool, identity ports.InvocationIdentity, tools map[ports.ToolVersionKey]domain.ToolVersionDefinition) error {
	db := stdlib.OpenDBFromPool(pool.Pool)
	defer func() { _ = db.Close() }()
	provider, err := migrations.NewProvider(db, migrations.Files())
	if err != nil {
		return err
	}
	if err := migrations.Up(ctx, provider); err != nil {
		return errors.New("apply TG demo PostgreSQL migrations")
	}
	return seedCatalog(ctx, pool, identity, tools, time.Now().UTC())
}

func buildServices(pool *postgres.Pool, cfg settings, catalog demoCatalog, execution githubExecution) (*app.DiscoveryService, *app.ToolCallService, error) {
	clock := domain.SystemClock{}
	identity := cfg.identity()
	repositories, err := postgres.NewTenantRepositories(pool, identity.TenantID)
	if err != nil {
		return nil, nil, err
	}
	catalog.ToolCatalogRepository = repositories.ToolCatalog
	discovery, err := app.NewDiscoveryService(catalog, catalog)
	if err != nil {
		return nil, nil, err
	}
	acquirer, err := postgres.NewLogicalInvocationAcquirer(pool, identity.TenantID)
	if err != nil {
		return nil, nil, err
	}
	owner, err := domain.NewUUIDv7(clock)
	if err != nil {
		return nil, nil, err
	}
	ledger, err := postgres.NewInvocationLedger(acquirer, repositories.Decisions, owner.String(), 30*time.Second, 0, clock)
	if err != nil {
		return nil, nil, err
	}
	peer, profile, version, err := cfg.authorizer()
	if err != nil {
		return nil, nil, err
	}
	repository, _ := json.Marshal(cfg.qualifiedRepository())
	authorizer := scratchAuthorization{next: peer, resources: []string{
		fmt.Sprintf("pull_number:%d", cfg.PullNumber), "repository:" + string(repository),
	}}
	calls, err := app.NewToolCallService(catalog, ledger, authorizer, execution, execution, schema.NewValidator(schema.Limits{}), clock,
		func() (domain.UUID, error) { return domain.NewUUIDv7(clock) }, profile, version)
	return discovery, calls, err
}
