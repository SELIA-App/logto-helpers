package audit

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// DefaultPageSize is the page size List callers use when none is given.
	DefaultPageSize = 50

	// MaxPageSize caps how many entries one page holds.
	MaxPageSize = 100

	// MinQueryLen is the shortest Filter.Q the API accepts, so a partial
	// Subject match cannot sweep up most of the table.
	MinQueryLen = 3
)

// Row is one audit_log row as returned by the audit log API.
type Row struct {
	ID          int64     `json:"id"`
	ReceivedAt  time.Time `json:"received_at"`
	Surface     string    `json:"surface"`
	Handler     string    `json:"handler"`
	Trigger     *string   `json:"trigger"`
	Subject     *string   `json:"subject"`
	LogtoUserID *string   `json:"logto_user_id"`
	Outcome     string    `json:"outcome"`
	Detail      *string   `json:"detail"`
	DurationMs  *int32    `json:"duration_ms"`
	StatusCode  int16     `json:"status_code"`
	AppSha      *string   `json:"app_sha"`
}

// Filter narrows List. Every non-empty field must match; a field holding
// several values matches any of them.
type Filter struct {
	Surfaces     []string
	Handlers     []string
	Triggers     []string
	Outcomes     []string
	LogtoUserIDs []string

	// Q matches entries whose Logto User ID equals Q or whose Subject
	// contains Q (case-insensitively).
	Q string

	// From (inclusive) and To (exclusive) bound received_at; zero means
	// unbounded.
	From, To time.Time

	// Unlinked keeps only Unlinked entries.
	Unlinked bool
}

// where builds the SQL condition for f, numbering its parameters from $1.
func (f Filter) where() (string, []any) {
	var conds []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	// The enum columns are compared against a cast parameter, not cast
	// themselves, so their indexes stay usable.
	if len(f.Surfaces) > 0 {
		conds = append(conds, "surface = any("+arg(f.Surfaces)+"::text[]::audit_surface[])")
	}
	if len(f.Handlers) > 0 {
		conds = append(conds, "handler = any("+arg(f.Handlers)+"::text[])")
	}
	if len(f.Triggers) > 0 {
		conds = append(conds, "event = any("+arg(f.Triggers)+"::text[])")
	}
	if len(f.Outcomes) > 0 {
		conds = append(conds, "outcome = any("+arg(f.Outcomes)+"::text[]::audit_outcome[])")
	}
	if len(f.LogtoUserIDs) > 0 {
		conds = append(conds, "logto_user_id = any("+arg(f.LogtoUserIDs)+"::text[])")
	}
	if f.Q != "" {
		conds = append(conds, "(logto_user_id = "+arg(f.Q)+" or subject ilike '%' || "+arg(escapeLike(f.Q))+" || '%')")
	}
	if !f.From.IsZero() {
		conds = append(conds, "received_at >= "+arg(f.From))
	}
	if !f.To.IsZero() {
		conds = append(conds, "received_at < "+arg(f.To))
	}
	if f.Unlinked {
		conds = append(conds, "(surface = 'connector' and logto_user_id is null)")
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " where " + strings.Join(conds, " and "), args
}

// List returns page (1-based) of the entries matching f, size per page,
// newest first, and how many entries match in total.
func List(ctx context.Context, pool *pgxpool.Pool, f Filter, page, size int) ([]Row, int64, error) {
	where, args := f.where()

	var total int64
	if err := pool.QueryRow(ctx, `select count(*) from audit_log`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	n := len(args)
	rs, err := pool.Query(ctx, fmt.Sprintf(`
		select id, received_at, surface::text, handler, event, subject, logto_user_id,
		       outcome::text, detail, duration_ms, status_code, app_sha
		  from audit_log%s
		 order by received_at desc, id desc
		 limit $%d offset $%d`, where, n+1, n+2),
		append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, 0, err
	}
	defer rs.Close()

	out := []Row{}
	for rs.Next() {
		var r Row
		if err := rs.Scan(&r.ID, &r.ReceivedAt, &r.Surface, &r.Handler, &r.Trigger, &r.Subject, &r.LogtoUserID,
			&r.Outcome, &r.Detail, &r.DurationMs, &r.StatusCode, &r.AppSha); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	if err := rs.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// escapeLike escapes LIKE wildcards so q matches literally.
func escapeLike(q string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
}
