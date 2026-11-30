package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
)

// signatureHeader is the header Logto populates with the HMAC-SHA256 of the
// raw request body, hex-encoded.
const signatureHeader = "logto-signature-sha-256"

// HMAC wraps next so the request is rejected unless its
// "logto-signature-sha-256" header matches an HMAC-SHA256 of the raw body
// computed with signingKey.
//
// The raw body is read once here (required: the signature is over the raw
// bytes, not a re-serialized JSON object) and made available to next via the
// request context as a []byte. Use BodyFromContext to retrieve it instead of
// re-reading r.Body.
//
// If signingKey is empty, every request is rejected — a hook must always have
// a signing key configured in Logto Console → Webhooks.
func HMAC(signingKey string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if signingKey == "" {
			slog.Warn("hmac: no signing key configured", "path", r.URL.Path)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		raw, err := io.ReadAll(r.Body)
		if err != nil {
			slog.Warn("hmac: read body failed", "path", r.URL.Path, "error", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		r.Body.Close()

		mac := hmac.New(sha256.New, []byte(signingKey))
		mac.Write(raw)
		expected := hex.EncodeToString(mac.Sum(nil))

		// Constant-time compare to avoid timing leaks.
		if !hmac.Equal([]byte(r.Header.Get(signatureHeader)), []byte(expected)) {
			slog.Warn("hmac: signature mismatch", "path", r.URL.Path)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		ctx := withBody(r.Context(), raw)
		next(w, r.WithContext(ctx))
	}
}
