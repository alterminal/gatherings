package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// validEnv is a complete environment for Load; individual tests tweak it.
func validEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL":       "postgres://postgres:postgres@127.0.0.1:5432/gatherings_dev",
		"JWT_SECRET":         "0123456789abcdef",
		"OIDC_WELL_KNOWN":    "https://alterminal.com/.well-known/openid-configuration",
		"OIDC_CLIENT_ID":     "pnOdV52Zoh43pLvCJTcqEw",
		"OIDC_CLIENT_SECRET": "secret",
		"OIDC_REDIRECT_URL":  "http://localhost:3000/callback",
	}
}

func setEnv(t *testing.T, env map[string]string) {
	t.Helper()
	// clearEnv covers keys not present in the given map.
	for _, key := range []string{
		"PORT", "DATABASE_DRIVER", "DATABASE_URL", "JWT_SECRET", "SESSION_SECRET", "OIDC_WELL_KNOWN",
		"OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URL",
	} {
		t.Setenv(key, env[key]) // empty string unsets, as read by os.Getenv
	}
}

func TestLoadValid(t *testing.T) {
	env := validEnv()
	setEnv(t, env)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Port != 3000 {
		t.Errorf("Port = %d, want default 3000 when PORT is unset", cfg.Port)
	}
	if cfg.OIDCIssuer != "https://alterminal.com" {
		t.Errorf("OIDCIssuer = %q, want %q", cfg.OIDCIssuer, "https://alterminal.com")
	}
	if cfg.DatabaseURL != env["DATABASE_URL"] {
		t.Errorf("DatabaseURL = %q, want %q", cfg.DatabaseURL, env["DATABASE_URL"])
	}
	if cfg.DatabaseDriver != "postgres" {
		t.Errorf("DatabaseDriver = %q, want default %q when DATABASE_DRIVER is unset", cfg.DatabaseDriver, "postgres")
	}
}

func TestLoadSQLiteDriver(t *testing.T) {
	env := validEnv()
	env["DATABASE_DRIVER"] = " SQLite "
	env["DATABASE_URL"] = "data/gatherings.db"
	setEnv(t, env)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DatabaseDriver != "sqlite" {
		t.Errorf("DatabaseDriver = %q, want %q", cfg.DatabaseDriver, "sqlite")
	}
	if cfg.DatabaseURL != env["DATABASE_URL"] {
		t.Errorf("DatabaseURL = %q, want %q", cfg.DatabaseURL, env["DATABASE_URL"])
	}
}

func TestLoadUnknownDriverRejected(t *testing.T) {
	env := validEnv()
	env["DATABASE_DRIVER"] = "mysql"
	setEnv(t, env)

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "DATABASE_DRIVER") {
		t.Fatalf("Load error = %v, want it to mention DATABASE_DRIVER", err)
	}
}

func TestLoadCustomPort(t *testing.T) {
	env := validEnv()
	env["PORT"] = "8080"
	setEnv(t, env)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Port != 8080 {
		t.Errorf("Port = %d, want 8080", cfg.Port)
	}
}

func TestLoadInvalidPort(t *testing.T) {
	env := validEnv()
	env["PORT"] = "not-a-number"
	setEnv(t, env)

	if _, err := Load(); err == nil {
		t.Fatal("expected error for non-numeric PORT")
	}
}

func TestLoadMissingRequired(t *testing.T) {
	for _, key := range []string{
		"DATABASE_URL", "JWT_SECRET", "OIDC_WELL_KNOWN",
		"OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URL",
	} {
		env := validEnv()
		delete(env, key)
		setEnv(t, env)

		_, err := Load()
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("unset %s: Load error = %v, want it to mention %s", key, err, key)
		}
	}
}

func TestLoadOIDCOptional(t *testing.T) {
	env := validEnv()
	for _, key := range []string{
		"OIDC_WELL_KNOWN", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URL",
	} {
		delete(env, key)
	}
	setEnv(t, env)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.OIDCIssuer != "" {
		t.Errorf("OIDCIssuer = %q, want empty when OIDC is disabled", cfg.OIDCIssuer)
	}
}

func TestLoadLegacySessionSecretFallback(t *testing.T) {
	env := validEnv()
	env["SESSION_SECRET"] = env["JWT_SECRET"]
	delete(env, "JWT_SECRET")
	setEnv(t, env)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.JWTSecret != env["SESSION_SECRET"] {
		t.Errorf("JWTSecret = %q, want the legacy SESSION_SECRET value", cfg.JWTSecret)
	}
}

func TestLoadJWTSecretWinsOverLegacy(t *testing.T) {
	env := validEnv()
	env["SESSION_SECRET"] = "legacy-secret"
	setEnv(t, env)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.JWTSecret != env["JWT_SECRET"] {
		t.Errorf("JWTSecret = %q, want JWT_SECRET to win over SESSION_SECRET", cfg.JWTSecret)
	}
}

func TestLoadWellKnownWithoutSuffixRejected(t *testing.T) {
	env := validEnv()
	env["OIDC_WELL_KNOWN"] = "https://alterminal.com"
	setEnv(t, env)

	_, err := Load()
	if err == nil {
		t.Fatal("expected error when OIDC_WELL_KNOWN lacks the discovery suffix")
	}
}

func TestLoadTrimsTrailingSlash(t *testing.T) {
	env := validEnv()
	env["OIDC_WELL_KNOWN"] = "https://alterminal.com/.well-known/openid-configuration/"
	setEnv(t, env)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.OIDCIssuer != "https://alterminal.com" {
		t.Errorf("OIDCIssuer = %q, want %q", cfg.OIDCIssuer, "https://alterminal.com")
	}
}

// TestLoadEnvFileOverridesEnvironment pins the precedence rule: a .env entry
// wins over an already-set process environment variable.
func TestLoadEnvFileOverridesEnvironment(t *testing.T) {
	setEnv(t, validEnv())

	const fromFile = "postgres://file:file@127.0.0.1:5432/from_env_file"
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("DATABASE_URL="+fromFile+"\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	t.Chdir(dir)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DatabaseURL != fromFile {
		t.Errorf("DatabaseURL = %q, want the .env value %q", cfg.DatabaseURL, fromFile)
	}
}
