// Command thinkpixeltg runs the ThinkPixelTG HTTP service.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	httpadapter "github.com/bdobrica/ThinkPixelTG/internal/adapters/http"
	postgresadapter "github.com/bdobrica/ThinkPixelTG/internal/adapters/postgres"
	"github.com/bdobrica/ThinkPixelTG/internal/config"
	"github.com/bdobrica/ThinkPixelTG/internal/gateway"
	"github.com/bdobrica/ThinkPixelTG/internal/telemetry"
)

var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "healthcheck" {
		healthcheck(os.Args[2])
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "thinkpixeltg:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Args[1:], os.Environ())
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	logger := telemetry.NewLogger(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: parseLogLevel(cfg.Telemetry.LogLevel)}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	observability, err := telemetry.Bootstrap(ctx, telemetry.BootstrapConfig{
		ServiceName: cfg.Telemetry.ServiceName, ServiceVersion: version, TraceMode: telemetry.TraceMode(cfg.Telemetry.Mode),
		OTLPEndpoint: cfg.Telemetry.Endpoint, OTLPInsecure: cfg.Telemetry.OTLPInsecure,
	})
	if err != nil {
		return fmt.Errorf("telemetry: %w", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
		defer cancel()
		_ = observability.Shutdown(shutdownCtx)
	}()
	options := httpadapter.Options{Config: cfg.HTTP, Logger: logger, Observability: observability}
	if cfg.Database.URL != "" {
		pool, openErr := postgresadapter.Open(ctx, postgresadapter.PoolConfig{
			URL: cfg.Database.URL, MaxConnections: cfg.Database.MaxConnections, MinConnections: cfg.Database.MinConnections,
			MaxConnectionLifetime: cfg.Database.MaxConnectionLifetime, MaxConnectionIdleTime: cfg.Database.MaxConnectionIdleTime,
			HealthCheckPeriod: cfg.Database.HealthCheckPeriod, ConnectTimeout: cfg.Database.ConnectTimeout,
			ReadinessTimeout: cfg.Database.ReadinessTimeout, StatementTimeout: cfg.Database.StatementTimeout,
			LockTimeout: cfg.Database.LockTimeout, IdleTransactionTimeout: cfg.Database.IdleTransactionTimeout,
			TransactionTimeout: cfg.Database.TransactionTimeout, ShutdownTimeout: cfg.Database.ShutdownTimeout,
		}, observability.Registry)
		if openErr != nil {
			return fmt.Errorf("database: %w", openErr)
		}
		defer func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Database.ShutdownTimeout)
			defer cancel()
			_ = pool.Shutdown(shutdownCtx)
		}()
		options.Readiness = pool.Ready
		var mcpServer *httpadapter.Server
		var mcpListener net.Listener
		if cfg.StandingGateway != nil {
			standing, err := gateway.NewStandingHandlers(ctx, cfg, pool)
			if err != nil {
				return fmt.Errorf("standing gateway: %w", err)
			}
			defer standing.Close()
			options.Application = standing.ControlHandler
			mcpOpts := httpadapter.Options{
				Config:             cfg.HTTP,
				Logger:             logger,
				Observability:      observability,
				Readiness:          pool.Ready,
				Application:        standing.MCPHandler,
				TLS:                standing.MCPTLSConfig,
				ApplicationTimeout: cfg.MCP.ResponseTimeout(),
			}
			mcpOpts.Config.Address = standing.MCPAddress
			mcpServer, err = httpadapter.New(mcpOpts)
			if err != nil {
				return fmt.Errorf("standing MCP server: %w", err)
			}
			mcpListener, err = net.Listen("tcp", standing.MCPAddress)
			if err != nil {
				return fmt.Errorf("listen standing MCP: %w", err)
			}
		} else if cfg.RunGateway != nil {
			handler, tlsConfig, closeConnections, err := gateway.NewRunHandler(ctx, cfg, pool)
			if err != nil {
				return fmt.Errorf("run gateway: %w", err)
			}
			defer closeConnections()
			options.Application = handler
			options.TLS = tlsConfig
			options.ApplicationTimeout = cfg.MCP.ResponseTimeout()
		}
		server, err := httpadapter.New(options)
		if err != nil {
			return fmt.Errorf("HTTP server: %w", err)
		}
		listener, err := net.Listen("tcp", cfg.HTTP.Address)
		if err != nil {
			return fmt.Errorf("listen: %w", err)
		}
		_ = telemetry.LogEvent(ctx, logger, slog.LevelInfo, "service.started", slog.String("service.version", version), slog.String("service.commit", commit), slog.String("http.address", cfg.HTTP.Address))
		if mcpServer != nil {
			errCh := make(chan error, 2)
			go func() { errCh <- mcpServer.Run(ctx, mcpListener) }()
			go func() { errCh <- server.Run(ctx, listener) }()
			firstErr := <-errCh
			stop()
			secondErr := <-errCh
			if err = errors.Join(firstErr, secondErr); err != nil {
				return err
			}
		} else if err := server.Run(ctx, listener); err != nil {
			return err
		}
		_ = telemetry.LogEvent(context.Background(), logger, slog.LevelInfo, "service.stopped")
		return nil
	}
	server, err := httpadapter.New(options)
	if err != nil {
		return fmt.Errorf("HTTP server: %w", err)
	}
	listener, err := net.Listen("tcp", cfg.HTTP.Address)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	_ = telemetry.LogEvent(ctx, logger, slog.LevelInfo, "service.started", slog.String("service.version", version), slog.String("service.commit", commit), slog.String("http.address", cfg.HTTP.Address))
	if err := server.Run(ctx, listener); err != nil {
		return err
	}
	_ = telemetry.LogEvent(context.Background(), logger, slog.LevelInfo, "service.stopped")
	return nil
}

func parseLogLevel(level string) slog.Level {
	switch strings.ToLower(level) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

func healthcheck(url string) {
	client := http.Client{Timeout: 2 * time.Second}
	response, err := client.Get(url)
	if err != nil || response.StatusCode != http.StatusOK {
		os.Exit(1)
	}
	_ = response.Body.Close()
}
