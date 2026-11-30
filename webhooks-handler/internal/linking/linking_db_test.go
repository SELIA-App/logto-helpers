package linking

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/selia-app/logto-helpers/webhooks-handler/internal/db"
	"github.com/selia-app/logto-helpers/webhooks-handler/internal/logto"
	"github.com/jackc/pgx/v5/pgxpool"
)

// testPool connects to TEST_DB_URL (a disposable Postgres), applies the
// migrations and empties audit_log. Skips when TEST_DB_URL is unset.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DB_URL")
	if url == "" {
		t.Skip("TEST_DB_URL not set")
	}
	if err := db.Migrate(url); err != nil {
		t.Fatal(err)
	}
	pool, err := db.NewPool(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(context.Background(), `truncate audit_log`); err != nil {
		t.Fatal(err)
	}
	return pool
}

func insertConnector(t *testing.T, pool *pgxpool.Pool, subject, age string) {
	t.Helper()
	_, err := pool.Exec(context.Background(), `
		insert into audit_log (received_at, surface, handler, subject, outcome, status_code)
		values (now() - $2::interval, 'connector', 'sms', $1, 'success', 200)
	`, subject, age)
	if err != nil {
		t.Fatal(err)
	}
}

func linkedTo(t *testing.T, pool *pgxpool.Pool, subject string) string {
	t.Helper()
	var id *string
	if err := pool.QueryRow(context.Background(),
		`select logto_user_id from audit_log where subject = $1 limit 1`, subject).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return deref(id)
}

func TestRecipientKey(t *testing.T) {
	pool := testPool(t)
	cases := map[string]string{
		"+359 0888 123 456": "359888123456",
		"00359888123456":    "359888123456",
		"0888123456":        "0888123456", // no country code: left as digits
		" Ivan@Example.BG ": "ivan@example.bg",
		"":                  "",
	}
	for in, want := range cases {
		var got *string
		if err := pool.QueryRow(context.Background(), `select recipient_key($1)`, in).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if deref(got) != want {
			t.Errorf("recipient_key(%q) = %q, want %q", in, deref(got), want)
		}
	}
}

func TestLinkNeverRelinks(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	insertConnector(t, pool, "+359 0888 123 456", "40 days")
	insertConnector(t, pool, "Ivan@Example.bg", "1 day")
	l := New(pool)

	n, err := l.Link(ctx, "u1", "ivan@example.bg", "359888123456")
	if err != nil || n != 2 {
		t.Fatalf("Link = %d, %v; want 2 entries", n, err)
	}
	// A later owner of the same Recipients does not take the entries over.
	if n, _ := l.Link(ctx, "u2", "ivan@example.bg", "359888123456"); n != 0 {
		t.Errorf("relinked %d entries, want 0", n)
	}
	if got := linkedTo(t, pool, "+359 0888 123 456"); got != "u1" {
		t.Errorf("linked to %q, want u1", got)
	}
}

type fakeSearcher map[string][]logto.User

func (f fakeSearcher) SearchUsers(field, value string) ([]logto.User, error) {
	return f[field+"="+value], nil
}

func str(s string) *string { return &s }

func TestResolverTick(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	insertConnector(t, pool, "+359888123456", "1 hour")
	insertConnector(t, pool, "00359 888 123 456", "60 days") // same Recipient, outside the window
	insertConnector(t, pool, "typo@example.bg", "1 hour")
	insertConnector(t, pool, "old@example.bg", "60 days") // only outside the window

	search := fakeSearcher{
		"primaryPhone=359888123456":   {{ID: "u1", PrimaryPhone: str("359888123456")}},
		"primaryEmail=old@example.bg": {{ID: "u9", PrimaryEmail: str("old@example.bg")}},
	}
	st := NewResolver(pool, search, New(pool)).Tick(ctx)
	want := TickStats{Due: 2, Checked: 2, Linked: 1, LinkedEntries: 2, Unmatched: 1}
	if st != want {
		t.Errorf("Tick stats = %+v, want %+v", st, want)
	}

	if got := linkedTo(t, pool, "+359888123456"); got != "u1" {
		t.Errorf("recent entry linked to %q, want u1", got)
	}
	if got := linkedTo(t, pool, "00359 888 123 456"); got != "u1" {
		t.Errorf("old entry of a matched Recipient linked to %q, want u1", got)
	}
	if got := linkedTo(t, pool, "old@example.bg"); got != "" {
		t.Errorf("Recipient outside the window linked to %q, want unlinked", got)
	}

	// The unmatched Recipient was checked, so it is not due again for a
	// while; a new Recipient is.
	insertConnector(t, pool, "new@example.bg", "1 minute")
	keys, err := NewResolver(pool, search, New(pool)).dueRecipients(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0] != "new@example.bg" {
		t.Errorf("dueRecipients = %v, want only new@example.bg", keys)
	}
}

func TestResolverBacklog(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	for i := range perTick + 1 {
		insertConnector(t, pool, fmt.Sprintf("user%d@example.bg", i), "1 hour")
	}
	r := NewResolver(pool, fakeSearcher{}, New(pool))
	if st := r.Tick(ctx); !st.Backlog || st.Due != perTick+1 || st.Checked != perTick {
		t.Errorf("first Tick = %+v, want backlog with %d due and %d checked", st, perTick+1, perTick)
	}
	if st := r.Tick(ctx); st.Backlog || st.Due != 1 || st.Unmatched != 1 {
		t.Errorf("second Tick = %+v, want no backlog, 1 due, 1 unmatched", st)
	}
	if st := r.Tick(ctx); st != (TickStats{}) {
		t.Errorf("third Tick = %+v, want nothing due", st)
	}
	if keys, _ := r.dueRecipients(ctx); len(keys) != 0 {
		t.Errorf("after two Ticks %d Recipients still due, want 0", len(keys))
	}
}
