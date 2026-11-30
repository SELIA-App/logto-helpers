// Package auth provides authentication middlewares for incoming webhook
// requests. Two mechanisms are supported, mirroring Logto's two outbound
// integration features:
//
//   - Bearer: a shared-secret token in the "Authorization" header, used by
//     Logto's Connectors (email/SMS plugins).
//   - HMAC: an HMAC-SHA256 signature of the raw request body, sent by Logto's
//     Webhooks feature in the "logto-signature-sha-256" header and verified
//     against a per-hook signing key.
package auth

import (
	"net/http"
)

// Bearer wraps next so the request is rejected unless the "Authorization"
// header matches token. An empty token disables the check (used when a
// connector is configured without auth in trusted network environments).
func Bearer(token string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if token != "" && r.Header.Get("Authorization") != token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}
