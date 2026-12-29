package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/connectors/github"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/postgres"
	"github.com/bdobrica/ThinkPixelTG/internal/canonicaljson"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
	"github.com/bdobrica/ThinkPixelTG/internal/schema"
	"github.com/jackc/pgx/v5"
)

const toolVersion = "1.0.0"

func githubTool(operation string, timeouts demoTimeouts) domain.ToolVersionDefinition {
	write := operation == github.PullComment
	version, deadline := timeouts.readVersion, timeouts.readDeadline
	properties := map[string]any{
		"repository":  map[string]any{"type": "string", "pattern": "^[A-Za-z0-9-]{1,39}/[A-Za-z0-9_.-]{1,100}$"},
		"pull_number": map[string]any{"type": "integer", "minimum": 1, "maximum": 2147483647},
	}
	required := []string{"repository", "pull_number"}
	title, description := "Read a GitHub pull request", "Read the configured scratch GitHub pull request."
	risk, retry := domain.RiskRead, domain.RetrySafe
	if write {
		version, _ = domain.ParseSemanticVersion(toolVersion)
		deadline = defaultToolDeadline
		risk, retry = domain.RiskBoundedWrite, domain.RetryNonRetryable
		title, description = "Comment on a GitHub pull request", "Post a comment to the configured scratch GitHub pull request."
		properties["body"] = map[string]any{"type": "string", "minLength": 1, "maxLength": 4096}
		required = append(required, "body")
	}
	input, _ := json.Marshal(map[string]any{
		"type": "object", "properties": properties, "required": required, "additionalProperties": false,
	})
	return domain.ToolVersionDefinition{
		ToolID: domain.ToolID("github." + operation), Version: version, Risk: risk, Retry: retry,
		Approval: domain.ApprovalPolicy, SideEffect: write, OpenWorldResult: true,
		Description: domain.ReviewedDescription{Title: title, Description: description, ReviewRef: "CRED-014"},
		InputSchema: input, OutputSchema: []byte(`{"type":"object"}`), CanonicalProfile: "jcs-v1",
		Connector:          domain.ConnectorBinding{ConnectorType: github.ConnectorType, Operation: operation, InstanceSelector: "demo"},
		CredentialSelector: "demo", RetryQualification: "CRED-014",
		ResourceProjection: domain.ResourceProjectionDefinition{Fields: []domain.ResourceProjectionField{
			{Name: "pull_number", Pointer: "/pull_number", Required: true, Type: domain.ProjectionNumber},
			{Name: "repository", Pointer: "/repository", Required: true, Type: domain.ProjectionString},
		}},
		Metering: domain.MeteringRule{Dimension: "calls", Units: "1", ChargePoint: domain.MeterAtResult, DeduplicationScope: domain.MeterPerLogicalInvocation},
		Limits:   domain.ToolLimits{RequestBytes: 32 << 10, ResultBytes: 64 << 10, Deadline: deadline, Concurrency: 1, MaxAttempts: 1},
	}
}

func catalogDocument(tool domain.ToolVersionDefinition) ([]byte, error) {
	return json.Marshal(map[string]any{
		"description": tool.Description.Description, "input_schema": json.RawMessage(tool.InputSchema),
		"output_schema": json.RawMessage(tool.OutputSchema), "risk": tool.Risk, "side_effect": tool.SideEffect,
		"retry_class": tool.Retry, "approval": tool.Approval, "open_world_result": tool.OpenWorldResult,
		"connector_type": tool.Connector.ConnectorType, "operation": tool.Connector.Operation,
		"instance_selector": tool.Connector.InstanceSelector, "credential_selector": tool.CredentialSelector,
		"canonical_profile": tool.CanonicalProfile, "retry_qualification": tool.RetryQualification,
		"review": tool.Description, "resource_projection": tool.ResourceProjection, "limits": tool.Limits, "metering": tool.Metering,
	})
}

type demoCatalog struct {
	postgres.ToolCatalogRepository
	identity ports.InvocationIdentity
	tools    map[string]domain.ToolVersionDefinition
}

// The deployment grants discovery to the run bound to the socket, limited to
// this compiled catalog. Seam B evaluates concrete operations at invocation.
func (catalog demoCatalog) AuthorizeToolDiscovery(_ context.Context, request ports.DiscoveryAuthorizationRequest) (ports.DiscoveryAuthorizationDecision, error) {
	identity := ports.InvocationIdentity{
		TenantID: request.TenantID, Subject: request.Subject, Actor: request.Actor, AgentID: request.AgentID,
		AgentVersion: request.AgentVersion, RunID: request.RunID, WorkloadID: request.WorkloadID,
	}
	if identity != catalog.identity {
		return ports.DiscoveryAuthorizationDecision{}, errors.New("demo discovery context mismatch")
	}
	allowed := make([]ports.ToolVersionKey, 0, len(catalog.tools))
	for _, key := range request.Candidates {
		if definition, ok := catalog.tools[key.ToolID]; ok && definition.Version.String() == key.Version {
			allowed = append(allowed, key)
		}
	}
	return ports.DiscoveryAuthorizationDecision{Allowed: allowed}, nil
}

func (catalog demoCatalog) ResolveInvocationTool(ctx context.Context, identity ports.InvocationIdentity, toolID, version string) (ports.ResolvedToolVersion, error) {
	definition, ok := catalog.tools[toolID]
	if identity != catalog.identity || !ok || version != "" && version != definition.Version.String() {
		return ports.ResolvedToolVersion{}, domain.NewError(domain.CodeToolNotFound, "demo tool version unavailable", nil)
	}
	stored, err := catalog.GetExposedVersion(ctx, toolID, definition.Version.String())
	if err != nil {
		return ports.ResolvedToolVersion{}, err
	}
	if err := matchDefinition(stored, definition); err != nil {
		return ports.ResolvedToolVersion{}, err
	}
	return ports.ResolvedToolVersion{Definition: definition}, nil
}

func (catalog demoCatalog) ListExposedForDiscovery(ctx context.Context) ([]ports.CatalogToolVersion, error) {
	records, err := catalog.ToolCatalogRepository.ListExposedForDiscovery(ctx)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if definition, ok := catalog.tools[record.ToolID]; ok && definition.Version.String() == record.Version {
			if err := matchDefinition(postgres.ToolVersion{DefinitionDigest: record.DefinitionDigest}, definition); err != nil {
				return nil, err
			}
		}
	}
	return records, nil
}

func matchDefinition(stored postgres.ToolVersion, definition domain.ToolVersionDefinition) error {
	document, err := catalogDocument(definition)
	if err != nil {
		return err
	}
	canonical, err := canonicaljson.Canonicalize(document, canonicaljson.Limits{})
	if err != nil {
		return err
	}
	digest := domain.DigestBytes(canonical)
	if !bytes.Equal(stored.DefinitionDigest, digest[:]) {
		return errors.New("stored tool version differs from the compiled demo catalog")
	}
	return nil
}

func seedCatalog(ctx context.Context, pool *postgres.Pool, identity ports.InvocationIdentity, tools map[string]domain.ToolVersionDefinition, now time.Time) error {
	transactor, err := postgres.NewTransactor(pool)
	if err != nil {
		return err
	}
	return transactor.WithinTransaction(ctx, pgx.TxOptions{}, func(ctx context.Context, db postgres.DBTX) error {
		if _, err := db.Exec(ctx, "INSERT INTO tenants (tenant_id,created_at) VALUES ($1,$2) ON CONFLICT DO NOTHING", identity.TenantID, now); err != nil {
			return err
		}
		admin, err := postgres.NewAdminToolCatalogRepository(db)
		if err != nil {
			return err
		}
		validator := schema.NewValidator(schema.Limits{})
		// All preparations use a fixed lock order for the two published versions.
		for _, operation := range []string{github.PullComment, github.PullGet} {
			id := "github." + operation
			definition := tools[id]
			version := definition.Version.String()
			if err := domain.ValidateToolPublication(definition, validator); err != nil {
				return err
			}
			stored, err := admin.Get(ctx, id, version)
			var classified *domain.Error
			switch {
			case errors.As(err, &classified) && classified.Code == domain.CodeNotFound:
				document, err := catalogDocument(definition)
				if err != nil {
					return err
				}
				if err := admin.SaveDraft(ctx, id, version, document, now); err != nil {
					return err
				}
				if err := admin.Publish(ctx, id, version, now); err != nil {
					return err
				}
			case err != nil:
				return err
			case stored.State != "published":
				return errors.New("demo tool version already exists in a non-published state")
			default:
				if err := matchDefinition(stored, definition); err != nil {
					return err
				}
			}
			if _, err := db.Exec(ctx, `INSERT INTO tenant_tool_exposures
				(tenant_id, tool_id, version, enabled, updated_at) VALUES ($1,$2,$3,true,$4)
				ON CONFLICT (tenant_id, tool_id, version) DO NOTHING`, identity.TenantID, id, version, now); err != nil {
				return err
			}
		}
		return nil
	})
}
