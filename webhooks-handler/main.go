package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"

	"github.com/selia-app/logto-helpers/webhooks-handler/internal/audit"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/buildinfo"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/config"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/db"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/linking"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/logto"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/server"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	}))
	slog.SetDefault(logger)

	slog.Info("Application Version", "commit", buildinfo.Commit, "build_time", buildinfo.BuildTime, "source", buildinfo.Source)

	cfg := config.Load()
	cfg.Validate()

	// Run pending DB migrations before starting the server.
	if err := db.Migrate(cfg.DBURL); err != nil {
		slog.Error("db migrations failed", "error", err)
		os.Exit(1)
	}

	// Create the shared pgx connection pool (owned by main, closed on exit).
	pool, err := db.NewPool(context.Background(), cfg.DBURL)
	if err != nil {
		slog.Error("db pool init failed", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	auditLogger := audit.New(pool)

	// The Resolver links Connector audit entries to Logto users in the
	// background; it needs Management API credentials.
	if cfg.LogtoEnabled() {
		client := logto.New(cfg.LogtoEndpoint, cfg.LogtoM2MResource, cfg.LogtoM2MClientID, cfg.LogtoM2MClientSecret)
		go linking.NewResolver(pool, client, linking.New(pool)).Start(context.Background())
	}

	slog.Info("server listening", "port", cfg.Port, "lang", cfg.Lang,
		"email", cfg.EmailEnabled(), "sms", cfg.SmsEnabled(),
		"user_identity_sync", cfg.IdentitySyncEnabled(), "user_backup", cfg.UserBackupEnabled(),
		"resolver", cfg.LogtoEnabled(), "audit_api", cfg.AuditAPIEnabled())
	if err := http.ListenAndServe(":"+cfg.Port, server.New(cfg, pool, auditLogger)); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}
