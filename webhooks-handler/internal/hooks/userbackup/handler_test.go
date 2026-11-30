package userbackup

import (
	"encoding/json"
	"testing"
)

func TestExtractDeletedUser(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		wantID   string
		wantData string
	}{
		{
			name:     "data entity",
			body:     `{"event":"User.Deleted","data":{"id":"u1","username":"pc123","primaryEmail":"a@b.bg"}}`,
			wantID:   "u1",
			wantData: `{"id":"u1","username":"pc123","primaryEmail":"a@b.bg"}`,
		},
		{
			name:     "user entity",
			body:     `{"event":"User.Deleted","user":{"id":"u2"}}`,
			wantID:   "u2",
			wantData: `{"id":"u2"}`,
		},
		{
			name:     "data takes precedence over user",
			body:     `{"event":"User.Deleted","user":{"id":"u3"},"data":{"id":"u4"}}`,
			wantID:   "u4",
			wantData: `{"id":"u4"}`,
		},
		{
			name:   "id from route params when data is null",
			body:   `{"event":"User.Deleted","method":"DELETE","path":"/users/u5","matchedRoute":"/users/:userId","params":{"userId":"u5"},"data":null}`,
			wantID: "u5",
		},
		{
			name:     "no id anywhere",
			body:     `{"event":"User.Deleted","data":{"name":"NoId"}}`,
			wantID:   "",
			wantData: `{"name":"NoId"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p webhookPayload
			if err := json.Unmarshal([]byte(tc.body), &p); err != nil {
				t.Fatal(err)
			}
			du := extractDeletedUser(p)
			if du.ID != tc.wantID {
				t.Fatalf("extractDeletedUser ID = %q, want %q", du.ID, tc.wantID)
			}
			if string(du.Data) != tc.wantData {
				t.Fatalf("extractDeletedUser Data = %s, want %s", du.Data, tc.wantData)
			}
		})
	}
}

func TestExtractDeletedUserRecipients(t *testing.T) {
	var p webhookPayload
	body := `{"event":"User.Deleted","data":{"id":"u1","primaryEmail":"a@b.bg","primaryPhone":"359888123456"}}`
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatal(err)
	}
	du := extractDeletedUser(p)
	if du.PrimaryEmail != "a@b.bg" || du.PrimaryPhone != "359888123456" {
		t.Errorf("recipients = %q, %q; want a@b.bg, 359888123456", du.PrimaryEmail, du.PrimaryPhone)
	}
}
