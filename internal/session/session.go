// Package session manages login state via signed JWTs.
//
// Two kinds of visitor get tokens, and their tokens never cross: organizer
// (account) tokens claim issuer "gatherings", guest tokens claim issuer
// "gatherings/guest", and each read validates its own issuer — so a guest
// token opens no organizer page and an organizer token names no guest.
//
// After the OIDC flow succeeds, SignIn mints an HS256 JWT (subject =
// account ID) and stores it in an HttpOnly cookie. After a guest's
// credentials check out at the door, GuestSignIn mints an equivalent token
// (subject = guest ID) in its own cookie, scoped to /checkin — the only
// place a guest's identity matters. The server keeps no state for either
// kind, so restarts do not log anyone out. Only IDs are carried; profile
// data is re-read from the database on every request, which is also what
// neutralizes deleted accounts and guests even though issued tokens cannot
// be revoked before they expire (defaultTTL). API clients may send the
// account token as an "Authorization: Bearer <token>" header instead of the
// cookie; guest tokens are cookie-only, because guests are phones following
// a printed QR code, not API clients.
package session

import (
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	// cookieName is the browser-side cookie holding the organizer's JWT.
	cookieName = "gatherings_token"

	// guestCookieName holds the guest's JWT. It is separate from the
	// organizer cookie so the two sessions coexist on one browser — the
	// host at the door is often signed in as an organizer on the same
	// phone they hand to a guest.
	guestCookieName = "gatherings_guest_token"

	// issuer identifies this application inside account tokens' iss claim.
	issuer = "gatherings"

	// guestIssuer identifies guest tokens. It differs from issuer so a
	// token of one kind never verifies as the other, and it is prefixed
	// with issuer to keep both recognizable as this app's tokens in logs.
	guestIssuer = "gatherings/guest"

	// defaultTTL is how long a login token stays valid; the cookie's
	// MaxAge matches so browser and token expire together.
	defaultTTL = 7 * 24 * time.Hour
)

// Store creates and verifies login JWTs.
type Store struct {
	secret []byte
	ttl    time.Duration
}

// New returns a Store signing tokens with the given secret (any non-empty
// string; typically a hex string generated with `openssl rand -hex 32`).
func New(secret string) *Store {
	return &Store{secret: []byte(secret), ttl: defaultTTL}
}

// AccountID returns the signed-in account, or uuid.Nil when the request
// carries no valid account token. A missing, tampered or expired token —
// or a guest token — counts as not signed in rather than an error.
func (s *Store) AccountID(r *http.Request) uuid.UUID {
	raw := tokenFromRequest(r)
	if raw == "" {
		return uuid.Nil
	}
	return s.subject(raw, issuer)
}

// GuestID returns the guest the request's guest cookie names, or uuid.Nil
// when it carries no valid guest token (an organizer token does not count).
// Unlike AccountID there is no Bearer form: guests are browsers following
// a printed QR code, not API clients.
func (s *Store) GuestID(r *http.Request) uuid.UUID {
	c, err := r.Cookie(guestCookieName)
	if err != nil {
		return uuid.Nil
	}
	return s.subject(c.Value, guestIssuer)
}

// subject verifies raw as a token of the given kind and returns its
// subject as a UUID, or uuid.Nil when it does not verify.
func (s *Store) subject(raw, iss string) uuid.UUID {
	claims, err := s.parse(raw, iss)
	if err != nil {
		return uuid.Nil
	}
	id, err := uuid.Parse(claims.Subject)
	if err != nil {
		return uuid.Nil
	}
	return id
}

// SignIn mints a JWT for the account and sets it as the login cookie on
// the response.
func (s *Store) SignIn(w http.ResponseWriter, r *http.Request, id uuid.UUID) error {
	return s.setToken(w, cookieName, "/", issuer, id)
}

// GuestSignIn mints a JWT for the guest and sets it as the guest cookie on
// the response. The cookie is scoped to /checkin: a guest's identity is
// only meaningful on the check-in pages their event's key opens, so the
// token neither travels with other requests nor could future non-guest
// routes grow to rely on it.
func (s *Store) GuestSignIn(w http.ResponseWriter, r *http.Request, id uuid.UUID) error {
	return s.setToken(w, guestCookieName, "/checkin", guestIssuer, id)
}

// SignOut clears the login cookie on the response. The token itself stays
// valid until it expires; handlers re-check the account on every request,
// so clearing the cookie is what ends the browser's session.
func (s *Store) SignOut(w http.ResponseWriter, r *http.Request) error {
	return clearCookie(w, cookieName, "/")
}

// GuestSignOut clears the guest cookie on the response — the shared-phone
// at the door: the next person to scan the poster QR starts at the
// credential form, not as the previous guest.
func (s *Store) GuestSignOut(w http.ResponseWriter, r *http.Request) error {
	return clearCookie(w, guestCookieName, "/checkin")
}

// setToken mints a token for id with the given issuer and sets it as the
// named cookie, path-scoped, with the cookie's MaxAge matching the token's
// TTL so browser and token expire together.
func (s *Store) setToken(w http.ResponseWriter, name, path, iss string, id uuid.UUID) error {
	now := time.Now()
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Issuer:    iss,
		Subject:   id.String(),
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(s.ttl)),
	})
	signed, err := tok.SignedString(s.secret)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    signed,
		Path:     path,
		MaxAge:   int(s.ttl.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		// Secure stays off because local development runs over plain http on
		// localhost; enable it once the app is served over TLS.
	})
	return nil
}

// clearCookie expires the named cookie on the response.
func clearCookie(w http.ResponseWriter, name, path string) error {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     path,
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// tokenFromRequest picks the raw organizer JWT: the Authorization header
// wins when present (API clients), otherwise the cookie (browsers).
func tokenFromRequest(r *http.Request) string {
	if h := r.Header.Get("Authorization"); h != "" {
		scheme, rest, ok := strings.Cut(h, " ")
		if !ok || !strings.EqualFold(scheme, "bearer") {
			return ""
		}
		return strings.TrimSpace(rest)
	}
	if c, err := r.Cookie(cookieName); err == nil {
		return c.Value
	}
	return ""
}

// parse verifies the signature, algorithm, issuer and expiry. iss selects
// which kind of token is expected.
func (s *Store) parse(raw, iss string) (jwt.RegisteredClaims, error) {
	claims := jwt.RegisteredClaims{}
	_, err := jwt.ParseWithClaims(raw, &claims, func(*jwt.Token) (any, error) {
		return s.secret, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(iss),
		jwt.WithExpirationRequired(),
	)
	return claims, err
}
