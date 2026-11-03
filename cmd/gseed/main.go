// Command gseed mints a login JWT cookie for an existing account so browser
// E2E can run without real OIDC credentials. Temporary dev tool; run with
// JWT_SECRET (or the legacy SESSION_SECRET) from .env:
// go run ./cmd/gseed <account-uuid>.
package main

import (
	"fmt"
	"net/http/httptest"
	"os"

	"github.com/google/uuid"

	"gatherings/internal/session"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: gseed <account-uuid>")
		os.Exit(2)
	}
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		secret = os.Getenv("SESSION_SECRET") // legacy name
	}
	if secret == "" {
		fmt.Fprintln(os.Stderr, "JWT_SECRET is required")
		os.Exit(1)
	}
	store := session.New(secret)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	if err := store.SignIn(rec, req, uuid.MustParse(os.Args[1])); err != nil {
		fmt.Fprintln(os.Stderr, "mint:", err)
		os.Exit(1)
	}
	cookie := rec.Result().Cookies()[0]
	fmt.Printf("%s=%s; path=/\n", cookie.Name, cookie.Value)
}
