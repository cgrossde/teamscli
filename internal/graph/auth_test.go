package graph

import (
	"testing"

	"github.com/cgrossde/teamscli/internal/keychain"
)

func TestOAuthConfigFromEnv(t *testing.T) {
	t.Setenv("TEAMSCLI_CLIENT_ID", "env-client")
	t.Setenv("TEAMSCLI_TENANT_ID", "env-tenant")
	t.Setenv("TEAMSCLI_SCOPES", "Scope.One Scope.Two")

	cfg := OAuthConfigFromEnv()
	if cfg.ClientID != "env-client" || cfg.TenantID != "env-tenant" || cfg.Scopes != "Scope.One Scope.Two" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if cfg.TokenURL != "https://login.microsoftonline.com/env-tenant/oauth2/v2.0/token" {
		t.Fatalf("unexpected token URL %q", cfg.TokenURL)
	}
	if cfg.AuthorizeURL != "https://login.microsoftonline.com/env-tenant/oauth2/v2.0/authorize" {
		t.Fatalf("unexpected authorize URL %q", cfg.AuthorizeURL)
	}
}

func TestOAuthConfigFromEntry(t *testing.T) {
	t.Run("stored config wins over environment", func(t *testing.T) {
		t.Setenv("TEAMSCLI_CLIENT_ID", "env-client")
		t.Setenv("TEAMSCLI_TENANT_ID", "env-tenant")
		t.Setenv("TEAMSCLI_SCOPES", "Env.Scope")

		cfg, ok := OAuthConfigFromEntry(keychain.Entry{
			ClientID: "stored-client",
			TenantID: "stored-tenant",
			Scopes:   "Stored.Scope",
		})
		if !ok {
			t.Fatal("expected stored config to be detected")
		}
		if cfg.ClientID != "stored-client" || cfg.TenantID != "stored-tenant" || cfg.Scopes != "Stored.Scope" {
			t.Fatalf("unexpected config: %+v", cfg)
		}
		if cfg.TokenURL != "https://login.microsoftonline.com/stored-tenant/oauth2/v2.0/token" {
			t.Fatalf("unexpected token URL %q", cfg.TokenURL)
		}
	})

	t.Run("upstream entry has no stored config", func(t *testing.T) {
		if _, ok := OAuthConfigFromEntry(keychain.Entry{}); ok {
			t.Fatal("expected no stored config")
		}
	})

	t.Run("partial config fills defaults", func(t *testing.T) {
		cfg, ok := OAuthConfigFromEntry(keychain.Entry{ClientID: "stored-client"})
		if !ok {
			t.Fatal("expected stored config to be detected")
		}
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
