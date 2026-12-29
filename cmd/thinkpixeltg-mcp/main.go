// Command thinkpixeltg-mcp bridges Codex stdio to a Run-bound TG endpoint.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/mcp"
	"github.com/bdobrica/ThinkPixelTG/internal/config"
)

func main() {
	endpoint := flag.String("endpoint", "", "Run-bound TG MCP HTTPS URL")
	configFile := flag.String("config", "", "TG JSON configuration file")
	flag.Parse()
	if *endpoint == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	var args []string
	if *configFile != "" {
		args = append(args, "--config", *configFile)
	}
	cfg, err := config.Load(args, os.Environ())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ca, err := os.ReadFile(os.Getenv("CODEX_CA_CERTIFICATE"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "TG MCP trust bundle unavailable")
		os.Exit(1)
	}
	if err := mcp.BridgeHTTPS(context.Background(), stdio{}, *endpoint, os.Getenv("THINKPIXEL_TG_MCP_TOKEN"), ca, cfg.MCP); err != nil {
		fmt.Fprintln(os.Stderr, "TG MCP bridge disconnected")
		os.Exit(1)
	}
}

type stdio struct{}

func (stdio) Read(data []byte) (int, error)  { return os.Stdin.Read(data) }
func (stdio) Write(data []byte) (int, error) { return os.Stdout.Write(data) }
func (stdio) Close() error                   { return os.Stdin.Close() }
