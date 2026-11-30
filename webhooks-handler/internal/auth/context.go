package auth

import (
	"context"
)

type bodyKey struct{}

// withBody stores the verified raw body in the context so the downstream
// handler can decode it without re-reading r.Body (which has already been
// consumed for signature verification).
func withBody(ctx context.Context, body []byte) context.Context {
	return context.WithValue(ctx, bodyKey{}, body)
}

// BodyFromContext returns the raw body that was verified by HMAC, or nil if
// the request did not go through the HMAC middleware.
func BodyFromContext(ctx context.Context) []byte {
	b, _ := ctx.Value(bodyKey{}).([]byte)
	return b
}
