// Package db owns the webhooks-handler database schema. It embeds the
// SQL migrations and exposes Migrate, which runs all pending up-migrations
// at startup. The schema is shared across packages (audit_log, future
// tables), so it lives here rather than under any single consumer.
package db

import (
	"context"
	"embed"
	"fmt"
	"log/slog"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// NewPool creates a pgx connection pool for the given database URL. The
// pool is tuned for low-frequency, non-critical writes (audit logging),
// with a small number of connections.
func NewPool(ctx context.Context, dbURL string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		return nil, fmt.Errorf("parse db url: %w", err)
	}
	cfg.MaxConns = 5
	cfg.MinConns = 1

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping db: %w", err)
	}
	return pool, nil
}

// Migrate runs all pending up-migrations embedded in the migrations/
// directory. It should be called once at startup, before the server begins
// accepting requests.
func Migrate(dbURL string) error {
	d, err := iofs.New(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("create migration source: %w", err)
	}

	// golang-migrate's pgx/v5 driver expects a "pgx5://" scheme prefix to
	// distinguish it from the v4 pgx driver. Replace the scheme if needed.
	url := normalizePgxURL(dbURL)

	m, err := migrate.NewWithSourceInstance("iofs", d, url)
	if err != nil {
		return fmt.Errorf("create migrate instance: %w", err)
	}
	defer m.Close()

	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		return fmt.Errorf("run migrations: %w", err)
	}

	version, dirty, err := m.Version()
	if err != nil && err != migrate.ErrNilVersion {
		slog.Warn("db: could not get migration version", "error", err)
	} else {
		slog.Info("db: migrations applied", "version", version, "dirty", dirty)
	}
	return nil
}

// normalizePgxURL ensures the database URL uses the pgx5:// scheme that
// golang-migrate's pgx/v5 database driver expects. It accepts postgres://,
// postgresql://, and pgx5:// URLs.
func normalizePgxURL(raw string) string {
	for _, prefix := range []string{"postgres://", "postgresql://", "pgx://"} {
		if len(raw) > len(prefix) && raw[:len(prefix)] == prefix {
			return "pgx5://" + raw[len(prefix):]
		}
	}
	if len(raw) > 7 && raw[:7] == "pgx5://" {
		return raw
	}
	return raw
}

// Nullable returns nil for empty strings so the column gets SQL NULL
// rather than an empty string.
func Nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// NullableInt returns nil for zero so the column gets SQL NULL.
func NullableInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

// DurationToMs converts a time.Duration to milliseconds (rounded).
func DurationToMs(d time.Duration) int {
	return int(d.Round(time.Millisecond).Milliseconds())
}
