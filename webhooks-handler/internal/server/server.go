package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	netmail "net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/selia-app/logto-helpers/webhooks-handler/internal/audit"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/auth"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/buildinfo"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/config"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/connectors/mail"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/connectors/sms"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/db"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/hooks/identitysync"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/hooks/userbackup"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/linking"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/logto"
	"github.com/jackc/pgx/v5/pgxpool"
)

type connectorRequest struct {
	To      string          `json:"to"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type codePayload struct {
	Code string `json:"code"`
}

// connectorSurface is shared by the "email" and "sms" Handlers. Handler
// names are known values in docs/openapi.yaml: keep it in step.
const connectorSurface = "connector"

// New returns an http.Handler with all configured surfaces mounted under
// their respective prefixes:
//
//	GET  /version                  — build info / health
//	POST /connectors/email         — Logto email connector (bearer auth)
//	POST /connectors/sms           — Logto SMS connector   (bearer auth)
//	POST /hooks/user-identity-sync — Logto webhook         (HMAC auth)
//	POST /hooks/user-backup        — Logto webhook         (HMAC auth)
//	GET  /audit-log[?…]            — audit log API for SELIA (bearer auth)
//
// Surfaces are only registered when their config is present, so the same
// binary can run as a connectors-only, hooks-only, or combined service.
// The pool is used by hooks that write to the database directly.
func New(cfg config.Config, pool *pgxpool.Pool, auditLogger *audit.Logger) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"commit":     buildinfo.Commit,
			"build_time": buildinfo.BuildTime,
			"source":     buildinfo.Source,
		})
	})

	if cfg.EmailEnabled() {
		mux.HandleFunc("/connectors/email", makeEmailHandler(cfg, auditLogger))
	}
	if cfg.SmsEnabled() {
		mux.HandleFunc("/connectors/sms", makeSmsHandler(cfg, auditLogger))
	}
	linker := linking.New(pool)

	if cfg.IdentitySyncEnabled() {
		client := logto.New(cfg.LogtoEndpoint, cfg.LogtoM2MResource, cfg.LogtoM2MClientID, cfg.LogtoM2MClientSecret)
		h := identitysync.New(client, auditLogger, linker)
		mux.HandleFunc("/hooks/user-identity-sync", auth.HMAC(cfg.IdentitySyncSigningKey, h.ServeHTTP))
	}
	if cfg.UserBackupEnabled() {
		h := userbackup.New(pool, auditLogger, linker)
		mux.HandleFunc("/hooks/user-backup", auth.HMAC(cfg.UserBackupSigningKey, h.ServeHTTP))
	}

	if cfg.AuditAPIEnabled() {
		mux.HandleFunc("/audit-log", auth.Bearer("Bearer "+cfg.AuditAPIToken, makeAuditLogHandler(pool)))
	}

	return mux
}

type auditLogResponse struct {
	Entries []audit.Row `json:"entries"`
	Total   int64       `json:"total"`
	Page    int         `json:"page"`
	Size    int         `json:"size"`
}

// makeAuditLogHandler serves GET /audit-log: one page of the Audit Entries
// matching the query's filters, newest first, with the total match count.
// The parameters are described in docs/openapi.yaml.
func makeAuditLogHandler(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		f, page, size, err := parseAuditLogQuery(r.URL.Query())
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		resp := auditLogResponse{Page: page, Size: size}
		resp.Entries, resp.Total, err = audit.List(r.Context(), pool, f, page, size)
		if err != nil {
			slog.Error("audit-log: query failed", "error", err)
			writeJSONError(w, http.StatusInternalServerError, "internal error")
			return
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}
}

// parseAuditLogQuery reads the /audit-log query string. Blank values count
// as absent; list parameters may be repeated.
func parseAuditLogQuery(v url.Values) (f audit.Filter, page, size int, err error) {
	page, size = 1, audit.DefaultPageSize
	if s := strings.TrimSpace(v.Get("page")); s != "" {
		if page, err = strconv.Atoi(s); err != nil || page < 1 || page > math.MaxInt32 {
			return f, 0, 0, errors.New("page must be a positive integer")
		}
	}
	if s := strings.TrimSpace(v.Get("size")); s != "" {
		if size, err = strconv.Atoi(s); err != nil || size < 1 || size > audit.MaxPageSize {
			return f, 0, 0, fmt.Errorf("size must be between 1 and %d", audit.MaxPageSize)
		}
	}

	f.Surfaces = queryValues(v, "surface")
	f.Handlers = queryValues(v, "handler")
	f.Triggers = queryValues(v, "trigger")
	f.Outcomes = queryValues(v, "outcome")
	f.LogtoUserIDs = queryValues(v, "logto_user_id")
	for _, s := range f.Surfaces {
		if !slices.Contains(audit.Surfaces, s) {
			return f, 0, 0, fmt.Errorf("surface must be one of: %s", strings.Join(audit.Surfaces, ", "))
		}
	}
	for _, o := range f.Outcomes {
		if !slices.Contains(audit.Outcomes, o) {
			return f, 0, 0, fmt.Errorf("outcome must be one of: %s", strings.Join(audit.Outcomes, ", "))
		}
	}

	if f.Q = strings.TrimSpace(v.Get("q")); f.Q != "" && utf8.RuneCountInString(f.Q) < audit.MinQueryLen {
		return f, 0, 0, fmt.Errorf("q must be at least %d characters", audit.MinQueryLen)
	}

	for _, b := range []struct {
		name string
		t    *time.Time
	}{{"from", &f.From}, {"to", &f.To}} {
		if s := strings.TrimSpace(v.Get(b.name)); s != "" {
			if *b.t, err = time.Parse(time.RFC3339, s); err != nil {
				return f, 0, 0, fmt.Errorf("%s must be an RFC 3339 timestamp, e.g. 2026-11-03T00:00:00Z", b.name)
			}
		}
	}
	if !f.From.IsZero() && !f.To.IsZero() && !f.From.Before(f.To) {
		return f, 0, 0, errors.New("from must be before to")
	}

	switch strings.TrimSpace(v.Get("unlinked")) {
	case "":
	case "true":
		f.Unlinked = true
	default:
		return f, 0, 0, errors.New("unlinked must be true when given")
	}
	return f, page, size, nil
}

// queryValues returns the non-blank values of a repeatable query parameter.
func queryValues(v url.Values, key string) []string {
	var out []string
	for _, s := range v[key] {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func decodeConnectorRequest(r *http.Request) (connectorRequest, codePayload, error) {
	var req connectorRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return req, codePayload{}, err
	}
	req.To = strings.TrimSpace(req.To)
	if req.To == "" {
		return req, codePayload{}, errors.New("missing recipient")
	}
	var p codePayload
	if err := json.Unmarshal(req.Payload, &p); err != nil {
		return req, codePayload{}, err
	}
	if p.Code == "" {
		return req, codePayload{}, errors.New("missing code")
	}
	return req, p, nil
}

func makeEmailHandler(cfg config.Config, al *audit.Logger) http.HandlerFunc {
	return auth.Bearer(cfg.EmailAuthToken, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			al.Log(context.Background(), audit.Entry{
				Surface: connectorSurface, Handler: "email", Outcome: audit.OutcomeRejected, StatusCode: http.StatusMethodNotAllowed,
			})
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		req, p, err := decodeConnectorRequest(r)
		if err != nil {
			al.Log(context.Background(), audit.Entry{
				Surface: connectorSurface, Handler: "email", Outcome: audit.OutcomeRejected, StatusCode: http.StatusBadRequest,
				Detail: "invalid request body",
			})
			http.Error(w, "Невалидна заявка! Моля опитайте по-късно!", http.StatusBadRequest)
			return
		}

		if _, err := netmail.ParseAddress(req.To); err != nil {
			slog.Warn("email recipient rejected", "type", req.Type, "to", req.To, "error", err)
			al.Log(context.Background(), audit.Entry{
				Surface: connectorSurface, Handler: "email", Outcome: audit.OutcomeRejected, StatusCode: http.StatusBadRequest,
				Subject: req.To, Detail: "invalid recipient",
			})
			http.Error(w, "Невалиден получател!", http.StatusBadRequest)
			return
		}

		subject, plainBody, htmlBody := mail.Render(cfg.Lang, req.Type, p.Code)

		// Respond immediately: Logto's frontend aborts requests after 10s,
		// so the send must not block the response. The duration is captured at
		// log time (after the send) so it reflects the actual async work.
		go func() {
			ctx := context.Background()
			start := time.Now()
			d := func() time.Duration { return time.Since(start).Round(time.Millisecond) }
			if err := mail.Send(mail.Config{
				Host:     cfg.SMTPHost,
				Port:     cfg.SMTPPort,
				User:     cfg.SMTPUser,
				Pass:     cfg.SMTPPass,
				From:     cfg.SMTPFrom,
				Insecure: cfg.SMTPInsecure,
			}, req.To, subject, plainBody, htmlBody); err != nil {
				slog.Error("email send failed", "type", req.Type, "to", req.To, "durationInMs", db.DurationToMs(d()), "error", err)
				al.Log(ctx, audit.Entry{
					Surface: connectorSurface, Handler: "email", Trigger: req.Type, Subject: req.To,
					Outcome: audit.OutcomeFailed, Detail: "send failed: " + err.Error(),
					DurationMs: db.DurationToMs(d()), StatusCode: http.StatusOK,
				})
				return
			}
			slog.Info("email sent", "type", req.Type, "to", req.To, "durationInMs", db.DurationToMs(d()))
			al.Log(ctx, audit.Entry{
				Surface: connectorSurface, Handler: "email", Trigger: req.Type, Subject: req.To,
				Outcome:    audit.OutcomeSuccess,
				DurationMs: db.DurationToMs(d()), StatusCode: http.StatusOK,
			})
		}()

		w.WriteHeader(http.StatusOK)
	})
}

func makeSmsHandler(cfg config.Config, al *audit.Logger) http.HandlerFunc {
	return auth.Bearer(cfg.SmsAuthToken, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			al.Log(context.Background(), audit.Entry{
				Surface: connectorSurface, Handler: "sms", Outcome: audit.OutcomeRejected, StatusCode: http.StatusMethodNotAllowed,
			})
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		req, p, err := decodeConnectorRequest(r)
		if err != nil {
			al.Log(context.Background(), audit.Entry{
				Surface: connectorSurface, Handler: "sms", Outcome: audit.OutcomeRejected, StatusCode: http.StatusBadRequest,
				Detail: "invalid request body",
			})
			http.Error(w, "Невалидна заявка! Моля опитайте отново по-късно!", http.StatusBadRequest)
			return
		}

		phone, err := sms.ParsePhone(req.To)
		if err != nil {
			slog.Warn("sms recipient rejected", "type", req.Type, "to", req.To, "error", err)
			al.Log(context.Background(), audit.Entry{
				Surface: connectorSurface, Handler: "sms", Outcome: audit.OutcomeRejected, StatusCode: http.StatusBadRequest,
				Subject: req.To, Detail: "invalid recipient: " + err.Error(),
			})
			http.Error(w, "Невалиден получател! Моля използвайте само български мобилни телефонни номера!", http.StatusBadRequest)
			return
		}

		message := sms.Render(cfg.Lang, req.Type, p.Code)
		subject, entered := smsSubject(req.To, phone)

		go func() {
			ctx := context.Background()
			start := time.Now()
			d := func() time.Duration { return time.Since(start).Round(time.Millisecond) }
			if err := sms.Send(sms.Config{
				APIURL: cfg.SMSAPIURL,
				User:   cfg.SMSUser,
				Pass:   cfg.SMSPass,
				Lang:   cfg.Lang,
			}, phone, message); err != nil {
				slog.Error("sms send failed", "type", req.Type, "to", req.To, "durationInMs", db.DurationToMs(d()), "error", err)
				al.Log(ctx, audit.Entry{
					Surface: connectorSurface, Handler: "sms", Trigger: req.Type, Subject: subject,
					Outcome: audit.OutcomeFailed, Detail: joinDetail("send failed: "+err.Error(), entered),
					DurationMs: db.DurationToMs(d()), StatusCode: http.StatusOK,
				})
				return
			}
			slog.Info("sms sent", "type", req.Type, "to", req.To, "durationInMs", db.DurationToMs(d()))
			al.Log(ctx, audit.Entry{
				Surface: connectorSurface, Handler: "sms", Trigger: req.Type, Subject: subject,
				Outcome: audit.OutcomeSuccess, Detail: entered,
				DurationMs: db.DurationToMs(d()), StatusCode: http.StatusOK,
			})
		}()

		w.WriteHeader(http.StatusOK)
	})
}

// smsSubject returns the audit Subject for an SMS Recipient: the normalised
// number the code was actually sent to (e.g. "359876628611"). When the
// Recipient was entered differently (e.g. "+359 0876 628 611"), entered
// records the original for the audit detail; otherwise it is "".
func smsSubject(to string, phone int64) (subject, entered string) {
	subject = strconv.FormatInt(phone, 10)
	if to != subject {
		entered = fmt.Sprintf("entered as %q", to)
	}
	return subject, entered
}

// joinDetail joins the non-empty parts of an audit detail with "; ".
func joinDetail(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "; ")
}
