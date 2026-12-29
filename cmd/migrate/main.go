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
	"github.com/bdobrica/ThinkPixelTG/internal/config"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load(os.Args[1:], os.Environ())
	if err == nil {
		err = run(ctx, cfg.Database)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
	fmt.Println("ThinkPixelTG PostgreSQL migrations are current")
}

func run(ctx context.Context, database config.Database) error {
	if database.URL == "" {
		return errors.New("TPTG_DATABASE_URL is required")
	}
	db, err := sql.Open("pgx", database.URL)
	if err != nil {
		return errors.New("open PostgreSQL using TPTG_DATABASE_URL")
	}
	defer func() { _ = db.Close() }()
	if err := waitForPostgres(ctx, db, time.Duration(database.MigrationReadinessTimeout), database.ReadinessTimeout); err != nil {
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

func waitForPostgres(ctx context.Context, db *sql.DB, budget, probeTimeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	// Give kubelet and the network policy controller time to enable pod egress.
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		probe, stop := context.WithTimeout(ctx, probeTimeout)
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
