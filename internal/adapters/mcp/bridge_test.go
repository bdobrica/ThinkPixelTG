package mcp

import (
	"bytes"
	"crypto/sha256"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/config"
)

func TestMCPStdioHTTPSBridge(t *testing.T) {
	const token = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	server := httptest.NewUnstartedServer(nil)
	host := server.Listener.Addr().String()
	server.Config.Handler = NewRunHTTP(Tools{}, host, sha256.Sum256([]byte(token)), time.Now().Add(time.Minute), "read-call-1", "comment-call-1", requestTimeout)
	server.StartTLS()
	defer server.Close()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	call := `{"jsonrpc":"2.0","id":9,"method":"server/discover","params":{` + modernMeta + "}}\n"
	for _, trial := range []struct {
		token string
		want  string
	}{{token, ProtocolVersion}, {"BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA", "TG MCP transport unavailable"}} {
		stream := &testBridgeStream{Reader: strings.NewReader(call)}
		if err := BridgeHTTPS(t.Context(), stream, server.URL+HTTPPath, trial.token, cert, config.Default().MCP); err != nil {
			t.Fatal(err)
		}
		if result := stream.String(); !strings.Contains(result, trial.want) || !strings.Contains(result, `"id":9`) {
			t.Fatalf("unexpected bridge response: %s", result)
		}
	}
}

func TestHTTPSBridgeDeliversResponseAfterLocalStdioDeadline(t *testing.T) {
	t.Parallel()
	const token = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	server := httptest.NewUnstartedServer(nil)
	dispatch := 12 * time.Second
	handler := NewRunHTTP(Tools{}, server.Listener.Addr().String(), sha256.Sum256([]byte(token)), time.Now().Add(time.Minute), "read-call-1", "comment-call-1", dispatch)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A proxy handoff can use part of the transport window before dispatch.
		delay := time.NewTimer(requestTimeout)
		defer delay.Stop()
		select {
		case <-delay.C:
			handler.ServeHTTP(w, r)
		case <-r.Context().Done():
		}
	})
	budgets := config.Default().MCP
	budgets.RequestTimeout = config.Duration(dispatch)
	server.Config.WriteTimeout = budgets.ResponseTimeout()
	server.StartTLS()
	defer server.Close()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	stream := &testBridgeStream{Reader: strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"server/discover","params":{` + modernMeta + "}}\n")}
	if err := BridgeHTTPS(t.Context(), stream, server.URL+HTTPPath, token, cert, budgets); err != nil {
		t.Fatal(err)
	}
	if result := stream.String(); !strings.Contains(result, ProtocolVersion) || strings.Contains(result, `"error"`) {
		t.Fatalf("bridge dropped the bounded HTTPS response: %s", result)
	}
}

type testBridgeStream struct {
	Reader *strings.Reader
	bytes.Buffer
}

func (s *testBridgeStream) Read(data []byte) (int, error) { return s.Reader.Read(data) }
func (s *testBridgeStream) Close() error                  { return nil }
