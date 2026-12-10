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
// name so tests can assert the page never leaks the guest list, and is
// created already started because the page only records check-ins while
// the event runs — tests for the closed-door cases rewind the status
// themselves.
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
			Status:      model.GatheringStarted,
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
		"已開始",
		`action="/checkin/8XQ2M7KT"`,
		`name="account"`, `name="password"`, `type="text"`,
		"簽到帳號", "簽到密碼",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("check-in page missing %q", want)
		}
	}
	// A password input makes browsers offer to save the credentials and
	// warn about a weak password the guest never chose.
	if strings.Contains(body, `type="password"`) {
		t.Error("check-in page rendered a password input for the check-in code")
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

// TestCheckinPageCustomLabels renames the two credential fields on the
// gathering and checks the page shows the host's wording — and that a
// blank submission asks for those labels instead of 帳號 and 密碼.
func TestCheckinPageCustomLabels(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)
	if err := db.Model(w.banquet).Updates(map[string]any{
		"checkin_account_label":  "姓名",
		"checkin_password_label": "手機末四碼",
	}).Error; err != nil {
		t.Fatalf("update check-in labels: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, w.path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<label for="account">姓名</label>`,
		`<label for="password">手機末四碼</label>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("check-in page missing %q", want)
		}
	}
	for _, unwanted := range []string{"簽到帳號", "簽到密碼"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("check-in page still shows the default label %q", unwanted)
		}
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, w.path, url.Values{}, nil))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("blank submit status = %d, want 422", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "請輸入姓名與手機末四碼") {
		t.Error("blank submission did not ask for the custom labels")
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

// TestCheckinCardShowsTable covers the card's table line: a seated guest
// is told which table to walk to, an unseated one is pointed at the staff
// instead of at a blank, and a table reference from another gathering —
// which only inconsistent data can produce — never leaks its name.
func TestCheckinCardShowsTable(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	submit := func(form url.Values) string {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, w.path, form, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		return rec.Body.String()
	}

	if body := submit(url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}}); !strings.Contains(body, "尚未安排桌次") {
		t.Error("unseated guest's card must point at the staff instead of naming a table")
	}

	table := &model.Table{GatheringID: w.banquet.ID, Name: "第三桌", Seats: 10, Position: 1}
	if err := db.Create(table).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	if err := db.Model(w.lee).Update("table_id", table.ID).Error; err != nil {
		t.Fatalf("seat guest: %v", err)
	}
	body := submit(url.Values{"account": {"LEE02"}, "password": {"BBBBBB"}})
	for _, want := range []string{"您的桌次", "第三桌"} {
		if !strings.Contains(body, want) {
			t.Errorf("seated guest's card missing %q", want)
		}
	}
	if strings.Contains(body, "尚未安排桌次") {
		t.Error("seated guest's card still claims no table was assigned")
	}
	// The table is the card's hero: it is read at the door, so it must
	// come before the guest name/time row rather than under it.
	tableAt, doneAt := strings.Index(body, `class="checkin-table-name"`), strings.Index(body, `class="checkin-done"`)
	if tableAt < 0 || doneAt < 0 || tableAt > doneAt {
		t.Errorf("table block must precede the name/time row (table at %d, done at %d)", tableAt, doneAt)
	}

	other := &model.Gathering{OwnerID: w.banquet.OwnerID, Name: "其他尾牙", Status: model.GatheringStarted}
	if err := db.Create(other).Error; err != nil {
		t.Fatalf("create other gathering: %v", err)
	}
	foreign := &model.Table{GatheringID: other.ID, Name: "別場的桌", Seats: 6, Position: 1}
	if err := db.Create(foreign).Error; err != nil {
		t.Fatalf("create other gathering's table: %v", err)
	}
	if err := db.Model(w.wang).Update("table_id", foreign.ID).Error; err != nil {
		t.Fatalf("point guest at a foreign table: %v", err)
	}
	body = submit(url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}})
	if strings.Contains(body, "別場的桌") {
		t.Error("card leaked another gathering's table name")
	}
	if !strings.Contains(body, "尚未安排桌次") {
		t.Error("a foreign table reference must fall back to the unseated card")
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

// TestCheckinCardShowsTimeInGatheringZone checks the card reads the
// check-in time in the gathering's own zone, not the server's: the same
// instant is 02:05 in Tokyo and 17:05 the day before in UTC.
func TestCheckinCardShowsTimeInGatheringZone(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)
	if err := db.Model(w.banquet).Update("time_zone", "Asia/Tokyo").Error; err != nil {
		t.Fatalf("set gathering zone: %v", err)
	}

	at := time.Date(2026, 1, 2, 17, 5, 0, 0, time.UTC)
	if err := db.Model(w.wang).Update("checkin_at", at).Error; err != nil {
		t.Fatalf("pre-check-in guest: %v", err)
	}

	form := url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, w.path, form, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	// Same Tokyo date renders "02:05" alone; any other day prefixes it
	// with the date — either way read in the gathering's clock.
	if !strings.Contains(body, "02:05") {
		t.Error("card does not show the check-in time in the gathering's zone")
	}
	if strings.Contains(body, "17:05") {
		t.Error("card shows the check-in time in the server's zone")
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

// TestCheckinSubmitRequiresStartedGathering guards the door's timing:
// the poster QR is printable long before the event, but a check-in is
// recorded only while the gathering runs. Submissions before the start
// and after the end are refused without validating credentials or
// starting a guest session.
func TestCheckinSubmitRequiresStartedGathering(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status model.GatheringStatus
		want   string
	}{
		{"not started", model.GatheringNotStarted, checkinNotStartedMsg},
		{"ended", model.GatheringEnded, checkinEndedMsg},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testDB(t)
			srv := newServer(t, db)
			w := newCheckinWorld(t, db)
			if err := db.Model(w.banquet).Update("status", tc.status).Error; err != nil {
				t.Fatalf("set gathering status: %v", err)
			}

			form := url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}}
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, post(t, w.path, form, nil))
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422", rec.Code)
			}
			if body := rec.Body.String(); !strings.Contains(body, tc.want) {
				t.Errorf("refusal missing %q", tc.want)
			}
			for _, c := range rec.Result().Cookies() {
				if c.Name == "gatherings_guest_token" {
					t.Error("refused submission must not start a guest session")
				}
			}
			var checked int64
			if err := db.Model(&model.Guest{}).
				Where("gathering_id = ? AND checkin_at IS NOT NULL", w.banquet.ID).
				Count(&checked).Error; err != nil {
				t.Fatalf("count checked-in guests: %v", err)
			}
			if checked != 0 {
				t.Errorf("checked-in guests = %d, want 0", checked)
			}
		})
	}
}

// TestCheckinSubmitDuringDrawing checks that the drawing phase is still
// part of the running event: guests may keep checking in while the host
// is drawing, so late arrivals join the pool instead of being turned
// away with the pre-start message.
func TestCheckinSubmitDuringDrawing(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)
	if err := db.Model(w.banquet).Update("status", model.GatheringDrawing).Error; err != nil {
		t.Fatalf("set gathering status: %v", err)
	}

	form := url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, w.path, form, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "簽到成功") {
		t.Error("drawing gathering refused a check-in")
	}

	var got model.Guest
	if err := db.First(&got, w.wang.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.CheckinAt == nil {
		t.Error("guest not marked checked in while the gathering was drawing")
	}
}

// guestSessionCookie submits matching credentials on path and returns the
// guest session cookie the success response set.
func guestSessionCookie(t *testing.T, srv http.Handler, path string, form url.Values) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, form, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("submit credentials: status = %d, want 200", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == "gatherings_guest_token" {
			return c
		}
	}
	t.Fatal("successful check-in set no guest session cookie")
	return nil
}

// TestCheckinSubmitStartsGuestSession covers the feature's core: checking
// in sets a guest session cookie, and re-opening the same link with it
// renders the guest's card directly — no form, no retyping — which is
// what staying signed in means at the door.
func TestCheckinSubmitStartsGuestSession(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	c := guestSessionCookie(t, srv, w.path,
		url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}})

	r := httptest.NewRequest(http.MethodGet, w.path, nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"已完成簽到", "王小明", "切換賓客身分"} {
		if !strings.Contains(body, want) {
			t.Errorf("re-visit card missing %q", want)
		}
	}
	if strings.Contains(body, `name="account"`) {
		t.Error("re-visit with a guest session must not show the credential form")
	}
}

// TestCheckinSessionKeepsOriginalTime pre-checks the guest in from the
// host side, then re-visits with a session minted afterwards: the card
// reports the earlier state and the original time survives, exactly like
// a repeat submission does.
func TestCheckinSessionKeepsOriginalTime(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	c := guestSessionCookie(t, srv, w.path,
		url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}})
	first := time.Date(2026, 1, 2, 17, 5, 0, 0, time.Local)
	if err := db.Model(w.wang).Update("checkin_at", first).Error; err != nil {
		t.Fatalf("move check-in time: %v", err)
	}

	r := httptest.NewRequest(http.MethodGet, w.path, nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"已完成簽到", "17:05", "無需重複簽到"} {
		if !strings.Contains(body, want) {
			t.Errorf("re-visit card missing %q", want)
		}
	}
	var got model.Guest
	if err := db.First(&got, w.wang.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.CheckinAt == nil || !got.CheckinAt.Equal(first) {
		t.Errorf("CheckinAt = %v, want the original %v", got.CheckinAt, first)
	}
}

// TestCheckinSessionScopedToGathering checks that a guest session from one
// event does not open another event's page: the guest is looked up within
// the gathering the key resolved to, so a foreign token degrades to the
// credential form and leaks nothing.
func TestCheckinSessionScopedToGathering(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	other := &model.Gathering{OwnerID: w.banquet.OwnerID, Name: "其他尾牙", Status: model.GatheringStarted}
	if err := db.Create(other).Error; err != nil {
		t.Fatalf("create other gathering: %v", err)
	}
	chen := &model.Guest{GatheringID: other.ID, Name: "陳大同", Account: "CHEN03", Password: "CCCCCC"}
	if err := db.Create(chen).Error; err != nil {
		t.Fatalf("create other guest: %v", err)
	}
	if err := db.Create(&model.CheckinKey{GatheringID: other.ID, Key: "OTHERKEY"}).Error; err != nil {
		t.Fatalf("create other key: %v", err)
	}
	c := guestSessionCookie(t, srv, "/checkin/OTHERKEY",
		url.Values{"account": {"CHEN03"}, "password": {"CCCCCC"}})

	r := httptest.NewRequest(http.MethodGet, w.path, nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `name="account"`) {
		t.Error("a foreign event's guest session must fall back to the credential form")
	}
	for _, leak := range []string{"王小明", "陳大同"} {
		if strings.Contains(body, leak) {
			t.Errorf("page leaked guest name %q through a foreign session", leak)
		}
	}
}

// TestCheckinSessionDeletedGuest drops the guest a cookie names and
// re-visits: the page falls back to the credential form rather than
// erroring — a stale token names nobody.
func TestCheckinSessionDeletedGuest(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	c := guestSessionCookie(t, srv, w.path,
		url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}})
	if err := db.Delete(w.wang).Error; err != nil {
		t.Fatalf("delete guest: %v", err)
	}

	r := httptest.NewRequest(http.MethodGet, w.path, nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `name="account"`) {
		t.Error("a deleted guest's session must fall back to the credential form")
	}
	if strings.Contains(body, "王小明") {
		t.Error("page leaked a deleted guest's name")
	}
}

// TestCheckinSessionReChecksInAfterHostUndo documents the re-visit
// semantics: the cookie proves who the guest is, and opening the event's
// check-in page is the intent to be checked in — so after the host undoes
// a check-in, the guest's next visit restores it with a fresh time.
func TestCheckinSessionReChecksInAfterHostUndo(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	c := guestSessionCookie(t, srv, w.path,
		url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}})
	if err := db.Model(w.wang).Update("checkin_at", nil).Error; err != nil {
		t.Fatalf("undo check-in: %v", err)
	}

	r := httptest.NewRequest(http.MethodGet, w.path, nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "簽到成功") {
		t.Error("re-visit after a host undo must check the guest back in")
	}
	var got model.Guest
	if err := db.First(&got, w.wang.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.CheckinAt == nil {
		t.Error("guest not re-checked in on re-visit")
	}
}

// TestCheckinSessionReCheckInRequiresStartedGathering covers the session
// path of the same timing rule: after the host undoes a check-in, a
// re-visit restores it only while the gathering runs. Before the start
// the session guest is held at the credential form with the reason
// instead of being quietly checked back in.
func TestCheckinSessionReCheckInRequiresStartedGathering(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	c := guestSessionCookie(t, srv, w.path,
		url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}})
	if err := db.Model(w.wang).Update("checkin_at", nil).Error; err != nil {
		t.Fatalf("undo check-in: %v", err)
	}
	if err := db.Model(w.banquet).Update("status", model.GatheringNotStarted).Error; err != nil {
		t.Fatalf("rewind gathering status: %v", err)
	}

	r := httptest.NewRequest(http.MethodGet, w.path, nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, checkinNotStartedMsg) || !strings.Contains(body, `name="account"`) {
		t.Error("held session guest must see the credential form with the reason")
	}
	if strings.Contains(body, "王小明") {
		t.Error("page leaked the held guest's name")
	}
	var got model.Guest
	if err := db.First(&got, w.wang.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.CheckinAt != nil {
		t.Error("re-visit before the start must not check the guest in")
	}
}

// TestCheckinCardSurvivesGatheringEnd keeps the card honest: a guest who
// checked in while the event ran still sees it after the host ends the
// event — showing the recorded fact again is not a new check-in.
func TestCheckinCardSurvivesGatheringEnd(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	c := guestSessionCookie(t, srv, w.path,
		url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}})
	var before model.Guest
	if err := db.First(&before, w.wang.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if err := db.Model(w.banquet).Update("status", model.GatheringEnded).Error; err != nil {
		t.Fatalf("end gathering: %v", err)
	}

	r := httptest.NewRequest(http.MethodGet, w.path, nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "已完成簽到") {
		t.Error("an ended event must still show a checked-in guest their card")
	}
	var got model.Guest
	if err := db.First(&got, w.wang.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.CheckinAt == nil || !got.CheckinAt.Equal(*before.CheckinAt) {
		t.Errorf("CheckinAt = %v, want the original %v", got.CheckinAt, before.CheckinAt)
	}
}

// TestCheckinLogoutSwitchesGuest exercises the shared-phone-at-the-door
// flow: clearing the guest session redirects back to the page, which is
// the credential form again — the next person checks in as themselves.
// An unknown key stays a plain 404.
func TestCheckinLogoutSwitchesGuest(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	w := newCheckinWorld(t, db)

	c := guestSessionCookie(t, srv, w.path,
		url.Values{"account": {"WANG01"}, "password": {"AAAAAA"}})

	r := httptest.NewRequest(http.MethodPost, w.path+"/logout", nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != w.path {
		t.Errorf("Location = %q, want %q", loc, w.path)
	}
	var cleared *http.Cookie
	for _, cc := range rec.Result().Cookies() {
		if cc.Name == "gatherings_guest_token" {
			cleared = cc
		}
	}
	if cleared == nil || cleared.MaxAge >= 0 || cleared.Value != "" {
		t.Fatalf("logout Set-Cookie = %+v, want an expired empty guest cookie", cleared)
	}

	r2 := httptest.NewRequest(http.MethodGet, w.path, nil)
	r2.AddCookie(cleared)
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, r2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("status after logout = %d, want 200", rec2.Code)
	}
	body := rec2.Body.String()
	if !strings.Contains(body, `name="account"`) {
		t.Error("page after logout must be the credential form")
	}
	if strings.Contains(body, "王小明") {
		t.Error("page after logout leaked the previous guest's name")
	}

	rec3 := httptest.NewRecorder()
	srv.ServeHTTP(rec3, httptest.NewRequest(http.MethodPost, "/checkin/NOPE/logout", nil))
	if rec3.Code != http.StatusNotFound {
		t.Errorf("logout with unknown key: status = %d, want 404", rec3.Code)
	}
}
