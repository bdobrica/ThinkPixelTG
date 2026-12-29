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

	"github.com/bdobrica/ThinkPixelTG/internal/adapters/postgres/migrations"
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
	provider, err := migrations.NewProvider(db, migrations.Files())
	if err != nil {
		return err
	}
	if err := migrations.Up(ctx, provider); err != nil {
		return errors.New("apply ThinkPixelTG PostgreSQL migrations")
	}
	return nil
}
