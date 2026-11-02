// Package auth implements OIDC sign-in (authorization code flow + PKCE).
package auth

import (
	"context"
	"fmt"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// scopes requested from the provider; profile/name and email populate the
// account on first sign-in.
const scopes = "openid profile email"

// Provider bundles the OIDC provider metadata with the OAuth2 client.
type Provider struct {
	oauth2   oauth2.Config
	verifier *oidc.IDTokenVerifier
}

// NewProvider discovers the provider's endpoints from the issuer's
// well-known document. It performs network I/O, so call it once at startup.
func NewProvider(ctx context.Context, issuer, clientID, clientSecret, redirectURL string) (*Provider, error) {
	op, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, fmt.Errorf("discover OIDC provider %s: %w", issuer, err)
	}
	return &Provider{
		oauth2: oauth2.Config{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			RedirectURL:  redirectURL,
			Endpoint:     op.Endpoint(),
			Scopes:       []string{scopes},
		},
		verifier: op.Verifier(&oidc.Config{ClientID: clientID}),
	}, nil
}

// Claims are the ID-token claims the application consumes. Issuer and
// Subject come from the verified token itself, not the JSON payload, so
// they are filled in by the caller.
type Claims struct {
	Email            string `json:"email"`
	EmailVerified    bool   `json:"email_verified"`
	Name             string `json:"name"`
	PreferredUsername string `json:"preferred_username"`
}

// authCodeURL builds the provider authorization URL carrying the given
// state, nonce and PKCE verifier (S256). It is a pure function of the
// endpoints so it can be tested without network access.
func authCodeURL(endpoint oauth2.Endpoint, clientID, redirectURL, state, nonce, verifier string) string {
	cfg := oauth2.Config{
		ClientID:    clientID,
		RedirectURL: redirectURL,
		Endpoint:    endpoint,
		Scopes:      []string{scopes},
	}
	return cfg.AuthCodeURL(state,
		oidc.Nonce(nonce),
		oauth2.S256ChallengeOption(verifier),
	)
}
