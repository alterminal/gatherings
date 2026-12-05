package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"gatherings/internal/database"
	"gatherings/internal/model"
	"gatherings/internal/session"
	"gatherings/internal/web"

	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
)

// Error keys passed to /login?error=... after a failed sign-in. The login
// page maps them to user-facing messages; unknown keys are ignored so the
// URL cannot inject arbitrary text into the page.
const (
	errState    = "state"
	errDenied   = "denied"
	errExchange = "exchange"
	errIDToken  = "idtoken"
	errEmail    = "email"
	errSSO      = "sso"
	errInternal = "internal"
)

var loginErrors = map[string]string{
	errState:    "登入階段已過期或不一致，請重新登入。",
	errDenied:   "身份提供者拒絕了登入請求。",
	errExchange: "無法與身份提供者完成登入交換，請稍後再試。",
	errIDToken:  "身份提供者回傳的憑證無效，請重新登入。",
	errEmail:    "身份提供者未提供已驗證的 email，無法登入。",
	errSSO:      "目前無法連線身份提供者（可能沒有網路），請改用本機帳號密碼登入。",
	errInternal: "系統發生錯誤，請稍後再試。",
}

// The flow cookie carries state/nonce/PKCE verifier from /auth/start to
// /callback. It lives only for the duration of one login attempt.
const (
	flowCookieName = "gatherings_oidc_flow"
	flowCookieTTL  = 10 * time.Minute
)

// flow is the per-login-attempt state shared between the two redirects.
type flow struct {
	State    string `json:"state"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
}

// Handler serves the sign-in and account routes.
type Handler struct {
	provider *Provider
	db       *gorm.DB
	sessions *session.Store
	render   *web.Renderer
}

// NewHandler wires the OIDC sign-in routes' dependencies.
func NewHandler(p *Provider, db *gorm.DB, sessions *session.Store, render *web.Renderer) *Handler {
	return &Handler{provider: p, db: db, sessions: sessions, render: render}
}

// Register mounts the routes on mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /login", h.loginPage)
	mux.HandleFunc("GET /local-login", h.localLoginPage)
	mux.HandleFunc("POST /local-login", h.localLogin)
	mux.HandleFunc("GET /auth/start", h.start)
	mux.HandleFunc("GET /callback", h.callback)
	mux.HandleFunc("POST /logout", h.logout)
}

// loginPage renders the sign-in page, optionally explaining a failure
// carried in ?error=.
func (h *Handler) loginPage(w http.ResponseWriter, r *http.Request) {
	if h.sessions.AccountID(r) != uuid.Nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	h.render.Render(w, http.StatusOK, "login", web.LoginView{
		Error: loginErrors[r.URL.Query().Get("error")],
	})
}

// start begins the OIDC flow: it stores state/nonce/verifier in a
// short-lived cookie and redirects to the provider's authorization URL. With
// no provider (discovery failed at startup, e.g. started offline) it sends
// the visitor back to the login page with an explanation instead.
func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	if h.sessions.AccountID(r) != uuid.Nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if h.provider == nil {
		http.Redirect(w, r, "/login?error="+errSSO, http.StatusSeeOther)
		return
	}
	f, err := newFlow()
	if err != nil {
		h.render.Render(w, http.StatusInternalServerError, "error", web.ErrorView{Nav: h.nav(r)})
		return
	}
	b, err := json.Marshal(f)
	if err != nil {
		h.render.Render(w, http.StatusInternalServerError, "error", web.ErrorView{Nav: h.nav(r)})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     flowCookieName,
		Value:    base64.RawURLEncoding.EncodeToString(b),
		Path:     "/",
		MaxAge:   int(flowCookieTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, authCodeURL(
		h.provider.oauth2.Endpoint,
		h.provider.oauth2.ClientID,
		h.provider.oauth2.RedirectURL,
		f.State, f.Nonce, f.Verifier,
	), http.StatusFound)
}

// callback finishes the OIDC flow: it checks state, exchanges the code
// (with PKCE), verifies the ID token (signature, iss, aud, expiry and
// nonce), provisions the account, and starts the session.
func (h *Handler) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		h.loginFail(w, r, errDenied)
		return
	}

	var f flow
	if c, err := r.Cookie(flowCookieName); err == nil {
		if b, err := base64.RawURLEncoding.DecodeString(c.Value); err == nil {
			_ = json.Unmarshal(b, &f)
		}
	}
	if f.State == "" || !secureEqual(q.Get("state"), f.State) {
		h.loginFail(w, r, errState)
		return
	}
	clearFlowCookie(w)

	ctx := r.Context()
	tok, err := h.provider.oauth2.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(f.Verifier))
	if err != nil {
		h.loginFail(w, r, errExchange)
		return
	}
	rawIDToken, ok := tok.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		h.loginFail(w, r, errIDToken)
		return
	}
	idToken, err := h.provider.verifier.Verify(ctx, rawIDToken)
	if err != nil {
		h.loginFail(w, r, errIDToken)
		return
	}
	if idToken.Nonce == "" || !secureEqual(idToken.Nonce, f.Nonce) {
		h.loginFail(w, r, errIDToken)
		return
	}
	var claims Claims
	if err := idToken.Claims(&claims); err != nil {
		h.loginFail(w, r, errIDToken)
		return
	}

	accountID, err := h.provision(ctx, idToken.Issuer, idToken.Subject, claims)
	if err != nil {
		if errors.Is(err, errUnverifiedEmail) {
			h.loginFail(w, r, errEmail)
			return
		}
		h.loginFail(w, r, errInternal)
		return
	}

	if err := h.sessions.SignIn(w, r, accountID); err != nil {
		h.loginFail(w, r, errInternal)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// logout clears the local session. RP-initiated logout through the
// provider is deliberately not wired up yet.
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	_ = h.sessions.SignOut(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// errUnverifiedEmail marks a first-time login whose ID token carries no
// verified email, which is the only handle for creating an account.
var errUnverifiedEmail = errors.New("id token has no verified email claim")

// provision finds or creates the account for a verified identity, retrying
// once when a concurrent login wins the race on a unique constraint.
func (h *Handler) provision(ctx context.Context, issuer, subject string, claims Claims) (uuid.UUID, error) {
	for attempt := 0; attempt < 2; attempt++ {
		id, err := h.provisionOnce(ctx, issuer, subject, claims)
		if err == nil {
			return id, nil
		}
		if !isUniqueViolation(err) {
			return uuid.Nil, err
		}
	}
	return uuid.Nil, errors.New("provisioning still conflicting after retry")
}

// provisionOnce runs one provisioning pass in a transaction:
//
//   - identity known: refresh its provider-side fields and return the account
//   - identity new: require a verified email, then link to the existing
//     account with that email or create a fresh one
func (h *Handler) provisionOnce(ctx context.Context, issuer, subject string, claims Claims) (uuid.UUID, error) {
	now := time.Now()
	var accountID uuid.UUID
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ident model.OIDCIdentity
		err := tx.Where("issuer = ? AND subject = ?", issuer, subject).First(&ident).Error
		switch {
		case err == nil:
			if claims.Email != "" {
				ident.Email = &claims.Email
			}
			ident.LastLoginAt = &now
			if err := tx.Save(&ident).Error; err != nil {
				return err
			}
			accountID = ident.AccountID
			return nil

		case errors.Is(err, gorm.ErrRecordNotFound):
			if claims.Email == "" || !claims.EmailVerified {
				return errUnverifiedEmail
			}
			var acc model.Account
			err := tx.Where("email = ?", claims.Email).First(&acc).Error
			switch {
			case err == nil:
				// Link the new identity to the existing account.
			case errors.Is(err, gorm.ErrRecordNotFound):
				acc = model.Account{Email: claims.Email}
				if claims.Name != "" {
					acc.Name = &claims.Name
				}
				if err := tx.Create(&acc).Error; err != nil {
					return err
				}
			default:
				return err
			}
			link := model.OIDCIdentity{
				Issuer:      issuer,
				Subject:     subject,
				Email:       &claims.Email,
				LastLoginAt: &now,
				AccountID:   acc.ID,
			}
			if err := tx.Create(&link).Error; err != nil {
				return err
			}
			accountID = acc.ID
			return nil

		default:
			return err
		}
	})
	return accountID, err
}

func (h *Handler) loginFail(w http.ResponseWriter, r *http.Request, key string) {
	http.Redirect(w, r, "/login?error="+key, http.StatusSeeOther)
}

// nav builds the navigation bar state for the request. A missing or
// deleted account falls back to the signed-out state rather than
// erroring; the page-level handlers re-read the account anyway.
func (h *Handler) nav(r *http.Request) web.Nav {
	id := h.sessions.AccountID(r)
	if id == uuid.Nil {
		return web.Nav{}
	}
	var acc model.Account
	if err := h.db.WithContext(r.Context()).First(&acc, "id = ?", id).Error; err != nil {
		return web.Nav{}
	}
	return web.Nav{SignedIn: true, Label: acc.Label()}
}

func clearFlowCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     flowCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// newFlow draws fresh state, nonce and PKCE verifier values.
func newFlow() (flow, error) {
	state, err := randomHex(32)
	if err != nil {
		return flow{}, err
	}
	nonce, err := randomHex(32)
	if err != nil {
		return flow{}, err
	}
	return flow{State: state, Nonce: nonce, Verifier: oauth2.GenerateVerifier()}, nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// secureEqual compares strings in constant time.
func secureEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// isUniqueViolation reports a unique-constraint failure, which signals a
// concurrent login created the same rows first.
func isUniqueViolation(err error) bool {
	return database.IsUniqueViolation(err)
}
