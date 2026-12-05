package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"gatherings/internal/model"
)

// newTestMux registers the auth routes on a fresh mux so the tests exercise
// the patterns the server actually serves.
func newTestMux(t *testing.T, db *gorm.DB) (*Handler, *http.ServeMux) {
	t.Helper()
	h := newTestHandler(t, db)
	mux := http.NewServeMux()
	h.Register(mux)
	return h, mux
}

func localLoginForm(email, password string) *http.Request {
	form := url.Values{"email": {email}, "password": {password}}
	req := httptest.NewRequest(http.MethodPost, "/local-login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

func TestSeedLocalAccountCreatesPasswordAccount(t *testing.T) {
	db := testDB(t)
	if err := SeedLocalAccount(db, DefaultLocalLoginPassword); err != nil {
		t.Fatalf("seed local account: %v", err)
	}

	var acc model.Account
	if err := db.First(&acc, "email = ?", LocalLoginEmail).Error; err != nil {
		t.Fatalf("load local account: %v", err)
	}
	if acc.PasswordHash == nil {
		t.Fatal("local account has no password hash")
	}
	if *acc.PasswordHash == DefaultLocalLoginPassword {
		t.Error("password stored in plain text, want a bcrypt hash")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(*acc.PasswordHash), []byte(DefaultLocalLoginPassword)); err != nil {
		t.Errorf("seeded hash does not verify the documented password: %v", err)
	}
	if acc.Label() != LocalLoginEmail {
		t.Errorf("label = %q, want %q", acc.Label(), LocalLoginEmail)
	}
}

func TestSeedLocalAccountKeepsExistingPassword(t *testing.T) {
	db := testDB(t)
	if err := SeedLocalAccount(db, "first-password"); err != nil {
		t.Fatalf("first seed: %v", err)
	}
	if err := SeedLocalAccount(db, "second-password"); err != nil {
		t.Fatalf("second seed: %v", err)
	}

	var count int64
	if err := db.Model(&model.Account{}).Where("email = ?", LocalLoginEmail).Count(&count).Error; err != nil {
		t.Fatalf("count accounts: %v", err)
	}
	if count != 1 {
		t.Errorf("local accounts = %d, want 1", count)
	}

	var acc model.Account
	if err := db.First(&acc, "email = ?", LocalLoginEmail).Error; err != nil {
		t.Fatalf("load local account: %v", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(*acc.PasswordHash), []byte("first-password")); err != nil {
		t.Error("first password no longer verifies; restart must not reset it")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(*acc.PasswordHash), []byte("second-password")); err == nil {
		t.Error("second seed overwrote the password")
	}
}

func TestLocalLoginPageRendersForm(t *testing.T) {
	_, mux := newTestMux(t, testDB(t))

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/local-login", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`action="/local-login"`, `name="email"`, `name="password"`, "本機登入"} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
}

func TestLocalLoginSuccessStartsSession(t *testing.T) {
	db := testDB(t)
	if err := SeedLocalAccount(db, DefaultLocalLoginPassword); err != nil {
		t.Fatalf("seed local account: %v", err)
	}
	h, mux := newTestMux(t, db)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, localLoginForm(LocalLoginEmail, DefaultLocalLoginPassword))

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("status/location = %d %q, want 303 /", rec.Code, rec.Header().Get("Location"))
	}

	var token string
	for _, c := range rec.Result().Cookies() {
		if c.Name == "gatherings_token" && c.Value != "" {
			token = c.Value
		}
	}
	if token == "" {
		t.Fatal("no login cookie set")
	}

	signedIn := httptest.NewRequest(http.MethodGet, "/", nil)
	signedIn.AddCookie(&http.Cookie{Name: "gatherings_token", Value: token})
	if h.sessions.AccountID(signedIn) == uuid.Nil {
		t.Error("login cookie does not name an account")
	}
}

func TestLocalLoginRejectsBadCredentials(t *testing.T) {
	db := testDB(t)
	if err := SeedLocalAccount(db, DefaultLocalLoginPassword); err != nil {
		t.Fatalf("seed local account: %v", err)
	}
	oidcAccount := model.Account{Email: "dan@example.com"}
	if err := db.Create(&oidcAccount).Error; err != nil {
		t.Fatalf("seed OIDC account: %v", err)
	}
	_, mux := newTestMux(t, db)

	cases := map[string]struct{ email, password string }{
		"wrong password":     {LocalLoginEmail, "not-the-password"},
		"empty password":     {LocalLoginEmail, ""},
		"unknown account":    {"nobody", "whatever"},
		"OIDC-only account":  {"dan@example.com", "whatever"},
		"blank account name": {"", DefaultLocalLoginPassword},
	}
	for name, tc := range cases {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, localLoginForm(tc.email, tc.password))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), localLoginFailedMsg) {
			t.Errorf("%s: page does not explain the failure", name)
		}
		for _, c := range rec.Result().Cookies() {
			if c.Name == "gatherings_token" && c.Value != "" {
				t.Errorf("%s: login cookie set on failure", name)
			}
		}
	}
}

func TestLocalLoginRedirectsSignedInVisitor(t *testing.T) {
	db := testDB(t)
	h, mux := newTestMux(t, db)

	acc := model.Account{Email: "host@example.com"}
	if err := db.Create(&acc).Error; err != nil {
		t.Fatalf("seed account: %v", err)
	}
	rec := httptest.NewRecorder()
	if err := h.sessions.SignIn(rec, httptest.NewRequest(http.MethodGet, "/", nil), acc.ID); err != nil {
		t.Fatalf("sign in: %v", err)
	}
	cookies := rec.Result().Cookies()

	req := httptest.NewRequest(http.MethodGet, "/local-login", nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Errorf("status/location = %d %q, want 303 /", rec.Code, rec.Header().Get("Location"))
	}
}

func TestStartWithoutProviderExplainsSSOUnavailable(t *testing.T) {
	_, mux := newTestMux(t, testDB(t))

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/start", nil))

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?error="+errSSO {
		t.Fatalf("status/location = %d %q, want 303 /login?error=%s", rec.Code, rec.Header().Get("Location"), errSSO)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login?error="+errSSO, nil))
	if !strings.Contains(rec.Body.String(), loginErrors[errSSO]) {
		t.Error("login page does not show the SSO-unavailable message")
	}
}
