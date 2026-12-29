package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
)

const (
	ToolBudgetPath    = "/mcp/tool-budget/v1"
	BoundedToolCallID = "bounded-run-call-v1"
)

// ToolBudget observes the durable slot already enforced by the Run's call ID.
type ToolBudget struct {
	CallID string
	Query  interface {
		GetToolCall(context.Context, ports.InvocationIdentity, string) (ports.ToolCallView, error)
	}
}

func (handler *runHTTP) serveToolBudget(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" || r.URL.ForceQuery || r.ContentLength != 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !handler.matchesToken(r.Header) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	receipt := struct {
		Version  string    `json:"schema_version"`
		Run      string    `json:"run_id"`
		Limit    int       `json:"tool_calls_limit"`
		Used     *int      `json:"tool_calls_used,omitempty"`
		Deadline time.Time `json:"expires_at"`
		Closed   bool      `json:"closed"`
	}{"1.0.0", handler.tools.Identity.RunID, 1, nil, handler.expiresAt, handler.budgetClosed.Load() || !time.Now().Before(handler.expiresAt)}
	if r.Method == http.MethodPost {
		handler.budgetClosed.Store(true)
		// Stop admitting MCP operations first, then wait for the in-flight
		// caller to finish recording any acquired invocation.
		select {
		case handler.requestInProgress <- struct{}{}:
			defer func() { <-handler.requestInProgress }()
		case <-r.Context().Done():
			return
		}
		receipt.Closed = true
		used := 1
		_, err := handler.budget.Query.GetToolCall(r.Context(), handler.tools.Identity, handler.budget.CallID)
		if err != nil {
			var typed *domain.Error
			if !errors.As(err, &typed) || typed.Code != domain.CodeNotFound {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			used = 0
		}
		receipt.Used = &used
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(receipt)
}
