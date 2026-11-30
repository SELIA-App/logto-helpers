// Package userbackup implements the /hooks/user-backup endpoint: a
// tombstone backup of deleted Logto users.
//
// It listens ONLY to the User.Deleted event. Once Logto has deleted a
// user, the Management API no longer returns their data, so the webhook
// payload is the last chance to capture it — the handler stores the raw
// user entity from the payload in the deleted_users table, exactly as
// Logto sent it.
//
// Unlike the user-identity-sync hook, the work is done synchronously and a
// failed insert responds 5xx: Logto retries webhooks that get a non-2xx
// response, and a deletion payload that is not stored now can never be
// recovered later. A retry of an already backed-up deletion is a no-op —
// rows are deduplicated on (logto_user_id, SHA-256 of the raw entity).
package userbackup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/selia-app/logto-helpers/webhooks-handler/internal/audit"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/auth"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/db"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/linking"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	surface = "hook"
	// handler is a known Handler value: keep docs/openapi.yaml in step.
	handler = "user-backup"

	// eventUserDeleted is the only event this hook acts on. It is a known
	// Trigger value: keep docs/openapi.yaml in step.
	eventUserDeleted = "User.Deleted"
)

// Handler is the HTTP handler for /hooks/user-backup.
type Handler struct {
	pool   *pgxpool.Pool
	audit  *audit.Logger
	linker *linking.Linker
}

func New(pool *pgxpool.Pool, auditLogger *audit.Logger, linker *linking.Linker) *Handler {
	return &Handler{pool: pool, audit: auditLogger, linker: linker}
}

// webhookPayload is the subset of the Logto webhook body we need: the
// event name and whichever field carries the deleted user entity.
type webhookPayload struct {
	Event  string          `json:"event"`
	HookID string          `json:"hookId"`
	UserID string          `json:"userId,omitempty"`
	User   json.RawMessage `json:"user,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
}

// entityID is the minimal shape of the `user`/`data` entity: its `id` and
// the Recipients used for Linking.
type entityID struct {
	ID           string `json:"id"`
	PrimaryEmail string `json:"primaryEmail"`
	PrimaryPhone string `json:"primaryPhone"`
}

// routeParams is the shape of a data-mutation payload's `params`: the path
// parameters of the Management API route that fired it.
type routeParams struct {
	UserID string `json:"userId"`
}

// ServeHTTP is the http.HandlerFunc for POST /hooks/user-backup.
// It must be wrapped by auth.HMAC(signingKey, ...) by the router.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.audit.Log(context.Background(), audit.Entry{
			Surface: surface, Handler: handler, Outcome: audit.OutcomeRejected, StatusCode: http.StatusMethodNotAllowed,
		})
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	raw := auth.BodyFromContext(r.Context())
	if raw == nil {
		slog.Warn("user-backup: no verified body on context", "path", r.URL.Path)
		h.audit.Log(context.Background(), audit.Entry{
			Surface: surface, Handler: handler, Outcome: audit.OutcomeRejected, StatusCode: http.StatusInternalServerError,
			Detail: "no verified body on context",
		})
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	var p webhookPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		slog.Warn("user-backup: decode payload failed", "error", err)
		h.audit.Log(context.Background(), audit.Entry{
			Surface: surface, Handler: handler, Trigger: p.Event, Outcome: audit.OutcomeRejected, StatusCode: http.StatusBadRequest,
			Detail: "decode payload failed",
		})
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	if p.Event != eventUserDeleted {
		slog.Info("user-backup: irrelevant event, skipping", "event", p.Event)
		h.audit.Log(context.Background(), audit.Entry{
			Surface: surface, Handler: handler, Trigger: p.Event, Outcome: audit.OutcomeSkipped, StatusCode: http.StatusOK,
			Detail: "irrelevant event; this hook only handles " + eventUserDeleted,
		})
		w.WriteHeader(http.StatusOK)
		return
	}

	du := extractDeletedUser(p)
	if du.ID == "" {
		slog.Error("user-backup: no user id in payload, skipping", "event", p.Event)
		h.audit.Log(context.Background(), audit.Entry{
			Surface: surface, Handler: handler, Trigger: p.Event, Outcome: audit.OutcomeSkipped, StatusCode: http.StatusOK,
			Detail: "no user id in payload",
		})
		w.WriteHeader(http.StatusOK)
		return
	}

	start := time.Now()
	d := func() time.Duration { return time.Since(start).Round(time.Millisecond) }

	inserted, err := h.insertDeletedUser(r.Context(), du)
	if err != nil {
		slog.Error("user-backup: insert failed", "event", p.Event, "userId", du.ID, "durationInMs", db.DurationToMs(d()), "error", err)
		h.audit.Log(context.Background(), audit.Entry{
			Surface: surface, Handler: handler, Trigger: p.Event, Subject: du.ID, LogtoUserID: du.ID,
			Outcome: audit.OutcomeFailed, Detail: "insert failed: " + err.Error(),
			DurationMs: db.DurationToMs(d()), StatusCode: http.StatusInternalServerError,
		})
		// 5xx so Logto retries the webhook: a deletion payload that is not
		// stored now can never be recovered later.
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// The payload is the last place the user's primary email/phone exist:
	// link their still-unlinked Connector entries to them now, so the
	// entries stay with this (deleted) user even if someone re-registers
	// with the same Recipient later. Best-effort, like auditing.
	if n, err := h.linker.Link(r.Context(), du.ID, du.PrimaryEmail, du.PrimaryPhone); err != nil {
		slog.Error("user-backup: link connector entries failed", "userId", du.ID, "error", err)
	} else if n > 0 {
		slog.Info("user-backup: linked connector entries", "userId", du.ID, "entries", n)
	}

	outcome, detail := audit.OutcomeSuccess, "backed up deleted user"
	if !inserted {
		outcome, detail = audit.OutcomeNoOp, "already backed up (deduplicated)"
	}
	slog.Info("user-backup: backed up deleted user", "event", p.Event, "userId", du.ID, "deduplicated", !inserted, "durationInMs", db.DurationToMs(d()))
	h.audit.Log(context.Background(), audit.Entry{
		Surface: surface, Handler: handler, Trigger: p.Event, Subject: du.ID, LogtoUserID: du.ID,
		Outcome: outcome, Detail: detail,
		DurationMs: db.DurationToMs(d()), StatusCode: http.StatusOK,
	})
	w.WriteHeader(http.StatusOK)
}

// insertDeletedUser stores the deleted user. It returns inserted=false
// when the row was already present (a Logto retry of the same deletion).
func (h *Handler) insertDeletedUser(ctx context.Context, du deletedUser) (bool, error) {
	data := du.Data
	if len(data) == 0 {
		data = json.RawMessage("null")
	}
	sum := sha256.Sum256(data)
	tag, err := h.pool.Exec(ctx, `
		insert into deleted_users (logto_user_id, data, data_sha)
		values ($1, $2, $3)
		on conflict (logto_user_id, data_sha) do nothing
	`, du.ID, data, hex.EncodeToString(sum[:]))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// deletedUser is what the handler backs up: the user id and the raw user
// entity exactly as Logto sent it (nil when the payload carried none —
// the id can still come from the route params).
type deletedUser struct {
	ID   string
	Data json.RawMessage

	// From the entity, when present; used for Linking.
	PrimaryEmail string
	PrimaryPhone string
}

// extractDeletedUser pulls the user id and raw entity out of a User.Deleted
// payload. Data-mutation events put the entity in `data`, user-flow events
// in `user`; sub-resource routes (e.g. DELETE /api/users/:userId) put only
// the id in the route `params`. The entity's own id takes precedence.
func extractDeletedUser(p webhookPayload) deletedUser {
	du := deletedUser{ID: p.UserID}

	entity := p.Data
	if len(entity) == 0 || entity[0] != '{' {
		entity = p.User
	}
	if len(entity) > 0 && entity[0] == '{' {
		du.Data = entity
		var e entityID
		if err := json.Unmarshal(entity, &e); err == nil {
			if e.ID != "" {
				du.ID = e.ID
			}
			du.PrimaryEmail, du.PrimaryPhone = e.PrimaryEmail, e.PrimaryPhone
		}
	}

	if du.ID == "" && len(p.Params) > 0 && p.Params[0] == '{' {
		var rp routeParams
		if err := json.Unmarshal(p.Params, &rp); err == nil {
			du.ID = rp.UserID
		}
	}
	return du
}
