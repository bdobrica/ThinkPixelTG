package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/connectors/github"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/credentials/kubernetes"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/mcp"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/postgres"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/thinkpixelag"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/thinkpixelgr"
	"github.com/bdobrica/ThinkPixelTG/internal/app"
	"github.com/bdobrica/ThinkPixelTG/internal/config"
	"github.com/bdobrica/ThinkPixelTG/internal/connectors"
	"github.com/bdobrica/ThinkPixelTG/internal/connectors/downstreamhttp"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
	"github.com/bdobrica/ThinkPixelTG/internal/schema"
)

type StandingHandlers struct {
	ControlHandler http.Handler
	MCPHandler     http.Handler
	MCPTLSConfig   *tls.Config
	MCPAddress     string
	Close          func()
}

type runBindingEntry struct {
	identity  ports.InvocationIdentity
	tools     mcp.Tools
	expiresAt time.Time
	budget    *mcp.ToolBudget
	handler   http.Handler
}

type standingRegistry struct {
	mu          sync.RWMutex
	byToken     map[[sha256.Size]byte]runBindingEntry
	byRunID     map[string][sha256.Size]byte
	boundedRuns map[string]time.Time
}

func newStandingRegistry() *standingRegistry {
	return &standingRegistry{
		byToken:     make(map[[sha256.Size]byte]runBindingEntry),
		byRunID:     make(map[string][sha256.Size]byte),
		boundedRuns: make(map[string]time.Time),
	}
}

func (r *standingRegistry) register(entry runBindingEntry, host string, timeout time.Duration) (string, error) {
	raw := make([]byte, sha256.Size)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	digest := sha256.Sum256([]byte(token))
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, existing := range r.byToken {
		if !now.Before(existing.expiresAt.Add(time.Minute)) {
			delete(r.byToken, k)
			delete(r.byRunID, existing.identity.RunID)
		}
	}
	for id, expiry := range r.boundedRuns {
		if !now.Before(expiry) {
			delete(r.boundedRuns, id)
		}
	}
	if entry.budget != nil {
		if _, exists := r.boundedRuns[entry.identity.RunID]; exists {
			return "", errors.New("bounded Run already bound")
		}
		r.boundedRuns[entry.identity.RunID] = entry.expiresAt.Add(time.Minute)
		entry.handler = mcp.NewRunHTTP(entry.tools, host, digest, entry.expiresAt,
			entry.budget.CallID, "", timeout, *entry.budget)
	}
	if oldDigest, ok := r.byRunID[entry.identity.RunID]; ok {
		delete(r.byToken, oldDigest)
	}
	r.byToken[digest] = entry
	r.byRunID[entry.identity.RunID] = digest
	return token, nil
}

func (r *standingRegistry) forRun(runID string) (runBindingEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	key, ok := r.byRunID[runID]
	if !ok {
		return runBindingEntry{}, false
	}
	entry, ok := r.byToken[key]
	return entry, ok
}

func (r *standingRegistry) revoke(runID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if digest, ok := r.byRunID[runID]; ok {
		delete(r.byToken, digest)
		delete(r.byRunID, runID)
	}
}

func (r *standingRegistry) resolve(digest [sha256.Size]byte) (mcp.Tools, time.Time, http.Handler, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.byToken[digest]
	if !ok {
		return mcp.Tools{}, time.Time{}, nil, false
	}
	return entry.tools, entry.expiresAt, entry.handler, true
}

type staticFileCapability struct {
	token []byte
	meta  ports.CredentialCapabilityMetadata
}

func (c *staticFileCapability) Metadata() ports.CredentialCapabilityMetadata { return c.meta }
func (c *staticFileCapability) UseSecret(fn func([]byte) error) error {
	if c == nil || len(c.token) == 0 {
		return errors.New("credential released")
	}
	return fn(c.token)
}
func (c *staticFileCapability) Release() {
	clear(c.token)
	c.token = nil
}

type staticFileCredentialProvider struct {
	path      string
	audiences []string
	resources []string
	clock     domain.Clock
}

func (p *staticFileCredentialProvider) Resolve(_ context.Context, binding domain.CredentialBinding, _ ports.CredentialProviderContext) (ports.CredentialCapability, error) {
	raw, err := os.ReadFile(p.path)
	if err != nil {
		return nil, errors.New("read static credential file")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		clear(raw)
		return nil, errors.New("static credential file is empty")
	}
	token := append([]byte(nil), trimmed...)
	clear(raw)
	now := domain.UTCNow(p.clock)
	return &staticFileCapability{
		token: token,
		meta: ports.CredentialCapabilityMetadata{
			Kind:        domain.CapabilityAPIToken,
			ProviderRef: binding.Definition().Provider.ProviderRef,
			Issuer:      "kubernetes-secret",
			Audiences:   append([]string(nil), p.audiences...),
			Resources:   append([]string(nil), p.resources...),
			IssuedAt:    now,
			ExpiresAt:   now.Add(5 * time.Minute),
			LeaseID:     binding.Definition().ID.String(),
		},
	}, nil
}

func NewStandingHandlers(ctx context.Context, cfg config.Config, pool *postgres.Pool) (StandingHandlers, error) {
	sg := cfg.StandingGateway
	if sg == nil {
		return StandingHandlers{}, errors.New("standing_gateway config is required")
	}
	tenantUUID, err := domain.ParseUUID(sg.TenantID)
	if err != nil || tenantUUID == (domain.UUID{}) || tenantUUID.String() != sg.TenantID {
		return StandingHandlers{}, errors.New("standing_gateway tenant_id must be a canonical UUID")
	}
	if sg.MCPAddress == "" || sg.MCPHost == "" || !filepath.IsAbs(sg.MCPCertFile) || !filepath.IsAbs(sg.MCPKeyFile) {
		return StandingHandlers{}, errors.New("standing_gateway MCP address, host, cert and key are required")
	}
	cert, err := tls.LoadX509KeyPair(sg.MCPCertFile, sg.MCPKeyFile)
	if err != nil {
		return StandingHandlers{}, errors.New("load standing MCP server identity")
	}
	var controlToken []byte
	if sg.ControlAuthTokenFile != "" {
		raw, readErr := os.ReadFile(sg.ControlAuthTokenFile)
		if readErr != nil || len(bytes.TrimSpace(raw)) < 16 {
			return StandingHandlers{}, errors.New("control_auth_token_file must contain at least 16 bytes")
		}
		controlToken = append([]byte(nil), bytes.TrimSpace(raw)...)
	}

	repositories, err := postgres.NewTenantRepositories(pool, sg.TenantID)
	if err != nil {
		return StandingHandlers{}, err
	}
	if len(sg.Tools) == 0 || len(sg.Tools) > 64 {
		return StandingHandlers{}, errors.New("standing_gateway requires 1 to 64 pinned tool versions")
	}
	validator := schema.NewValidator(schema.Limits{})
	defaultVersions := make(map[string]string, len(sg.Tools))
	definitions := make([]domain.ToolVersionDefinition, 0, len(sg.Tools))
	probeIdentity := ports.InvocationIdentity{TenantID: sg.TenantID}
	probeCatalog := runCatalog{ToolCatalogRepository: repositories.ToolCatalog, identity: probeIdentity, versions: defaultVersions}
	for _, t := range sg.Tools {
		if _, exists := defaultVersions[t.ID]; exists || t.Version == "" {
			return StandingHandlers{}, errors.New("standing_gateway tool IDs must be unique and versions explicit")
		}
		defaultVersions[t.ID] = t.Version
		resolved, resErr := probeCatalog.ResolveInvocationTool(ctx, probeIdentity, t.ID, t.Version)
		if resErr != nil {
			return StandingHandlers{}, resErr
		}
		if err := domain.ValidateToolPublication(resolved.Definition, validator); err != nil {
			return StandingHandlers{}, err
		}
		definitions = append(definitions, resolved.Definition)
	}

	authorizer, closeAG, err := newStandingAuthorizer(sg.SeamB, cfg.Authorization)
	if err != nil {
		return StandingHandlers{}, err
	}
	clock := domain.SystemClock{}
	var execution connectorExecution
	closeGitHub := func() {}
	var recorded *recording
	if sg.ReplayRecordingFile != "" {
		if len(definitions) != 1 || len(controlToken) == 0 || sg.GitHub.Endpoint != "" ||
			sg.GitHub.StaticTokenFile != "" || sg.GitHub.ProjectedTokenPath != "" {
			closeAG()
			return StandingHandlers{}, errors.New("recorded playback requires one pinned tool, trusted control authentication, and no live provider")
		}
		recorded, err = loadRecording(sg.ReplayRecordingFile, definitions[0], validator)
	} else {
		execution, closeGitHub, err = newStandingGitHubExecution(cfg, sg.TenantID, sg.GitHub, definitions, clock)
	}
	if err != nil {
		closeAG()
		return StandingHandlers{}, err
	}
	closeBase := func() { closeGitHub(); closeAG() }
	var guardrails []ports.PreToolGuardrail
	closeAll := closeBase
	if gr := sg.PreToolGuardrail; gr != nil {
		if recorded != nil || len(controlToken) == 0 || len(definitions) != 1 ||
			definitions[0].Risk != domain.RiskRead || definitions[0].SideEffect ||
			time.Duration(gr.Timeout) >= time.Duration(cfg.MCP.RequestTimeout) {
			closeBase()
			return StandingHandlers{}, errors.New("mandatory pre-tool guardrail requires one pinned read-only live tool, authenticated control, and a bounded timeout")
		}
		client, err := thinkpixelgr.New(gr.Endpoint, gr.Policy, gr.TokenFile, gr.CAFile, time.Duration(gr.Timeout))
		if err != nil {
			closeBase()
			return StandingHandlers{}, err
		}
		guardrails = []ports.PreToolGuardrail{client}
		closeAll = func() { client.Close(); closeBase() }
	}

	acquirer, err := postgres.NewLogicalInvocationAcquirer(pool, sg.TenantID)
	if err != nil {
		closeAll()
		return StandingHandlers{}, err
	}
	owner, err := domain.NewUUIDv7(clock)
	if err != nil {
		closeAll()
		return StandingHandlers{}, err
	}
	leaseDur := time.Duration(cfg.MCP.RequestTimeout)
	if leaseDur > 5*time.Minute {
		leaseDur = 5 * time.Minute
	}
	ledger, err := postgres.NewInvocationLedger(acquirer, repositories.Decisions, owner.String(), leaseDur, 0, clock)
	if err != nil {
		closeAll()
		return StandingHandlers{}, err
	}

	registry := newStandingRegistry()
	mcpHandler := mcp.NewMultiRunHTTP(sg.MCPHost, registry.resolve, time.Duration(cfg.MCP.RequestTimeout))

	mux := http.NewServeMux()
	requireControlAuth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if len(controlToken) > 0 {
				hdr := r.Header.Get("Authorization")
				got, ok := strings.CutPrefix(hdr, "Bearer ")
				if !ok || subtle.ConstantTimeCompare([]byte(got), controlToken) != 1 {
					w.Header().Set("WWW-Authenticate", "Bearer")
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
			}
			next(w, r)
		}
	}

	mux.HandleFunc("POST /v1/trusted/run-bindings", requireControlAuth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TenantID              string               `json:"tenant_id"`
			Subject               string               `json:"subject"`
			AgentID               string               `json:"agent_id"`
			AgentVersion          string               `json:"agent_version"`
			RunID                 string               `json:"run_id"`
			WorkloadID            string               `json:"workload_id"`
			ExpiresAt             time.Time            `json:"expires_at"`
			Tools                 []config.ToolVersion `json:"tools,omitempty"`
			ReplayRecordingDigest string               `json:"replay_recording_digest,omitempty"`
			ToolDiagnostics       bool                 `json:"tool_diagnostics,omitempty"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, `{"error":"invalid json"}`, http.StatusBadRequest)
			return
		}
		if req.TenantID == "" {
			req.TenantID = sg.TenantID
		}
		if req.TenantID != sg.TenantID || req.RunID == "" || req.Subject == "" || req.AgentID == "" || req.AgentVersion == "" || req.WorkloadID == "" {
			http.Error(w, `{"error":"missing identity fields"}`, http.StatusBadRequest)
			return
		}
		now := time.Now()
		if req.ToolDiagnostics != (len(guardrails) != 0) ||
			(recorded == nil && req.ReplayRecordingDigest != "") ||
			(recorded != nil && req.ReplayRecordingDigest != recorded.digest) {
			http.Error(w, `{"error":"requested Run profile unavailable"}`, http.StatusUnprocessableEntity)
			return
		}
		if recorded != nil || req.ToolDiagnostics {
			runID, parseErr := domain.ParseUUID(req.RunID)
			if parseErr != nil || runID == (domain.UUID{}) || runID.String() != req.RunID ||
				!req.ExpiresAt.After(now) || req.ExpiresAt.After(now.Add(5*time.Minute)) || len(req.Tools) != 0 {
				http.Error(w, `{"error":"invalid bounded Run binding"}`, http.StatusUnprocessableEntity)
				return
			}
		}
		if req.ExpiresAt.IsZero() || !req.ExpiresAt.After(now) {
			req.ExpiresAt = time.Now().UTC().Add(10 * time.Minute)
		}
		versions := make(map[string]string, len(defaultVersions))
		if len(req.Tools) > 0 {
			for _, t := range req.Tools {
				if v, ok := defaultVersions[t.ID]; ok {
					if t.Version != "" {
						versions[t.ID] = t.Version
					} else {
						versions[t.ID] = v
					}
				}
			}
		} else {
			for k, v := range defaultVersions {
				versions[k] = v
			}
		}
		if len(versions) == 0 {
			http.Error(w, `{"error":"no allowed tools selected"}`, http.StatusBadRequest)
			return
		}
		identity := ports.InvocationIdentity{
			TenantID: req.TenantID, Subject: req.Subject, AgentID: req.AgentID,
			AgentVersion: req.AgentVersion, RunID: req.RunID, WorkloadID: req.WorkloadID,
		}
		cat := runCatalog{ToolCatalogRepository: repositories.ToolCatalog, identity: identity, versions: versions}
		discovery, err := app.NewDiscoveryService(cat, cat)
		if err != nil {
			http.Error(w, `{"error":"discovery init failed"}`, http.StatusInternalServerError)
			return
		}
		policyVer := sg.SeamB.PolicyVersion
		if policyVer == "" {
			policyVer = "current"
		}
		var calls *app.ToolCallService
		var budget *mcp.ToolBudget
		newID := func() (domain.UUID, error) { return domain.NewUUIDv7(clock) }
		if recorded != nil || req.ToolDiagnostics {
			_, lookupErr := ledger.GetToolCall(r.Context(), identity, mcp.BoundedToolCallID)
			var typed *domain.Error
			if lookupErr == nil {
				http.Error(w, `{"error":"bounded Run already used"}`, http.StatusConflict)
				return
			}
			if !errors.As(lookupErr, &typed) || typed.Code != domain.CodeNotFound {
				http.Error(w, `{"error":"bounded Run slot unavailable"}`, http.StatusServiceUnavailable)
				return
			}
			budget = &mcp.ToolBudget{CallID: mcp.BoundedToolCallID, Query: ledger}
		}
		if recorded != nil {
			player := &playback{recording: recorded}
			budget.Replay = player
			calls, err = app.NewRecordedToolCallService(cat, ledger, authorizer, player, validator, clock,
				newID, sg.SeamB.PolicyProfile, policyVer)
		} else {
			calls, err = app.NewToolCallService(cat, ledger, authorizer, execution, execution, validator, clock,
				newID, sg.SeamB.PolicyProfile, policyVer, guardrails...)
		}
		if err != nil {
			http.Error(w, `{"error":"tool call service init failed"}`, http.StatusInternalServerError)
			return
		}
		token, err := registry.register(runBindingEntry{
			identity:  identity,
			tools:     mcp.Tools{Discovery: discovery, Calls: calls, Identity: identity},
			expiresAt: req.ExpiresAt.UTC(),
			budget:    budget,
		}, sg.MCPHost, time.Duration(cfg.MCP.RequestTimeout))
		if err != nil {
			http.Error(w, `{"error":"token generation failed"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		response := map[string]any{"run_id": req.RunID, "token": token, "expires_at": req.ExpiresAt.UTC()}
		if req.ToolDiagnostics {
			response["tool_diagnostics_version"] = "1.0.0"
		}
		_ = json.NewEncoder(w).Encode(response)
	}))

	if len(guardrails) != 0 {
		mux.HandleFunc("GET /v1/trusted/run-bindings/{run_id}/tool-diagnostics", requireControlAuth(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if r.URL.RawQuery != "" || r.URL.ForceQuery || r.ContentLength != 0 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			runID := r.PathValue("run_id")
			entry, found := registry.forRun(runID)
			handler, ok := entry.handler.(interface {
				ReadClosedBudget(context.Context, func() error) error
			})
			if !found || !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			var observation *ports.ToolObservation
			err := handler.ReadClosedBudget(r.Context(), func() error {
				var err error
				observation, err = repositories.Invocations.ToolObservation(r.Context(), runID, mcp.BoundedToolCallID)
				return err
			})
			if err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(struct {
				Version string                 `json:"schema_version"`
				RunID   string                 `json:"run_id"`
				Tool    *ports.ToolObservation `json:"tool,omitempty"`
			}{"1.0.0", runID, observation})
		}))
	}

	mux.HandleFunc("DELETE /v1/trusted/run-bindings/{run_id}", requireControlAuth(func(w http.ResponseWriter, r *http.Request) {
		runID := r.PathValue("run_id")
		if runID != "" {
			registry.revoke(runID)
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("GET /v1/tools", requireControlAuth(func(w http.ResponseWriter, r *http.Request) {
		items := make([]map[string]any, 0, len(definitions))
		for _, def := range definitions {
			items = append(items, map[string]any{
				"tool_id":     string(def.ToolID),
				"version":     def.Version.String(),
				"description": def.Description,
				"risk":        string(def.Risk),
				"side_effect": def.SideEffect,
				"approval":    string(def.Approval),
				"retry_class": string(def.Retry),
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	}))

	mux.HandleFunc("GET /v1/tool-calls", requireControlAuth(func(w http.ResponseWriter, r *http.Request) {
		runID := strings.TrimSpace(r.URL.Query().Get("run_id"))
		limit := 50
		if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 1 && parsed <= 100 {
				limit = parsed
			}
		}
		items, err := repositories.Invocations.ListToolCalls(r.Context(), runID, limit)
		if err != nil {
			http.Error(w, `{"error":"query tool calls failed"}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	}))

	return StandingHandlers{
		ControlHandler: mux,
		MCPHandler:     mcpHandler,
		MCPTLSConfig:   &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}},
		MCPAddress:     sg.MCPAddress,
		Close:          closeAll,
	}, nil
}

func newStandingAuthorizer(cfg config.SeamB, auth config.Authorization) (ports.Authorizer, func(), error) {
	endpoint, err := url.Parse(cfg.Endpoint)
	if err != nil || endpoint.EscapedPath() != thinkpixelag.SeamBPath || endpoint.ForceQuery ||
		strings.TrimSpace(cfg.PolicyProfile) != cfg.PolicyProfile || cfg.PolicyProfile == "" ||
		!filepath.IsAbs(cfg.CAFile) || !filepath.IsAbs(cfg.CertFile) || !filepath.IsAbs(cfg.KeyFile) {
		return nil, nil, errors.New("invalid AG Seam B URL or trust files")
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

func newStandingGitHubExecution(cfg config.Config, tenantID string, settings config.GitHub, tools []domain.ToolVersionDefinition, clock domain.Clock) (connectorExecution, func(), error) {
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
	policy := downstreamhttp.Policy{
		AllowedSchemes: []string{"https"}, AllowedHosts: []string{target.Hostname()}, AllowedPorts: []uint16{uint16(port)},
		AllowedRequestHeaders: []string{"Authorization", "Accept", "Content-Type", "User-Agent"},
		RequestTimeout:        time.Duration(cfg.Downstream.RequestTimeout), ConnectTimeout: time.Duration(cfg.Downstream.ConnectTimeout),
		ResponseHeaderTimeout: time.Duration(cfg.Downstream.ResponseHeaderTimeout), MaxResponseBodyBytes: cfg.Downstream.MaxResponseBodyBytes, MaxConnectionsPerHost: cfg.Downstream.MaxConnectionsPerHost,
	}
	if settings.AllowPrivateAddress {
		address, err := netip.ParseAddr(target.Hostname())
		if err != nil || !address.IsPrivate() || settings.CAFile == "" {
			return connectorExecution{}, nil, errors.New("private connector endpoint requires a fixed private IP and dedicated CA")
		}
		policy.AllowPrivateAddresses = true
	}
	if settings.CAFile != "" {
		policy.RootCAs, err = readTrustRoot(settings.CAFile)
		if err != nil {
			return connectorExecution{}, nil, err
		}
	}
	tenant, _ := domain.ParseUUID(tenantID)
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
			return connectorExecution{}, nil, errors.New("standing tool does not match configured connector and credential")
		}
		selectors = append(selectors, domain.CredentialToolSelector{ToolID: tool.ToolID, Version: tool.Version, CredentialSelector: settings.CredentialSelector})
	}
	resources := make([]string, 0, len(settings.Repositories))
	for _, repository := range settings.Repositories {
		owner, name, ok := strings.Cut(repository, "/")
		if !ok || owner != settings.Owner || name == "" || strings.Contains(name, "/") {
			return connectorExecution{}, nil, errors.New("GitHub credential repository must be qualified by configured owner")
		}
		resources = append(resources, "repository:"+repository)
	}
	if len(resources) == 0 {
		return connectorExecution{}, nil, errors.New("GitHub credential repository scope is required")
	}

	var provider ports.CredentialProvider
	var providerBinding domain.CredentialProviderBinding
	if settings.StaticTokenFile != "" {
		if !filepath.IsAbs(settings.StaticTokenFile) {
			return connectorExecution{}, nil, errors.New("static_token_file must be an absolute path")
		}
		provider = &staticFileCredentialProvider{
			path: settings.StaticTokenFile, audiences: []string{target.Hostname()}, resources: resources, clock: clock,
		}
		providerBinding = domain.CredentialProviderBinding{
			ProviderType: "secret_file", ProviderRef: "file:" + settings.StaticTokenFile,
			Capability: domain.CapabilityAPIToken, Audiences: []string{target.Hostname()}, Resources: resources,
		}
	} else {
		provider, err = kubernetes.New(kubernetes.Config{
			Mode: cfg.Mode, Clock: clock, AllowedTokenPaths: []string{settings.ProjectedTokenPath},
			TrustedIssuers: settings.TrustedTokenIssuers, MaximumTokenLifetime: time.Duration(settings.MaximumTokenLifetime),
		})
		if err != nil {
			return connectorExecution{}, nil, err
		}
		providerBinding = domain.CredentialProviderBinding{
			ProviderType: "kubernetes_projected", ProviderRef: "projected:" + settings.ProjectedTokenPath,
			Capability: domain.CapabilityAPIToken, Audiences: []string{target.Hostname()}, Resources: resources,
		}
	}

	binding, err := domain.NewCredentialBinding(domain.CredentialBindingDefinition{
		ID: bindingID, TenantID: tenant, ConnectorInstanceID: instanceID, ToolSelectors: selectors, Enabled: true,
		Provider: providerBinding, Delegation: domain.SubjectDelegationPolicy{Mode: domain.DelegationNone},
	})
	if err != nil {
		return connectorExecution{}, nil, err
	}
	return connectorExecution{registry: registry, provider: provider, bindings: []domain.CredentialBinding{binding}, tenant: tenant}, client.CloseIdleConnections, nil
}
