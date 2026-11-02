// Package session manages browser sessions via gorilla/sessions cookies.
//
// The whole session lives in an encrypted+signed cookie keyed by
// SessionSecret, so the server keeps no state and restarts do not log
// anyone out. Only the account ID is stored; profile data is re-read
// from the database on every request.
package session

import (
	"net/http"

	"github.com/gorilla/sessions"
	"github.com/google/uuid"
)

const (
	// cookieName is the browser-side session cookie.
	cookieName = "gatherings_session"

	// accountKey holds the signed-in account's UUID inside the session.
	accountKey = "account_id"
)

// Store creates and reads login sessions.
type Store struct {
	store *sessions.CookieStore
}

// New returns a Store secured by the given secret (any non-empty string;
// typically a hex string generated with `openssl rand -hex 32`).
func New(secret string) *Store {
	s := sessions.NewCookieStore([]byte(secret))
	// 64 bytes is the hash key length gorilla recommends for AES-256+
	// HMAC-SHA256; short secrets are stretched by securecookie, so hex
	// secrets of 32 bytes are acceptable for local development.
	s.Options.HttpOnly = true
	s.Options.SameSite = http.SameSiteLaxMode
	// Secure stays off because local development runs over plain http on
	// localhost; enable it once the app is served over TLS.
	return &Store{store: s}
}

// AccountID returns the signed-in account, or uuid.Nil when the request
// has no valid session. A tampered or undecryptable cookie counts as not
// signed in rather than an error.
func (s *Store) AccountID(r *http.Request) uuid.UUID {
	sess, err := s.store.Get(r, cookieName)
	if err != nil {
		return uuid.Nil
	}
	raw, ok := sess.Values[accountKey].(string)
	if !ok {
		return uuid.Nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil
	}
	return id
}

// SignIn persists the account ID into the session cookie on the response.
func (s *Store) SignIn(w http.ResponseWriter, r *http.Request, id uuid.UUID) error {
	sess, err := s.store.Get(r, cookieName)
	if err != nil {
		sess = sessions.NewSession(s.store, cookieName)
		sess.Options = s.store.Options
	}
	sess.Values[accountKey] = id.String()
	return sess.Save(r, w)
}

// SignOut clears the session cookie on the response.
func (s *Store) SignOut(w http.ResponseWriter, r *http.Request) error {
	sess, err := s.store.Get(r, cookieName)
	if err != nil {
		sess = sessions.NewSession(s.store, cookieName)
		sess.Options = s.store.Options
	}
	sess.Options.MaxAge = -1
	return sess.Save(r, w)
}
