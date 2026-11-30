// Package audit provides audit logging for incoming requests processed by
// webhooks-handler. Every request to /connectors/* and /hooks/* is recorded
// in the `audit_log` table with its surface, handler, trigger, subject,
// outcome, duration, and HTTP status.
//
// The Logger is safe for concurrent use. Writes are non-blocking: if the
// database insert fails, the error is logged via slog but does not affect
// the request response (which has already been sent by the time the async
// work completes).
package audit

import (
	"context"
	"log/slog"

	"github.com/selia-app/logto-helpers/webhooks-handler/internal/buildinfo"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Outcome constants for the audit_log.outcome column. Keep Outcomes and
// docs/openapi.yaml in step with them.
const (
	OutcomeSuccess  = "success"
	OutcomeNoOp     = "no_op"
	OutcomeSkipped  = "skipped"
	OutcomeFailed   = "failed"
	OutcomeRejected = "rejected"
)

// Outcomes lists every audit_outcome value.
var Outcomes = []string{OutcomeSuccess, OutcomeNoOp, OutcomeSkipped, OutcomeFailed, OutcomeRejected}

// Surfaces lists every audit_surface value. Keep docs/openapi.yaml in step.
var Surfaces = []string{"connector", "hook"}

// Entry is a single audit log record.
type Entry struct {
	Surface     string // "connector" or "hook"
	Handler     string // "email", "sms", "user-identity-sync", etc.
	Trigger     string // Webhook Event (hooks) or Message Type (connectors); stored in the `event` column
	Subject     string // user ID (hooks) or recipient (connectors)
	LogtoUserID string // Logto User ID when known (hooks); connectors get it via Linking
	Outcome     string // one of the Outcome* constants
	Detail      string // error message, skip reason, or new value
	DurationMs  int    // async work duration; 0 if no async work
	StatusCode  int    // HTTP status returned to caller
}

// Logger writes audit entries to the audit_log table.
type Logger struct {
	pool *pgxpool.Pool
}

// New creates a Logger backed by the given pgx connection pool. The
// caller owns the pool's lifecycle (close it after the logger is no
// longer in use).
func New(pool *pgxpool.Pool) *Logger {
	return &Logger{pool: pool}
}

// Log writes a single audit entry. It is safe to call from goroutines.
// A write failure is logged via slog but does not return an error to the
// caller, since audit logging is best-effort and must not break request
// processing.
func (l *Logger) Log(ctx context.Context, e Entry) {
	if l == nil || l.pool == nil {
		return
	}

	_, err := l.pool.Exec(ctx, `
		insert into audit_log (surface, handler, event, subject, logto_user_id, outcome, detail, duration_ms, status_code, app_sha)
		values ($1::audit_surface, $2, $3, $4, $5, $6::audit_outcome, $7, $8, $9, $10)
	`,
		e.Surface, e.Handler, db.Nullable(e.Trigger), db.Nullable(e.Subject), db.Nullable(e.LogtoUserID),
		e.Outcome, db.Nullable(e.Detail), db.NullableInt(e.DurationMs), e.StatusCode,
		db.Nullable(buildinfo.Commit),
	)
	if err != nil {
		slog.Error("audit: write failed", "surface", e.Surface, "handler", e.Handler, "error", err)
	}
}
