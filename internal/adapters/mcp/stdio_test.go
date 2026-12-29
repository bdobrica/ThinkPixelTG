package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/bdobrica/ThinkPixelTG/internal/app"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
)

const modernMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`

func TestMCPDiscoveryAndCanonicalCall(t *testing.T) {
	identity := ports.InvocationIdentity{TenantID: "tenant", Subject: "subject", RunID: "run", WorkloadID: "worker", AgentID: "agent", AgentVersion: "version"}
	definition := json.RawMessage(`{"description":"Reviewed comment","input_schema":{"type":"object","properties":{"body":{"type":"string"}},"required":["body"],"additionalProperties":false},"output_schema":{"type":"object"},"risk":"bounded_write","side_effect":true,"retry_class":"non_retryable","approval":"policy","open_world_result":true}`)
	discovery := catalogStub{records: []ports.CatalogToolVersion{
		{ToolID: "github.pull.get", Version: "1.0.0", Definition: definition},
		{ToolID: "github.pull.comment", Version: "2.0.0", Definition: definition},
		{ToolID: "github.pull.comment", Version: "1.0.0", Definition: definition},
	}}
	calls := 0
	tools := Tools{Identity: identity, Discovery: discovery, Calls: callStub(func(_ context.Context, req app.ToolCallRequest) (app.ToolCallResult, error) {
		calls++
		if req.Identity != identity || req.ToolCallID != "logical-call-1" || req.ToolID != "github.pull.comment" ||
			req.Version != "1.0.0" || string(req.Arguments) != `{"body":"test"}` {
			t.Fatalf("unexpected canonical request: %+v", req)
		}
		return app.ToolCallResult{Invocation: ports.LogicalInvocation{ToolCallID: req.ToolCallID}, State: "ambiguous"}, nil
	})}

	result, problem := tools.handle(t.Context(), envelope{Method: "tools/list", Params: params("")})
	if problem != nil {
		t.Fatalf("list: %+v", problem)
	}
	items := result["tools"].([]tool)
	if len(items) != 3 || items[0].Name != "github.pull.comment__1.0.0" || items[1].Name != "github.pull.comment__2.0.0" ||
		items[2].Name != "github.pull.get__1.0.0" || items[0].Description != "Reviewed comment" ||
		items[0].Annotations["readOnlyHint"] || items[0].Annotations["idempotentHint"] || !items[0].Annotations["openWorldHint"] ||
		result["cacheScope"] != "private" || result["ttlMs"] != 0 {
		t.Fatalf("unexpected discovery result: %+v", result)
	}

	call := envelope{Method: "tools/call", ID: json.RawMessage(`"transport-1"`), Params: params(`"name":"github.pull.comment__1.0.0","arguments":{"body":"test","thinkpixel_tool_call_id":"logical-call-1"},`)}
	for _, rpcID := range []string{`"transport-1"`, `123`} {
		call.ID = json.RawMessage(rpcID)
		result, problem = tools.handle(t.Context(), call)
		if problem != nil || result["isError"] != true || result["structuredContent"].(map[string]any)["state"] != "ambiguous" {
			t.Fatalf("ambiguous response: %+v %+v", result, problem)
		}
	}
	call.Params = params(`"name":"github.pull.comment__1.0.0","arguments":{"body":"test"},`)
	if _, problem := tools.handle(t.Context(), call); problem == nil || calls != 2 {
		t.Fatal("call fell back to the transport ID")
	}
	call.Params = params(`"name":"github.pull.comment__1.0.0","arguments":{"body":"test","thinkpixel_tool_call_id":"logical-call-1"},"requestState":"untrusted",`)
	if _, problem := tools.handle(t.Context(), call); problem == nil || calls != 2 {
		t.Fatal("unsupported continuation reached the canonical service")
	}
}

func TestMCPProtocolAndBoundedErrors(t *testing.T) {
	tools := Tools{
		Discovery: catalogStub{records: []ports.CatalogToolVersion{{ToolID: "github.pull.comment", Version: "1.0.0"}}},
		Calls: callStub(func(context.Context, app.ToolCallRequest) (app.ToolCallResult, error) {
			return app.ToolCallResult{}, domain.NewError(domain.CodeConnectorError, "provider-canary", errors.New("internal-canary"))
		}),
	}
	for _, request := range []envelope{
		{Method: "tools/list", Params: json.RawMessage(`{}`)},
		{Method: "tools/list", Params: json.RawMessage(`{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}`)},
	} {
		if _, problem := tools.handle(t.Context(), request); problem == nil || problem.Code != -32602 {
			t.Fatalf("accepted malformed protocol metadata: %+v", problem)
		}
	}
	unsupported := bytes.ReplaceAll(params(""), []byte(ProtocolVersion), []byte("2025-11-25"))
	if _, problem := tools.handle(t.Context(), envelope{Method: "tools/list", Params: unsupported}); problem == nil || problem.Code != -32022 {
		t.Fatalf("accepted an unpinned revision: %+v", problem)
	}
	for _, line := range []string{
		`[{"jsonrpc":"2.0","id":1,"method":"tools/call"}]`,
		`{"jsonrpc":"2.0","id":null,"method":"tools/call"}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","method":"tools/call"}`,
	} {
		if _, problem := decodeRequest([]byte(line)); problem == nil {
			t.Fatalf("accepted malformed envelope: %s", line)
		}
	}
	call := envelope{Method: "tools/call", Params: params(`"name":"github.pull.comment__1.0.0","arguments":{"thinkpixel_tool_call_id":"logical-call-1"},`)}
	result, problem := tools.handle(t.Context(), call)
	encoded, err := json.Marshal(result)
	if problem != nil || err != nil || strings.Contains(string(encoded), "canary") || !strings.Contains(string(encoded), "connector_error") {
		t.Fatalf("unexpected public error: %s %+v %v", encoded, problem, err)
	}
}

func params(fields string) json.RawMessage { return json.RawMessage("{" + fields + modernMeta + "}") }

type catalogStub struct {
	records []ports.CatalogToolVersion
}

func (stub catalogStub) Discover(context.Context, ports.DiscoveryAuthorizationRequest) ([]ports.CatalogToolVersion, error) {
	return stub.records, nil
}

type callStub func(context.Context, app.ToolCallRequest) (app.ToolCallResult, error)

func (stub callStub) Create(ctx context.Context, request app.ToolCallRequest) (app.ToolCallResult, error) {
	return stub(ctx, request)
}
