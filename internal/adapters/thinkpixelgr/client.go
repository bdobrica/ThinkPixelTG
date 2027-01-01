// Package thinkpixelgr implements the authenticated ThinkPixelGR /v1 evaluation contract.
package thinkpixelgr

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/ports"
	"go.opentelemetry.io/otel/propagation"
)

var (
	policyRef    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]{0,127}@[1-9][0-9]{0,15}$`)
	evaluationID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
)

// Client applies one pinned mandatory policy for the pre_tool stage.
type Client struct {
	endpoint, policy, token string
	http                    *http.Client
}

func New(endpoint, policy, tokenFile, caFile string, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.EscapedPath() != "/v1/evaluations" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !policyRef.MatchString(policy) ||
		!filepath.IsAbs(tokenFile) || timeout <= 0 {
		return nil, errors.New("invalid pre-tool guardrail configuration")
	}
	host, _ := netip.ParseAddr(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && host.IsLoopback()) {
		return nil, errors.New("guardrail endpoint requires HTTPS or literal loopback")
	}
	raw, err := os.ReadFile(tokenFile)
	token := string(bytes.TrimSpace(raw))
	clear(raw)
	if err != nil || len(token) < 16 || len(token) > 1024 || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("invalid pre-tool guardrail credential")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	if caFile != "" {
		ca, err := os.ReadFile(caFile)
		roots, rootErr := x509.SystemCertPool()
		if err != nil || rootErr != nil || !roots.AppendCertsFromPEM(ca) {
			return nil, errors.New("invalid pre-tool guardrail CA")
		}
		transport.TLSClientConfig.RootCAs = roots
	}
	return &Client{endpoint: endpoint, policy: policy, token: token, http: &http.Client{
		Transport: transport, Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (c *Client) Close() { c.http.CloseIdleConnections() }

func (c *Client) Evaluate(ctx context.Context, identity ports.InvocationIdentity, call ports.LogicalInvocation, args json.RawMessage) (ports.GuardrailReceipt, error) {
	const stage = "pre_tool"
	requestID := call.ID + ":" + stage
	raw, err := json.Marshal(map[string]any{
		"request_id": requestID, "stage": stage, "tenant_id": identity.TenantID,
		"guardrails": map[string]any{"policies": []string{c.policy}},
		"content":    map[string]any{"type": "json", "data": map[string]any{"tool": call.ToolID, "arguments": args}},
		"target":     map[string]string{"tool": call.ToolID, "tool_version": call.ToolVersion},
	})
	if err != nil {
		return ports.GuardrailReceipt{}, errors.New("guardrail request projection is invalid")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(raw))
	if err != nil {
		return ports.GuardrailReceipt{}, errors.New("guardrail request could not be created")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(req.Header))
	resp, err := c.http.Do(req)
	if err != nil {
		return ports.GuardrailReceipt{}, errors.New("guardrail request did not complete")
	}
	defer resp.Body.Close()
	var result struct {
		EvaluationID string   `json:"evaluation_id"`
		RequestID    string   `json:"request_id"`
		Policies     []string `json:"applied_policies"`
		Decision     struct {
			Action      string          `json:"action"`
			Reason      string          `json:"reason"`
			Transformed json.RawMessage `json:"transformed_content"`
		} `json:"decision"`
		Failures []json.RawMessage `json:"detector_failures"`
	}
	const maxBody = 128 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || resp.StatusCode != http.StatusOK || len(body) > maxBody ||
		json.Unmarshal(body, &result) != nil || result.RequestID != requestID || !evaluationID.MatchString(result.EvaluationID) ||
		len(result.Policies) != 1 || result.Policies[0] != c.policy || len(result.Failures) != 0 ||
		result.Decision.Reason == "" || len(result.Decision.Transformed) != 0 ||
		(result.Decision.Action != "allow" && result.Decision.Action != "block") {
		return ports.GuardrailReceipt{}, errors.New("guardrail response did not confirm the pinned policy")
	}
	return ports.GuardrailReceipt{EvaluationID: result.EvaluationID, Policy: c.policy, Stage: stage, Decision: result.Decision.Action}, nil
}
