package ports

import (
	"context"
	"encoding/json"
	"time"
)

// PreToolGuardrail evaluates canonical arguments for an already authorized tool.
type PreToolGuardrail interface {
	Evaluate(context.Context, InvocationIdentity, LogicalInvocation, json.RawMessage) (GuardrailReceipt, error)
}

type GuardrailReceipt struct {
	EvaluationID string `json:"evaluation_id"`
	Policy       string `json:"policy"`
	Stage        string `json:"stage"`
	Decision     string `json:"decision"`
}

type ToolObservation struct {
	ID        string            `json:"tool_id"`
	Version   string            `json:"tool_version"`
	Outcome   string            `json:"outcome"`
	Guardrail *GuardrailReceipt `json:"guardrail,omitempty"`
}

type GuardrailRecorder interface {
	RecordPreToolGuardrail(context.Context, InvocationIdentity, LogicalInvocation, GuardrailReceipt, time.Time) error
}
