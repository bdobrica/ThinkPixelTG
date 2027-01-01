package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/canonicaljson"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
	"github.com/bdobrica/ThinkPixelTG/internal/resourceprojection"
	"github.com/bdobrica/ThinkPixelTG/internal/schema"
)

type ToolCallRequest struct {
	ToolCallID, ToolID, Version string
	Arguments                   json.RawMessage
	Identity                    ports.InvocationIdentity
}

type ToolCallResult struct {
	Invocation ports.LogicalInvocation
	State      string
	Result     json.RawMessage
	Existing   bool
}

// InvocationStateRecorder is optionally implemented by the ledger to persist
// lifecycle state transitions and safe execution results for UI/activity visibility.
type InvocationStateRecorder interface {
	UpdateInvocationState(ctx context.Context, identity ports.InvocationIdentity, invocationID, state, terminalCode string, safeResult json.RawMessage, at time.Time) error
}

type ToolCallQueryService struct{ reader ports.ToolCallReader }

func NewToolCallQueryService(reader ports.ToolCallReader) (*ToolCallQueryService, error) {
	if reader == nil {
		return nil, errors.New("tool-call reader is required")
	}
	return &ToolCallQueryService{reader: reader}, nil
}

func (service *ToolCallQueryService) Get(ctx context.Context, identity ports.InvocationIdentity, toolCallID string) (ports.ToolCallView, error) {
	if service == nil || !validInvocationIdentity(identity) || !validToolCallID(toolCallID) {
		return ports.ToolCallView{}, domain.NewError(domain.CodeToolCallNotFound, "tool call was not found", nil)
	}
	view, err := service.reader.GetToolCall(ctx, identity, toolCallID)
	if err != nil {
		var classified *domain.Error
		if errors.As(err, &classified) && classified.Code == domain.CodeNotFound {
			return ports.ToolCallView{}, domain.NewError(domain.CodeToolCallNotFound, "tool call was not found", err)
		}
		return ports.ToolCallView{}, err
	}
	if view.ToolCallID != toolCallID {
		return ports.ToolCallView{}, domain.NewError(domain.CodeInternal, "tool-call reader returned a mismatched projection", nil)
	}
	if !publicInvocationState(view.State) {
		return ports.ToolCallView{}, domain.NewError(domain.CodeInternal, "tool-call reader returned an invalid state", nil)
	}
	if view.State != "succeeded" {
		view.Result = nil
	} else if len(view.Result) != 0 && !json.Valid(view.Result) {
		return ports.ToolCallView{}, domain.NewError(domain.CodeInternal, "tool-call reader returned an invalid safe result", nil)
	}
	return view, nil
}

func publicInvocationState(state string) bool {
	switch state {
	case "received", "validated", "authorized", "pre_tool_passed", "waiting_for_approval", "ready", "executing", "retry_wait", "reconciling", "ambiguous", "manual_review", "post_tool", "succeeded", "failed", "denied", "blocked", "cancelled":
		return true
	default:
		return false
	}
}

type ToolCallService struct {
	tools                        ports.InvocationToolResolver
	ledger                       ports.InvocationLedger
	authorizer                   ports.Authorizer
	credentials                  ports.CredentialBroker
	preTool                      ports.PreToolGuardrail
	connector                    ports.ConnectorExecutor
	validator                    *schema.Validator
	clock                        domain.Clock
	newID                        func() (domain.UUID, error)
	policyProfile, policyVersion string
}

func NewToolCallService(tools ports.InvocationToolResolver, ledger ports.InvocationLedger, authorizer ports.Authorizer, credentials ports.CredentialBroker, connector ports.ConnectorExecutor, validator *schema.Validator, clock domain.Clock, newID func() (domain.UUID, error), policyProfile, policyVersion string, guardrail ...ports.PreToolGuardrail) (*ToolCallService, error) {
	if credentials == nil {
		return nil, errors.New("live tool-call service requires a credential broker")
	}
	service, err := newToolCallService(tools, ledger, authorizer, credentials, connector, validator, clock, newID, policyProfile, policyVersion)
	if err != nil {
		return nil, err
	}
	if len(guardrail) != 0 {
		_, recordsGuardrail := ledger.(ports.GuardrailRecorder)
		_, recordsTerminal := ledger.(InvocationStateRecorder)
		if len(guardrail) != 1 || guardrail[0] == nil || !recordsGuardrail || !recordsTerminal {
			return nil, errors.New("mandatory pre-tool guardrail requires a durable receipt recorder")
		}
		service.preTool = guardrail[0]
	}
	return service, nil
}

// NewRecordedToolCallService uses the same invocation service with a recorded
// executor. Recorded execution never leases a downstream credential.
func NewRecordedToolCallService(tools ports.InvocationToolResolver, ledger ports.InvocationLedger, authorizer ports.Authorizer, playback ports.ConnectorExecutor, validator *schema.Validator, clock domain.Clock, newID func() (domain.UUID, error), policyProfile, policyVersion string) (*ToolCallService, error) {
	return newToolCallService(tools, ledger, authorizer, nil, playback, validator, clock, newID, policyProfile, policyVersion)
}

func newToolCallService(tools ports.InvocationToolResolver, ledger ports.InvocationLedger, authorizer ports.Authorizer, credentials ports.CredentialBroker, connector ports.ConnectorExecutor, validator *schema.Validator, clock domain.Clock, newID func() (domain.UUID, error), policyProfile, policyVersion string) (*ToolCallService, error) {
	if tools == nil || ledger == nil || authorizer == nil || connector == nil || validator == nil || clock == nil || newID == nil || policyProfile == "" || policyVersion == "" {
		return nil, errors.New("tool-call service dependencies are required")
	}
	return &ToolCallService{tools: tools, ledger: ledger, authorizer: authorizer, credentials: credentials, connector: connector, validator: validator, clock: clock, newID: newID, policyProfile: policyProfile, policyVersion: policyVersion}, nil
}

func (service *ToolCallService) Create(ctx context.Context, request ToolCallRequest) (ToolCallResult, error) {
	if service == nil || request.ToolCallID == "" || !validInvocationIdentity(request.Identity) {
		return ToolCallResult{}, domain.NewError(domain.CodeInvalidContext, "tool-call context is invalid", nil)
	}
	if !validToolCallID(request.ToolCallID) {
		return ToolCallResult{}, domain.NewError(domain.CodeInvalidArguments, "idempotency key is invalid", nil)
	}
	if _, err := domain.ParseToolID(request.ToolID); err != nil {
		return ToolCallResult{}, domain.NewError(domain.CodeToolNotFound, "tool version is not available", nil)
	}
	if request.Version != "" {
		if _, err := domain.ParseSemanticVersion(request.Version); err != nil {
			return ToolCallResult{}, domain.NewError(domain.CodeToolNotFound, "tool version is not available", nil)
		}
	}
	resolved, err := service.tools.ResolveInvocationTool(ctx, request.Identity, request.ToolID, request.Version)
	if err != nil {
		return ToolCallResult{}, err
	}
	tool := resolved.Definition
	if err := domain.ValidateToolPublication(tool, service.validator); err != nil || string(tool.ToolID) != request.ToolID || request.Version != "" && tool.Version.String() != request.Version {
		return ToolCallResult{}, domain.NewError(domain.CodeInternal, "resolved tool version is invalid", err)
	}
	compiled, err := service.validator.Compile(tool.InputSchema)
	if err != nil {
		return ToolCallResult{}, domain.NewError(domain.CodeInternal, "published input schema is invalid", err)
	}
	normalized, err := canonicaljson.NormalizeArguments(ctx, request.Arguments, canonicaljson.Limits{MaxBytes: int(tool.Limits.RequestBytes)}, func(_ context.Context, value any) error {
		raw, marshalErr := json.Marshal(value)
		if marshalErr != nil {
			return marshalErr
		}
		return compiled.ValidateJSON(raw)
	})
	if err != nil {
		return ToolCallResult{}, domain.NewError(domain.CodeInvalidArguments, "arguments are invalid", err)
	}
	projection, err := resourceprojection.Project(normalized, projectionDefinition(tool.ResourceProjection))
	if err != nil {
		return ToolCallResult{}, domain.NewError(domain.CodeInvalidArguments, "resource projection failed", err)
	}
	now := domain.UTCNow(service.clock)
	invocationID, err := service.newID()
	if err != nil {
		return ToolCallResult{}, domain.NewError(domain.CodeInternal, "invocation identity could not be created", err)
	}
	invocation := ports.LogicalInvocation{ID: invocationID.String(), RunID: request.Identity.RunID, ToolCallID: request.ToolCallID, ToolID: request.ToolID, ToolVersion: tool.Version.String(), ArgumentProfile: normalized.Profile, ArgumentDigest: normalized.Digest, ResourceDigest: projection.Digest, ResourceProjection: append([]byte(nil), projection.Canonical...), RetryClass: string(tool.Retry), State: "validated", CreatedAt: now, UpdatedAt: now}
	acquired, err := service.ledger.Acquire(ctx, request.Identity, invocation)
	if err != nil {
		return ToolCallResult{}, err
	}
	if acquired.Kind == ports.InvocationConflict {
		return ToolCallResult{}, domain.NewError(domain.CodeReplayConflict, "logical invocation does not match its original request", nil)
	}
	if acquired.Kind != ports.InvocationOwned {
		return ToolCallResult{Invocation: acquired.Invocation, State: acquired.Invocation.State, Existing: true}, nil
	}
	// Recovery continues the durable invocation identity returned by the ledger;
	// a new transport request must never replace it with its provisional UUID.
	invocation = acquired.Invocation
	authRequest := authorizationRequest(request.Identity, invocation, tool, projection.Value, service.policyProfile, service.policyVersion)
	if tool.Approval != domain.ApprovalNever && len(normalized.Canonical) > 0 && len(normalized.Canonical) <= 8192 {
		authRequest.ReviewSummary = append([]byte(nil), normalized.Canonical...)
	}
	decision, err := service.authorizer.AuthorizeToolInvocation(ctx, authRequest)
	if err != nil {
		return ToolCallResult{}, domain.NewError(domain.CodeServiceUnavailable, "authorization could not be established", err)
	}
	if err := decision.ValidateFor(authRequest); err != nil {
		return ToolCallResult{}, domain.NewError(domain.CodeAuthorizationDenied, "authorization decision is invalid", err)
	}
	if err := service.ledger.RecordAuthorization(ctx, request.Identity, invocation.ID, decision, normalized.Digest, projection.Digest, now); err != nil {
		return ToolCallResult{}, err
	}

	recorder, _ := service.ledger.(InvocationStateRecorder)
	// Interactive approval hold-and-poll: when AG creates a pending tool approval,
	// transition the invocation to waiting_for_approval and poll AG until a human
	// approves, rejects, or the approval/context expires.
	if decision.Outcome != ports.AuthorizationAllow && decision.Approval.Required && decision.Approval.ApprovalID != "" {
		if recorder != nil {
			_ = recorder.UpdateInvocationState(ctx, request.Identity, invocation.ID, "waiting_for_approval", "", nil, domain.UTCNow(service.clock))
		}
		pollRequest := authRequest
		pollRequest.ApprovalID = decision.Approval.ApprovalID
		pollRequest.ReviewSummary = nil
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				if recorder != nil {
					_ = recorder.UpdateInvocationState(context.Background(), request.Identity, invocation.ID, "cancelled", "approval_timeout", nil, domain.UTCNow(service.clock))
				}
				return ToolCallResult{}, domain.NewError(domain.CodeApprovalRequired, "tool invocation approval timed out", ctx.Err())
			case <-ticker.C:
				polled, pollErr := service.authorizer.AuthorizeToolInvocation(ctx, pollRequest)
				if pollErr != nil {
					continue
				}
				if err := polled.ValidateFor(pollRequest); err != nil {
					continue
				}
				if polled.Outcome == ports.AuthorizationAllow {
					decision = polled
					_ = service.ledger.RecordAuthorization(ctx, request.Identity, invocation.ID, decision, normalized.Digest, projection.Digest, domain.UTCNow(service.clock))
					goto approved
				}
				if slices.Contains(polled.Reasons, ports.ReasonApprovalPending) {
					continue
				}
				if recorder != nil {
					code := "approval_rejected"
					if slices.Contains(polled.Reasons, ports.ReasonApprovalExpired) {
						code = "approval_expired"
					}
					_ = recorder.UpdateInvocationState(ctx, request.Identity, invocation.ID, "denied", code, nil, domain.UTCNow(service.clock))
				}
				return ToolCallResult{}, domain.NewError(domain.CodeAuthorizationDenied, "tool invocation approval was denied or expired", nil)
			}
		}
	}
approved:
	if decision.Outcome != ports.AuthorizationAllow {
		if recorder != nil {
			_ = recorder.UpdateInvocationState(ctx, request.Identity, invocation.ID, "denied", "authorization_denied", nil, domain.UTCNow(service.clock))
		}
		return ToolCallResult{}, domain.NewError(domain.CodeAuthorizationDenied, "tool invocation is not authorized", nil)
	}
	narrowed, err := NarrowAuthorizationConstraints(decision, ConstraintCeiling{Resources: authRequest.Resources, Actions: authRequest.Actions, ArgumentMax: map[string]int64{}, MaxResultBytes: tool.Limits.ResultBytes, MaxDuration: tool.Limits.Deadline})
	if err != nil {
		return ToolCallResult{}, domain.NewError(domain.CodeAuthorizationDenied, "authorization constraints cannot be enforced", err)
	}
	if !slices.Equal(narrowed.Resources, authRequest.Resources) || !slices.Equal(narrowed.Actions, authRequest.Actions) {
		return ToolCallResult{}, domain.NewError(domain.CodeAuthorizationDenied, "authorization does not cover the whole operation", nil)
	}
	if repositories := decision.Constraints.Repositories; len(repositories) != 0 {
		repository, _ := projection.Value["repository"].(string)
		if !slices.Contains(repositories, repository) {
			return ToolCallResult{}, domain.NewError(domain.CodeAuthorizationDenied, "authorization does not cover the repository", nil)
		}
	}
	now = domain.UTCNow(service.clock)
	if now.Before(decision.NotBefore) || !now.Before(decision.ExpiresAt) {
		return ToolCallResult{}, domain.NewError(domain.CodeAuthorizationDenied, "authorization is not currently valid", nil)
	}
	approvalSatisfied := slices.Contains(decision.Reasons, ports.ReasonApprovalGranted)
	if !approvalSatisfied && (decision.Approval.Required || decision.Approval.Mode != "" && decision.Approval.Mode != "none" || tool.Approval == domain.ApprovalAlways) {
		return ToolCallResult{}, domain.NewError(domain.CodeApprovalRequired, "tool invocation requires approval", nil)
	}
	decision.Constraints = narrowed
	executionCtx, cancel := context.WithTimeout(ctx, min(narrowed.MaxDuration, decision.ExpiresAt.Sub(now)))
	defer cancel()
	if service.preTool != nil {
		evaluation, err := service.preTool.Evaluate(executionCtx, request.Identity, invocation, normalized.Canonical)
		if err != nil || evaluation.Stage != "pre_tool" ||
			(evaluation.Decision != "allow" && evaluation.Decision != "block") {
			_ = recorder.UpdateInvocationState(ctx, request.Identity, invocation.ID, "failed", "guardrail_unavailable", nil, domain.UTCNow(service.clock))
			return ToolCallResult{}, domain.NewError(domain.CodeServiceUnavailable, "mandatory guardrail did not confirm a decision", nil)
		}
		if err := service.ledger.(ports.GuardrailRecorder).RecordPreToolGuardrail(ctx, request.Identity, invocation, evaluation, domain.UTCNow(service.clock)); err != nil {
			return ToolCallResult{}, domain.NewError(domain.CodeServiceUnavailable, "guardrail decision could not be recorded", nil)
		}
		if evaluation.Decision == "block" {
			return ToolCallResult{}, domain.NewError(domain.CodeGuardrailBlocked, "tool call was blocked by the mandatory guardrail", nil)
		}
	}
	if err := executionCtx.Err(); err != nil {
		return ToolCallResult{}, domain.NewError(domain.CodeAuthorizationDenied, "authorization deadline elapsed before credential resolution", err)
	}
	if recorder != nil {
		_ = recorder.UpdateInvocationState(ctx, request.Identity, invocation.ID, "executing", "", nil, domain.UTCNow(service.clock))
	}
	var lease ports.CredentialCapability
	if service.credentials != nil {
		lease, err = service.credentials.Resolve(executionCtx, request.Identity, tool, decision)
		if err != nil {
			if recorder != nil {
				_ = recorder.UpdateInvocationState(ctx, request.Identity, invocation.ID, "failed", "credential_unavailable", nil, domain.UTCNow(service.clock))
			}
			return ToolCallResult{}, domain.NewError(domain.CodeCredentialUnavailable, "credential could not be resolved", err)
		}
		if lease == nil {
			return ToolCallResult{}, domain.NewError(domain.CodeInternal, "credential broker returned no capability", nil)
		}
		defer lease.Release()
	}
	if err := executionCtx.Err(); err != nil {
		return ToolCallResult{}, domain.NewError(domain.CodeAuthorizationDenied, "authorization deadline elapsed before execution", err)
	}
	output, err := service.connector.Execute(executionCtx, ports.ConnectorRequest{InvocationID: invocation.ID, Tool: tool, CanonicalArguments: append([]byte(nil), normalized.Canonical...), ResourceProjection: append([]byte(nil), projection.Canonical...), Decision: decision, Credential: lease})
	if err != nil {
		if recorder != nil {
			_ = recorder.UpdateInvocationState(ctx, request.Identity, invocation.ID, "failed", "connector_error", nil, domain.UTCNow(service.clock))
		}
		return ToolCallResult{}, domain.NewError(domain.CodeConnectorError, "connector execution failed", err)
	}
	if !validConnectorEvidence(output.Evidence) {
		return ToolCallResult{}, domain.NewError(domain.CodeInternal, "connector returned invalid evidence", nil)
	}
	state, ok := connectorState(output.Classification)
	if !ok {
		return ToolCallResult{}, domain.NewError(domain.CodeInternal, "connector returned an invalid public state", nil)
	}
	if recorder != nil {
		switch state {
		case "post_tool":
			_ = recorder.UpdateInvocationState(ctx, request.Identity, invocation.ID, "succeeded", "ok", output.Result, domain.UTCNow(service.clock))
		case "failed":
			_ = recorder.UpdateInvocationState(ctx, request.Identity, invocation.ID, "failed", "downstream_rejected", nil, domain.UTCNow(service.clock))
		}
	}
	return ToolCallResult{Invocation: invocation, State: state, Result: append(json.RawMessage(nil), output.Result...)}, nil
}

func validConnectorEvidence(evidence ports.ConnectorEvidence) bool {
	for _, value := range []string{evidence.ProviderRequestID, evidence.ProviderResultID, evidence.ResourceVersion} {
		if len(value) > 256 || strings.IndexFunc(value, func(character rune) bool {
			return character < 0x20 || character == 0x7f
		}) >= 0 {
			return false
		}
	}
	if len(evidence.SafeMetadata) == 0 {
		return true
	}
	if len(evidence.SafeMetadata) > 4096 {
		return false
	}
	var object map[string]any
	return json.Unmarshal(evidence.SafeMetadata, &object) == nil && object != nil
}

func connectorState(classification string) (string, bool) {
	switch classification {
	case "confirmed_success":
		return "post_tool", true
	case "definitely_rejected", "not_sent", "cancelled_pre_send":
		return "failed", true
	case "transient_safe":
		return "retry_wait", true
	case "unknown":
		return "ambiguous", true
	default:
		return "", false
	}
}

func validInvocationIdentity(identity ports.InvocationIdentity) bool {
	for _, value := range []string{identity.TenantID, identity.Subject, identity.AgentID, identity.AgentVersion, identity.RunID, identity.WorkloadID} {
		if !validInvocationText(value) {
			return false
		}
	}
	return identity.Actor == "" || validInvocationText(identity.Actor)
}

func validInvocationText(value string) bool {
	return value != "" && len(value) <= 512 && strings.TrimSpace(value) == value && !strings.ContainsAny(value, "\x00\r\n")
}

func validToolCallID(value string) bool {
	if len(value) < 8 || len(value) > 128 {
		return false
	}
	for index := range value {
		character := value[index]
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || index > 0 && (character == '.' || character == '_' || character == ':' || character == '-') {
			continue
		}
		return false
	}
	return true
}

func projectionDefinition(input domain.ResourceProjectionDefinition) resourceprojection.Definition {
	fields := make([]resourceprojection.Field, len(input.Fields))
	for i, field := range input.Fields {
		fields[i] = resourceprojection.Field{Name: field.Name, Pointer: field.Pointer, Literal: field.Literal, Required: field.Required, Type: resourceprojection.Type(field.Type)}
	}
	return resourceprojection.Definition{Fields: fields, MaxFields: input.MaxFields, MaxOutputBytes: input.MaxOutputBytes}
}

func authorizationRequest(identity ports.InvocationIdentity, invocation ports.LogicalInvocation, tool domain.ToolVersionDefinition, resource map[string]any, profile, version string) ports.AuthorizationRequest {
	resources := make([]string, 0, len(resource))
	for key, value := range resource {
		encoded, _ := json.Marshal(value)
		resources = append(resources, key+":"+string(encoded))
	}
	sort.Strings(resources)
	return ports.AuthorizationRequest{RequestID: invocation.ID, TenantID: identity.TenantID, Subject: identity.Subject, Actor: identity.Actor, AgentID: identity.AgentID, AgentVersion: identity.AgentVersion, RunID: identity.RunID, WorkloadID: identity.WorkloadID, ToolID: invocation.ToolID, ToolVersion: invocation.ToolVersion, Risk: string(tool.Risk), SideEffect: fmt.Sprintf("%t", tool.SideEffect), ApprovalMode: string(tool.Approval), RetryMode: string(tool.Retry), ArgumentProfile: invocation.ArgumentProfile, ConnectorType: tool.Connector.ConnectorType, Operation: tool.Connector.Operation, ArgumentDigest: invocation.ArgumentDigest, ResourceDigest: invocation.ResourceDigest, Resources: resources, Actions: []string{tool.Connector.Operation}, RequestedDeadline: tool.Limits.Deadline, PolicyProfile: profile, PolicyVersion: version}
}
