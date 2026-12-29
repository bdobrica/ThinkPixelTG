package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/postgres"
	"github.com/bdobrica/ThinkPixelTG/internal/canonicaljson"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
)

// runCatalog intersects the launcher's exact tool list with current tenant
// exposures. Published definitions remain authoritative in PostgreSQL.
type runCatalog struct {
	postgres.ToolCatalogRepository
	identity ports.InvocationIdentity
	versions map[string]string
}

func (catalog runCatalog) AuthorizeToolDiscovery(_ context.Context, request ports.DiscoveryAuthorizationRequest) (ports.DiscoveryAuthorizationDecision, error) {
	identity := ports.InvocationIdentity{
		TenantID: request.TenantID, Subject: request.Subject, Actor: request.Actor, AgentID: request.AgentID,
		AgentVersion: request.AgentVersion, RunID: request.RunID, WorkloadID: request.WorkloadID,
	}
	if identity != catalog.identity {
		return ports.DiscoveryAuthorizationDecision{}, errors.New("Run discovery context mismatch")
	}
	var allowed []ports.ToolVersionKey
	for _, key := range request.Candidates {
		if catalog.versions[key.ToolID] == key.Version {
			allowed = append(allowed, key)
		}
	}
	return ports.DiscoveryAuthorizationDecision{Allowed: allowed}, nil
}

func (catalog runCatalog) ResolveInvocationTool(ctx context.Context, identity ports.InvocationIdentity, toolID, version string) (ports.ResolvedToolVersion, error) {
	pinned := catalog.versions[toolID]
	if identity != catalog.identity || pinned == "" || version != "" && version != pinned {
		return ports.ResolvedToolVersion{}, domain.NewError(domain.CodeToolNotFound, "Run tool version unavailable", nil)
	}
	stored, err := catalog.GetExposedVersion(ctx, toolID, pinned)
	if err != nil {
		return ports.ResolvedToolVersion{}, err
	}
	definition, err := publishedDefinition(toolID, pinned, stored)
	if err != nil {
		return ports.ResolvedToolVersion{}, err
	}
	return ports.ResolvedToolVersion{Definition: definition}, nil
}

func publishedDefinition(toolID, version string, stored postgres.ToolVersion) (domain.ToolVersionDefinition, error) {
	var document struct {
		Description        string                              `json:"description"`
		InputSchema        json.RawMessage                     `json:"input_schema"`
		OutputSchema       json.RawMessage                     `json:"output_schema"`
		Risk               domain.RiskClass                    `json:"risk"`
		SideEffect         *bool                               `json:"side_effect"`
		Retry              domain.RetryClass                   `json:"retry_class"`
		Approval           domain.ApprovalClass                `json:"approval"`
		OpenWorldResult    *bool                               `json:"open_world_result"`
		ConnectorType      string                              `json:"connector_type"`
		Operation          string                              `json:"operation"`
		InstanceSelector   string                              `json:"instance_selector"`
		CredentialSelector string                              `json:"credential_selector"`
		CanonicalProfile   string                              `json:"canonical_profile"`
		RetryQualification string                              `json:"retry_qualification"`
		Review             domain.ReviewedDescription          `json:"review"`
		ResourceProjection domain.ResourceProjectionDefinition `json:"resource_projection"`
		Limits             domain.ToolLimits                   `json:"limits"`
		Metering           domain.MeteringRule                 `json:"metering"`
	}
	canonical, err := canonicaljson.Canonicalize(stored.Definition, canonicaljson.Limits{})
	if err != nil {
		return domain.ToolVersionDefinition{}, errors.New("invalid published tool metadata")
	}
	digest := domain.DigestBytes(canonical)
	decoder := json.NewDecoder(bytes.NewReader(canonical))
	decoder.DisallowUnknownFields()
	if !bytes.Equal(digest[:], stored.DefinitionDigest) || decoder.Decode(&document) != nil ||
		document.SideEffect == nil || document.OpenWorldResult == nil || document.Description != document.Review.Description {
		return domain.ToolVersionDefinition{}, errors.New("invalid published tool metadata")
	}
	id, err := domain.ParseToolID(toolID)
	if err != nil {
		return domain.ToolVersionDefinition{}, err
	}
	parsed, err := domain.ParseSemanticVersion(version)
	if err != nil {
		return domain.ToolVersionDefinition{}, err
	}
	return domain.ToolVersionDefinition{
		ToolID: id, Version: parsed, Description: document.Review, InputSchema: document.InputSchema, OutputSchema: document.OutputSchema,
		Risk: document.Risk, SideEffect: *document.SideEffect, Retry: document.Retry, Approval: document.Approval, OpenWorldResult: *document.OpenWorldResult,
		CanonicalProfile: document.CanonicalProfile, RetryQualification: document.RetryQualification, CredentialSelector: document.CredentialSelector,
		Connector:          domain.ConnectorBinding{ConnectorType: document.ConnectorType, Operation: document.Operation, InstanceSelector: document.InstanceSelector},
		ResourceProjection: document.ResourceProjection, Limits: document.Limits, Metering: document.Metering,
	}, nil
}
