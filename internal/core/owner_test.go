package core

import "testing"

func TestIsOwnerPrefersIDOverEmail(t *testing.T) {
	for _, c := range []struct {
		name   string
		env    map[string]string
		user   User
		expect bool
	}{
		{"id set, id match", map[string]string{"OWNER_USER_ID": "a", "OWNER_EMAIL": "owner@example.com"}, User{ID: "a", Email: "other@example.com"}, true},
		{"id set, email match only", map[string]string{"OWNER_USER_ID": "a", "OWNER_EMAIL": "owner@example.com"}, User{ID: "b", Email: "owner@example.com"}, false},
		{"id unset, id would match", map[string]string{"OWNER_EMAIL": "owner@example.com"}, User{ID: "a", Email: "other@example.com"}, false},
		{"id unset, email match", map[string]string{"OWNER_EMAIL": " Owner@Example.com "}, User{ID: "b", Email: "owner@example.COM "}, true},
		{"empty config", map[string]string{}, User{ID: "a", Email: "owner@example.com"}, false},
		{"empty config, empty email", map[string]string{}, User{ID: "a"}, false},
		{"anonymous user", map[string]string{"OWNER_USER_ID": "a", "OWNER_EMAIL": "owner@example.com"}, User{Email: "owner@example.com"}, false},
		{"anonymous user, email only config", map[string]string{"OWNER_EMAIL": "owner@example.com"}, User{Email: "owner@example.com"}, false},
	} {
		if got := (&App{Env: c.env}).IsOwner(c.user); got != c.expect {
			t.Errorf("%s: IsOwner = %v, want %v", c.name, got, c.expect)
		}
	}
}
