package demo

import (
	"context"
	"errors"
	"log/slog"
	"net/http/httptrace"
	"sync/atomic"

	"github.com/bdobrica/ThinkPixelTG/internal/app"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
)

type observedAuthorization struct{ next ports.Authorizer }

func (auth observedAuthorization) AuthorizeToolInvocation(ctx context.Context, request ports.AuthorizationRequest) (ports.AuthorizationDecision, error) {
	stages := [...]string{"validation", "dns", "connect", "tls", "request", "response"}
	var stage atomic.Uint32
	trace := &httptrace.ClientTrace{
		DNSStart:             func(httptrace.DNSStartInfo) { stage.Store(1) },
		ConnectStart:         func(string, string) { stage.Store(2) },
		TLSHandshakeStart:    func() { stage.Store(3) },
		WroteRequest:         func(httptrace.WroteRequestInfo) { stage.Store(4) },
		GotFirstResponseByte: func() { stage.Store(5) },
	}
	decision, err := auth.next.AuthorizeToolInvocation(httptrace.WithClientTrace(ctx, trace), request)
	if err != nil {
		failure := "adapter"
		switch {
		case errors.Is(err, context.Canceled):
			failure = "cancelled"
		case errors.Is(err, context.DeadlineExceeded):
			failure = "deadline"
		}
		// Record only bounded transport diagnostics and trusted correlation IDs.
		slog.Warn("Demo tool authorization did not complete", "run_id", request.RunID,
			"invocation_id", request.RequestID, "stage", stages[stage.Load()], "failure", failure)
	}
	return decision, err
}

type observedCalls struct{ next *app.ToolCallService }

func (calls observedCalls) Create(ctx context.Context, request app.ToolCallRequest) (app.ToolCallResult, error) {
	result, err := calls.next.Create(ctx, request)
	switch {
	case err != nil:
		code := domain.CodeInternal
		var classified *domain.Error
		if errors.As(err, &classified) {
			code = classified.Code
		}
		slog.Warn("Demo tool call did not complete", "run_id", request.Identity.RunID, "tool", request.ToolID, "code", code)
	case result.Existing && result.State == "validated":
		slog.Info("Demo tool call reused an existing acquisition", "run_id", request.Identity.RunID, "tool", request.ToolID, "invocation_id", result.Invocation.ID)
	}
	return result, err
}
