// Command thinkpixeltg-mcp bridges a Codex stdio process to a local TG socket.
package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if len(os.Args) != 2 || !filepath.IsAbs(os.Args[1]) {
		fmt.Fprintln(os.Stderr, "usage: thinkpixeltg-mcp /absolute/path/to/run.sock")
		os.Exit(2)
	}
	if err := bridge(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "TG MCP bridge disconnected")
		os.Exit(1)
	}
}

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
