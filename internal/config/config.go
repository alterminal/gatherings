// Package config loads application settings from the environment.
//
// Values come from process environment variables; a .env file in the working
// directory is loaded first (if present) so local development keeps all
// connection settings in one place. Entries in .env win over already-set
// process environment variables, so the file is the single source of truth
// whenever it exists.
package config

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/joho/godotenv"

	"gatherings/internal/database"
)

// wellKnownSuffix is appended to an issuer to form the standard OIDC
// discovery document URL.
const wellKnownSuffix = "/.well-known/openid-configuration"

// Config is the fully validated application configuration.
type Config struct {
	// Port the HTTP server listens on.
	Port int

	// DatabaseDriver selects the database: "postgres" (the default) or
	// "sqlite".
	DatabaseDriver string

	// DatabaseURL is the DSN handed to the driver: a PostgreSQL connection
	// URL, or a SQLite database file path.
	DatabaseURL string

	// JWTSecret signs the login JWTs (HS256; hex or raw bytes).
	JWTSecret string

	// OIDC settings for the single sign-on provider. They are optional: when
	// all of them are empty, SSO is disabled and sign-in goes through the
	// local password account (/local-login).
	OIDCWellKnown   string // discovery document URL
	OIDCIssuer      string // derived from WellKnown by trimming the suffix; empty when OIDC is disabled
	OIDCClientID    string
	OIDCSecret      string
	OIDCRedirectURL string
}

// Load reads the environment (after an optional .env file) and validates it.
func Load() (*Config, error) {
	// Overload (not Load) so .env entries replace inherited environment
	// variables; a missing .env is fine and leaves the environment as is.
	_ = godotenv.Overload()

	// JWT_SECRET is the canonical name; SESSION_SECRET is the legacy
	// cookie-store name, still honored so existing .env files keep working.
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		secret = os.Getenv("SESSION_SECRET")
	}

	cfg := &Config{
		DatabaseDriver:  strings.ToLower(strings.TrimSpace(os.Getenv("DATABASE_DRIVER"))),
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		JWTSecret:       secret,
		OIDCWellKnown:   strings.TrimRight(os.Getenv("OIDC_WELL_KNOWN"), "/"),
		OIDCClientID:    os.Getenv("OIDC_CLIENT_ID"),
		OIDCSecret:      os.Getenv("OIDC_CLIENT_SECRET"),
		OIDCRedirectURL: os.Getenv("OIDC_REDIRECT_URL"),
	}
	if cfg.DatabaseDriver == "" {
		cfg.DatabaseDriver = database.Postgres
	}

	var errs []error
	if !slices.Contains(database.Drivers, cfg.DatabaseDriver) {
		errs = append(errs, fmt.Errorf("DATABASE_DRIVER must be one of %s, got %q",
			strings.Join(database.Drivers, ", "), cfg.DatabaseDriver))
	}
	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if cfg.JWTSecret == "" {
		errs = append(errs, errors.New("JWT_SECRET is required"))
	}
	// OIDC is all-or-nothing: either every variable is set (SSO available)
	// or none is (SSO disabled, local password sign-in only). A partial set
	// is a configuration mistake and would only fail at sign-in time.
	oidcVars := []struct {
		name  string
		value string
	}{
		{"OIDC_WELL_KNOWN", cfg.OIDCWellKnown},
		{"OIDC_CLIENT_ID", cfg.OIDCClientID},
		{"OIDC_CLIENT_SECRET", cfg.OIDCSecret},
		{"OIDC_REDIRECT_URL", cfg.OIDCRedirectURL},
	}
	var missingOIDC []string
	for _, v := range oidcVars {
		if v.value == "" {
			missingOIDC = append(missingOIDC, v.name)
		}
	}
	if len(missingOIDC) > 0 && len(missingOIDC) < len(oidcVars) {
		errs = append(errs, fmt.Errorf("OIDC_* variables must be either all set or all empty, missing: %s",
			strings.Join(missingOIDC, ", ")))
	}

	port := os.Getenv("PORT")
	if port == "" {
		cfg.Port = 3000
	} else {
		p, err := strconv.Atoi(port)
		if err != nil || p <= 0 || p > 65535 {
			errs = append(errs, fmt.Errorf("PORT must be a number between 1 and 65535, got %q", port))
		} else {
			cfg.Port = p
		}
	}

	// The issuer is the discovery URL without the standard suffix, e.g.
	// "https://alterminal.com". go-oidc re-derives the discovery URL from
	// the issuer and checks it against the document's own "issuer" claim.
	// It stays empty when OIDC is disabled, which is how the server tells
	// "no SSO configured" apart from "SSO configured but unreachable".
	if cfg.OIDCWellKnown != "" {
		issuer := strings.TrimSuffix(cfg.OIDCWellKnown, wellKnownSuffix)
		if issuer == "" || issuer == cfg.OIDCWellKnown {
			errs = append(errs, fmt.Errorf(
				"OIDC_WELL_KNOWN must end with %q (got %q)", wellKnownSuffix, cfg.OIDCWellKnown))
		}
		cfg.OIDCIssuer = issuer
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return cfg, nil
}
