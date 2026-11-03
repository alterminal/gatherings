package gatherings

// Tests for the guest-facing self check-in page (/checkin/{key}); they
// reuse the helpers from gatherings_test.go within the same package.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"gatherings/internal/model"
)

// checkinWorld is the fixture the check-in page tests share: one banquet
// with two guests and the gathering's check-in key, plus the path of the
// page that key opens. The gathering is named without either guest's
// name so tests can assert the page never leaks the guest list.
type checkinWorld struct {
	banquet *model.Gathering
	wang    *model.Guest
	lee     *model.Guest
	path    string
}

func newCheckinWorld(t *testing.T, db *gorm.DB) checkinWorld {
	t.Helper()

	owner := model.Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	starts := time.Date(2026, 12, 24, 18, 0, 0, 0, time.Local)
	desc := "台北文華東方 3 樓宴會廳"
	w := checkinWorld{
		banquet: &model.Gathering{
			OwnerID:     owner.ID,
			Name:        "文華婚宴",
			Description: &desc,
			StartsAt:    &starts,
		},
	}
	if err := db.Create(w.banquet).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	w.wang = &model.Guest{GatheringID: w.banquet.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA"}
	w.lee = &model.Guest{GatheringID: w.banquet.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB"}
	for _, guest := range []*model.Guest{w.wang, w.lee} {
		if err := db.Create(guest).Error; err != nil {
			t.Fatalf("create guest %s: %v", guest.Name, err)
		}
	}
	key := model.CheckinKey{GatheringID: w.banquet.ID, Key: "8XQ2M7KT"}
	if err := db.Create(&key).Error; err != nil {
		t.Fatalf("create check-in key: %v", err)
	}
	w.path = "/checkin/8XQ2M7KT"
	return w
}

// TestCheckinPageShowsGatheringNotGuests renders the page anonymously —
// guests hold no session — and checks it names the event but none of the
// people on its list: the shared key names the door, and who walked in
// stays unknown until credentials say so. The page also carries no
// navigation: it is a dead end for guests, not a doorway into the app.
func TestCheckinPageShowsGatheringNotGuests(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, w.path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"文華婚宴",
		"台北文華東方 3 樓宴會廳",
		"2026-12-24 18:00",
		"未開始",
		`action="/checkin/8XQ2M7KT"`,
		`name="account"`, `name="password"`,
		"簽到帳號", "簽到密碼",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("check-in page missing %q", want)
		}
	}
	for _, leak := range []string{"王小明", "李小美", "WANG01", "LEE02", "AAAAAA", "BBBBBB"} {
		if strings.Contains(body, leak) {
			t.Errorf("check-in page leaked %q before any credentials were entered", leak)
		}
	}
	for _, nav := range []string{`class="nav"`, `class="brand"`, "登入"} {
		if strings.Contains(body, nav) {
			t.Errorf("check-in page showed navigation %q", nav)
		}
	}
}

// TestCheckinUnknownKey checks that an unrecognized key renders the
// not-found card instead of the form, for both the page and a submission.
func TestCheckinUnknownKey(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	newCheckinWorld(t, db)

	for _, r := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/checkin/NOPE", nil),
		post(t, "/checkin/NOPE", url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}}, nil),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: status = %d, want 404", r.Method, r.URL.Path, rec.Code)
		}
		if body := rec.Body.String(); !strings.Contains(body, "找不到簽到連結") {
			t.Errorf("%s %s: body missing the not-found card", r.Method, r.URL.Path)
		}
	}
}

// TestCheckinSubmitChecksIn submits matching credentials and expects the
// success card naming the guest, plus the check-in time in the database.
func TestCheckinSubmitChecksIn(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	form := url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, w.path, form, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"簽到成功", "王小明", "文華婚宴"} {
		if !strings.Contains(body, want) {
			t.Errorf("success card missing %q", want)
		}
	}

	var got model.Guest
	if err := db.First(&got, w.wang.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.CheckinAt == nil {
		t.Error("guest not marked checked in after submitting matching credentials")
	}
}

// TestCheckinSubmitWrongCredentials checks that a mismatch re-renders the
// form with a message, echoing the account but never any password, and
// checks nobody in.
func TestCheckinSubmitWrongCredentials(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	cases := []struct {
		name string
		form url.Values
	}{
		{"wrong password", url.Values{"account": {"WANG01"}, "password": {"CCCCCC"}}},
		{"wrong account", url.Values{"account": {"NOPE99"}, "password": {"AAAAAA"}}},
		{"other gathering's credentials", url.Values{"account": {"OUTSIDER"}, "password": {"DDDDDD"}}},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, w.path, tc.form, nil))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422", tc.name, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "帳號或密碼不正確") {
			t.Errorf("%s: body missing the mismatch message", tc.name)
		}
		if want := `value="` + tc.form.Get("account") + `"`; !strings.Contains(body, want) {
			t.Errorf("%s: account not echoed back: missing %q", tc.name, want)
		}
		for _, pwd := range []string{tc.form.Get("password"), "AAAAAA", "BBBBBB"} {
			if strings.Contains(body, pwd) {
				t.Errorf("%s: body echoed a password %q", tc.name, pwd)
			}
		}
	}
	var checked int64
	if err := db.Model(&model.Guest{}).
		Where("gathering_id = ? AND checkin_at IS NOT NULL", w.banquet.ID).
		Count(&checked).Error; err != nil {
		t.Fatalf("count checked-in guests: %v", err)
	}
	if checked != 0 {
		t.Errorf("guests checked in after failed submissions = %d, want 0", checked)
	}
}

// TestCheckinSubmitBlankFields expects a validation message rather than a
// credentials mismatch when either field is left empty.
func TestCheckinSubmitBlankFields(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	for _, form := range []url.Values{
		{"account": {""}, "password": {""}},
		{"account": {"WANG01"}, "password": {""}},
		{"account": {""}, "password": {"AAAAAA"}},
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, w.path, form, nil))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("form %v: status = %d, want 422", form, rec.Code)
		}
		if body := rec.Body.String(); !strings.Contains(body, "請輸入簽到帳號與密碼") {
			t.Errorf("form %v: body missing the blank-fields message", form)
		}
	}
}

// TestCheckinKeepsFirstTime pre-checks the guest in from the host side and
// submits again: the page reports the earlier state and the original time
// survives, exactly like the host-operated toggle.
func TestCheckinKeepsFirstTime(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	first := time.Date(2026, 1, 2, 17, 5, 0, 0, time.Local)
	if err := db.Model(w.wang).Update("checkin_at", first).Error; err != nil {
		t.Fatalf("pre-check-in guest: %v", err)
	}

	form := url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, w.path, form, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"已完成簽到", "王小明", "17:05", "無需重複簽到"} {
		if !strings.Contains(body, want) {
			t.Errorf("already-checked-in card missing %q", want)
		}
	}
	if strings.Contains(body, "簽到成功，") {
		t.Error("repeat submission must not claim a fresh check-in")
	}

	var got model.Guest
	if err := db.First(&got, w.wang.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.CheckinAt == nil || !got.CheckinAt.Equal(first) {
		t.Errorf("CheckinAt = %v, want the original %v", got.CheckinAt, first)
	}
}

// TestCheckinAcceptsOtherGuestCredentials documents the page's door
// semantics: the shared key opens the event, and the credentials — not
// the key — name who walked up, so any guest of the gathering checks
// themselves in on the same poster QR.
func TestCheckinAcceptsOtherGuestCredentials(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	form := url.Values{"account": {"LEE02"}, "password": {"BBBBBB"}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, w.path, form, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "李小美") || strings.Contains(body, "王小明") {
		t.Errorf("success card names the wrong guest for submitted credentials: %q", body)
	}

	var lee, wang model.Guest
	if err := db.First(&lee, w.lee.ID).Error; err != nil {
		t.Fatalf("reload submitting guest: %v", err)
	}
	if err := db.First(&wang, w.wang.ID).Error; err != nil {
		t.Fatalf("reload other guest: %v", err)
	}
	if lee.CheckinAt == nil {
		t.Error("submitting guest not marked checked in")
	}
	if wang.CheckinAt != nil {
		t.Error("a guest was checked in by someone else's credentials")
	}
}
