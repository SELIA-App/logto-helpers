// Package linking attaches Logto User IDs to Connector audit entries, which
// only carry a Recipient (email or phone). See "Linking" in CONTEXT.md and
// docs/adr/0005-linking-connector-entries-to-users.md.
//
// Two paths feed it: Hooks call Linker.Link whenever they learn a User's
// primary email/phone, and the Resolver periodically looks recent unlinked
// Recipients up in Logto. Either way, a link is only ever added to an entry
// that has none — an entry never changes owner.
//
// Recipients are compared through the recipient_key() SQL function
// (migration 000004), so "+359 0888…" and "359888…" are the same Recipient.
package linking

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Linker links Connector audit entries to Logto users. Safe for concurrent
// use; a nil Linker (or one without a pool) is a no-op.
type Linker struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Linker {
	return &Linker{pool: pool}
}

// Link sets logto_user_id = userID on every unlinked Connector entry whose
// Recipient matches one of recipients (typically the user's primary email
// and phone; empty values are ignored), regardless of age. It returns the
// number of entries linked.
func (l *Linker) Link(ctx context.Context, userID string, recipients ...string) (int64, error) {
	if l == nil || l.pool == nil || userID == "" {
		return 0, nil
	}
	var rs []string
	for _, r := range recipients {
		if r != "" {
			rs = append(rs, r)
		}
	}
	if len(rs) == 0 {
		return 0, nil
	}
	tag, err := l.pool.Exec(ctx, `
		update audit_log
		   set logto_user_id = $1
		 where logto_user_id is null
		   and surface = 'connector'
		   and recipient_key(subject) = any(array(select recipient_key(r) from unnest($2::text[]) r))
	`, userID, rs)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// deref returns *s, or "" for nil.
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
