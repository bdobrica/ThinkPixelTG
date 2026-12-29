package demo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/connectors/github"
	"github.com/bdobrica/ThinkPixelTG/internal/adapters/mcp"
	"github.com/bdobrica/ThinkPixelTG/internal/app"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
	"github.com/bdobrica/ThinkPixelTG/internal/ports"
)

var canaryID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{7,114}$`)

func Run(ctx context.Context, args []string, output io.Writer) error {
	if len(args) < 2 || len(args) > 3 ||
		(len(args) == 3 && (args[0] != "canary" || !canaryID.MatchString(args[2]))) ||
		(len(args) == 2 && args[0] != "prepare" && args[0] != "serve") {
		return errors.New("usage: thinkpixeltg demo {prepare|serve} CONFIG or demo canary CONFIG UNIQUE_CALL_PREFIX")
	}
	cfg, err := readSettings(args[1])
	if err != nil {
		return err
	}
	cfg.timeouts, err = loadDemoTimeouts(os.LookupEnv)
	if err != nil {
		return err
	}
	if args[0] == "serve" && (cfg.SeamB == nil || cfg.Socket != "" && cfg.MCPHTTP != nil ||
		cfg.MCPHTTP == nil && !filepath.IsAbs(cfg.Socket)) {
		return errors.New("demo serve requires Seam B mTLS and exactly one Unix socket or HTTPS listener")
	}
	catalog := demoCatalog{identity: cfg.identity(), tools: make(map[string]domain.ToolVersionDefinition)}
	for _, operation := range []string{github.PullGet, github.PullComment} {
		definition := githubTool(operation, cfg.timeouts)
		catalog.tools[string(definition.ToolID)] = definition
	}
	dbCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pool, err := openDatabase(dbCtx, os.Getenv("TPTG_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()
	if args[0] == "prepare" {
		return prepare(dbCtx, pool, catalog.identity, catalog.tools)
	}
	execution, err := newGitHubExecution(cfg, catalog.tools, domain.SystemClock{})
	if err != nil {
		return err
	}
	var evidence ports.ConnectorEvidence
	if args[0] == "canary" {
		execution.evidence = func(value ports.ConnectorEvidence) { evidence = value }
	}
	discovery, calls, err := buildServices(pool, cfg, catalog, execution)
	if err != nil {
		return err
	}
	if args[0] == "serve" {
		tools := mcp.Tools{Discovery: discovery, Calls: calls, Identity: catalog.identity}
		if cfg.MCPHTTP != nil {
			tools.Calls = observedCalls{next: calls}
			return serveHTTPS(ctx, *cfg.MCPHTTP, tools, cfg.timeouts.dispatch)
		}
		return serveSocket(ctx, cfg.Socket, tools)
	}
	for _, operation := range []string{github.PullGet, github.PullComment} {
		arguments := map[string]any{"repository": cfg.qualifiedRepository(), "pull_number": cfg.PullNumber}
		if operation == github.PullComment {
			arguments["body"] = "ThinkPixelTG live demo canary."
		}
		raw, _ := json.Marshal(arguments)
		toolID := "github." + operation
		result, err := calls.Create(dbCtx, app.ToolCallRequest{
			ToolCallID: args[2] + "." + operation, ToolID: toolID, Version: catalog.tools[toolID].Version.String(),
			Arguments: raw, Identity: catalog.identity,
		})
		if err != nil {
			var typed *domain.Error
			if errors.As(err, &typed) {
				return fmt.Errorf("%s: %s", toolID, typed.Code)
			}
			return fmt.Errorf("%s: invocation unavailable", toolID)
		}
		if result.Existing || result.State != "post_tool" {
			return fmt.Errorf("%s: state=%s existing=%t; inspect the original call before attempting another write", toolID, result.State, result.Existing)
		}
		if err := json.NewEncoder(output).Encode(map[string]any{
			"tool_id": toolID, "state": result.State, "invocation_id": result.Invocation.ID,
			"provider_request_id": evidence.ProviderRequestID, "provider_result_id": evidence.ProviderResultID,
		}); err != nil {
			return err
		}
	}
	return nil
}

func serveSocket(ctx context.Context, path string, tools mcp.Tools) error {
	parent, err := os.Lstat(filepath.Dir(path))
	if err != nil || !parent.IsDir() || parent.Mode().Perm()&0o027 != 0 {
		return errors.New("demo socket directory must be private to the TG owner and bridge group")
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return fmt.Errorf("listen on demo socket: %w", err)
	}
	defer func() { _ = listener.Close() }()
	if err := os.Chmod(path, 0o660); err != nil {
		return fmt.Errorf("set demo socket permissions: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()

	// One local client at a time keeps this demo bounded. A client disconnect
	// releases the slot without altering the run or any invocation's identity.
	for ctx.Err() == nil {
		stream, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		stop := context.AfterFunc(ctx, func() { _ = stream.Close() })
		_ = tools.Serve(ctx, socketStream{stream})
		stop()
	}
	return nil
}

type socketStream struct{ *net.UnixConn }

func (stream socketStream) Write(data []byte) (int, error) {
	if err := stream.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return 0, err
	}
	return stream.UnixConn.Write(data)
}
