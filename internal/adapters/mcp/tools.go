package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	gatewayhttp "github.com/bdobrica/ThinkPixelTG/internal/adapters/http"
	"github.com/bdobrica/ThinkPixelTG/internal/app"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
)

const logicalID = "thinkpixel_tool_call_id"

type Discovery interface {
	Discover(context.Context, ports.DiscoveryAuthorizationRequest) ([]ports.CatalogToolVersion, error)
}

type Tools struct {
	Discovery Discovery
	Calls     gatewayhttp.ToolCallCreator
	// Identity comes from the authenticated transport or trusted local launcher.
	Identity ports.InvocationIdentity
	callIDs  *runCallIDs
	replay   ReplayCoverage
}

// runCallIDs bounds the Run to one read and one write identity. TG's invocation
// ledger owns replay and conflict detection for each ID.
type runCallIDs struct{ read, write string }

type tool struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	InputSchema  map[string]any  `json:"inputSchema"`
	OutputSchema map[string]any  `json:"outputSchema"`
	Annotations  map[string]bool `json:"annotations"`
}

func nameFor(id, version string) string {
	name := id + "__" + strings.ReplaceAll(version, "+", "_")
	if len(name) > 128 {
		return id[:min(len(id), 62)] + "__" + domain.DigestBytes([]byte(name)).String()
	}
	return name
}

func (tools Tools) visible(ctx context.Context) ([]ports.CatalogToolVersion, error) {
	identity := tools.Identity
	return tools.Discovery.Discover(ctx, ports.DiscoveryAuthorizationRequest{
		TenantID: identity.TenantID, Subject: identity.Subject, Actor: identity.Actor,
		AgentID: identity.AgentID, AgentVersion: identity.AgentVersion, RunID: identity.RunID, WorkloadID: identity.WorkloadID,
	})
}

func (tools Tools) list(ctx context.Context) (map[string]any, *rpcError) {
	visible, err := tools.visible(ctx)
	if err != nil {
		return nil, &rpcError{Code: -32603, Message: "Tool discovery unavailable"}
	}
	ordered := append([]ports.CatalogToolVersion(nil), visible...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].ToolID == ordered[j].ToolID {
			return ordered[i].Version < ordered[j].Version
		}
		return ordered[i].ToolID < ordered[j].ToolID
	})
	items := make([]tool, 0, len(ordered))
	for _, record := range ordered {
		published, err := gatewayhttp.ProjectDiscoveryTool(record)
		if err != nil {
			return nil, &rpcError{Code: -32603, Message: "Tool metadata unavailable"}
		}
		properties, ok := published.InputSchema["properties"].(map[string]any)
		required, _ := published.InputSchema["required"].([]any)
		if published.InputSchema["type"] != "object" || !ok {
			return nil, &rpcError{Code: -32603, Message: "Tool metadata unavailable"}
		}
		if _, exists := properties[logicalID]; exists {
			return nil, &rpcError{Code: -32603, Message: "Tool metadata unavailable"}
		}
		properties[logicalID] = map[string]any{
			"type": "string", "pattern": "^[A-Za-z0-9][A-Za-z0-9._:-]{7,127}$",
			"description": "Unique ID for this intended call. Reuse it for the same call if its response is lost.",
		}
		published.InputSchema["required"] = append(required, logicalID)
		readOnly := !published.SideEffect && published.Risk == "read"
		items = append(items, tool{
			Name: nameFor(record.ToolID, record.Version), Description: published.Description,
			InputSchema: published.InputSchema, OutputSchema: published.OutputSchema,
			Annotations: map[string]bool{
				"readOnlyHint": readOnly, "destructiveHint": !readOnly,
				"idempotentHint": published.Approval == "never" && (readOnly || published.RetryClass == "downstream_idempotency"),
				"openWorldHint":  published.OpenWorldResult,
			},
		})
	}
	return map[string]any{"resultType": "complete", "tools": items, "ttlMs": 0, "cacheScope": "private"}, nil
}

func (tools Tools) call(ctx context.Context, name string, args map[string]json.RawMessage) (map[string]any, *rpcError) {
	var callID string
	if json.Unmarshal(args[logicalID], &callID) != nil || callID == "" {
		return nil, &rpcError{Code: -32602, Message: "A stable thinkpixel_tool_call_id is required"}
	}
	delete(args, logicalID)
	arguments, err := json.Marshal(args)
	if err != nil {
		return nil, invalidParams()
	}
	visible, err := tools.visible(ctx)
	if err != nil {
		return nil, &rpcError{Code: -32603, Message: "Tool discovery unavailable"}
	}
	for _, record := range visible {
		if nameFor(record.ToolID, record.Version) != name {
			continue
		}
		if tools.callIDs != nil {
			metadata, err := gatewayhttp.ProjectDiscoveryTool(record)
			if err != nil {
				return nil, &rpcError{Code: -32603, Message: "Tool metadata unavailable"}
			}
			allowed := tools.callIDs.read
			if metadata.SideEffect {
				allowed = tools.callIDs.write
			}
			if callID != allowed {
				if tools.replay != nil {
					tools.replay.Miss()
				}
				return statusResult(map[string]any{"error_code": domain.CodeAuthorizationDenied}, true), nil
			}
		}
		result, err := tools.Calls.Create(ctx, app.ToolCallRequest{
			ToolCallID: callID, ToolID: record.ToolID, Version: record.Version,
			Arguments: arguments, Identity: tools.Identity,
		})
		if err != nil {
			var typed *domain.Error
			code := domain.CodeServiceUnavailable
			if errors.As(err, &typed) {
				if tools.replay != nil && (typed.Code == domain.CodeInvalidArguments || typed.Code == domain.CodeReplayConflict) {
					tools.replay.Miss()
				}
				switch typed.Code {
				case domain.CodeInvalidArguments, domain.CodeReplayConflict, domain.CodeAuthorizationDenied, domain.CodeApprovalRequired,
					domain.CodeCredentialUnavailable, domain.CodeToolNotFound, domain.CodeConnectorError, domain.CodeGuardrailBlocked:
					code = typed.Code
				}
			}
			return statusResult(map[string]any{"error_code": code}, true), nil
		}
		if tools.replay != nil && result.Existing {
			tools.replay.Miss()
			return statusResult(map[string]any{"error_code": domain.CodeReplayConflict}, true), nil
		}
		if result.State == "blocked" {
			return statusResult(map[string]any{"error_code": domain.CodeGuardrailBlocked}, true), nil
		}
		payload := map[string]any{"tool_call_id": result.Invocation.ToolCallID, "state": result.State, "existing": result.Existing}
		if len(result.Result) > 0 && json.Valid(result.Result) {
			payload["result"] = json.RawMessage(result.Result)
		}
		return statusResult(payload, result.State == "failed" || result.State == "ambiguous"), nil
	}
	if tools.replay != nil {
		tools.replay.Miss()
	}
	return nil, &rpcError{Code: -32602, Message: "Tool version unavailable"}
}

func statusResult(status map[string]any, failed bool) map[string]any {
	text, _ := json.Marshal(status)
	return map[string]any{
		"resultType": "complete", "isError": failed, "structuredContent": status,
		"content": []map[string]string{{"type": "text", "text": string(text)}},
	}
}
