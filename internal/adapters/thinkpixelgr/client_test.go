package thinkpixelgr

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/ports"
)

func TestPreToolGuardrailRejectsUnboundAllow(t *testing.T) {
	const pinned = "application/ticket-tool@1"
	token := "synthetic-bearer-for-test"
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RequestID string `json:"request_id"`
			Stage     string `json:"stage"`
			Tenant    string `json:"tenant_id"`
		}
		if r.URL.Path != "/v1/evaluations" || r.Header.Get("Authorization") != "Bearer "+token ||
			json.NewDecoder(r.Body).Decode(&req) != nil || req.Stage != "pre_tool" || req.Tenant != "tenant" {
			t.Error("request lost its trusted evaluation scope")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"evaluation_id":    "eval_test",
			"request_id":       req.RequestID,
			"applied_policies": []string{"application/ticket-tool@2"},
			"decision":         map[string]string{"action": "allow", "reason": "no findings"},
		})
	}))
	// The production client permits HTTP only on a literal loopback address.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Listener.Close(); err != nil {
		t.Fatal(err)
	}
	server.Listener = ln
	server.Start()
	defer server.Close()
	client, err := New(server.URL+"/v1/evaluations", pinned, tokenFile, "", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := ports.LogicalInvocation{ID: "invocation", ToolID: "github.pull.get", ToolVersion: "1.0.1"}
	got, err := client.Evaluate(t.Context(), ports.InvocationIdentity{TenantID: "tenant"}, call, json.RawMessage(`{}`))
	if err == nil || got != (ports.GuardrailReceipt{}) {
		t.Fatalf("unexpected receipt for a different policy version: %#v, %v", got, err)
	}
}
