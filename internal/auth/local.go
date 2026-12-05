package auth

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// The local account is the fallback sign-in for running the app without a
// network: OIDC discovery needs the provider, password sign-in needs only
// the database.
const (
	// LocalLoginEmail is the login name of the seeded local account. It is
	// stored in the unique email column so that provisioning, lookups and
	// the generated API all use one identifier.
	LocalLoginEmail = "local"

	// DefaultLocalLoginPassword is the password the local account is
	// created with. It is only used when the account does not exist yet;
	// create it once and this value no longer applies.
	DefaultLocalLoginPassword = "KHbjb374MS5LE6DD"
)

// localLoginFailedMsg is deliberately the same for an unknown account, an
// account without a password, and a wrong password, so the form cannot be
// used to probe which accounts exist.
const localLoginFailedMsg = "帳號或密碼不正確。"

// dummyHash equalizes the work between "no such account" and "wrong
// password" responses; it is computed on first use so startup stays cheap.
var dummyHash = sync.OnceValue(func() []byte {
	h, err := bcrypt.GenerateFromPassword([]byte("gatherings-local-login-dummy"), bcrypt.DefaultCost)
	if err != nil {
		return nil
	}
	return h
})

// SeedLocalAccount makes sure the local password account exists, creating it
// with password when it does not. An existing account is left untouched, so
// the password is fixed at first start rather than reset on every boot.
// Concurrent starts race on the unique email; the loser keeps the winner's
// account.
func SeedLocalAccount(db *gorm.DB, password string) error {
	var count int64
	if err := db.Model(&model.Account{}).Where("email = ?", LocalLoginEmail).Count(&count).Error; err != nil {
		return fmt.Errorf("count local account: %w", err)
	}
	if count > 0 {
		return nil
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash local password: %w", err)
	}
	hashed := string(hash)
	acc := model.Account{Email: LocalLoginEmail, PasswordHash: &hashed}
	if err := db.Create(&acc).Error; err != nil {
		var count int64
		if e := db.Model(&model.Account{}).Where("email = ?", LocalLoginEmail).Count(&count).Error; e == nil && count > 0 {
			return nil
		}
		return fmt.Errorf("create local account: %w", err)
	}
	return nil
}

// localLoginPage renders the password sign-in form, the offline alternative
// to the OIDC flow.
func (h *Handler) localLoginPage(w http.ResponseWriter, r *http.Request) {
	if h.sessions.AccountID(r) != uuid.Nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	h.render.Render(w, http.StatusOK, "local_login", web.LocalLoginView{})
}

// localLogin checks the submitted account name and password against the
// password-hashed accounts and starts a session on success. Accounts that
// sign in through OIDC carry no hash and are never accepted here.
func (h *Handler) localLogin(w http.ResponseWriter, r *http.Request) {
	if h.sessions.AccountID(r) != uuid.Nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	email := strings.TrimSpace(r.PostFormValue("email"))
	password := r.PostFormValue("password")

	var acc model.Account
	err := h.db.WithContext(r.Context()).
		Where("password_hash IS NOT NULL AND LOWER(email) = ?", strings.ToLower(email)).
		First(&acc).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		// Spend the same time as a real comparison, then fail.
		if hashed := dummyHash(); hashed != nil {
			_ = bcrypt.CompareHashAndPassword(hashed, []byte(password))
		}
		h.localLoginFail(w, r, email)
		return
	case err != nil:
		h.render.Render(w, http.StatusInternalServerError, "error", web.ErrorView{})
		return
	}

	if bcrypt.CompareHashAndPassword([]byte(*acc.PasswordHash), []byte(password)) != nil {
		h.localLoginFail(w, r, email)
		return
	}
	if err := h.sessions.SignIn(w, r, acc.ID); err != nil {
		h.render.Render(w, http.StatusInternalServerError, "error", web.ErrorView{})
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// localLoginFail re-renders the form with the generic message, keeping the
// submitted account name so a typo can be corrected without retyping the
// password.
func (h *Handler) localLoginFail(w http.ResponseWriter, r *http.Request, email string) {
	h.render.Render(w, http.StatusUnauthorized, "local_login", web.LocalLoginView{
		Email: email,
		Error: localLoginFailedMsg,
	})
}
