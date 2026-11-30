// Package identitysync implements the /hooks/user-identity-sync endpoint
// (Identity Sync).
//
// It keeps two top-level Logto user columns in sync:
//
//   - `name` — built from the `profile.givenName`, `profile.middleName`
//     and `profile.familyName` fields:
//
//     name = join(" ", givenName, middleName, familyName)
//
//   - `username` — enforced to "pc" + customData.participantCode whenever
//     the user has a participantCode: a stored username that differs
//     (unset, stale, or set by hand) is overwritten. Users without a
//     participantCode keep whatever username they have; codes that would
//     produce an invalid Logto username are skipped (Logto requires
//     letters, numbers and underscores, no leading digit).
//
// The Logto webhook should subscribe to:
//
//   - PostRegister       — fires after UI sign-up, when the profile name
//     fields are first collected.
//   - User.Data.Updated  — fires on any user data mutation (profile update,
//     Management API PATCH, etc.).
//
// Loop guard: patching `name`/`username` is itself a user update and
// re-fires User.Data.Updated. The handler fetches the current user,
// computes the desired values, and only PATCHes the fields that differ
// from what is stored. A re-fire from our own write therefore re-fetches,
// finds the values equal, and stops. At most one extra cycle per real
// change.
//
// Empty-name guard: when the profile name fields are all empty (e.g.
// registration without collecting a name, or a profile update that cleared
// them), the handler leaves `name` untouched rather than writing an empty
// value. This protects any `name` set through another path from being
// wiped by a User.Data.Updated re-fire. The username enforcement is
// independent of it: a user with an empty profile name still gets their
// username enforced.
//
// Note: the webhook payload's UserEntity does NOT include the `profile`
// object, so we always fetch the full user via the Management API rather than
// reading from the payload.
package identitysync

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/selia-app/logto-helpers/webhooks-handler/internal/audit"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/auth"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/db"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/linking"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/logto"
)

const (
	surface = "hook"
	// handler is a known Handler value: keep docs/openapi.yaml in step.
	handler = "user-identity-sync"
)

// Handler is the HTTP handler for /hooks/user-identity-sync.
type Handler struct {
	client *logto.Client
	audit  *audit.Logger
	linker *linking.Linker
}

func New(client *logto.Client, auditLogger *audit.Logger, linker *linking.Linker) *Handler {
	return &Handler{client: client, audit: auditLogger, linker: linker}
}

// webhookPayload is the subset of the Logto webhook body we need. The `data`
// and `user` fields are decoded loosely (we only read the id); the rest is
// ignored.
type webhookPayload struct {
	Event            string          `json:"event"`
	HookID           string          `json:"hookId"`
	UserID           string          `json:"userId,omitempty"`
	User             json.RawMessage `json:"user,omitempty"`
	Data             json.RawMessage `json:"data,omitempty"`
	Params           json.RawMessage `json:"params,omitempty"`
	InteractionEvent string          `json:"interactionEvent,omitempty"`
}

// entityID is the minimal shape of both the `user` (user-flow events) and
// `data` (data-mutation events) fields: just an `id`.
type entityID struct {
	ID string `json:"id"`
}

// routeParams is the shape of a data-mutation payload's `params`: the path
// parameters of the Management API route that fired it.
type routeParams struct {
	UserID string `json:"userId"`
}

// events this handler acts on. They are known Trigger values: keep
// docs/openapi.yaml in step.
var events = []string{
	"PostRegister",
	"User.Data.Updated",
	"User.Created",
}

// ServeHTTP is the http.HandlerFunc for POST /hooks/user-identity-sync.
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
		slog.Warn("user-identity-sync: no verified body on context", "path", r.URL.Path)
		h.audit.Log(context.Background(), audit.Entry{
			Surface: surface, Handler: handler, Outcome: audit.OutcomeRejected, StatusCode: http.StatusInternalServerError,
			Detail: "no verified body on context",
		})
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	var p webhookPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		slog.Warn("user-identity-sync: decode payload failed", "error", err)
		h.audit.Log(context.Background(), audit.Entry{
			Surface: surface, Handler: handler, Trigger: p.Event, Outcome: audit.OutcomeRejected, StatusCode: http.StatusBadRequest,
			Detail: "decode payload failed",
		})
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	userID := resolveUserID(p)
	if userID == "" {
		// Debug: log the top-level keys present in the payload so we can see
		// where the user ID actually lives. Logs keys only, not values (no PII).
		var topKeys map[string]json.RawMessage
		_ = json.Unmarshal(raw, &topKeys)
		keys := make([]string, 0, len(topKeys))
		for k := range topKeys {
			keys = append(keys, k)
		}
		slog.Error("user-identity-sync: no user id, skipping", "event", p.Event, "payload_keys", keys)
		h.audit.Log(context.Background(), audit.Entry{
			Surface: surface, Handler: handler, Trigger: p.Event, Outcome: audit.OutcomeSkipped, StatusCode: http.StatusOK,
			Detail: "no user id; payload_keys=" + strings.Join(keys, ","),
		})
		w.WriteHeader(http.StatusOK)
		return
	}

	if !isRelevantEvent(p.Event) {
		slog.Info("user-identity-sync: irrelevant event, skipping", "event", p.Event, "userId", userID)
		h.audit.Log(context.Background(), audit.Entry{
			Surface: surface, Handler: handler, Trigger: p.Event, Subject: userID, LogtoUserID: userID, Outcome: audit.OutcomeSkipped, StatusCode: http.StatusOK,
			Detail: "irrelevant event",
		})
		w.WriteHeader(http.StatusOK)
		return
	}

	// Always respond 200 quickly; do the fetch+patch asynchronously so a slow
	// Management API doesn't trip Logto's 10s webhook timeout. Failures are
	// logged — Logto will retry the webhook if it ever sees a non-2xx, but we
	// don't want to block the response. The background work intentionally does
	// NOT use the request context, which is cancelled once we respond.
	go h.sync(p.Event, userID)

	w.WriteHeader(http.StatusOK)
}

func (h *Handler) sync(event, userID string) {
	ctx := context.Background()
	start := time.Now()
	d := func() time.Duration { return time.Since(start).Round(time.Millisecond) }

	user, err := h.client.GetUser(userID)
	if err != nil {
		slog.Error("user-identity-sync: fetch user failed", "event", event, "userId", userID, "step", "fetch", "durationInMs", db.DurationToMs(d()), "error", err)
		h.audit.Log(ctx, audit.Entry{
			Surface: surface, Handler: handler, Trigger: event, Subject: userID, LogtoUserID: userID,
			Outcome: audit.OutcomeFailed, Detail: "fetch failed: " + err.Error(),
			DurationMs: db.DurationToMs(d()), StatusCode: http.StatusOK,
		})
		return
	}

	// We know the user's current primary email/phone: link their unlinked
	// Connector entries (see linking package). Best-effort, like auditing.
	if n, err := h.linker.Link(ctx, user.ID, deref(user.PrimaryEmail), deref(user.PrimaryPhone)); err != nil {
		slog.Error("user-identity-sync: link connector entries failed", "userId", userID, "error", err)
	} else if n > 0 {
		slog.Info("user-identity-sync: linked connector entries", "userId", userID, "entries", n)
	}

	patch, notes := computePatch(user)
	if len(patch) == 0 {
		detail := "nothing to patch (" + strings.Join(notes, "; ") + ")"
		slog.Info("user-identity-sync: nothing to patch", "event", event, "userId", userID, "reasons", notes, "durationInMs", db.DurationToMs(d()))
		h.audit.Log(ctx, audit.Entry{
			Surface: surface, Handler: handler, Trigger: event, Subject: userID, LogtoUserID: userID,
			Outcome: audit.OutcomeNoOp, Detail: detail,
			DurationMs: db.DurationToMs(d()), StatusCode: http.StatusOK,
		})
		return
	}

	if err := h.client.PatchUser(userID, patch); err != nil {
		slog.Error("user-identity-sync: patch user failed", "event", event, "userId", userID, "step", "patch", "fields", fieldList(patch), "durationInMs", db.DurationToMs(d()), "error", err)
		h.audit.Log(ctx, audit.Entry{
			Surface: surface, Handler: handler, Trigger: event, Subject: userID, LogtoUserID: userID,
			Outcome: audit.OutcomeFailed, Detail: "patch failed: " + err.Error(),
			DurationMs: db.DurationToMs(d()), StatusCode: http.StatusOK,
		})
		return
	}

	slog.Info("user-identity-sync: patched", "event", event, "userId", userID, "fields", fieldList(patch), "durationInMs", db.DurationToMs(d()))
	h.audit.Log(ctx, audit.Entry{
		Surface: surface, Handler: handler, Trigger: event, Subject: userID, LogtoUserID: userID,
		Outcome: audit.OutcomeSuccess, Detail: patchedDetail(patch),
		DurationMs: db.DurationToMs(d()), StatusCode: http.StatusOK,
	})
}

// computePatch compares the fetched user with the desired state and returns
// the top-level fields that need patching, plus notes explaining what was
// deliberately left untouched (for the no-op log/audit):
//
//   - "name": the joined profile name, but only when non-empty and different
//     from the stored value. An existing name is never wiped — if the
//     profile name fields are all empty, `name` is left untouched to protect
//     values set through another path (see the empty-name guard in the
//     package doc).
//   - "username": "pc" + customData.participantCode, enforced — any other
//     stored value is overwritten. Users without a participantCode, and
//     codes that would produce an invalid Logto username, are skipped.
func computePatch(user *logto.User) (patch map[string]any, notes []string) {
	patch = map[string]any{}

	if desired := computeName(user.Profile); desired == "" {
		notes = append(notes, "empty profile name; leaving stored name untouched")
	} else if user.Name != nil && *user.Name == desired {
		notes = append(notes, "name already synced: "+desired)
	} else {
		patch["name"] = desired
	}

	if desired, ok, reason := DesiredUsername(user); !ok {
		notes = append(notes, reason)
	} else if user.Username != nil && strings.TrimSpace(*user.Username) == desired {
		notes = append(notes, "username already synced: "+desired)
	} else {
		patch["username"] = desired
	}

	return patch, notes
}

// DesiredUsername returns the username this hook enforces for the user:
// "pc" + customData.participantCode. ok is false when the user has no
// participantCode or it would produce an invalid Logto username; reason
// then says why, for logs and audits.
func DesiredUsername(user *logto.User) (desired string, ok bool, reason string) {
	code := participantCode(user)
	if code == "" {
		return "", false, "no participantCode in customData; leaving username untouched"
	}
	desired = "pc" + code
	if !validUsername(desired) {
		return "", false, fmt.Sprintf("participantCode %q yields invalid username %q; leaving username untouched", code, desired)
	}
	return desired, true, ""
}

// participantCode returns customData.participantCode — a string, or a JSON
// number formatted without a trailing ".0" — trimmed of surrounding
// whitespace. Returns "" when absent.
func participantCode(user *logto.User) string {
	switch v := user.CustomData["participantCode"].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return ""
	}
}

// usernameRe is Logto's baseline username validation: letters, numbers and
// underscores, not starting with a digit, at most 128 characters.
var usernameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

func validUsername(u string) bool {
	return usernameRe.MatchString(u)
}

// patchedDetail describes a successful patch with the values written, in
// stable field order, for the audit detail: patched name="Иван Петров", username="pc123"
func patchedDetail(patch map[string]any) string {
	parts := make([]string, 0, len(patch))
	for _, k := range slices.Sorted(maps.Keys(patch)) {
		parts = append(parts, fmt.Sprintf("%s=%q", k, patch[k]))
	}
	return "patched " + strings.Join(parts, ", ")
}

// fieldList returns the patch's field names in stable order, for logs.
func fieldList(patch map[string]any) string {
	return strings.Join(slices.Sorted(maps.Keys(patch)), ",")
}

// resolveUserID extracts the user id from either a user-flow payload
// (top-level `userId` and/or `user.id`) or a data-mutation payload (`data.id`,
// or `params.userId`). Sub-resource routes such as
// PATCH /api/users/:userId/profile put the profile, not the user, in `data`,
// so the id is only in the route params.
func resolveUserID(p webhookPayload) string {
	if p.UserID != "" {
		return p.UserID
	}
	if len(p.User) > 0 && p.User[0] == '{' {
		var e entityID
		if err := json.Unmarshal(p.User, &e); err == nil && e.ID != "" {
			return e.ID
		}
	}
	if len(p.Data) > 0 && p.Data[0] == '{' {
		var e entityID
		if err := json.Unmarshal(p.Data, &e); err == nil && e.ID != "" {
			return e.ID
		}
	}
	if len(p.Params) > 0 && p.Params[0] == '{' {
		var rp routeParams
		if err := json.Unmarshal(p.Params, &rp); err == nil && rp.UserID != "" {
			return rp.UserID
		}
	}
	return ""
}

// isRelevantEvent returns true for events where profile name fields may have
// been set or changed. User.Deleted and User.SuspensionStatus.Updated are
// intentionally excluded.
func isRelevantEvent(event string) bool {
	for _, e := range events {
		if e == event {
			return true
		}
	}
	return false
}

// computeName builds "${givenName} ${middleName} ${familyName}", dropping empty
// segments and collapsing internal whitespace. Returns "" when all three are
// empty.
func computeName(p logto.Profile) string {
	parts := []string{
		strings.TrimSpace(p.GivenName),
		strings.TrimSpace(p.MiddleName),
		strings.TrimSpace(p.FamilyName),
	}
	filtered := parts[:0]
	for _, s := range parts {
		if s != "" {
			filtered = append(filtered, s)
		}
	}
	return strings.Join(filtered, " ")
}

// deref returns *s, or "" for nil.
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
