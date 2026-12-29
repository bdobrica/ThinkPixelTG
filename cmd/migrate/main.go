// Command migrate applies ThinkPixelTG database migrations.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/postgres/migrations"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Getenv("TPTG_DATABASE_URL")); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
	fmt.Println("ThinkPixelTG PostgreSQL migrations are current")
}

func run(ctx context.Context, dsn string) error {
	if dsn == "" {
		return errors.New("TPTG_DATABASE_URL is required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return errors.New("open PostgreSQL using TPTG_DATABASE_URL")
	}
	defer func() { _ = db.Close() }()
	if err := waitForPostgres(ctx, db); err != nil {
		return err
	}
	provider, err := migrations.NewProvider(db, migrations.Files())
	if err != nil {
		return err
	}
	if err := migrations.Up(ctx, provider); err != nil {
		var pgError *pgconn.PgError
		if errors.As(err, &pgError) {
			return fmt.Errorf("apply ThinkPixelTG PostgreSQL migrations (SQLSTATE %s)", pgError.Code)
		}
		return errors.New("apply ThinkPixelTG PostgreSQL migrations")
	}
	return nil
}

func waitForPostgres(ctx context.Context, db *sql.DB) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// Give kubelet and the network policy controller time to enable pod egress.
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		probe, stop := context.WithTimeout(ctx, 2*time.Second)
		err := db.PingContext(probe)
		stop()
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("PostgreSQL connection did not become ready")
		case <-ticker.C:
		}
	}
}
