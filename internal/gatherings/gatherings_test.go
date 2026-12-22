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
		dsn = "postgres://postgres:***@127.0.0.1:5432/gatherings_test"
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
	web.RegisterSPAAssets(mux)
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

// put builds a form PUT to path with the session cookie from base.
func put(t *testing.T, path string, form url.Values, base *http.Request) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodPut, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if base != nil {
		r.Header.Set("Cookie", base.Header.Get("Cookie"))
	}
	return r
}

// deleteReq builds a DELETE to path with the session cookie from base.
func deleteReq(t *testing.T, path string, base *http.Request) *http.Request {
	t.Helper()
	r := httptest.NewRequest(http.MethodDelete, path, nil)
	if base != nil {
		r.Header.Set("Cookie", base.Header.Get("Cookie"))
	}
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

// decode reads a JSON response body into v.
func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode JSON response %q: %v", rec.Body.String(), err)
	}
}

// apiError extracts the {"error": "..."} message of a failed API answer.
func apiError(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	decode(t, rec, &body)
	return body.Error
}

// TestSPARoutesServeTheAppShell checks that the routes the React front end
// took over answer with its index.html (or the build-required notice when
// dist/ has not been built), while unmigrated pages keep rendering from
// templates.
func TestSPARoutesServeTheAppShell(t *testing.T) {
	srv := newServer(t, testDB(t))

	paths := []string{
		"/", "/gatherings", "/landing", "/gatherings/new",
		"/gatherings/" + uuid.New().String() + "/edit",
		"/gatherings/" + uuid.New().String() + "/dashboard",
		"/gatherings/" + uuid.New().String() + "/images",
		"/gatherings/" + uuid.New().String() + "/tables",
		"/gatherings/" + uuid.New().String() + "/tables/new",
		"/gatherings/" + uuid.New().String() + "/tables/batch",
		"/gatherings/" + uuid.New().String() + "/tables/" + uuid.New().String() + "/edit",
		"/gatherings/" + uuid.New().String() + "/guests",
		"/gatherings/" + uuid.New().String() + "/guests/new",
		"/gatherings/" + uuid.New().String() + "/guests/import",
		"/gatherings/" + uuid.New().String() + "/guests/" + uuid.New().String() + "/edit",
		"/gatherings/" + uuid.New().String() + "/prizes",
		"/gatherings/" + uuid.New().String() + "/prizes/new",
		"/gatherings/" + uuid.New().String() + "/prizes/import",
		"/gatherings/" + uuid.New().String() + "/prizes/" + uuid.New().String() + "/edit",
		"/gatherings/" + uuid.New().String() + "/testdata",
	}
	for _, path := range paths {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
			t.Errorf("GET %s = %d, want 200 (built) or 503 (front end not built)", path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("GET %s Content-Type = %q, want text/html", path, ct)
		}
		if !strings.Contains(rec.Body.String(), "Gatherings") {
			t.Errorf("GET %s body does not look like the app shell", path)
		}
	}

	// 匯入活動頁尚未遷移，仍由 Go 樣板提供：匿名者被導向 /landing。
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/gatherings/import", nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Errorf("GET /gatherings/import anonymous = %d %q, want 303 /landing", rec.Code, rec.Header().Get("Location"))
	}
}

func TestSessionAPI(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/session", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("anonymous session status = %d, want 200", rec.Code)
	}
	var anon apiSessionResponse
	decode(t, rec, &anon)
	if anon.SignedIn || anon.Label != "" {
		t.Errorf("anonymous session = %+v, want signed out", anon)
	}

	acc, req := signIn(t, db, "owner@example.com")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/api/session", req))
	var signed apiSessionResponse
	decode(t, rec, &signed)
	if !signed.SignedIn || signed.Label != acc.Label() {
		t.Errorf("signed-in session = %+v, want %q", signed, acc.Label())
	}
}

func TestAPIRequiresSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))
	id := uuid.New().String()

	requests := []*http.Request{
		httptest.NewRequest(http.MethodGet, "/api/gatherings", nil),
		post(t, "/api/gatherings", url.Values{"name": {"活動"}}, nil),
		httptest.NewRequest(http.MethodGet, "/api/gatherings/"+id, nil),
		put(t, "/api/gatherings/"+id, url.Values{"name": {"活動"}}, nil),
		deleteReq(t, "/api/gatherings/"+id, nil),
		httptest.NewRequest(http.MethodGet, "/api/gatherings/"+id+"/dashboard", nil),
		post(t, "/api/gatherings/"+id+"/status", url.Values{"status": {"started"}}, nil),
	}
	for _, r := range requests {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous = %d, want 401", r.Method, r.URL.Path, rec.Code)
		}
		if msg := apiError(t, rec); msg == "" {
			t.Errorf("%s %s: missing error message", r.Method, r.URL.Path)
		}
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
	srv.ServeHTTP(rec, get("/api/gatherings", ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body apiGatheringsResponse
	decode(t, rec, &body)
	if len(body.Gatherings) != 1 || body.Gatherings[0].Name != "主人的婚宴" {
		t.Errorf("gatherings = %+v, want only the owner's 主人的婚宴", body.Gatherings)
	}
	if body.Gatherings[0].Schedule != "時間未定" {
		t.Errorf("schedule = %q, want 時間未定", body.Gatherings[0].Schedule)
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
	srv.ServeHTTP(rec, post(t, "/api/gatherings", form, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s), want 201", rec.Code, rec.Body.String())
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

	// The answer carries the created gathering back in form shapes.
	var detail apiGatheringDetail
	decode(t, rec, &detail)
	if detail.ID != g.ID.String() || detail.Name != "王小明與李小美的婚宴" || detail.FireworksScale != "1.6" || detail.FireworksSparks != "80" {
		t.Errorf("response detail = %+v, want the stored values", detail)
	}

	// An empty optional description stays NULL, not an empty string, and
	// an unticked 使用自訂顏色 leaves the screen's default palette.
	empty := url.Values{"name": {"純名稱活動"}, "description": {"  "}, "text_color": {"#ffffff"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/api/gatherings", empty, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("bare create status = %d, want 201", rec.Code)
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
	srv.ServeHTTP(rec, post(t, "/api/gatherings", form, req))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", rec.Code)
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

	// The API returns the wall clock and the zone it is read in.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/api/gatherings/"+g.ID.String(), req))
	var detail apiGatheringDetail
	decode(t, rec, &detail)
	if detail.StartsAt != "2026-12-24T18:00" || detail.TimeZone != "Asia/Tokyo" {
		t.Errorf("detail startsAt/timeZone = %q/%q, want 2026-12-24T18:00/Asia/Tokyo", detail.StartsAt, detail.TimeZone)
	}

	// The list shows the schedule in the gathering's own zone, naming it.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/api/gatherings", req))
	var list apiGatheringsResponse
	decode(t, rec, &list)
	if len(list.Gatherings) != 1 {
		t.Fatalf("list = %+v, want one gathering", list.Gatherings)
	}
	if got := list.Gatherings[0].Schedule; !strings.Contains(got, "2026-12-24 18:00") || !strings.Contains(got, "（Asia/Tokyo）") {
		t.Errorf("schedule = %q, want the times in Asia/Tokyo with the zone named", got)
	}

	// Switching the zone re-reads the same wall clock in the new one.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, put(t, "/api/gatherings/"+g.ID.String(), url.Values{
		"name":      {"東京婚宴"},
		"time_zone": {"Asia/Taipei"},
		"starts_at": {"2026-12-24T18:00"},
		"ends_at":   {"2026-12-24T21:30"},
	}, req))
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, want 200", rec.Code)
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
		srv.ServeHTTP(rec, post(t, "/api/gatherings", tc.form, req))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422", tc.name, rec.Code)
		}
		if msg := apiError(t, rec); !strings.Contains(msg, tc.error) {
			t.Errorf("%s: error = %q, want it to contain %q", tc.name, msg, tc.error)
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

func TestGetAndUpdateGathering(t *testing.T) {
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

	// The API returns the stored values in the edit form's shapes.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/api/gatherings/"+g.ID.String(), req))
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d, want 200", rec.Code)
	}
	var detail apiGatheringDetail
	decode(t, rec, &detail)
	if detail.Name != "舊名稱" || detail.StartsAt != "2026-12-24T18:00" || detail.TextColor != "#ffffff" ||
		detail.FireworksScale != "0.7" || detail.FireworksSparks != "64" || detail.FireworksSparkScale != "1.6" ||
		detail.CheckinAccountLabel != "姓名" || detail.CheckinPasswordLabel != "生日" {
		t.Errorf("detail = %+v, want the stored values", detail)
	}
	// Update renames and clears the schedule.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, put(t, "/api/gatherings/"+g.ID.String(), url.Values{"name": {"新名稱"}, "starts_at": {""}, "ends_at": {""}}, req))
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d (%s), want 200", rec.Code, rec.Body.String())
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
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, put(t, "/api/gatherings/"+g.ID.String(), url.Values{"name": {"新名稱"}, "use_text_color": {"1"}, "text_color": {"#123456"}}, req))
	if rec.Code != http.StatusOK {
		t.Fatalf("update with colour status = %d, want 200", rec.Code)
	}
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.TextColor != "#123456" {
		t.Errorf("TextColor = %q, want #123456", got.TextColor)
	}

	// A submitted 中獎煙花大小 and 火花數 are stored as typed.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, put(t, "/api/gatherings/"+g.ID.String(), url.Values{"name": {"新名稱"}, "fireworks_scale": {"1.9"}, "fireworks_sparks": {"150"}, "fireworks_spark_scale": {"2.4"}}, req))
	if rec.Code != http.StatusOK {
		t.Fatalf("update with fireworks scale status = %d, want 200", rec.Code)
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

	// Validation failures answer 422 with the message and keep the row.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, put(t, "/api/gatherings/"+g.ID.String(), url.Values{"name": {""}}, req))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("invalid update status = %d, want 422", rec.Code)
	}
	if msg := apiError(t, rec); !strings.Contains(msg, "請輸入活動名稱") {
		t.Errorf("invalid update error = %q, want 請輸入活動名稱", msg)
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
	base := "/api/gatherings/" + g.ID.String()

	requests := []*http.Request{
		get(base, intruderReq),
		put(t, base, url.Values{"name": {"搶來的"}}, intruderReq),
		deleteReq(t, base, intruderReq),
		get("/api/gatherings/"+uuid.New().String(), intruderReq),
		get("/api/gatherings/not-a-uuid", intruderReq),
		get(base+"/dashboard", intruderReq),
		post(t, base+"/status", url.Values{"status": {"started"}}, intruderReq),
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
	srv.ServeHTTP(rec, deleteReq(t, "/api/gatherings/"+g.ID.String(), req))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d (%s), want 204", rec.Code, rec.Body.String())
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
	srv.ServeHTTP(rec, get("/api/gatherings", req))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	if rec.Header().Get("Set-Cookie") == "" {
		t.Error("expected the stale session cookie to be cleared on the response")
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/api/session", req))
	var sess apiSessionResponse
	decode(t, rec, &sess)
	if sess.SignedIn {
		t.Error("deleted account still reports signed in")
	}
}

// 大屏簽到 QR 碼 是活動設定的一個勾選項：建立與編輯都寫入，詳情 API 回傳
// 目前的狀態，取消勾選就關掉。
func TestScreenQRCodeSetting(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/api/gatherings", url.Values{"name": {"尾牙"}, "screen_qr_code": {"1"}}, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", rec.Code)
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
	srv.ServeHTTP(rec, post(t, "/api/gatherings", url.Values{"name": {"不提 QR"}}, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("bare create status = %d, want 201", rec.Code)
	}
	var bare model.Gathering
	if err := db.First(&bare, "name = ?", "不提 QR").Error; err != nil {
		t.Fatalf("load bare gathering: %v", err)
	}
	if bare.ScreenQRCode {
		t.Error("ScreenQRCode = true, want it off unless the box is ticked")
	}

	// The detail API reports the box ticked back from the stored setting.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/api/gatherings/"+g.ID.String(), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("detail status = %d, want 200", rec.Code)
	}
	var detail apiGatheringDetail
	decode(t, rec, &detail)
	if !detail.ScreenQRCode {
		t.Error("detail did not report 大屏簽到 QR 碼 ticked")
	}

	// Unticking it saves the switch off again.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, put(t, "/api/gatherings/"+g.ID.String(), url.Values{"name": {"尾牙"}}, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, want 200", rec.Code)
	}
	if err := db.First(&g, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if g.ScreenQRCode {
		t.Error("ScreenQRCode = true after unticking the box")
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/api/gatherings/"+g.ID.String(), ownerReq))
	decode(t, rec, &detail)
	if detail.ScreenQRCode {
		t.Error("detail still reports the cleared 大屏簽到 QR 碼")
	}
}
