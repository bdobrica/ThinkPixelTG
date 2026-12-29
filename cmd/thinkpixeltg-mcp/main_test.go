package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/pem"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/mcp"
)

func TestBridgeConfigFromFileAndEnv(t *testing.T) {
	const token = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	server := httptest.NewUnstartedServer(nil)
	server.Config.Handler = mcp.NewRunHTTP(mcp.Tools{}, server.Listener.Addr().String(), sha256.Sum256([]byte(token)), time.Now().Add(time.Minute), "read-call-1", "", 10*time.Second)
	server.StartTLS()
	defer server.Close()

	dir := t.TempDir()
	caPath := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "bridge.json")
	cfgBody := `{"mcp":{"endpoint":"` + server.URL + mcp.HTTPPath + `","ca_file":"` + caPath + `"}}`
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}

	call := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"` + mcp.ProtocolVersion + `","io.modelcontextprotocol/clientCapabilities":{}}}}` + "\n"

	t.Run("from config file", func(t *testing.T) {
		stream := &bufferStream{Reader: strings.NewReader(call)}
		if err := run([]string{"--config", cfgPath}, []string{"THINKPIXEL_TG_MCP_TOKEN=" + token}, stream); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stream.String(), `"resultType":"complete"`) {
			t.Fatalf("unexpected reply: %s", stream.String())
		}
	})

	t.Run("from environment", func(t *testing.T) {
		stream := &bufferStream{Reader: strings.NewReader(call)}
		err := run(nil, []string{
			"TPTG_MCP_ENDPOINT=" + server.URL + mcp.HTTPPath,
			"TPTG_MCP_CA_FILE=" + caPath,
			"THINKPIXEL_TG_MCP_TOKEN=" + token,
		}, stream)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(stream.String(), `"resultType":"complete"`) {
			t.Fatalf("unexpected reply: %s", stream.String())
		}
	})

	t.Run("missing endpoint fails with usage", func(t *testing.T) {
		stream := &bufferStream{Reader: strings.NewReader("")}
		if err := run(nil, nil, stream); !errors.Is(err, errUsage) {
			t.Fatalf("err = %v, want errUsage", err)
		}
	})
}

type bufferStream struct {
	Reader *strings.Reader
	bytes.Buffer
}

func (s *bufferStream) Read(data []byte) (int, error) { return s.Reader.Read(data) }
func (s *bufferStream) Close() error                  { return nil }
