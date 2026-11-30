package identitysync

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/selia-app/logto-helpers/webhooks-handler/internal/logto"
)

func TestResolveUserID(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"user flow", `{"event":"PostRegister","userId":"u1"}`, "u1"},
		{"user entity", `{"event":"User.Created","user":{"id":"u2"}}`, "u2"},
		{"data entity", `{"event":"User.Data.Updated","data":{"id":"u3","name":null}}`, "u3"},
		{
			"profile sub-resource",
			`{"event":"User.Data.Updated","method":"PATCH","path":"/users/u4/profile","matchedRoute":"/users/:userId/profile","params":{"userId":"u4"},"data":{"givenName":"Иван"}}`,
			"u4",
		},
		{"none", `{"event":"User.Data.Updated","data":{"givenName":"Иван"}}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p webhookPayload
			if err := json.Unmarshal([]byte(tc.body), &p); err != nil {
				t.Fatal(err)
			}
			if got := resolveUserID(p); got != tc.want {
				t.Fatalf("resolveUserID = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestComputePatch(t *testing.T) {
	str := func(s string) *string { return &s }
	code := func(v any) map[string]any { return map[string]any{"participantCode": v} }
	cases := []struct {
		name      string
		user      logto.User
		wantPatch map[string]any
	}{
		{
			name:      "code present, username unset",
			user:      logto.User{ID: "u1", CustomData: code("ab12")},
			wantPatch: map[string]any{"username": "pcab12"},
		},
		{
			name:      "code present, different username is overwritten",
			user:      logto.User{ID: "u1", Username: str("id_u1"), CustomData: code("ab12")},
			wantPatch: map[string]any{"username": "pcab12"},
		},
		{
			name:      "code present, username already expected",
			user:      logto.User{ID: "u1", Username: str("pcab12"), CustomData: code("ab12")},
			wantPatch: map[string]any{},
		},
		{
			name:      "no participantCode leaves username untouched",
			user:      logto.User{ID: "u1", Username: str("id_u1")},
			wantPatch: map[string]any{},
		},
		{
			name:      "numeric participantCode is formatted",
			user:      logto.User{ID: "u1", CustomData: code(42.0)},
			wantPatch: map[string]any{"username": "pc42"},
		},
		{
			name:      "code yielding an invalid username is skipped",
			user:      logto.User{ID: "u1", Username: str("keep"), CustomData: code("12 34")},
			wantPatch: map[string]any{},
		},
		{
			name:      "name change and code present patches both",
			user:      logto.User{ID: "u1", CustomData: code("ab12"), Profile: logto.Profile{GivenName: "Иван", FamilyName: "Иванов"}},
			wantPatch: map[string]any{"name": "Иван Иванов", "username": "pcab12"},
		},
		{
			name:      "name change with username in sync patches name only",
			user:      logto.User{ID: "u1", Name: str("Old Name"), Username: str("pcab12"), CustomData: code("ab12"), Profile: logto.Profile{GivenName: "Иван"}},
			wantPatch: map[string]any{"name": "Иван"},
		},
		{
			name:      "empty profile name never wipes the stored name",
			user:      logto.User{ID: "u1", Name: str("Kept Name"), Username: str("pcab12"), CustomData: code("ab12")},
			wantPatch: map[string]any{},
		},
		{
			name:      "already synced name with expected username is a no-op",
			user:      logto.User{ID: "u1", Name: str("Иван Иванов"), Username: str("pcab12"), CustomData: code("ab12"), Profile: logto.Profile{GivenName: "Иван", FamilyName: "Иванов"}},
			wantPatch: map[string]any{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			patch, _ := computePatch(&tc.user)
			if !reflect.DeepEqual(patch, tc.wantPatch) {
				t.Fatalf("computePatch() patch = %v, want %v", patch, tc.wantPatch)
			}
		})
	}
}

func TestPatchedDetail(t *testing.T) {
	got := patchedDetail(map[string]any{"username": "pc123", "name": "Иван Петров"})
	want := `patched name="Иван Петров", username="pc123"`
	if got != want {
		t.Errorf("patchedDetail = %s, want %s", got, want)
	}
}
