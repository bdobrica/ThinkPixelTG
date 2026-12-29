package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/connectors/github"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/credentials/kubernetes"
	"github.com/bdobrica/ThinkPixelTG/internal/app"
	"github.com/bdobrica/ThinkPixelTG/internal/config"
	"github.com/bdobrica/ThinkPixelTG/internal/connectors"
	"github.com/bdobrica/ThinkPixelTG/internal/connectors/downstreamhttp"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
)

type connectorExecution struct {
	registry *connectors.Registry
	provider ports.CredentialProvider
	bindings []domain.CredentialBinding
	tenant   domain.UUID
}

func (execution connectorExecution) Resolve(ctx context.Context, identity ports.InvocationIdentity, tool domain.ToolVersionDefinition, _ ports.AuthorizationDecision) (ports.CredentialCapability, error) {
	if identity.TenantID != execution.tenant.String() {
		return nil, errors.New("connector tenant mismatch")
	}
	resolved, err := execution.registry.Resolve(execution.tenant, tool)
	if err != nil {
		return nil, err
	}
	binding, err := app.SelectCredentialBinding(app.CredentialSelectionContext{
		TenantID: execution.tenant, ConnectorInstanceID: resolved.Instance.Definition().ID, Tool: tool,
	}, execution.bindings)
	if err != nil {
		return nil, err
	}
	return execution.provider.Resolve(ctx, binding, ports.CredentialProviderContext{Subject: identity.Subject, RunID: identity.RunID})
}

func (execution connectorExecution) Execute(ctx context.Context, request ports.ConnectorRequest) (ports.ConnectorResult, error) {
	resolved, err := execution.registry.Resolve(execution.tenant, request.Tool)
	if err != nil {
		return ports.ConnectorResult{}, err
	}
	return resolved.Executor.Execute(ctx, request)
}

func newGitHubExecution(cfg config.Config, identity ports.InvocationIdentity, tools []domain.ToolVersionDefinition, clock domain.Clock) (connectorExecution, func(), error) {
	settings := cfg.RunGateway.GitHub
	target, err := url.Parse(settings.Endpoint)
	if err != nil || target.Scheme != "https" || target.Hostname() == "" || target.User != nil ||
		target.EscapedPath() != "" || target.RawQuery != "" || target.ForceQuery || target.Fragment != "" {
		return connectorExecution{}, nil, errors.New("invalid GitHub connector HTTPS endpoint")
	}
	port := uint64(443)
	if target.Port() != "" {
		port, err = strconv.ParseUint(target.Port(), 10, 16)
		if err != nil || port == 0 {
			return connectorExecution{}, nil, errors.New("invalid GitHub connector port")
		}
	}
	var policy = downstreamhttp.Policy{
		AllowedSchemes: []string{"https"}, AllowedHosts: []string{target.Hostname()}, AllowedPorts: []uint16{uint16(port)},
		AllowedRequestHeaders: []string{"Authorization", "Accept", "Content-Type", "User-Agent"},
		RequestTimeout:        time.Duration(cfg.Downstream.RequestTimeout), ConnectTimeout: time.Duration(cfg.Downstream.ConnectTimeout),
		ResponseHeaderTimeout: time.Duration(cfg.Downstream.ResponseHeaderTimeout), MaxResponseBodyBytes: cfg.Downstream.MaxResponseBodyBytes, MaxConnectionsPerHost: cfg.Downstream.MaxConnectionsPerHost,
	}
	if settings.AllowPrivateAddress {
		address, err := netip.ParseAddr(target.Hostname())
		if err != nil || !address.IsPrivate() || settings.CAFile == "" {
			return connectorExecution{}, nil, errors.New("private connector endpoint requires a fixed private IP and a dedicated CA")
		}
		policy.AllowPrivateAddresses = true
	}
	if settings.CAFile != "" {
		policy.RootCAs, err = readTrustRoot(settings.CAFile)
		if err != nil {
			return connectorExecution{}, nil, err
		}
	}
	tenant, _ := domain.ParseUUID(identity.TenantID)
	instanceID, err := domain.NewUUIDv7(clock)
	if err != nil {
		return connectorExecution{}, nil, err
	}
	bindingID, err := domain.NewUUIDv7(clock)
	if err != nil {
		return connectorExecution{}, nil, err
	}
	destination, _ := json.Marshal(map[string]string{"base_url": target.String(), "owner": settings.Owner})
	instance, err := domain.NewConnectorInstance(domain.ConnectorInstanceDefinition{
		ID: instanceID, TenantID: tenant, Selector: settings.InstanceSelector, ConnectorType: github.ConnectorType,
		Enabled: true, DestinationConfig: destination, ConfigDigest: domain.DigestBytes(destination),
	})
	if err != nil {
		return connectorExecution{}, nil, err
	}
	client, err := downstreamhttp.NewClient(policy, downstreamhttp.Options{})
	if err != nil {
		return connectorExecution{}, nil, err
	}
	reader, err := github.NewPullReader(instance, client)
	if err != nil {
		return connectorExecution{}, nil, err
	}
	writer, err := github.NewCommentWriter(instance, client)
	if err != nil {
		return connectorExecution{}, nil, err
	}
	registry, err := connectors.NewRegistry(connectors.Config{
		Instances: []domain.ConnectorInstance{instance},
		Registrations: []connectors.Registration{{ConnectorType: github.ConnectorType,
			Operations: map[string]ports.ConnectorExecutor{github.PullGet: reader, github.PullComment: writer},
		}},
	})
	if err != nil {
		return connectorExecution{}, nil, err
	}
	selectors := make([]domain.CredentialToolSelector, 0, len(tools))
	for _, tool := range tools {
		if _, err := registry.Resolve(tenant, tool); err != nil || tool.CredentialSelector != settings.CredentialSelector {
			return connectorExecution{}, nil, errors.New("run tool does not match the configured connector and credential")
		}
		if tool.Connector.Operation == github.PullComment &&
			(!tool.SideEffect || tool.Risk == domain.RiskRead || tool.Retry != domain.RetryNonRetryable || tool.Approval == domain.ApprovalNever) {
			return connectorExecution{}, nil, errors.New("GitHub comment definition must declare governed non-retryable write semantics")
		}
		selectors = append(selectors, domain.CredentialToolSelector{ToolID: tool.ToolID, Version: tool.Version, CredentialSelector: settings.CredentialSelector})
	}
	resources := make([]string, 0, len(settings.Repositories))
	for _, repository := range settings.Repositories {
		owner, name, ok := strings.Cut(repository, "/")
		if !ok || owner != settings.Owner || name == "" || strings.Contains(name, "/") {
			return connectorExecution{}, nil, errors.New("GitHub credential repository must be qualified by the configured owner")
		}
		resources = append(resources, "repository:"+repository)
	}
	if len(resources) == 0 {
		return connectorExecution{}, nil, errors.New("GitHub credential repository scope is required")
	}
	binding, err := domain.NewCredentialBinding(domain.CredentialBindingDefinition{
		ID: bindingID, TenantID: tenant, ConnectorInstanceID: instanceID, ToolSelectors: selectors, Enabled: true,
		Provider: domain.CredentialProviderBinding{ProviderType: "kubernetes_projected", ProviderRef: "projected:" + settings.ProjectedTokenPath,
			Capability: domain.CapabilityAPIToken, Audiences: []string{target.Hostname()}, Resources: resources},
		Delegation: domain.SubjectDelegationPolicy{Mode: domain.DelegationNone},
	})
	if err != nil {
		return connectorExecution{}, nil, err
	}
	provider, err := kubernetes.New(kubernetes.Config{
		Mode: cfg.Mode, Clock: clock, AllowedTokenPaths: []string{settings.ProjectedTokenPath},
		TrustedIssuers: settings.TrustedTokenIssuers, MaximumTokenLifetime: time.Duration(settings.MaximumTokenLifetime),
	})
	if err != nil {
		return connectorExecution{}, nil, err
	}
	return connectorExecution{registry: registry, provider: provider, bindings: []domain.CredentialBinding{binding}, tenant: tenant}, client.CloseIdleConnections, nil
}
