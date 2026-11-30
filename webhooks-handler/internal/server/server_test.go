package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/selia-app/logto-helpers/webhooks-handler/internal/audit"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/config"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/connectors/sms"
)

type mobicaBody struct {
	SMS []struct {
		Phone int64 `json:"phone"`
	} `json:"sms"`
}

func newTestConfig(smsURL string) config.Config {
	return config.Config{
		Lang:           "bg",
		EmailAuthToken: "email-token",
		SmsAuthToken:   "sms-token",
		SMTPHost:       "smtp.example.com",
		SMTPPort:       "587",
		SMSAPIURL:      smsURL,
		SMSUser:        "user",
		SMSPass:        "pass",
	}
}

func connectorBody(to, code string) *bytes.Buffer {
	b, _ := json.Marshal(map[string]any{
		"to":      to,
		"type":    "SignIn",
		"payload": map[string]string{"code": code},
	})
	return bytes.NewBuffer(b)
}

func doRequest(t *testing.T, h http.Handler, path, token string, body *bytes.Buffer) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, body)
	req.Header.Set("Authorization", token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSmsHandlerRecipientValidation(t *testing.T) {
	var calls int64
	var gotPhone int64
	mobica := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&calls, 1)
		var b mobicaBody
		json.NewDecoder(r.Body).Decode(&b)
		if len(b.SMS) > 0 {
			atomic.StoreInt64(&gotPhone, b.SMS[0].Phone)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer mobica.Close()

	h := New(newTestConfig(mobica.URL), nil, audit.New(nil))

	cases := []struct {
		name     string
		to       string
		want     int
		wantBody string
	}{
		{"non-BG number rejected", "+44 7700 900123", http.StatusBadRequest, "Невалиден получател! Моля използвайте само български мобилни телефонни номера!"},
		{"BG number accepted", "+359 0888 123 456", http.StatusOK, ""},
		{"missing recipient", "", http.StatusBadRequest, "Невалидна заявка! Моля опитайте отново по-късно!"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := doRequest(t, h, "/connectors/sms", "sms-token", connectorBody(c.to, "123456"))
			if rec.Code != c.want {
				t.Errorf("status = %d, want %d", rec.Code, c.want)
			}
			if body := strings.TrimSpace(rec.Body.String()); body != c.wantBody {
				t.Errorf("body = %q, want %q", body, c.wantBody)
			}
		})
	}

	// The rejected request must never reach the Mobica API; give the async
	// goroutine for the accepted request a moment to land.
	deadline := time.Now().Add(2 * time.Second)
	for atomic.LoadInt64(&calls) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if calls := atomic.LoadInt64(&calls); calls != 1 {
		t.Fatalf("mobica received %d requests, want exactly 1 (rejected recipients must not send)", calls)
	}
	if phone := atomic.LoadInt64(&gotPhone); phone != 359888123456 {
		t.Errorf("mobica phone = %d, want 359888123456", phone)
	}
}

func TestSmsHandlerMissingCode(t *testing.T) {
	h := New(newTestConfig("http://127.0.0.1:1"), nil, audit.New(nil))
	rec := doRequest(t, h, "/connectors/sms", "sms-token", connectorBody("+359 888 123 456", ""))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != "Невалидна заявка! Моля опитайте отново по-късно!" {
		t.Errorf("body = %q, want %q", body, "Невалидна заявка! Моля опитайте отново по-късно!")
	}
}

func TestEmailHandlerRecipientValidation(t *testing.T) {
	h := New(newTestConfig("http://127.0.0.1:1"), nil, audit.New(nil))

	cases := []struct {
		name     string
		to       string
		want     int
		wantBody string
	}{
		{"invalid address rejected", "not-an-email", http.StatusBadRequest, "Невалиден получател!"},
		{"missing recipient", "", http.StatusBadRequest, "Невалидна заявка! Моля опитайте по-късно!"},
		{"valid address accepted", "user@example.com", http.StatusOK, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := doRequest(t, h, "/connectors/email", "email-token", connectorBody(c.to, "123456"))
			if rec.Code != c.want {
				t.Errorf("status = %d, want %d", rec.Code, c.want)
			}
			if body := strings.TrimSpace(rec.Body.String()); body != c.wantBody {
				t.Errorf("body = %q, want %q", body, c.wantBody)
			}
		})
	}
}

func TestEmailHandlerMissingCode(t *testing.T) {
	h := New(newTestConfig("http://127.0.0.1:1"), nil, audit.New(nil))
	rec := doRequest(t, h, "/connectors/email", "email-token", connectorBody("user@example.com", ""))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != "Невалидна заявка! Моля опитайте по-късно!" {
		t.Errorf("body = %q, want %q", body, "Невалидна заявка! Моля опитайте по-късно!")
	}
}

func TestIdentitySyncRoutes(t *testing.T) {
	cfg := config.Config{
		IdentitySyncSigningKey: "signing-key",
		LogtoEndpoint:          "http://logto.invalid",
		LogtoM2MClientID:       "id",
		LogtoM2MClientSecret:   "secret",
		LogtoM2MResource:       "https://default.logto.app/api",
	}
	h := New(cfg, nil, audit.New(nil))

	// The route is mounted behind HMAC: an unsigned request is rejected as
	// unauthorized. The pre-rename path is gone.
	if rec := doRequest(t, h, "/hooks/user-identity-sync", "", bytes.NewBufferString(`{}`)); rec.Code != http.StatusUnauthorized {
		t.Errorf("/hooks/user-identity-sync: status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	if rec := doRequest(t, h, "/hooks/user-name-sync", "", bytes.NewBufferString(`{}`)); rec.Code != http.StatusNotFound {
		t.Errorf("/hooks/user-name-sync: status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestAuditLogAPIGuards(t *testing.T) {
	h := New(config.Config{AuditAPIToken: "api-token"}, nil, audit.New(nil))
	get := func(path, auth string) int {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", auth)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := get("/audit-log", "api-token"); code != http.StatusUnauthorized {
		t.Errorf("without Bearer prefix: status = %d, want 401", code)
	}
	if code := get("/audit-log?q=ab", "Bearer api-token"); code != http.StatusBadRequest {
		t.Errorf("short q: status = %d, want 400", code)
	}

	req := httptest.NewRequest(http.MethodGet, "/audit-log?size=101", nil)
	req.Header.Set("Authorization", "Bearer api-token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var body struct{ Error string }
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("error body is not JSON: %v", err)
	}
	if body.Error != "size must be between 1 and 100" {
		t.Errorf("error = %q", body.Error)
	}
}

func TestParseAuditLogQuery(t *testing.T) {
	parse := func(q string) (audit.Filter, int, int, error) {
		v, err := url.ParseQuery(q)
		if err != nil {
			t.Fatal(err)
		}
		return parseAuditLogQuery(v)
	}

	f, page, size, err := parse("")
	if err != nil || page != 1 || size != audit.DefaultPageSize || !reflect.DeepEqual(f, audit.Filter{}) {
		t.Errorf("defaults = %+v, %d, %d, %v", f, page, size, err)
	}

	f, page, size, err = parse("page=3&size=100&surface=hook&handler=sms&handler=email&trigger=SignIn" +
		"&outcome=failed&outcome=rejected&logto_user_id=u1&q=+ivan+&from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00%2B02:00&unlinked=true&handler=")
	want := audit.Filter{
		Surfaces:     []string{"hook"},
		Handlers:     []string{"sms", "email"},
		Triggers:     []string{"SignIn"},
		Outcomes:     []string{"failed", "rejected"},
		LogtoUserIDs: []string{"u1"},
		Q:            "ivan",
		From:         time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Unlinked:     true,
	}
	if err != nil || page != 3 || size != 100 || !f.To.Equal(time.Date(2026, 1, 1, 22, 0, 0, 0, time.UTC)) {
		t.Fatalf("full = %+v, %d, %d, %v", f, page, size, err)
	}
	f.To = time.Time{}
	if !reflect.DeepEqual(f, want) {
		t.Errorf("filter = %+v, want %+v", f, want)
	}

	for _, q := range []string{
		"page=0", "page=x", "page=99999999999", "size=0", "size=101",
		"surface=Hook", "outcome=fail", "q=ab",
		"from=2026-01-01", "to=yesterday", "from=2026-01-02T00:00:00Z&to=2026-01-02T00:00:00Z",
		"unlinked=false", "unlinked=1",
	} {
		if _, _, _, err := parse(q); err == nil {
			t.Errorf("%s: want error", q)
		}
	}
}

func TestSmsSubject(t *testing.T) {
	cases := []struct{ to, subject, entered string }{
		{"3590876628611", "359876628611", `entered as "3590876628611"`},
		{"+359 0888 123 456", "359888123456", `entered as "+359 0888 123 456"`},
		{"359888123456", "359888123456", ""},
	}
	for _, c := range cases {
		phone, err := sms.ParsePhone(c.to)
		if err != nil {
			t.Fatal(err)
		}
		subject, entered := smsSubject(c.to, phone)
		if subject != c.subject || entered != c.entered {
			t.Errorf("smsSubject(%q) = %q, %q; want %q, %q", c.to, subject, entered, c.subject, c.entered)
		}
	}
	if got := joinDetail("send failed: boom", ""); got != "send failed: boom" {
		t.Errorf("joinDetail = %q", got)
	}
}
