package auth

import (
	"net/url"
	"testing"

	"golang.org/x/oauth2"
)

func TestAuthCodeURL(t *testing.T) {
	endpoint := oauth2.Endpoint{
		AuthURL:  "https://alterminal.com/authorize",
		TokenURL: "https://alterminal.com/token",
	}
	raw := authCodeURL(endpoint, "client-1", "http://localhost:3000/callback",
		"state-1", "nonce-1", "verifier-1")

	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse auth URL: %v", err)
	}
	if u.Scheme != "https" || u.Host != "alterminal.com" || u.Path != "/authorize" {
		t.Errorf("auth URL = %q, want https://alterminal.com/authorize", raw)
	}

	q := u.Query()
	want := map[string]string{
		"client_id":             "client-1",
		"redirect_uri":          "http://localhost:3000/callback",
		"response_type":         "code",
		"scope":                 "openid profile email",
		"state":                 "state-1",
		"nonce":                 "nonce-1",
		"code_challenge_method": "S256",
	}
	for key, val := range want {
		if got := q.Get(key); got != val {
			t.Errorf("query %s = %q, want %q", key, got, val)
		}
	}

	// The PKCE challenge must be the S256 hash of the verifier, not the
	// verifier itself.
	if got := q.Get("code_challenge"); got == "" || got == "verifier-1" {
		t.Errorf("code_challenge = %q, want the S256 digest of the verifier", got)
	}
}

func TestSecureEqual(t *testing.T) {
	if !secureEqual("abc", "abc") {
		t.Error("equal strings should compare equal")
	}
	if secureEqual("abc", "abd") || secureEqual("abc", "abcd") || secureEqual("", "a") {
		t.Error("different strings should not compare equal")
	}
}
