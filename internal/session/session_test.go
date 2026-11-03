package session

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

var testID = uuid.MustParse("11111111-1111-1111-1111-111111111111")

// signInCookie runs SignIn and returns the single Set-Cookie it produced.
func signInCookie(t *testing.T, s *Store, id uuid.UUID) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if err := s.SignIn(w, r, id); err != nil {
		t.Fatalf("SignIn: %v", err)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d Set-Cookie headers, want 1", len(cookies))
	}
	return cookies[0]
}

func requestWithCookie(c *http.Cookie) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(c)
	return r
}

func TestSignInRoundTrip(t *testing.T) {
	s := New("test-secret")
	c := signInCookie(t, s, testID)

	if c.Name != cookieName {
		t.Errorf("cookie name = %q, want %q", c.Name, cookieName)
	}
	if !c.HttpOnly {
		t.Error("cookie must be HttpOnly")
	}
	if c.MaxAge <= 0 {
		t.Errorf("cookie MaxAge = %d, want a positive TTL", c.MaxAge)
	}
	if got := s.AccountID(requestWithCookie(c)); got != testID {
		t.Errorf("AccountID() = %v, want %v", got, testID)
	}
}

func TestAccountIDWithoutToken(t *testing.T) {
	if got := New("test-secret").AccountID(httptest.NewRequest(http.MethodGet, "/", nil)); got != uuid.Nil {
		t.Errorf("AccountID() = %v, want uuid.Nil", got)
	}
}

func TestAccountIDGarbageToken(t *testing.T) {
	s := New("test-secret")
	r := requestWithCookie(&http.Cookie{Name: cookieName, Value: "not-a-jwt"})
	if got := s.AccountID(r); got != uuid.Nil {
		t.Errorf("AccountID() = %v, want uuid.Nil for garbage token", got)
	}
}

func TestAccountIDWrongSecret(t *testing.T) {
	c := signInCookie(t, New("secret-a"), testID)
	if got := New("secret-b").AccountID(requestWithCookie(c)); got != uuid.Nil {
		t.Errorf("AccountID() = %v, want uuid.Nil for token signed by another secret", got)
	}
}

func TestAccountIDExpired(t *testing.T) {
	now := time.Now()
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Issuer:    issuer,
		Subject:   testID.String(),
		IssuedAt:  jwt.NewNumericDate(now.Add(-2 * time.Hour)),
		ExpiresAt: jwt.NewNumericDate(now.Add(-time.Hour)),
	})
	raw, err := tok.SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	s := New("test-secret")
	r := requestWithCookie(&http.Cookie{Name: cookieName, Value: raw})
	if got := s.AccountID(r); got != uuid.Nil {
		t.Errorf("AccountID() = %v, want uuid.Nil for expired token", got)
	}
}

func TestAccountIDBearerHeader(t *testing.T) {
	s := New("test-secret")
	c := signInCookie(t, s, testID)

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer "+c.Value)
	if got := s.AccountID(r); got != testID {
		t.Errorf("AccountID() = %v, want %v via Bearer header", got, testID)
	}

	// A present-but-malformed Authorization header wins over a valid
	// cookie and means "no token".
	r = requestWithCookie(c)
	r.Header.Set("Authorization", "Basic dXNlcjpwYXNz")
	if got := s.AccountID(r); got != uuid.Nil {
		t.Errorf("AccountID() = %v, want uuid.Nil for non-Bearer Authorization header", got)
	}
}

func TestSignOutClearsCookie(t *testing.T) {
	s := New("test-secret")
	c := signInCookie(t, s, testID)

	w := httptest.NewRecorder()
	if err := s.SignOut(w, requestWithCookie(c)); err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	cleared := w.Result().Cookies()
	if len(cleared) != 1 || cleared[0].Name != cookieName || cleared[0].MaxAge >= 0 || cleared[0].Value != "" {
		t.Fatalf("SignOut Set-Cookie = %+v, want an expired empty %s cookie", cleared, cookieName)
	}
	if got := s.AccountID(requestWithCookie(cleared[0])); got != uuid.Nil {
		t.Errorf("AccountID() = %v, want uuid.Nil after sign-out", got)
	}
}

// guestSignInCookie runs GuestSignIn and returns the single Set-Cookie it
// produced.
func guestSignInCookie(t *testing.T, s *Store, id uuid.UUID) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/checkin/KEY", nil)
	if err := s.GuestSignIn(w, r, id); err != nil {
		t.Fatalf("GuestSignIn: %v", err)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("got %d Set-Cookie headers, want 1", len(cookies))
	}
	return cookies[0]
}

func TestGuestSignInRoundTrip(t *testing.T) {
	s := New("test-secret")
	c := guestSignInCookie(t, s, testID)

	if c.Name != guestCookieName {
		t.Errorf("cookie name = %q, want %q", c.Name, guestCookieName)
	}
	if !c.HttpOnly {
		t.Error("guest cookie must be HttpOnly")
	}
	if c.Path != "/checkin" {
		t.Errorf("guest cookie Path = %q, want /checkin so it only travels on check-in pages", c.Path)
	}
	if c.MaxAge <= 0 {
		t.Errorf("cookie MaxAge = %d, want a positive TTL", c.MaxAge)
	}
	if got := s.GuestID(requestWithCookie(c)); got != testID {
		t.Errorf("GuestID() = %v, want %v", got, testID)
	}
}

func TestGuestIDWithoutToken(t *testing.T) {
	if got := New("test-secret").GuestID(httptest.NewRequest(http.MethodGet, "/checkin/KEY", nil)); got != uuid.Nil {
		t.Errorf("GuestID() = %v, want uuid.Nil", got)
	}
}

// TestGuestAndAccountTokensDoNotCross is the session kinds' firewall: a
// guest token must not authenticate an organizer route and an organizer
// token must not name a guest, even though both share the secret. The
// issuers carry the distinction; each read validates its own.
func TestGuestAndAccountTokensDoNotCross(t *testing.T) {
	s := New("test-secret")
	guest := guestSignInCookie(t, s, testID)
	account := signInCookie(t, s, testID)

	// A guest cookie alone does not sign an organizer in...
	r := requestWithCookie(guest)
	if got := s.AccountID(r); got != uuid.Nil {
		t.Errorf("AccountID() = %v, want uuid.Nil for a guest token", got)
	}
	// ...and an organizer cookie alone does not name a guest.
	r = requestWithCookie(account)
	r.AddCookie(&http.Cookie{Name: guestCookieName, Value: account.Value})
	if got := s.GuestID(r); got != uuid.Nil {
		t.Errorf("GuestID() = %v, want uuid.Nil for an account token in the guest cookie", got)
	}

	// Both cookies on one browser — the host at the door handing their
	// phone to a guest — resolve to their own subjects.
	r = requestWithCookie(guest)
	r.AddCookie(account)
	if got := s.AccountID(r); got != testID {
		t.Errorf("AccountID() = %v, want %v alongside a guest cookie", got, testID)
	}
	if got := s.GuestID(r); got != testID {
		t.Errorf("GuestID() = %v, want %v alongside an account cookie", got, testID)
	}
}

func TestGuestIDGarbageAndForeignSecretTokens(t *testing.T) {
	s := New("test-secret")
	for name, value := range map[string]string{
		"garbage":      "not-a-jwt",
		"wrong secret": guestSignInCookie(t, New("secret-b"), testID).Value,
		"expired":      expiredGuestToken(t),
		"empty value":  "", // malformed token in the cookie
	} {
		r := httptest.NewRequest(http.MethodGet, "/checkin/KEY", nil)
		r.AddCookie(&http.Cookie{Name: guestCookieName, Value: value})
		if got := s.GuestID(r); got != uuid.Nil {
			t.Errorf("%s: GuestID() = %v, want uuid.Nil", name, got)
		}
	}
}

// expiredGuestToken signs a well-formed guest token that lapsed an hour
// ago, to check GuestID honours expiry.
func expiredGuestToken(t *testing.T) string {
	t.Helper()
	now := time.Now()
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Issuer:    guestIssuer,
		Subject:   testID.String(),
		IssuedAt:  jwt.NewNumericDate(now.Add(-2 * time.Hour)),
		ExpiresAt: jwt.NewNumericDate(now.Add(-time.Hour)),
	})
	raw, err := tok.SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return raw
}

func TestGuestSignOutClearsCookie(t *testing.T) {
	s := New("test-secret")
	c := guestSignInCookie(t, s, testID)

	w := httptest.NewRecorder()
	if err := s.GuestSignOut(w, requestWithCookie(c)); err != nil {
		t.Fatalf("GuestSignOut: %v", err)
	}
	cleared := w.Result().Cookies()
	if len(cleared) != 1 || cleared[0].Name != guestCookieName || cleared[0].MaxAge >= 0 || cleared[0].Value != "" {
		t.Fatalf("GuestSignOut Set-Cookie = %+v, want an expired empty %s cookie", cleared, guestCookieName)
	}
	if got := s.GuestID(requestWithCookie(cleared[0])); got != uuid.Nil {
		t.Errorf("GuestID() = %v, want uuid.Nil after sign-out", got)
	}
}
