// Command thinkpixeltg-mcp bridges Codex stdio to a Run-bound TG endpoint.
package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/mcp"
)

func main() {
	var err error
	switch {
	case len(os.Args) == 2 && filepath.IsAbs(os.Args[1]):
		err = bridge(os.Args[1])
	case len(os.Args) == 3 && os.Args[1] == "--endpoint":
		timeout, configErr := mcp.RequestTimeoutFromEnv(os.LookupEnv)
		if configErr != nil {
			fmt.Fprintln(os.Stderr, configErr)
			os.Exit(1)
		}
		ca, readErr := os.ReadFile(os.Getenv("CODEX_CA_CERTIFICATE"))
		if readErr != nil {
			fmt.Fprintln(os.Stderr, "TG MCP trust bundle unavailable")
			os.Exit(1)
		}
		err = mcp.BridgeHTTPS(context.Background(), stdio{}, os.Args[2], os.Getenv("THINKPIXEL_TG_MCP_TOKEN"), ca, timeout)
	default:
		fmt.Fprintln(os.Stderr, "usage: thinkpixeltg-mcp /absolute/path/to/run.sock or --endpoint HTTPS_URL")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "TG MCP bridge disconnected")
		os.Exit(1)
	}
}

type stdio struct{}

func (stdio) Read(data []byte) (int, error)  { return os.Stdin.Read(data) }
func (stdio) Write(data []byte) (int, error) { return os.Stdout.Write(data) }
func (stdio) Close() error                   { return os.Stdin.Close() }

func bridge(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var dialer net.Dialer
	stream, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return err
	}
	conn := stream.(*net.UnixConn)
	defer func() { _ = conn.Close() }()
	go func() {
		_, _ = io.Copy(conn, os.Stdin)
		_ = conn.CloseWrite()
	}()
	_, err = io.Copy(os.Stdout, conn)
	return err
}
