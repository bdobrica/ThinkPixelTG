// Command thinkpixeltg-mcp bridges Codex stdio to a Run-bound TG endpoint.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/mcp"
	"github.com/bdobrica/ThinkPixelTG/internal/config"
)

var errUsage = errors.New("usage: thinkpixeltg-mcp [--config path] [--endpoint https://host/mcp]")

func main() {
	if err := run(os.Args[1:], os.Environ(), stdio{}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		if errors.Is(err, errUsage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func run(args, environ []string, stream mcpStream) error {
	set := flag.NewFlagSet("thinkpixeltg-mcp", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	endpointFlag := set.String("endpoint", "", "Run-bound TG MCP HTTPS URL")
	configFile := set.String("config", "", "TG JSON configuration file")
	if err := set.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if set.NArg() != 0 {
		return errUsage
	}
	var configArgs []string
	if *configFile != "" {
		configArgs = append(configArgs, "--config", *configFile)
	}
	cfg, err := config.Load(configArgs, environ)
	if err != nil {
		return err
	}
	endpoint := cfg.MCP.Endpoint
	if *endpointFlag != "" {
		endpoint = *endpointFlag
	}
	if endpoint == "" {
		return errUsage
	}
	caFile := cfg.MCP.CAFile
	if caFile == "" {
		caFile = lookupEnv(environ, "CODEX_CA_CERTIFICATE")
	}
	ca, err := os.ReadFile(caFile)
	if err != nil {
		return fmt.Errorf("TG MCP trust bundle unavailable")
	}
	if err := mcp.BridgeHTTPS(context.Background(), stream, endpoint, lookupEnv(environ, "THINKPIXEL_TG_MCP_TOKEN"), ca, cfg.MCP); err != nil {
		return fmt.Errorf("TG MCP bridge disconnected")
	}
	return nil
}

func lookupEnv(environ []string, name string) string {
	prefix := name + "="
	value := ""
	for _, entry := range environ {
		if len(entry) >= len(prefix) && entry[:len(prefix)] == prefix {
			value = entry[len(prefix):]
		}
	}
	return value
}

type mcpStream interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Close() error
}

type stdio struct{}

func (stdio) Read(data []byte) (int, error)  { return os.Stdin.Read(data) }
func (stdio) Write(data []byte) (int, error) { return os.Stdout.Write(data) }
func (stdio) Close() error                   { return os.Stdin.Close() }
