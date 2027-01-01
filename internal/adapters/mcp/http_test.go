package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/app"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
)

func TestRunHTTPBindsTransportAndCommentIdentity(t *testing.T) {
	const (
		host   = "tg.example:8443"
		token  = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		callID = BoundedToolCallID
		name   = "github.pull.comment__1.0.0"
	)
	identity := ports.InvocationIdentity{TenantID: "tenant", Subject: "subject", RunID: "run", WorkloadID: "worker"}
	definition := json.RawMessage(`{"description":"Reviewed comment","input_schema":{"type":"object","properties":{"body":{"type":"string"}}},"output_schema":{"type":"object"},"risk":"bounded_write","side_effect":true,"retry_class":"non_retryable","approval":"policy","open_world_result":true}`)
	calls := 0
	tools := Tools{
		Identity: identity,
		Discovery: catalogStub{records: []ports.CatalogToolVersion{
			{ToolID: "github.pull.comment", Version: "1.0.0", Definition: definition},
		}},
		Calls: callStub(func(_ context.Context, req app.ToolCallRequest) (app.ToolCallResult, error) {
			calls++
			if req.Identity != identity || req.ToolCallID != callID || req.ToolID != "github.pull.comment" ||
				string(req.Arguments) != `{"body":"test"}` {
				t.Fatalf("unexpected canonical request: %+v", req)
			}
			return app.ToolCallResult{Invocation: ports.LogicalInvocation{ToolCallID: callID}, State: "post_tool"}, nil
		}),
	}
	createRequest := func(id string) *http.Request {
		fields := fmt.Sprintf(`"name":%q,"arguments":{"body":"test","thinkpixel_tool_call_id":%q},`, name, id)
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":%s}`, params(fields))
		request := httptest.NewRequest(http.MethodPost, "https://"+host+HTTPPath, strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		request.Header.Set("Mcp-Protocol-Version", ProtocolVersion)
		request.Header.Set("Mcp-Method", "tools/call")
		request.Header.Set("Mcp-Name", name)
		return request
	}
	digest := sha256.Sum256([]byte(token))
	handler := NewRunHTTP(tools, host, digest, time.Now().Add(time.Minute), "approved-read-1", callID, requestTimeout,
		ToolBudget{CallID: callID, Query: budgetQuery(func(_ context.Context, caller ports.InvocationIdentity, id string) (ports.ToolCallView, error) {
			if caller != identity || id != callID || calls != 1 {
				t.Fatal("tool receipt did not inspect the acquired Run slot")
			}
			return ports.ToolCallView{ToolCallID: callID}, nil
		})})
	// Standing bounded Runs use the same live budget endpoint through the
	// multi-Run bearer dispatcher.
	listener := NewMultiRunHTTP(host, func(got [sha256.Size]byte) (Tools, time.Time, http.Handler, bool) {
		return tools, time.Now().Add(time.Minute), handler, got == digest
	}, requestTimeout)
	budget := func(method string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "https://"+host+ToolBudgetPath, nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		listener.ServeHTTP(response, request)
		return response
	}
	if got := budget(http.MethodGet); got.Code != 200 || !strings.Contains(got.Body.String(), `"tool_calls_limit":1`) ||
		strings.Contains(got.Body.String(), "tool_calls_used") {
		t.Fatalf("unexpected Tool Budget proof: %d %s", got.Code, got.Body.String())
	}
	for _, test := range []struct {
		name   string
		edit   func(*http.Request)
		status int
		code   string
	}{
		{"wrong-token", func(r *http.Request) { r.Header.Set("Authorization", "Bearer other") }, 401, ""},
		{"wrong-host", func(r *http.Request) { r.Host = "other.example" }, 403, ""},
		{"no-tls", func(r *http.Request) { r.TLS = nil }, 403, ""},
		{"origin", func(r *http.Request) { r.Header.Set("Origin", "https://other.example") }, 403, ""},
		{"wrong-method", func(r *http.Request) { r.Header.Set("Mcp-Method", "tools/list") }, 400, "-32020"},
		{"wrong-tool", func(r *http.Request) { r.Header.Set("Mcp-Name", "another-tool") }, 400, "-32020"},
		{"duplicate-version", func(r *http.Request) { r.Header.Add("Mcp-Protocol-Version", ProtocolVersion) }, 400, "-32020"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := createRequest(callID)
			test.edit(request)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status || !strings.Contains(response.Body.String(), test.code) || calls != 0 {
				t.Fatalf("unexpected rejection: %d %q, dispatched %d times", response.Code, response.Body, calls)
			}
		})
	}
	for _, test := range []struct {
		id   string
		body string
	}{{"unapproved-comment", "authorization_denied"}, {callID, "post_tool"}, {"second-comment", "authorization_denied"}} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, createRequest(test.id))
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), test.body) {
			t.Fatalf("unexpected result: %d %q", response.Code, response.Body)
		}
	}
	if got := budget(http.MethodPost); got.Code != 200 || !strings.Contains(got.Body.String(), `"tool_calls_used":1`) ||
		!strings.Contains(got.Body.String(), `"closed":true`) {
		t.Fatalf("unexpected Tool Budget close receipt: %d %s", got.Code, got.Body.String())
	}
	closed := httptest.NewRecorder()
	handler.ServeHTTP(closed, createRequest(callID))
	if closed.Code != http.StatusUnauthorized || calls != 1 {
		t.Fatal("closed credential reached the canonical invocation service")
	}
	response := httptest.NewRecorder()
	NewRunHTTP(tools, host, digest, time.Now().Add(-time.Second), "approved-read-1", callID, requestTimeout).ServeHTTP(response, createRequest(callID))
	if response.Code != http.StatusUnauthorized || calls != 1 {
		t.Fatalf("expired credential was accepted: %d, dispatched %d times", response.Code, calls)
	}
}

type budgetQuery func(context.Context, ports.InvocationIdentity, string) (ports.ToolCallView, error)

func (q budgetQuery) GetToolCall(ctx context.Context, identity ports.InvocationIdentity, id string) (ports.ToolCallView, error) {
	return q(ctx, identity, id)
}
