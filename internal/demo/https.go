package demo

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/mcp"
	"github.com/bdobrica/ThinkPixelTG/internal/domain"
)

func serveHTTPS(ctx context.Context, cfg mcpHTTPSettings, tools mcp.Tools, dispatchTimeout time.Duration) error {
	digest, err := domain.ParseDigest(cfg.TokenSHA256)
	host, hostErr := url.Parse("https://" + cfg.Host)
	_, port, listenErr := net.SplitHostPort(cfg.Listen)
	now := time.Now()
	if err != nil || digest == (domain.Digest{}) || hostErr != nil || host.Hostname() == "" || host.User != nil ||
		host.Host != cfg.Host || host.Port() == "" || listenErr != nil || port == "" ||
		!filepath.IsAbs(cfg.Cert) || !filepath.IsAbs(cfg.Key) || !cfg.ExpiresAt.After(now) ||
		cfg.ExpiresAt.After(now.Add(5*time.Minute)) || !canaryID.MatchString(cfg.ReadCallID) ||
		!canaryID.MatchString(cfg.SideEffectCallID) || cfg.ReadCallID == cfg.SideEffectCallID {
		return errors.New("invalid demo HTTPS host, TLS files, Run token deadline or call identities")
	}
	ctx, cancel := context.WithDeadline(ctx, cfg.ExpiresAt)
	defer cancel()
	server := &http.Server{
		Addr:              cfg.Listen,
		Handler:           mcp.NewRunHTTP(tools, cfg.Host, digest, cfg.ExpiresAt, cfg.ReadCallID, cfg.SideEffectCallID, dispatchTimeout),
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       mcp.HTTPReadTimeout,
		WriteTimeout:      mcp.HTTPWriteTimeout(dispatchTimeout),
		IdleTimeout:       15 * time.Second,
		MaxHeaderBytes:    8 << 10,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12},
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	if err := server.ListenAndServeTLS(cfg.Cert, cfg.Key); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return errors.New("serve demo MCP HTTPS")
	}
	return nil
}
