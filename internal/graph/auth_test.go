package graph

import (
	"testing"

	"github.com/cgrossde/teamscli/internal/keychain"
)

func TestOAuthConfigFromEnv(t *testing.T) {
	stored := OAuthConfigFromEntry(keychain.Entry{
		ClientID: "stored-client",
		TenantID: "stored-tenant",
		Scopes:   "Stored.Scope",
	})

	t.Run("environment overrides every field", func(t *testing.T) {
		t.Setenv("TEAMSCLI_CLIENT_ID", "env-client")
		t.Setenv("TEAMSCLI_TENANT_ID", "env-tenant")
		t.Setenv("TEAMSCLI_SCOPES", "Scope.One Scope.Two")

		cfg := OAuthConfigFromEnv(stored)
		if cfg.ClientID != "env-client" || cfg.TenantID != "env-tenant" || cfg.Scopes != "Scope.One Scope.Two" {
			t.Fatalf("unexpected config: %+v", cfg)
		}
		if cfg.TokenURL != "https://login.microsoftonline.com/env-tenant/oauth2/v2.0/token" {
			t.Fatalf("unexpected token URL %q", cfg.TokenURL)
		}
		if cfg.AuthorizeURL != "https://login.microsoftonline.com/env-tenant/oauth2/v2.0/authorize" {
			t.Fatalf("unexpected authorize URL %q", cfg.AuthorizeURL)
		}
	})

	t.Run("re-login without environment keeps the stored profile config", func(t *testing.T) {
		t.Setenv("TEAMSCLI_CLIENT_ID", "")
		t.Setenv("TEAMSCLI_TENANT_ID", "")
		t.Setenv("TEAMSCLI_SCOPES", "")

		cfg := OAuthConfigFromEnv(stored)
		if cfg != stored {
			t.Fatalf("stored config not kept:\n got: %+v\nwant: %+v", cfg, stored)
		}
	})

	t.Run("one variable overrides only its field", func(t *testing.T) {
		t.Setenv("TEAMSCLI_CLIENT_ID", "")
		t.Setenv("TEAMSCLI_TENANT_ID", "")
		t.Setenv("TEAMSCLI_SCOPES", "Env.Scope")

		cfg := OAuthConfigFromEnv(stored)
		if cfg.ClientID != "stored-client" || cfg.TenantID != "stored-tenant" || cfg.Scopes != "Env.Scope" {
			t.Fatalf("unexpected config: %+v", cfg)
		}
	})

	t.Run("fresh profile without environment gets defaults", func(t *testing.T) {
		t.Setenv("TEAMSCLI_CLIENT_ID", "")
		t.Setenv("TEAMSCLI_TENANT_ID", "")
		t.Setenv("TEAMSCLI_SCOPES", "")

		cfg := OAuthConfigFromEnv(OAuthConfigFromEntry(keychain.Entry{}))
		if cfg.ClientID != defaultClientID || cfg.TenantID != defaultTenantID || cfg.Scopes != defaultScopes {
			t.Fatalf("unexpected config: %+v", cfg)
		}
	})
}

func TestOAuthConfigFromEntry(t *testing.T) {
	t.Run("stored config is used", func(t *testing.T) {
		cfg := OAuthConfigFromEntry(keychain.Entry{
			ClientID: "stored-client",
			TenantID: "stored-tenant",
			Scopes:   "Stored.Scope",
		})
		if cfg.ClientID != "stored-client" || cfg.TenantID != "stored-tenant" || cfg.Scopes != "Stored.Scope" {
			t.Fatalf("unexpected config: %+v", cfg)
		}
		if cfg.TokenURL != "https://login.microsoftonline.com/stored-tenant/oauth2/v2.0/token" {
			t.Fatalf("unexpected token URL %q", cfg.TokenURL)
		}
	})

	t.Run("empty entry gives defaults even with environment set", func(t *testing.T) {
		t.Setenv("TEAMSCLI_CLIENT_ID", "env-client")
		t.Setenv("TEAMSCLI_TENANT_ID", "env-tenant")
		t.Setenv("TEAMSCLI_SCOPES", "Env.Scope")

		cfg := OAuthConfigFromEntry(keychain.Entry{})
		if cfg.ClientID != defaultClientID || cfg.TenantID != defaultTenantID || cfg.Scopes != defaultScopes {
			t.Fatalf("environment leaked into profile config: %+v", cfg)
		}
	})

	t.Run("partial config fills defaults", func(t *testing.T) {
		cfg := OAuthConfigFromEntry(keychain.Entry{ClientID: "stored-client"})
		if cfg.ClientID != "stored-client" {
			t.Fatalf("unexpected client ID %q", cfg.ClientID)
		}
		if cfg.TenantID != defaultTenantID {
			t.Fatalf("expected default tenant, got %q", cfg.TenantID)
		}
		if cfg.Scopes != defaultScopes {
			t.Fatalf("expected default scopes, got %q", cfg.Scopes)
		}
	})
}
