package mcp

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/config"
)

// BridgeHTTPS preserves the pinned stdio protocol for clients whose native
// HTTP transport negotiates an older revision.
func BridgeHTTPS(ctx context.Context, stream io.ReadWriteCloser, endpoint, token string, caPEM []byte, budgets config.MCP) error {
	target, err := url.Parse(endpoint)
	if err != nil || target.Scheme != "https" || target.Hostname() == "" || target.User != nil ||
		target.EscapedPath() != HTTPPath || target.RawQuery != "" || target.ForceQuery || target.Fragment != "" {
		return errors.New("invalid TG MCP HTTPS endpoint")
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(decoded) != 32 {
		return errors.New("invalid TG MCP Run bearer")
	}
	clear(decoded)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return errors.New("invalid TG MCP trust root")
	}
	replyTimeout := budgets.ResponseTimeout()
	transport := &http.Transport{
		TLSClientConfig:       &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   time.Duration(budgets.SetupTimeout),
		ResponseHeaderTimeout: replyTimeout,
		IdleConnTimeout:       time.Duration(budgets.SetupTimeout + budgets.FramingTimeout),
		MaxConnsPerHost:       1,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	remote := httpsBridge{client: client, endpoint: target.String(), token: token}
	// Allow transport setup and delivery around the server's dispatch budget.
	// The Run and the server still cap execution independently.
	return serveStdio(ctx, stream, time.Duration(budgets.SetupTimeout)+replyTimeout, remote.forward)
}

type httpsBridge struct {
	client   *http.Client
	endpoint string
	token    string
}

func (bridge httpsBridge) forward(ctx context.Context, request envelope) (map[string]any, *rpcError) {
	var params requestParams
	if decode(request.Params, &params) != nil {
		return nil, invalidParams()
	}
	var version string
	if json.Unmarshal(params.Meta[metadataPrefix+"protocolVersion"], &version) != nil || version == "" {
		return nil, invalidParams()
	}
	if version != ProtocolVersion {
		return nil, unsupportedVersion()
	}
	switch request.Method {
	case "server/discover", "ping", "tools/list", "tools/call":
	default:
		return nil, &rpcError{Code: -32601, Message: "Method unavailable"}
	}
	wire, err := json.Marshal(request)
	if err != nil {
		return nil, invalidParams()
	}
	outbound, err := http.NewRequestWithContext(ctx, http.MethodPost, bridge.endpoint, bytes.NewReader(wire))
	if err != nil {
		return nil, transportUnavailable()
	}
	outbound.Header.Set("Authorization", "Bearer "+bridge.token)
	outbound.Header.Set("Content-Type", "application/json")
	outbound.Header.Set("Accept", "application/json, text/event-stream")
	outbound.Header.Set("Mcp-Protocol-Version", version)
	outbound.Header.Set("Mcp-Method", request.Method)
	if request.Method == "tools/call" {
		if params.Name == "" || strings.ContainsAny(params.Name, "\r\n") {
			return nil, invalidParams()
		}
		outbound.Header.Set("Mcp-Name", params.Name)
	}
	response, err := bridge.client.Do(outbound)
	if err != nil {
		return nil, transportUnavailable()
	}
	defer func() { _ = response.Body.Close() }()
	if response.Header.Get("Content-Type") != "application/json" {
		return nil, transportUnavailable()
	}
	result, err := io.ReadAll(io.LimitReader(response.Body, maxMessageBytes+1))
	if err != nil || len(result) > maxMessageBytes {
		return nil, transportUnavailable()
	}
	var decoded reply
	if decode(result, &decoded) != nil || decoded.JSONRPC != "2.0" || !bytes.Equal(decoded.ID, request.ID) ||
		(decoded.Result == nil) == (decoded.Error == nil) {
		return nil, transportUnavailable()
	}
	return decoded.Result, decoded.Error
}

func transportUnavailable() *rpcError {
	return &rpcError{Code: -32000, Message: "TG MCP transport unavailable"}
}
