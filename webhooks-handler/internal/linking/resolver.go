package linking

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/selia-app/logto-helpers/webhooks-handler/internal/logto"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// BusyInterval is the delay before the next run while more Recipients
	// are due than one run can check; IdleInterval otherwise.
	BusyInterval = time.Minute
	IdleInterval = 10 * time.Minute

	// window limits which unlinked Recipients the Resolver looks up. A match
	// still links that Recipient's older entries too.
	window = "7 days"

	// perTick caps the Logto lookups per run.
	perTick = 25

	// recheckAfter is how long a Recipient that did not match waits before
	// it is due again, so it cannot keep the Resolver busy on its own.
	recheckAfter = "10 minutes"
)

// UserSearcher is the part of the Logto client the Resolver needs.
type UserSearcher interface {
	SearchUsers(field, value string) ([]logto.User, error)
}

// Resolver periodically links recent unlinked Connector entries by looking
// their Recipients up in Logto.
type Resolver struct {
	pool   *pgxpool.Pool
	logto  UserSearcher
	linker *Linker
}

func NewResolver(pool *pgxpool.Pool, client UserSearcher, linker *Linker) *Resolver {
	return &Resolver{pool: pool, logto: client, linker: linker}
}

// Start runs Tick until ctx is cancelled: again after BusyInterval while a
// backlog remains, otherwise after IdleInterval. Every run logs a summary,
// so the logs show the Resolver is alive even when there is nothing to do.
func (r *Resolver) Start(ctx context.Context) {
	slog.Info("resolver: started", "perRun", perTick, "window", window, "recheckAfter", recheckAfter,
		"busyInterval", BusyInterval.String(), "idleInterval", IdleInterval.String())
	timer := time.NewTimer(BusyInterval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			start := time.Now()
			st := r.Tick(ctx)
			next := IdleInterval
			if st.Backlog {
				next = BusyInterval
			}
			slog.Info("resolver: run",
				"due", st.Due, "checked", st.Checked, "linked", st.Linked, "linkedEntries", st.LinkedEntries,
				"unmatched", st.Unmatched, "failed", st.Failed, "backlog", st.Backlog,
				"durationInMs", time.Since(start).Milliseconds(), "nextRunIn", next.String())
			timer.Reset(next)
		}
	}
}

// TickStats summarises one Resolver run.
type TickStats struct {
	Due           int   // Recipients due for a check at the start of the run
	Checked       int   // Recipients looked up in Logto
	Linked        int   // of those, matched to exactly one user
	LinkedEntries int64 // audit entries linked by those matches
	Unmatched     int   // of those, no (unique) user yet
	Failed        int   // lookups or updates that errored; retried next run
	Backlog       bool  // more Recipients were due than one run checks
}

// Tick looks up to perTick due Recipients in Logto, least recently checked
// first, and links each one that matches exactly one user.
func (r *Resolver) Tick(ctx context.Context) (st TickStats) {
	due, err := r.countDue(ctx)
	if err != nil {
		slog.Error("resolver: count due recipients failed", "error", err)
		st.Failed++
		return st
	}
	st.Due, st.Backlog = due, due > perTick
	if due == 0 {
		return st
	}

	keys, err := r.dueRecipients(ctx)
	if err != nil {
		slog.Error("resolver: query due recipients failed", "error", err)
		st.Failed++
		return st
	}
	for _, key := range keys {
		user, err := r.lookup(key)
		if err != nil {
			// Not marked as checked: a Logto outage should not push the
			// Recipient to the back of the queue.
			slog.Warn("resolver: lookup failed", "recipient", key, "error", err)
			st.Failed++
			continue
		}
		st.Checked++
		if user == nil {
			st.Unmatched++
		} else {
			n, err := r.linker.Link(ctx, user.ID, deref(user.PrimaryEmail), deref(user.PrimaryPhone))
			if err != nil {
				slog.Error("resolver: link failed", "recipient", key, "logtoUserId", user.ID, "error", err)
				st.Failed++
				continue
			}
			slog.Info("resolver: linked", "recipient", key, "logtoUserId", user.ID, "entries", n)
			st.Linked++
			st.LinkedEntries += n
		}
		if err := r.markChecked(ctx, key); err != nil {
			slog.Error("resolver: mark checked failed", "recipient", key, "error", err)
			st.Failed++
		}
	}
	return st
}

// dueFilter selects the unlinked Connector entries in the window, grouped
// by normalised Recipient, whose Recipient was not checked within
// recheckAfter.
const dueFilter = `
		  from audit_log
		 where surface = 'connector'
		   and logto_user_id is null
		   and recipient_key(subject) is not null
		   and received_at > now() - interval '` + window + `'
		 group by recipient_key(subject)
		having max(logto_user_id_checked_at) is null
		    or max(logto_user_id_checked_at) < now() - interval '` + recheckAfter + `'`

// countDue returns how many Recipients are due for a check.
func (r *Resolver) countDue(ctx context.Context) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `select count(*) from (select 1 `+dueFilter+`) due`).Scan(&n)
	return n, err
}

// dueRecipients returns up to perTick due Recipients (see dueFilter):
// never-checked first, then least recently checked, so Recipients that
// never match cannot starve the rest.
func (r *Resolver) dueRecipients(ctx context.Context) ([]string, error) {
	rows, err := r.pool.Query(ctx, `select recipient_key(subject) as key `+dueFilter+`
		 order by max(logto_user_id_checked_at) nulls first, min(received_at)
		 limit $1
	`, perTick)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// lookup finds the single Logto user whose primary email/phone is the
// normalised Recipient key. It returns nil when there is no unique match.
func (r *Resolver) lookup(key string) (*logto.User, error) {
	var users []logto.User
	var err error
	if strings.ContainsRune(key, '@') {
		users, err = r.logto.SearchUsers("primaryEmail", key)
	} else {
		// Logto stores phones as digits, but accept a "+"-prefixed value too.
		users, err = r.logto.SearchUsers("primaryPhone", key)
		if err == nil && len(users) == 0 {
			users, err = r.logto.SearchUsers("primaryPhone", "+"+key)
		}
	}
	if err != nil {
		return nil, err
	}
	switch len(users) {
	case 1:
		return &users[0], nil
	case 0:
		return nil, nil
	default:
		slog.Warn("resolver: ambiguous recipient, skipping", "recipient", key, "matches", len(users))
		return nil, nil
	}
}

func (r *Resolver) markChecked(ctx context.Context, key string) error {
	_, err := r.pool.Exec(ctx, `
		update audit_log
		   set logto_user_id_checked_at = now()
		 where logto_user_id is null
		   and surface = 'connector'
		   and recipient_key(subject) = $1
	`, key)
	return err
}
