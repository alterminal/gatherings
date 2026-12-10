package gatherings

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gatherings/internal/database"
	"gatherings/internal/model"
	"gatherings/internal/session"
	"gatherings/internal/web"
)

// testSchemaLockKey serializes schema resets across test binaries. go
// test runs package binaries in parallel, and every test below drops and
// re-migrates the same shared database; the key must match the ones in
// internal/model and internal/auth.
const testSchemaLockKey = int64(918273645)

// testDB connects to the local test database and resets the schema,
// mirroring internal/model's test setup (including its
// TEST_DATABASE_DRIVER=sqlite mode).
func testDB(t *testing.T) *gorm.DB {
	t.Helper()

	if os.Getenv("TEST_DATABASE_DRIVER") == database.SQLite {
		// A private database file per test: nothing is shared, so there
		// is no schema to lock or reset.
		db, err := database.Open(database.SQLite, filepath.Join(t.TempDir(), "test.db"), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
		if err != nil {
			t.Fatalf("open sqlite test database: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("get underlying sql.DB: %v", err)
		}
		t.Cleanup(func() { sqlDB.Close() })
		if err := db.AutoMigrate(&model.Account{}, &model.OIDCIdentity{}, &model.Gathering{}, &model.Table{}, &model.GuestGroup{}, &model.Guest{}, &model.GuestGroupMember{}, &model.CheckinKey{}, &model.Gift{}, &model.Prize{}, &model.Winner{}, &model.File{}, &model.GatheringImage{}); err != nil {
			t.Fatalf("auto migrate: %v", err)
		}
		return db
	}

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://postgres:postgres@127.0.0.1:5432/gatherings_test"
	}
	db, err := database.Open(database.Postgres, dsn, &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Skipf("skipping: test database unavailable: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	t.Cleanup(func() { sqlDB.Close() })

	// Hold a session-level advisory lock on a dedicated connection for
	// the whole test: without it another package binary's DROP TABLE
	// races this AutoMigrate and fails with "relation ... does not
	// exist". Cleanup runs LIFO, so the lock releases before sqlDB.Close.
	lockConn, err := sqlDB.Conn(context.Background())
	if err != nil {
		t.Fatalf("schema lock connection: %v", err)
	}
	if _, err := lockConn.ExecContext(context.Background(), "SELECT pg_advisory_lock($1)", testSchemaLockKey); err != nil {
		t.Fatalf("acquire schema lock: %v", err)
	}
	t.Cleanup(func() {
		lockConn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", testSchemaLockKey)
		lockConn.Close()
	})

	// Check-in keys, prizes, gifts, tables, guest groups and guests drop
	// first and migrate last: they reference gatherings (gifts reference
	// guests too, guests reference tables, and check-in keys reference
	// gatherings); guest group memberships reference groups and guests,
	// winners reference gatherings, prizes and guests, and gathering
	// images reference gatherings and files, so they drop before all of
	// those.
	if err := db.Migrator().DropTable(&model.GuestGroupMember{}, &model.GatheringImage{}, &model.Winner{}, &model.CheckinKey{}, &model.Prize{}, &model.Gift{}, &model.Guest{}, &model.GuestGroup{}, &model.Table{}, &model.Gathering{}, &model.OIDCIdentity{}, &model.Account{}, &model.File{}); err != nil {
		t.Fatalf("drop tables: %v", err)
	}
	if err := db.AutoMigrate(&model.Account{}, &model.OIDCIdentity{}, &model.Gathering{}, &model.Table{}, &model.GuestGroup{}, &model.Guest{}, &model.GuestGroupMember{}, &model.CheckinKey{}, &model.Gift{}, &model.Prize{}, &model.Winner{}, &model.File{}, &model.GatheringImage{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	return db
}

// newServer builds the handler stack over the test database.
func newServer(t *testing.T, db *gorm.DB) http.Handler {
	t.Helper()
	render, err := web.NewRenderer()
	if err != nil {
		t.Fatalf("renderer: %v", err)
	}
	mux := http.NewServeMux()
	NewHandler(db, session.New("test-secret"), render).Register(mux)
	return mux
}

// signIn creates an account and returns both it and a request carrying a
// valid session cookie for it.
func signIn(t *testing.T, db *gorm.DB, email string) (*model.Account, *http.Request) {
	t.Helper()
	acc := model.Account{Email: email}
	if err := db.Create(&acc).Error; err != nil {
		t.Fatalf("create account %s: %v", email, err)
	}
	store := session.New("test-secret")
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if err := store.SignIn(w, r, acc.ID); err != nil {
		t.Fatalf("sign in %s: %v", email, err)
	}
	signed := httptest.NewRequest(http.MethodGet, "/", nil)
	signed.Header.Set("Cookie", w.Header().Get("Set-Cookie"))
	return &acc, signed
}

// post builds a form POST to path with the session cookie from base.
func post(t *testing.T, path string, form url.Values, base *http.Request) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if base != nil {
		r.Header.Set("Cookie", base.Header.Get("Cookie"))
	}
	return r
}

// postJSON builds a POST that asks for the API answer — what the edit page's
// fetch sends — with the session cookie from base.
func postJSON(t *testing.T, path string, form url.Values, base *http.Request) *http.Request {
	t.Helper()
	r := post(t, path, form, base)
	r.Header.Set("Accept", "application/json")
	return r
}

// get builds a GET to path with the session cookie from base.
func get(path string, base *http.Request) *http.Request {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	if base != nil {
		r.Header.Set("Cookie", base.Header.Get("Cookie"))
	}
	return r
}

func TestListRequiresSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))

	for _, path := range []string{"/", "/gatherings"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
			t.Errorf("GET %s anonymous = %d %q, want 303 /landing", path, rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestLandingPageIntroducesFeatures(t *testing.T) {
	srv := newServer(t, testDB(t))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/landing", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"活動管理", "賓客管理", "桌次與座位", "門口 QR 自助簽到", "禮金簿",
		"抽獎控制", "抽獎大屏", "現場總覽", "活動匯出與匯入", `href="/login"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("landing page missing %q", want)
		}
	}
	// The page brings its own header and call to action; the app's
	// anonymous header and the signed-in sidebar must stay off it.
	if strings.Contains(body, `<header class="nav">`) || strings.Contains(body, `<aside class="sidebar">`) {
		t.Error("landing page should not render the app navigation")
	}
}

func TestLandingRedirectsSignedIn(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	_, req := signIn(t, db, "host@example.com")

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/landing", req))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Errorf("GET /landing signed in = %d %q, want 303 /", rec.Code, rec.Header().Get("Location"))
	}
}

func TestListShowsOnlyOwnGatherings(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	other, _ := signIn(t, db, "other@example.com")
	for _, g := range []model.Gathering{
		{OwnerID: owner.ID, Name: "主人的婚宴"},
		{OwnerID: other.ID, Name: "別人的尾牙"},
	} {
		if err := db.Create(&g).Error; err != nil {
			t.Fatalf("create gathering: %v", err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings", ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "主人的婚宴") {
		t.Error("list missing the owner's gathering")
	}
	if strings.Contains(body, "別人的尾牙") {
		t.Error("list leaked another owner's gathering")
	}
}

func TestCreateGathering(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	form := url.Values{
		"name":                   {"王小明與李小美的婚宴"},
		"description":            {"台北文華東方"},
		"starts_at":              {"2026-12-24T18:00"},
		"ends_at":                {"2026-12-24T21:30"},
		"use_text_color":         {"1"},
		"text_color":             {"#FFCC00"},
		"fireworks_scale":        {"1.6"},
		"fireworks_sparks":       {"80"},
		"fireworks_spark_scale":  {"2.2"},
		"checkin_account_label":  {"姓名"},
		"checkin_password_label": {"手機末四碼"},
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings", form, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/gatherings" {
		t.Fatalf("status = %d %q, want 303 /gatherings", rec.Code, rec.Header().Get("Location"))
	}

	var g model.Gathering
	if err := db.First(&g, "owner_id = ?", owner.ID).Error; err != nil {
		t.Fatalf("load created gathering: %v", err)
	}
	if g.Name != form.Get("name") {
		t.Errorf("Name = %q, want %q", g.Name, form.Get("name"))
	}
	if g.Description == nil || *g.Description != "台北文華東方" {
		t.Errorf("Description = %v, want the submitted note", g.Description)
	}
	if g.TextColor != "#ffcc00" {
		t.Errorf("TextColor = %q, want the submitted colour in lowercase", g.TextColor)
	}
	if g.CheckinAccountLabel != "姓名" || g.CheckinPasswordLabel != "手機末四碼" {
		t.Errorf("check-in labels = %q/%q, want the submitted wording", g.CheckinAccountLabel, g.CheckinPasswordLabel)
	}
	if g.FireworksScale != 1.6 {
		t.Errorf("FireworksScale = %v, want the submitted 1.6", g.FireworksScale)
	}
	if g.FireworksSparks != 80 {
		t.Errorf("FireworksSparks = %d, want the submitted 80", g.FireworksSparks)
	}
	if g.FireworksSparkScale != 2.2 {
		t.Errorf("FireworksSparkScale = %v, want the submitted 2.2", g.FireworksSparkScale)
	}
	wantStart, _ := time.ParseInLocation(web.DatetimeLocalLayout, "2026-12-24T18:00", time.Local)
	wantEnd, _ := time.ParseInLocation(web.DatetimeLocalLayout, "2026-12-24T21:30", time.Local)
	if !g.StartsAt.Local().Equal(wantStart) || !g.EndsAt.Local().Equal(wantEnd) {
		t.Errorf("times = %v..%v, want %v..%v", g.StartsAt, g.EndsAt, wantStart, wantEnd)
	}

	// An empty optional description stays NULL, not an empty string, and
	// an unticked 使用自訂顏色 leaves the screen's default palette.
	empty := url.Values{"name": {"純名稱活動"}, "description": {"  "}, "text_color": {"#ffffff"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings", empty, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("bare create status = %d, want 303", rec.Code)
	}
	var bare model.Gathering
	if err := db.First(&bare, "name = ?", "純名稱活動").Error; err != nil {
		t.Fatalf("load bare gathering: %v", err)
	}
	if bare.Description != nil || bare.StartsAt != nil || bare.EndsAt != nil {
		t.Errorf("optional fields = %v %v %v, want all NULL", bare.Description, bare.StartsAt, bare.EndsAt)
	}
	if bare.TextColor != "" {
		t.Errorf("TextColor = %q, want it cleared without 使用自訂顏色", bare.TextColor)
	}
	// Left empty, the check-in labels fall back to the page's defaults.
	if bare.CheckinAccountLabel != "" || bare.CheckinPasswordLabel != "" {
		t.Errorf("check-in labels = %q/%q, want them empty", bare.CheckinAccountLabel, bare.CheckinPasswordLabel)
	}
	// Left empty, the fireworks keep the default size.
	if bare.FireworksScale != model.DefaultFireworksScale {
		t.Errorf("FireworksScale = %v, want the default %v", bare.FireworksScale, model.DefaultFireworksScale)
	}
	if bare.FireworksSparks != model.DefaultFireworksSparks {
		t.Errorf("FireworksSparks = %d, want the default %d", bare.FireworksSparks, model.DefaultFireworksSparks)
	}
	if bare.FireworksSparkScale != model.DefaultFireworksSparkScale {
		t.Errorf("FireworksSparkScale = %v, want the default %v", bare.FireworksSparkScale, model.DefaultFireworksSparkScale)
	}
	if bare.CheckinAccountFieldLabel() != "簽到帳號" || bare.CheckinPasswordFieldLabel() != "簽到密碼" {
		t.Errorf("default labels = %q/%q, want 簽到帳號/簽到密碼", bare.CheckinAccountFieldLabel(), bare.CheckinPasswordFieldLabel())
	}
}

// 活動可指定自己的時區：表單的開始與結束時間以該時區解讀，編輯表單與
// 列表也以同一時區回填與顯示。
func TestGatheringTimeZone(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, req := signIn(t, db, "owner@example.com")
	form := url.Values{
		"name":      {"東京婚宴"},
		"time_zone": {"Asia/Tokyo"},
		"starts_at": {"2026-12-24T18:00"},
		"ends_at":   {"2026-12-24T21:30"},
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings", form, req))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create status = %d, want 303", rec.Code)
	}
	var g model.Gathering
	if err := db.First(&g, "owner_id = ?", owner.ID).Error; err != nil {
		t.Fatalf("load created gathering: %v", err)
	}
	if g.TimeZone != "Asia/Tokyo" {
		t.Errorf("TimeZone = %q, want the submitted Asia/Tokyo", g.TimeZone)
	}
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatalf("load Asia/Tokyo: %v", err)
	}
	wantStart := time.Date(2026, 12, 24, 18, 0, 0, 0, tokyo)
	if g.StartsAt == nil || !g.StartsAt.Equal(wantStart) {
		t.Errorf("StartsAt = %v, want %v (18:00 in Asia/Tokyo)", g.StartsAt, wantStart)
	}

	// The edit form prefills the wall clock and the zone it is read in.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings/"+g.ID.String()+"/edit", req))
	body := rec.Body.String()
	for _, want := range []string{`value="2026-12-24T18:00"`, `value="Asia/Tokyo"`} {
		if !strings.Contains(body, want) {
			t.Errorf("edit form missing %q", want)
		}
	}

	// The list shows the schedule in the gathering's own zone, naming it.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings", req))
	if body := rec.Body.String(); !strings.Contains(body, "2026-12-24 18:00") || !strings.Contains(body, "（Asia/Tokyo）") {
		t.Errorf("list missing the schedule in Asia/Tokyo: %s", body)
	}

	// Switching the zone re-reads the same wall clock in the new one.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings/"+g.ID.String(), url.Values{
		"name":      {"東京婚宴"},
		"time_zone": {"Asia/Taipei"},
		"starts_at": {"2026-12-24T18:00"},
		"ends_at":   {"2026-12-24T21:30"},
	}, req))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update status = %d, want 303", rec.Code)
	}
	if err := db.First(&g, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	taipei, err := time.LoadLocation("Asia/Taipei")
	if err != nil {
		t.Fatalf("load Asia/Taipei: %v", err)
	}
	wantStart = time.Date(2026, 12, 24, 18, 0, 0, 0, taipei)
	if g.TimeZone != "Asia/Taipei" || g.StartsAt == nil || !g.StartsAt.Equal(wantStart) {
		t.Errorf("after zone change TimeZone/StartsAt = %q/%v, want Asia/Taipei/%v", g.TimeZone, g.StartsAt, wantStart)
	}
}

// The edit page saves over the API: the refreshed form comes back as JSON so
// the host stays on the page, and the answer carries the stored name for the
// sidebar. A refused save answers the same shape with the message, and a
// plain form post still redirects to the list.
func TestUpdateAnswersTheEditPageInPlace(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, req := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "舊名稱"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	path := "/gatherings/" + g.ID.String()

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postJSON(t, path, url.Values{"name": {"新名稱"}}, req))
	if rec.Code != http.StatusOK {
		t.Fatalf("save status = %d, want 200 (the page stays)", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want JSON", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	var saved struct {
		HTML  string `json:"html"`
		Name  string `json:"name"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode answer: %v (%s)", err, rec.Body.String())
	}
	for _, want := range []string{
		"已儲存。",
		`value="新名稱"`,
		`data-stay="1"`,
		`action="` + path + `"`,
		"儲存變更",
	} {
		if !strings.Contains(saved.HTML, want) {
			t.Errorf("refreshed form missing %q", want)
		}
	}
	// The answer is the form body only: the layout (sidebar, sign-out,
	// scripts) stays the page's own.
	for _, notWant := range []string{"登出", `<aside class="sidebar">`, "<script"} {
		if strings.Contains(saved.HTML, notWant) {
			t.Errorf("refreshed form should not carry the layout, found %q", notWant)
		}
	}
	if saved.Name != "新名稱" || saved.Title != "編輯活動" {
		t.Errorf("answer name/title = %q/%q, want 新名稱/編輯活動", saved.Name, saved.Title)
	}
	var got model.Gathering
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.Name != "新名稱" {
		t.Errorf("Name = %q, want 新名稱", got.Name)
	}

	// A refused save keeps the page too: 422 with the message in the body.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, postJSON(t, path, url.Values{"name": {"   "}}, req))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("refused save status = %d, want 422", rec.Code)
	}
	var refused struct {
		HTML string `json:"html"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refused); err != nil {
		t.Fatalf("decode refused answer: %v (%s)", err, rec.Body.String())
	}
	if !strings.Contains(refused.HTML, "請輸入活動名稱。") {
		t.Errorf("refused answer missing the message: %s", refused.HTML)
	}
	if strings.Contains(refused.HTML, "已儲存") {
		t.Error("refused answer claims the save succeeded")
	}
	if refused.Name != "" {
		t.Errorf("refused answer name = %q, want empty so the sidebar is left alone", refused.Name)
	}

	// The no-JavaScript post keeps its redirect.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, url.Values{"name": {"再改一次"}}, req))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/gatherings" {
		t.Fatalf("plain post = %d %q, want 303 /gatherings", rec.Code, rec.Header().Get("Location"))
	}
}

func TestCreateValidation(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	_, req := signIn(t, db, "owner@example.com")
	cases := []struct {
		name  string
		form  url.Values
		error string // expected message snippet
	}{
		{
			name:  "missing name",
			form:  url.Values{"name": {"   "}, "starts_at": {"2026-12-24T18:00"}},
			error: "請輸入活動名稱",
		},
		{
			name:  "bad start format",
			form:  url.Values{"name": {"活動"}, "starts_at": {"2026/12/24 18:00"}},
			error: "開始時間格式不正確",
		},
		{
			name:  "bad end format",
			form:  url.Values{"name": {"活動"}, "ends_at": {"not-a-date"}},
			error: "結束時間格式不正確",
		},
		{
			name:  "end before start",
			form:  url.Values{"name": {"活動"}, "starts_at": {"2026-12-24T18:00"}, "ends_at": {"2026-12-24T17:00"}},
			error: "結束時間必須晚於開始時間",
		},
		{
			name:  "unknown time zone",
			form:  url.Values{"name": {"活動"}, "time_zone": {"Mars/Olympus"}},
			error: "時區代碼不正確",
		},
		{
			name:  "bad text colour",
			form:  url.Values{"name": {"活動"}, "use_text_color": {"1"}, "text_color": {"royalblue"}},
			error: "文字顏色格式不正確",
		},
		{
			name:  "fireworks scale out of range",
			form:  url.Values{"name": {"活動"}, "fireworks_scale": {"3"}},
			error: "煙花大小必須是 0.5 到 2",
		},
		{
			name:  "fireworks sparks out of range",
			form:  url.Values{"name": {"活動"}, "fireworks_sparks": {"5"}},
			error: "火花數必須是 12 到 200 的整數",
		},
		{
			name:  "fireworks spark size out of range",
			form:  url.Values{"name": {"活動"}, "fireworks_spark_scale": {"4"}},
			error: "火花大小必須是 0.5 到 3",
		},
		{
			name:  "fireworks spark size not a number",
			form:  url.Values{"name": {"活動"}, "fireworks_spark_scale": {"fat"}},
			error: "火花大小必須是 0.5 到 3",
		},
		{
			name:  "fireworks sparks not an integer",
			form:  url.Values{"name": {"活動"}, "fireworks_sparks": {"4.5"}},
			error: "火花數必須是 12 到 200 的整數",
		},
		{
			name:  "fireworks scale not a number",
			form:  url.Values{"name": {"活動"}, "fireworks_scale": {"big"}},
			error: "煙花大小必須是 0.5 到 2",
		},
		{
			name:  "check-in account label too long",
			form:  url.Values{"name": {"活動"}, "checkin_account_label": {strings.Repeat("字", 256)}},
			error: "簽到帳號標籤不得超過 255 字",
		},
		{
			name:  "check-in password label too long",
			form:  url.Values{"name": {"活動"}, "checkin_password_label": {strings.Repeat("字", 256)}},
			error: "簽到密碼標籤不得超過 255 字",
		},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, "/gatherings", tc.form, req))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422", tc.name, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, tc.error) {
			t.Errorf("%s: body missing error %q", tc.name, tc.error)
		}
		// The submitted name is echoed back so the user does not retype it.
		if name := tc.form.Get("name"); name != "" && !strings.Contains(body, name) {
			t.Errorf("%s: body missing echoed name %q", tc.name, name)
		}
	}

	var count int64
	if err := db.Model(&model.Gathering{}).Count(&count).Error; err != nil {
		t.Fatalf("count gatherings: %v", err)
	}
	if count != 0 {
		t.Errorf("gatherings stored after invalid submissions = %d, want 0", count)
	}
}

func TestNewForm(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	_, req := signIn(t, db, "owner@example.com")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings/new", req))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"建立活動", `action="/gatherings"`, `type="datetime-local"`, `name="fireworks_scale"`, `name="fireworks_sparks"`, `name="fireworks_spark_scale"`, "登出"} {
		if !strings.Contains(body, want) {
			t.Errorf("create form missing %q", want)
		}
	}
	if strings.Contains(body, "刪除活動") {
		t.Error("create form must not render the delete button")
	}
}

func TestEditAndUpdate(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, req := signIn(t, db, "owner@example.com")
	starts := time.Date(2026, 12, 24, 18, 0, 0, 0, time.Local)
	g := model.Gathering{
		OwnerID: owner.ID, Name: "舊名稱", StartsAt: &starts, TextColor: "#ffffff", FireworksScale: 0.7, FireworksSparks: 64, FireworksSparkScale: 1.6,
		CheckinAccountLabel: "姓名", CheckinPasswordLabel: "生日",
	}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// The edit form is prefilled with the stored values.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings/"+g.ID.String()+"/edit", req))
	if rec.Code != http.StatusOK {
		t.Fatalf("edit form status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"舊名稱", `value="2026-12-24T18:00"`, "/gatherings/" + g.ID.String() + "/delete", `value="#ffffff"`, `value="1" checked`, `value="姓名"`, `value="生日"`, `value="0.7"`, `value="64"`, `value="1.6"`} {
		if !strings.Contains(body, want) {
			t.Errorf("edit form missing %q", want)
		}
	}
	// The form page keeps the signed-in nav state (the layout renders a
	// signed-out bar when Nav is left zero).
	if !strings.Contains(body, "登出") || !strings.Contains(body, "owner@example.com") {
		t.Error("edit form rendered a signed-out navigation bar")
	}

	// Update renames and clears the schedule.
	form := url.Values{"name": {"新名稱"}, "starts_at": {""}, "ends_at": {""}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings/"+g.ID.String(), form, req))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/gatherings" {
		t.Fatalf("update status = %d %q, want 303 /gatherings", rec.Code, rec.Header().Get("Location"))
	}
	var got model.Gathering
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.Name != "新名稱" {
		t.Errorf("Name = %q, want 新名稱", got.Name)
	}
	if got.StartsAt != nil {
		t.Errorf("StartsAt = %v, want cleared", got.StartsAt)
	}
	// Without 使用自訂顏色 the colour is cleared too, back to the screen's
	// default palette.
	if got.TextColor != "" {
		t.Errorf("TextColor = %q, want cleared with the unticked box", got.TextColor)
	}
	// Omitting the labels clears them, back to the page's defaults.
	if got.CheckinAccountLabel != "" || got.CheckinPasswordLabel != "" {
		t.Errorf("check-in labels = %q/%q, want them cleared when omitted", got.CheckinAccountLabel, got.CheckinPasswordLabel)
	}

	// Omitting 中獎煙花大小 resets it to the default size, and likewise
	// the spark count back to its default.
	if got.FireworksScale != model.DefaultFireworksScale {
		t.Errorf("FireworksScale = %v, want the default %v when omitted", got.FireworksScale, model.DefaultFireworksScale)
	}
	if got.FireworksSparks != model.DefaultFireworksSparks {
		t.Errorf("FireworksSparks = %d, want the default %d when omitted", got.FireworksSparks, model.DefaultFireworksSparks)
	}
	if got.FireworksSparkScale != model.DefaultFireworksSparkScale {
		t.Errorf("FireworksSparkScale = %v, want the default %v when omitted", got.FireworksSparkScale, model.DefaultFireworksSparkScale)
	}

	// Ticking the box stores the picked colour.
	withColor := url.Values{"name": {"新名稱"}, "use_text_color": {"1"}, "text_color": {"#123456"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings/"+g.ID.String(), withColor, req))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update with colour status = %d, want 303", rec.Code)
	}
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.TextColor != "#123456" {
		t.Errorf("TextColor = %q, want #123456", got.TextColor)
	}

	// A submitted 中獎煙花大小 and 火花數 are stored as typed.
	withScale := url.Values{"name": {"新名稱"}, "fireworks_scale": {"1.9"}, "fireworks_sparks": {"150"}, "fireworks_spark_scale": {"2.4"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings/"+g.ID.String(), withScale, req))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update with fireworks scale status = %d, want 303", rec.Code)
	}
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.FireworksScale != 1.9 {
		t.Errorf("FireworksScale = %v, want 1.9", got.FireworksScale)
	}
	if got.FireworksSparks != 150 {
		t.Errorf("FireworksSparks = %d, want 150", got.FireworksSparks)
	}
	if got.FireworksSparkScale != 2.4 {
		t.Errorf("FireworksSparkScale = %v, want 2.4", got.FireworksSparkScale)
	}
}

func TestOwnershipEnforced(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, _ := signIn(t, db, "owner@example.com")
	_, intruderReq := signIn(t, db, "intruder@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "主人的活動"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	base := "/gatherings/" + g.ID.String()

	requests := []*http.Request{
		get(base+"/edit", intruderReq),
		post(t, base, url.Values{"name": {"搶來的"}}, intruderReq),
		post(t, base+"/delete", url.Values{}, intruderReq),
		get("/gatherings/"+uuid.New().String()+"/edit", intruderReq),
		get("/gatherings/not-a-uuid/edit", intruderReq),
	}
	for i, r := range requests {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("request %d (%v %s): status = %d, want 404", i, r.Method, r.URL.Path, rec.Code)
		}
	}

	var count int64
	if err := db.Model(&model.Gathering{}).Where("id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count gatherings: %v", err)
	}
	if count != 1 {
		t.Errorf("gathering after foreign access = %d rows, want 1", count)
	}
}

func TestDeleteGathering(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, req := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "將被刪除"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings/"+g.ID.String()+"/delete", url.Values{}, req))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/gatherings" {
		t.Fatalf("delete status = %d %q, want 303 /gatherings", rec.Code, rec.Header().Get("Location"))
	}

	var count int64
	if err := db.Model(&model.Gathering{}).Where("id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count gatherings: %v", err)
	}
	if count != 0 {
		t.Errorf("gathering rows after delete = %d, want 0", count)
	}
}

func TestDeletedAccountSignedOut(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	acc, req := signIn(t, db, "deleted@example.com")
	if err := db.Delete(acc).Error; err != nil {
		t.Fatalf("delete account: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings", req))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Fatalf("status = %d %q, want 303 /landing", rec.Code, rec.Header().Get("Location"))
	}
	if rec.Header().Get("Set-Cookie") == "" {
		t.Error("expected the stale session cookie to be cleared on the response")
	}
}

// 大屏簽到 QR 碼 是活動設定的一個勾選項：建立與編輯都寫入，編輯表單勾回
// 目前的狀態，取消勾選就關掉。
func TestScreenQRCodeSetting(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings", url.Values{"name": {"尾牙"}, "screen_qr_code": {"1"}}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create status = %d, want 303", rec.Code)
	}
	var g model.Gathering
	if err := db.First(&g, "owner_id = ?", owner.ID).Error; err != nil {
		t.Fatalf("load created gathering: %v", err)
	}
	if !g.ScreenQRCode {
		t.Error("ScreenQRCode = false, want the ticked 大屏簽到 QR 碼 saved")
	}

	// A gathering created without the tick keeps the corner switched off.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings", url.Values{"name": {"不提 QR"}}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("bare create status = %d, want 303", rec.Code)
	}
	var bare model.Gathering
	if err := db.First(&bare, "name = ?", "不提 QR").Error; err != nil {
		t.Fatalf("load bare gathering: %v", err)
	}
	if bare.ScreenQRCode {
		t.Error("ScreenQRCode = true, want it off unless the box is ticked")
	}

	// The edit form ticks the box back from the stored setting.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings/"+g.ID.String()+"/edit", ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("edit form status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `id="screen_qr_code" name="screen_qr_code" type="checkbox" value="1" checked`) {
		t.Error("edit form did not tick 大屏簽到 QR 碼")
	}

	// Unticking it saves the switch off again.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings/"+g.ID.String(), url.Values{"name": {"尾牙"}}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update status = %d, want 303", rec.Code)
	}
	if err := db.First(&g, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if g.ScreenQRCode {
		t.Error("ScreenQRCode = true after unticking the box")
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings/"+g.ID.String()+"/edit", ownerReq))
	if strings.Contains(rec.Body.String(), `name="screen_qr_code" type="checkbox" value="1" checked`) {
		t.Error("edit form still ticks the cleared 大屏簽到 QR 碼")
	}
}
