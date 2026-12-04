package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPublicAuthConfigExposesOnlyPublicBootstrapValues(t *testing.T) {
	for _, key := range []string{"sb_publishable_unit-public", signedJWT(t, "HS256", map[string]any{"role": "anon"}, "dummy-secret")} {
		app := &App{Env: map[string]string{"SUPABASE_URL": "https://project.supabase.co/", "SUPABASE_PUBLISHABLE_KEY": key, "SUPABASE_SERVICE_ROLE_KEY": "private-service", "SUPABASE_JWT_SECRET": "private-jwt", "AUTH_APPLE_ENABLED": "true", "AUTH_EMAIL_ENABLED": "false"}}
		config := PublicAuthConfig(app)
		providers := Object(config["providers"])
		if config["configured"] != true || config["url"] != "https://project.supabase.co" || config["publishableKey"] != key || providers["google"] != true || providers["apple"] != true || providers["email"] != false {
			t.Fatal("public bootstrap contract mismatch", config)
		}
		data, _ := json.Marshal(config)
		if strings.Contains(string(data), "private-service") || strings.Contains(string(data), "private-jwt") {
			t.Fatal("private configuration exposed")
		}
	}
}

func TestPublicAuthConfigRejectsPrivilegedKeysAndInvalidOrigins(t *testing.T) {
	serviceRole := signedJWT(t, "HS256", map[string]any{"role": "service_role"}, "dummy-secret")
	for _, env := range []map[string]string{
		{"SUPABASE_URL": "https://project.supabase.co", "SUPABASE_ANON_KEY": serviceRole},
		{"SUPABASE_URL": "https://project.supabase.co", "SUPABASE_PUBLISHABLE_KEY": "sb_secret_private"},
		{"SUPABASE_URL": "https://project.supabase.co", "SUPABASE_PUBLISHABLE_KEY": "sb_secret_private", "SUPABASE_ANON_KEY": "sb_publishable_valid-fallback"},
		{"SUPABASE_URL": "http://project.supabase.co", "SUPABASE_ANON_KEY": "sb_publishable_public"},
		{"SUPABASE_URL": "http://127.0.0.1:54321", "SUPABASE_ANON_KEY": "sb_publishable_public"},
		{"SUPABASE_URL": "https://user:secret@project.supabase.co", "SUPABASE_ANON_KEY": "sb_publishable_public"},
		{"SUPABASE_URL": "https://project.supabase.co/path", "SUPABASE_ANON_KEY": "sb_publishable_public"},
		{"SUPABASE_URL": "https://project.supabase.co?other=origin", "SUPABASE_ANON_KEY": "sb_publishable_public"},
		{"SUPABASE_URL": "https://project.supabase.co#fragment", "SUPABASE_ANON_KEY": "sb_publishable_public"},
	} {
		config := PublicAuthConfig(&App{Env: env})
		if config["configured"] != false || config["reason"] != "invalid_public_configuration" || config["url"] != nil || config["publishableKey"] != nil {
			t.Fatal("dangerous public configuration accepted")
		}
		for _, enabled := range Object(config["providers"]) {
			if enabled != false {
				t.Fatal("invalid configuration enabled a login method")
			}
		}
	}
}

func TestPublicAuthMissingConfigurationNeverDerivesServiceRoleAndDevHTTPIsExplicit(t *testing.T) {
	for _, env := range []map[string]string{
		{}, {"SUPABASE_URL": "https://project.supabase.co", "SUPABASE_SERVICE_ROLE_KEY": "private-service"},
	} {
		config := PublicAuthConfig(&App{Env: env})
		if config["configured"] != false || config["reason"] != "missing_configuration" {
			t.Fatal("missing public values inferred from private settings")
		}
	}
	config := PublicAuthConfig(&App{Env: map[string]string{"NODE_ENV": "development", "SUPABASE_URL": "http://127.0.0.1:54321", "SUPABASE_ANON_KEY": "sb_publishable_public"}})
	if config["configured"] != true || Object(config["providers"])["apple"] != false {
		t.Fatal("explicit local authentication bootstrap rejected", config)
	}
}
