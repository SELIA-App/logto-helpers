package config

import (
	"log/slog"
	"os"
	"strings"
)

type Config struct {
	Port string
	Lang string

	// Connectors (email/SMS) — bearer-token auth
	EmailAuthToken string
	SmsAuthToken   string

	SMTPHost     string
	SMTPPort     string
	SMTPUser     string
	SMTPPass     string
	SMTPFrom     string
	SMTPInsecure bool

	SMSAPIURL string
	SMSUser   string
	SMSPass   string

	// Hooks — HMAC signature auth, one signing key per hook
	IdentitySyncSigningKey string
	UserBackupSigningKey   string

	// Logto Management API (M2M) — used by hooks
	LogtoEndpoint        string
	LogtoM2MClientID     string
	LogtoM2MClientSecret string
	LogtoM2MResource     string

	// Audit log API (GET /audit-log) — bearer-token auth, for SELIA
	AuditAPIToken string

	// Database — dedicated Postgres instance for the audit_log and
	// deleted_users tables
	DBURL string
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func isTruthy(v string) bool {
	return strings.EqualFold(v, "true") || v == "1"
}

func fatal(msg string) {
	slog.Error(msg)
	os.Exit(1)
}

func Load() Config {
	cfg := Config{
		Port:           envOr("PORT", "3000"),
		Lang:           envOr("LANG", "bg"),
		EmailAuthToken: os.Getenv("EMAIL_AUTH_TOKEN"),
		SmsAuthToken:   os.Getenv("SMS_AUTH_TOKEN"),

		SMTPHost:     os.Getenv("SMTP_HOST"),
		SMTPPort:     envOr("SMTP_PORT", "587"),
		SMTPUser:     os.Getenv("SMTP_USER"),
		SMTPPass:     os.Getenv("SMTP_PASS"),
		SMTPFrom:     envOr("SMTP_FROM", os.Getenv("SMTP_USER")),
		SMTPInsecure: isTruthy(os.Getenv("SMTP_INSECURE")),

		SMSAPIURL: os.Getenv("SMS_API_URL"),
		SMSUser:   os.Getenv("SMS_USER"),
		SMSPass:   os.Getenv("SMS_PASS"),

		IdentitySyncSigningKey: os.Getenv("USER_IDENTITY_SYNC_SIGNING_KEY"),
		UserBackupSigningKey:   os.Getenv("USER_BACKUP_SIGNING_KEY"),

		LogtoEndpoint:        strings.TrimRight(os.Getenv("LOGTO_ENDPOINT"), "/"),
		LogtoM2MClientID:     os.Getenv("LOGTO_M2M_CLIENT_ID"),
		LogtoM2MClientSecret: os.Getenv("LOGTO_M2M_CLIENT_SECRET"),
		LogtoM2MResource:     os.Getenv("LOGTO_M2M_RESOURCE"),

		AuditAPIToken: os.Getenv("AUDIT_API_TOKEN"),

		DBURL: os.Getenv("DB_URL"),
	}
	// No default for LOGTO_M2M_RESOURCE: the Management API resource indicator
	// is NOT derived from the endpoint URL. For self-hosted (OSS) Logto it is
	// "https://default.logto.app/api"; for Logto Cloud it is
	// "https://<tenant-id>.logto.app/api". The user must set it explicitly.
	return cfg
}

// Validate checks only the parts that are configured. Connectors and hooks are
// independent: a missing connector config does not block the hooks, and vice
// versa. Each enabled surface requires its own credentials.
func (c *Config) Validate() {
	// Connectors
	if c.SMTPHost != "" {
		if c.SMTPUser == "" {
			fatal("SMTP_USER required when SMTP_HOST is set")
		}
		if c.SMTPPass == "" {
			fatal("SMTP_PASS required when SMTP_HOST is set")
		}
		if c.EmailAuthToken == "" {
			fatal("EMAIL_AUTH_TOKEN required when SMTP_HOST is set")
		}
	}
	if c.SMSUser != "" {
		if c.SMSPass == "" {
			fatal("SMS_PASS required when SMS_USER is set")
		}
		if c.SmsAuthToken == "" {
			fatal("SMS_AUTH_TOKEN required when SMS_USER is set")
		}
		if c.SMSAPIURL == "" {
			fatal("SMS_API_URL required when SMS_USER is set")
		}
	}

	// Hooks
	if c.IdentitySyncSigningKey != "" {
		if c.LogtoEndpoint == "" {
			fatal("LOGTO_ENDPOINT required when USER_IDENTITY_SYNC_SIGNING_KEY is set")
		}
		if c.LogtoM2MClientID == "" || c.LogtoM2MClientSecret == "" {
			fatal("LOGTO_M2M_CLIENT_ID and LOGTO_M2M_CLIENT_SECRET required when USER_IDENTITY_SYNC_SIGNING_KEY is set")
		}
		if c.LogtoM2MResource == "" {
			fatal("LOGTO_M2M_RESOURCE required when USER_IDENTITY_SYNC_SIGNING_KEY is set — for self-hosted Logto it is typically https://default.logto.app/api; verify in Console → API resources")
		}
		if strings.Contains(c.LogtoM2MResource, "railway.internal") {
			fatal("LOGTO_M2M_RESOURCE must be the registered Management API resource indicator (e.g. https://default.logto.app/api), not the internal transport URL")
		}
	}

	if c.SMTPHost == "" && c.SMSUser == "" && c.IdentitySyncSigningKey == "" && c.UserBackupSigningKey == "" {
		fatal("no surface configured: set SMTP_HOST/SMS_USER (connectors) and/or USER_IDENTITY_SYNC_SIGNING_KEY/USER_BACKUP_SIGNING_KEY (hooks)")
	}

	// Audit database
	if c.DBURL == "" {
		fatal("DB_URL required — provide a Postgres connection string for the audit log database")
	}
}

// Enabled surfaces — used by the server to decide which routes to register.

func (c *Config) EmailEnabled() bool { return c.SMTPHost != "" }
func (c *Config) SmsEnabled() bool   { return c.SMSUser != "" }
func (c *Config) IdentitySyncEnabled() bool {
	return c.IdentitySyncSigningKey != "" && c.LogtoEnabled()
}

// LogtoEnabled reports whether Management API credentials are configured;
// the Resolver runs only then.
func (c *Config) LogtoEnabled() bool {
	return c.LogtoEndpoint != "" && c.LogtoM2MClientID != "" && c.LogtoM2MClientSecret != "" && c.LogtoM2MResource != ""
}

func (c *Config) AuditAPIEnabled() bool   { return c.AuditAPIToken != "" }
func (c *Config) UserBackupEnabled() bool { return c.UserBackupSigningKey != "" }
