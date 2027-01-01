package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
	"github.com/jackc/pgx/v5"
)

func (ledger *InvocationLedger) RecordPreToolGuardrail(ctx context.Context, identity ports.InvocationIdentity, call ports.LogicalInvocation, decision ports.GuardrailReceipt, at time.Time) error {
	tenant := ledger.acquirer.tenantID
	if identity.TenantID != tenant || identity.RunID != call.RunID || decision.Stage != "pre_tool" {
		return errors.New("guardrail decision is outside the invocation scope")
	}
	return ledger.acquirer.transactor.WithinTransaction(ctx, pgx.TxOptions{}, func(ctx context.Context, db DBTX) error {
		repositories, err := NewTenantRepositories(db, tenant)
		if err != nil {
			return err
		}
		// Fence the receipt to the authorized logical invocation and commit a
		// block together with its terminal state.
		var state string
		err = repositories.Decisions.db.QueryRow(ctx, `SELECT state FROM invocations
			WHERE tenant_id=$1 AND run_id=$2 AND invocation_id=$3 FOR UPDATE`, tenant, identity.RunID, call.ID).Scan(&state)
		if err != nil {
			return err
		}
		if state != "validated" && state != "authorized" {
			return errors.New("guardrail invocation state is no longer current")
		}
		if err := repositories.Decisions.RecordGuardrail(ctx, GREvaluation{
			InvocationID: call.ID, EvaluationID: decision.EvaluationID, Phase: decision.Stage,
			ContentDigest: call.ArgumentDigest[:], Decision: decision.Decision, PolicyRef: decision.Policy,
			SafeMetadata: []byte("{}"), CreatedAt: at,
		}); err != nil {
			return err
		}
		if decision.Decision != "block" {
			return nil
		}
		_, err = repositories.Decisions.db.Exec(ctx, `UPDATE invocations SET state='blocked',
			state_version=state_version+1, terminal_code='guardrail_blocked', terminal_at=$4, updated_at=$4
			WHERE tenant_id=$1 AND run_id=$2 AND invocation_id=$3`, tenant, identity.RunID, call.ID, at)
		return err
	})
}

// ToolObservation returns the bounded terminal evidence without loading even
// the tool's safe result. The trusted caller closes the Run slot before lookup.
func (r InvocationRepository) ToolObservation(ctx context.Context, runID, callID string) (*ports.ToolObservation, error) {
	const query = `SELECT i.tool_id,i.tool_version,i.state,g.evaluation_id,g.policy_ref,g.phase,g.decision
		FROM invocations i LEFT JOIN gr_evaluations g
		ON g.tenant_id=i.tenant_id AND g.invocation_id=i.invocation_id AND g.phase='pre_tool'
		WHERE i.tenant_id=$1 AND i.run_id=$2 AND i.tool_call_id=$3`
	rows, err := r.db.Query(ctx, query, r.tenantID, runID, callID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var observed ports.ToolObservation
	var state string
	var id, policy, stage, decision *string
	if err := rows.Scan(&observed.ID, &observed.Version, &state, &id, &policy, &stage, &decision); err != nil {
		return nil, err
	}
	if rows.Next() {
		return nil, errors.New("multiple guardrail decisions for one bounded call")
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if id != nil && policy != nil && stage != nil && decision != nil {
		observed.Guardrail = &ports.GuardrailReceipt{EvaluationID: *id, Policy: *policy, Stage: *stage, Decision: *decision}
	}
	switch state {
	case "succeeded":
		observed.Outcome = "completed"
		if observed.Guardrail == nil || observed.Guardrail.Decision != "allow" {
			return nil, errors.New("completed call lacks a pre-tool allow decision")
		}
	case "denied", "blocked":
		observed.Outcome = "denied"
		if state == "blocked" && (observed.Guardrail == nil || observed.Guardrail.Decision != "block") {
			return nil, errors.New("blocked call lacks its guardrail decision")
		}
	case "failed", "cancelled":
		observed.Outcome = "failed"
	default:
		return nil, domain.NewError(domain.CodeServiceUnavailable, "tool outcome is not terminal", nil)
	}
	return &observed, nil
}
