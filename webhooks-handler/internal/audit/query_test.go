package audit

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/selia-app/logto-helpers/webhooks-handler/internal/db"
)

func TestEscapeLike(t *testing.T) {
	if got, want := escapeLike(`50%_a\b`), `50\%\_a\\b`; got != want {
		t.Errorf("escapeLike = %s, want %s", got, want)
	}
}

func TestListDB(t *testing.T) {
	url := os.Getenv("TEST_DB_URL")
	if url == "" {
		t.Skip("TEST_DB_URL not set")
	}
	ctx := context.Background()
	if err := db.Migrate(url); err != nil {
		t.Fatal(err)
	}
	pool, err := db.NewPool(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `truncate audit_log`); err != nil {
		t.Fatal(err)
	}
	l := New(pool)
	// Oldest first; each entry is received one day after the previous one,
	// starting on 2026-01-01.
	entries := []Entry{
		{Surface: "connector", Handler: "email", Trigger: "SignIn", Subject: "ivan_50%@example.bg", Outcome: OutcomeSuccess, StatusCode: 200},
		{Surface: "hook", Handler: "user-backup", Trigger: "User.Deleted", Subject: "u1", LogtoUserID: "u1", Outcome: OutcomeSuccess, StatusCode: 200},
		{Surface: "connector", Handler: "sms", Trigger: "Register", Subject: "359888123456", Outcome: OutcomeFailed, StatusCode: 200},
		{Surface: "hook", Handler: "user-identity-sync", Trigger: "User.Data.Updated", Subject: "u2", LogtoUserID: "u2", Outcome: OutcomeNoOp, StatusCode: 200},
		{Surface: "connector", Handler: "sms", Trigger: "SignIn", Subject: "359888999999", LogtoUserID: "u2", Outcome: OutcomeRejected, StatusCode: 400},
		{Surface: "hook", Handler: "user-identity-sync", Outcome: OutcomeRejected, StatusCode: 400},
	}
	for _, e := range entries {
		l.Log(ctx, e)
	}
	if _, err := pool.Exec(ctx, `
		update audit_log a
		   set received_at = '2026-01-01T00:00:00Z'::timestamptz + (n.rn - 1) * interval '1 day'
		  from (select id, row_number() over (order by id) as rn from audit_log) n
		 where a.id = n.id`); err != nil {
		t.Fatal(err)
	}
	day := func(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }

	cases := []struct {
		name string
		f    Filter
		want []string // Subjects of the expected page, newest first; "" for none
	}{
		{"no filter", Filter{}, []string{"", "359888999999", "u2", "359888123456", "u1", "ivan_50%@example.bg"}},
		{"surface", Filter{Surfaces: []string{"hook"}}, []string{"", "u2", "u1"}},
		{"handler", Filter{Handlers: []string{"sms"}}, []string{"359888999999", "359888123456"}},
		{"trigger", Filter{Triggers: []string{"SignIn"}}, []string{"359888999999", "ivan_50%@example.bg"}},
		{"outcomes OR", Filter{Outcomes: []string{OutcomeFailed, OutcomeRejected}}, []string{"", "359888999999", "359888123456"}},
		{"filters AND", Filter{Surfaces: []string{"connector"}, Outcomes: []string{OutcomeRejected}}, []string{"359888999999"}},
		{"logto user id", Filter{LogtoUserIDs: []string{"u2"}}, []string{"359888999999", "u2"}},
		{"q matches user id", Filter{Q: "u1"}, []string{"u1"}},
		{"q matches subject case-insensitively", Filter{Q: "IVAN_50%"}, []string{"ivan_50%@example.bg"}},
		{"q wildcards are literal", Filter{Q: "ivan_5x"}, nil},
		{"q AND surface", Filter{Q: "888", Surfaces: []string{"hook"}}, nil},
		{"from inclusive, to exclusive", Filter{From: day(2), To: day(4)}, []string{"359888123456", "u1"}},
		{"unlinked", Filter{Unlinked: true}, []string{"359888123456", "ivan_50%@example.bg"}},
		{"unlinked with hook surface", Filter{Unlinked: true, Surfaces: []string{"hook"}}, nil},
		{"unknown handler", Filter{Handlers: []string{"nope"}}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows, total, err := List(ctx, pool, c.f, 1, MaxPageSize)
			if err != nil {
				t.Fatal(err)
			}
			if got := subjects(rows); !slices.Equal(got, c.want) || total != int64(len(c.want)) {
				t.Errorf("List = %q (total %d), want %q (total %d)", got, total, c.want, len(c.want))
			}
		})
	}

	t.Run("pagination", func(t *testing.T) {
		f := Filter{Surfaces: []string{"connector"}}
		for page, want := range map[int][]string{
			1: {"359888999999", "359888123456"},
			2: {"ivan_50%@example.bg"},
			3: nil,
		} {
			rows, total, err := List(ctx, pool, f, page, 2)
			if err != nil {
				t.Fatal(err)
			}
			if got := subjects(rows); !slices.Equal(got, want) || total != 3 {
				t.Errorf("page %d = %q (total %d), want %q (total 3)", page, got, total, want)
			}
		}
	})

	t.Run("trigger is returned", func(t *testing.T) {
		rows, _, err := List(ctx, pool, Filter{Handlers: []string{"user-backup"}}, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].Trigger == nil || *rows[0].Trigger != "User.Deleted" {
			t.Errorf("Trigger = %v, want User.Deleted", rows)
		}
	})
}

func subjects(rows []Row) []string {
	var out []string
	for _, r := range rows {
		if r.Subject == nil {
			out = append(out, "")
		} else {
			out = append(out, *r.Subject)
		}
	}
	return out
}
