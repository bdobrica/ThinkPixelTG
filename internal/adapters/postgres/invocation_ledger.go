package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
)

// InvocationLedger adapts the transactional logical-invocation acquisition
// primitive and tenant decision repository to the application port.
type InvocationLedger struct {
	acquirer      *LogicalInvocationAcquirer
	decisions     DecisionRepository
	protected     *ProtectedMutationExecutor
	ownerID       string
	lease         time.Duration
	maxRecoveries int
	clock         domain.Clock
}

func NewInvocationLedger(acquirer *LogicalInvocationAcquirer, decisions DecisionRepository, ownerID string, lease time.Duration, maxRecoveries int, clock domain.Clock) (*InvocationLedger, error) {
	if acquirer == nil || decisions.db == nil || ownerID == "" || lease <= 0 || lease > 5*time.Minute || maxRecoveries < 0 || maxRecoveries > 10 || clock == nil {
		return nil, errors.New("invocation ledger configuration is invalid")
	}
	protected, err := NewProtectedMutationExecutor(acquirer.db, acquirer.tenantID)
	if err != nil {
		return nil, err
	}
	return &InvocationLedger{acquirer: acquirer, decisions: decisions, protected: protected, ownerID: ownerID, lease: lease, maxRecoveries: maxRecoveries, clock: clock}, nil
}

func (ledger *InvocationLedger) Acquire(ctx context.Context, identity ports.InvocationIdentity, value ports.LogicalInvocation) (ports.InvocationAcquisition, error) {
	if identity.TenantID != ledger.acquirer.tenantID || identity.RunID != value.RunID {
		return ports.InvocationAcquisition{}, domain.NewError(domain.CodeInvalidArgument, "invocation scope does not match the tenant ledger", nil)
	}
	invocation := Invocation{ID: value.ID, RunID: value.RunID, ToolCallID: value.ToolCallID, ToolID: value.ToolID, ToolVersion: value.ToolVersion, ArgumentProfile: value.ArgumentProfile, ArgumentDigest: append([]byte(nil), value.ArgumentDigest[:]...), ResourceProjection: append([]byte(nil), value.ResourceProjection...), ResourceDigest: append([]byte(nil), value.ResourceDigest[:]...), RetryClass: value.RetryClass, State: value.State, StateVersion: 1, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt}
	result, err := ledger.acquirer.Acquire(ctx, AcquisitionRequest{Invocation: invocation, OwnerID: ledger.ownerID, Now: domain.UTCNow(ledger.clock), LeaseDuration: ledger.lease, MaxRecoveries: ledger.maxRecoveries})
	if err != nil {
		return ports.InvocationAcquisition{}, err
	}
	kind := ports.InvocationExisting
	if result.Kind == AcquisitionOwned || result.Kind == AcquisitionRecovered {
		kind = ports.InvocationOwned
	}
	if result.Kind == AcquisitionConflict {
		kind = ports.InvocationConflict
	}
	return ports.InvocationAcquisition{Kind: kind, Invocation: portInvocation(result.Invocation)}, nil
}

func (ledger *InvocationLedger) RecordAuthorization(ctx context.Context, identity ports.InvocationIdentity, invocationID string, decision ports.AuthorizationDecision, argumentDigest, resourceDigest domain.Digest, at time.Time) error {
	if identity.TenantID != ledger.acquirer.tenantID {
		return domain.NewError(domain.CodeInvalidArgument, "authorization scope does not match the tenant ledger", nil)
	}
	contextDigest, err := domain.ParseDigest(strings.TrimPrefix(decision.ContextDigest, "sha256:"))
	if err != nil {
		return domain.NewError(domain.CodeInternal, "authorization context digest is invalid", err)
	}
	constraints, err := json.Marshal(decision.Constraints)
	if err != nil {
		return domain.NewError(domain.CodeInternal, "authorization constraints could not be persisted", err)
	}
	checkpoint := decision.RevocationCheckpoint
	record := AuthorizationDecision{InvocationID: invocationID, DecisionID: decision.DecisionID, ContextDigest: contextDigest[:], ArgumentDigest: argumentDigest[:], ResourceDigest: resourceDigest[:], Outcome: string(decision.Outcome), PolicyRef: decision.PolicyID + "@" + decision.PolicyVersion, Constraints: constraints, IssuedAt: decision.IssuedAt, ExpiresAt: decision.ExpiresAt, RecordedAt: at, RevocationCheckpoint: &checkpoint}
	eventID, err := domain.NewUUIDv7(ledger.clock)
	if err != nil {
		return domain.NewError(domain.CodeInternal, "authorization evidence identity could not be created", err)
	}
	outboxID, err := domain.NewUUIDv7(ledger.clock)
	if err != nil {
		return domain.NewError(domain.CodeInternal, "authorization publication identity could not be created", err)
	}
	correlation, _ := json.Marshal(map[string]string{"invocation_id": invocationID, "decision_id": decision.DecisionID, "run_id": identity.RunID})
	payload, _ := json.Marshal(map[string]string{"event_id": eventID.String(), "event_type": "authorization.decision", "invocation_id": invocationID, "decision_id": decision.DecisionID, "outcome": string(decision.Outcome)})
	digest := domain.DigestBytes(payload)
	invocation := invocationID
	records := ProtectedMutationRecords{
		Audit:  AuditEvent{EventID: eventID.String(), InvocationID: &invocation, EventType: "authorization.decision", EvidenceProfile: "tg.evidence/v1alpha1", ActorClass: "workload", ActorRef: &identity.WorkloadID, Outcome: string(decision.Outcome), Correlation: correlation, SafePayload: payload, PayloadDigest: digest[:], OccurredAt: at, RecordedAt: at},
		Outbox: []OutboxMessage{{ID: outboxID.String(), EventID: eventID.String(), Topic: "evidence", EventType: "authorization.decision", SafePayload: payload, PayloadDigest: digest[:], CreatedAt: at, AvailableAt: at}},
	}
	return ledger.protected.Execute(ctx, records, func(txCtx context.Context, repositories *TenantRepositories) error {
		return repositories.Decisions.RecordAuthorization(txCtx, record)
	})
}

func (ledger *InvocationLedger) GetToolCall(ctx context.Context, identity ports.InvocationIdentity, toolCallID string) (ports.ToolCallView, error) {
	if identity.TenantID != ledger.acquirer.tenantID || identity.RunID == "" {
		return ports.ToolCallView{}, domain.NewError(domain.CodeNotFound, "tool call was not found", nil)
	}
	repositories, err := NewTenantRepositories(ledger.acquirer.db, identity.TenantID)
	if err != nil {
		return ports.ToolCallView{}, err
	}
	return repositories.Invocations.GetToolCallView(ctx, identity.RunID, toolCallID)
}

func (ledger *InvocationLedger) UpdateInvocationState(ctx context.Context, identity ports.InvocationIdentity, invocationID, state, terminalCode string, safeResult json.RawMessage, at time.Time) error {
	if identity.TenantID != ledger.acquirer.tenantID || invocationID == "" {
		return nil
	}
	isTerminal := state == "succeeded" || state == "failed" || state == "denied" || state == "blocked" || state == "cancelled"
	var termCode any
	var termAt any
	if isTerminal {
		if terminalCode == "" {
			terminalCode = state
		}
		termCode = terminalCode
		termAt = at.UTC()
	}
	if _, err := ledger.acquirer.db.Exec(ctx,
		`UPDATE invocations SET state=$1, state_version=state_version+1, terminal_code=$2, terminal_at=$3, updated_at=GREATEST(updated_at, $4) WHERE tenant_id=$5 AND invocation_id=$6`,
		state, termCode, termAt, at.UTC(), ledger.acquirer.tenantID, invocationID,
	); err != nil {
		return err
	}
	if len(safeResult) > 0 && json.Valid(safeResult) {
		digest := domain.DigestBytes(safeResult)
		classification := "confirmed_success"
		if state != "succeeded" && state != "post_tool" {
			classification = "confirmed_failure"
		}
		_, _ = ledger.acquirer.db.Exec(ctx,
			`INSERT INTO execution_results(tenant_id, invocation_id, result_digest, safe_result, classification, data_classification, created_at)
			 VALUES($1,$2,$3,$4::jsonb,$5,'C1',$6)
			 ON CONFLICT (tenant_id, invocation_id) DO UPDATE SET result_digest=EXCLUDED.result_digest, safe_result=EXCLUDED.safe_result, classification=EXCLUDED.classification`,
			ledger.acquirer.tenantID, invocationID, digest[:], []byte(safeResult), classification, at.UTC(),
		)
	}
	return nil
}

func portInvocation(value Invocation) ports.LogicalInvocation {
	var argument, resource domain.Digest
	copy(argument[:], value.ArgumentDigest)
	copy(resource[:], value.ResourceDigest)
	return ports.LogicalInvocation{ID: value.ID, RunID: value.RunID, ToolCallID: value.ToolCallID, ToolID: value.ToolID, ToolVersion: value.ToolVersion, ArgumentProfile: value.ArgumentProfile, ArgumentDigest: argument, ResourceDigest: resource, ResourceProjection: append([]byte(nil), value.ResourceProjection...), RetryClass: value.RetryClass, State: value.State, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt}
}
