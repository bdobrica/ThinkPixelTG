// Package mcp adapts the pinned MCP wire protocol to TG's application services.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/canonicaljson"
)

const (
	ProtocolVersion = "2026-07-28"
	metadataPrefix  = "io.modelcontextprotocol/"
	maxMessageBytes = 1 << 20
)

type envelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type requestParams struct {
	Meta      map[string]json.RawMessage `json:"_meta"`
	Name      string                     `json:"name,omitempty"`
	Arguments map[string]json.RawMessage `json:"arguments,omitempty"`
}

type reply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  map[string]any  `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int            `json:"code"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data,omitempty"`
}

// Serve handles a newline-delimited connection already bound to Tools.Identity.
// At most one request executes per connection. Only in-flight cancellation is
// connection-local; discovery and calls derive no authority from MCP metadata.
func (tools Tools) Serve(ctx context.Context, stream io.ReadWriteCloser) error {
	return serveStdio(ctx, stream, requestTimeout, tools.handle)
}

func serveStdio(ctx context.Context, stream io.ReadWriteCloser, timeout time.Duration, handle func(context.Context, envelope) (map[string]any, *rpcError)) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	defer func() { _ = stream.Close() }()
	messages := make(chan []byte)
	readErr := make(chan error, 1)
	go func() {
		defer close(messages)
		scanner := bufio.NewScanner(stream)
		defer func() { readErr <- scanner.Err() }()
		scanner.Buffer(make([]byte, 4096), maxMessageBytes)
		for scanner.Scan() {
			select {
			case messages <- bytes.Clone(scanner.Bytes()):
			case <-ctx.Done():
				return
			}
		}
	}()

	responses := make(chan reply, 1)
	var activeID json.RawMessage
	var cancel context.CancelFunc
	var cancelled, inputClosed bool
	write := func(response reply) error {
		_, err := stream.Write(append(encodeReply(response), '\n'))
		return err
	}
	defer func() {
		if cancel != nil {
			cancel()
			<-responses
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case line, ok := <-messages:
			if !ok {
				if err := <-readErr; err != nil {
					return err
				}
				if cancel == nil {
					return nil
				}
				messages, inputClosed = nil, true
				continue
			}
			request, problem := decodeRequest(line)
			if problem != nil {
				if err := write(reply{ID: request.ID, Error: problem}); err != nil {
					return err
				}
				continue
			}
			if request.ID == nil {
				var params struct {
					RequestID json.RawMessage `json:"requestId"`
					Reason    string          `json:"reason,omitempty"`
					Meta      json.RawMessage `json:"_meta,omitempty"`
				}
				if cancel != nil && request.Method == "notifications/cancelled" &&
					decode(request.Params, &params) == nil && bytes.Equal(params.RequestID, activeID) {
					cancelled = true
					cancel()
				}
				continue
			}
			if cancel != nil {
				if err := write(reply{ID: request.ID, Error: &rpcError{Code: -32000, Message: "Another request is in progress"}}); err != nil {
					return err
				}
				continue
			}
			reqCtx, cancelRequest := context.WithTimeout(ctx, timeout)
			cancel = cancelRequest
			activeID, cancelled = request.ID, false
			go func() {
				defer cancelRequest()
				result, problem := handle(reqCtx, request)
				responses <- reply{ID: request.ID, Result: result, Error: problem}
			}()
		case response := <-responses:
			cancel()
			cancel = nil
			if !cancelled {
				if err := write(response); err != nil {
					return err
				}
			}
			if inputClosed {
				return nil
			}
		}
	}
}

func decodeRequest(line []byte) (envelope, *rpcError) {
	var request envelope
	if _, err := canonicaljson.Parse(line, canonicaljson.Limits{MaxBytes: maxMessageBytes}); err != nil {
		return request, &rpcError{Code: -32700, Message: "Invalid JSON"}
	}
	if decode(line, &request) != nil || request.JSONRPC != "2.0" || request.Method == "" {
		return envelope{}, &rpcError{Code: -32600, Message: "Invalid request"}
	}
	if request.ID != nil {
		var text string
		var number int64
		if bytes.Equal(request.ID, []byte("null")) || len(request.ID) > 256 ||
			json.Unmarshal(request.ID, &text) != nil && json.Unmarshal(request.ID, &number) != nil {
			return envelope{}, &rpcError{Code: -32600, Message: "Invalid request ID"}
		}
	}
	return request, nil
}

func (tools Tools) handle(ctx context.Context, request envelope) (map[string]any, *rpcError) {
	var params requestParams
	if decode(request.Params, &params) != nil {
		return nil, invalidParams()
	}
	return tools.dispatch(ctx, request.Method, params)
}

func (tools Tools) dispatch(ctx context.Context, method string, params requestParams) (map[string]any, *rpcError) {
	var version string
	if json.Unmarshal(params.Meta[metadataPrefix+"protocolVersion"], &version) != nil || version == "" {
		return nil, invalidParams()
	}
	if version != ProtocolVersion {
		return nil, unsupportedVersion()
	}
	var capabilities map[string]json.RawMessage
	if json.Unmarshal(params.Meta[metadataPrefix+"clientCapabilities"], &capabilities) != nil || capabilities == nil {
		return nil, invalidParams()
	}
	if raw := params.Meta[metadataPrefix+"clientInfo"]; raw != nil {
		var info struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		}
		if json.Unmarshal(raw, &info) != nil || info.Name == "" || info.Version == "" {
			return nil, invalidParams()
		}
	}
	if method != "tools/call" && (params.Name != "" || params.Arguments != nil) {
		return nil, invalidParams()
	}
	switch method {
	case "server/discover":
		return map[string]any{
			"resultType": "complete", "supportedVersions": []string{ProtocolVersion}, "ttlMs": 0, "cacheScope": "private",
			"capabilities": map[string]any{"tools": map[string]any{}},
			"_meta":        map[string]any{metadataPrefix + "serverInfo": map[string]string{"name": "thinkpixeltg", "version": "1.0.0"}},
		}, nil
	case "ping":
		return map[string]any{"resultType": "complete"}, nil
	case "tools/list":
		return tools.list(ctx)
	case "tools/call":
		if params.Name == "" || params.Arguments == nil {
			return nil, invalidParams()
		}
		return tools.call(ctx, params.Name, params.Arguments)
	default:
		return nil, &rpcError{Code: -32601, Message: "Method unavailable"}
	}
}

func encodeReply(response reply) []byte {
	response.JSONRPC = "2.0"
	encoded, err := json.Marshal(response)
	if err != nil || len(encoded) >= maxMessageBytes {
		encoded, _ = json.Marshal(reply{JSONRPC: "2.0", ID: response.ID, Error: &rpcError{Code: -32603, Message: "Response unavailable"}})
	}
	return encoded
}

func unsupportedVersion() *rpcError {
	return &rpcError{Code: -32022, Message: "Unsupported protocol version", Data: map[string]any{"supported": []string{ProtocolVersion}}}
}

func decode(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("trailing message data")
	}
	return nil
}

func invalidParams() *rpcError {
	return &rpcError{Code: -32602, Message: "Invalid params"}
}
