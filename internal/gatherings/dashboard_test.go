package gatherings

// Tests for the live dashboard; they reuse the helpers from
// gatherings_test.go within the same package.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

// dashboardBase is the dashboard path of one gathering.
func dashboardBase(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/dashboard"
}

func TestDashboardRequiresSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, dashboardBase(uuid.New()), nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Errorf("GET dashboard anonymous = %d %q, want 303 /landing", rec.Code, rec.Header().Get("Location"))
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings/"+uuid.New().String()+"/status", url.Values{"status": {"started"}}, nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Errorf("POST status anonymous = %d %q, want 303 /landing", rec.Code, rec.Header().Get("Location"))
	}
}

func TestDashboardShowsStatistics(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	other, _ := signIn(t, db, "other@example.com")

	banquet := model.Gathering{OwnerID: owner.ID, Name: "主人的婚宴"}
	foreign := model.Gathering{OwnerID: other.ID, Name: "別人的活動"}
	for _, g := range []*model.Gathering{&banquet, &foreign} {
		if err := db.Create(g).Error; err != nil {
			t.Fatalf("create gathering %s: %v", g.Name, err)
		}
	}

	// 兩筆賓客合計四人，超過兩座的小桌；賓客筆數本身不超額。
	small := model.Table{GatheringID: banquet.ID, Name: "小桌", Seats: 2, Position: 1}
	big := model.Table{GatheringID: banquet.ID, Name: "大桌", Seats: 4, Position: 2}
	if err := db.Create(&small).Error; err != nil {
		t.Fatalf("create small table: %v", err)
	}
	if err := db.Create(&big).Error; err != nil {
		t.Fatalf("create big table: %v", err)
	}

	now := time.Now()
	earlier := now.Add(-2 * time.Minute)
	later := now.Add(-time.Minute)
	wang := model.Guest{GatheringID: banquet.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", PersonCount: 3, TableID: &small.ID, CheckinAt: &earlier}
	lee := model.Guest{GatheringID: banquet.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB", PersonCount: 4, CheckinAt: &later}
	chen := model.Guest{GatheringID: banquet.ID, Name: "陳大同", Account: "CHEN03", Password: "CCCCCC", TableID: &small.ID}
	outsider := model.Guest{GatheringID: foreign.ID, Name: "外人的賓客", Account: "OUTSIDER", Password: "DDDDDD", CheckinAt: &now}
	// Created through pointers so the database-generated IDs are
	// backfilled for the winner record below.
	for _, guest := range []*model.Guest{&wang, &lee, &chen, &outsider} {
		if err := db.Create(guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}

	amount := int64(6000)
	description := "花瓶一對"
	for _, gift := range []model.Gift{
		{GatheringID: banquet.ID, Name: "王小明", Amount: &amount},
		{GatheringID: banquet.ID, Name: "李小美", Description: &description},
	} {
		if err := db.Create(&gift).Error; err != nil {
			t.Fatalf("create gift for %q: %v", gift.Name, err)
		}
	}
	grand := model.Prize{GatheringID: banquet.ID, Name: "頭獎", Quantity: 1, Position: 1}
	mugs := model.Prize{GatheringID: banquet.ID, Name: "三獎", Quantity: 3, Position: 2}
	// Created through pointers so the database-generated IDs are
	// backfilled for the winner record below.
	for _, prize := range []*model.Prize{&grand, &mugs} {
		if err := db.Create(prize).Error; err != nil {
			t.Fatalf("create prize %q: %v", prize.Name, err)
		}
	}
	// One winner drawn against the four-seat quota.
	if err := db.Create(&model.Winner{GatheringID: banquet.ID, PrizeID: grand.ID, GuestID: &wang.ID, GuestName: wang.Name}).Error; err != nil {
		t.Fatalf("create winner: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(dashboardBase(banquet.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"現場總覽", "主人的婚宴",
		"已簽到 66% · 未簽到 1 位",
		"2 桌 · 6 個座位 · 未入座 4 人", "1 桌超額",
		`4<span class="stat-unit"> / 8 人</span>`,
		`2<span class="stat-unit"> / 3 位</span>`,
		"6,000", "2 筆登記 · 1 筆禮金",
		"4<span class=\"stat-unit\"> 個</span>", "2 個獎項 · 已抽出 1 名",
		"王小明", "李小美",
		"action=\"/gatherings/" + banquet.ID.String() + "/status\"",
		"<button class=\"btn-ghost compact\" type=\"submit\" disabled>未開始</button>",
		// The QR sheet opens in its own tab so the dashboard stays on screen.
		"href=\"/gatherings/" + banquet.ID.String() + "/qrcodes\" target=\"_blank\"",
		"簽到 QRCode",
		"登出", // the sidebar renders — a view without Nav truncates the page
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	// The feed is newest first and only covers this gathering.
	if i, j := strings.Index(body, "李小美"), strings.Index(body, "王小明"); i < 0 || j < 0 || i > j {
		t.Error("dashboard feed is not ordered newest check-in first")
	}
	if strings.Contains(body, "外人的賓客") || strings.Contains(body, "別人的活動") {
		t.Error("dashboard leaked another gathering's data")
	}
}

func TestDashboardEmptyGathering(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "空活動"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(dashboardBase(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"已簽到 0% · 未簽到 0 位", "0 桌 · 0 個座位 · 未入座 0 人", "還沒有人簽到。"} {
		if !strings.Contains(body, want) {
			t.Errorf("empty dashboard missing %q", want)
		}
	}
	if strings.Contains(body, "桌超額") {
		t.Error("empty dashboard reported an overfull table")
	}
}

func TestDashboardOwnershipEnforced(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	_, intruderReq := signIn(t, db, "intruder@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "主人的婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// The owner sees the page; a foreign account, an unknown or malformed
	// ID get plain 404s that do not reveal whether the gathering exists.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(dashboardBase(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("owner status = %d, want 200", rec.Code)
	}
	for _, path := range []string{
		dashboardBase(g.ID),
		dashboardBase(uuid.New()),
		"/gatherings/not-a-uuid/dashboard",
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, get(path, intruderReq))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s as intruder = %d, want 404", path, rec.Code)
		}
	}

	// A foreign account cannot change the status either.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings/"+g.ID.String()+"/status", url.Values{"status": {"started"}}, intruderReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("POST status as intruder = %d, want 404", rec.Code)
	}
	var got model.Gathering
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.Status != model.GatheringNotStarted {
		t.Errorf("Status after foreign submission = %q, want %q", got.Status, model.GatheringNotStarted)
	}
}

func TestGatheringListLinksToDashboard(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings", ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if want := "href=\"" + dashboardBase(g.ID) + "\""; !strings.Contains(body, want) {
		t.Errorf("gathering list missing dashboard link %q", want)
	}
	// The list is a chooser: one 選擇活動 button per gathering, plus the
	// create button in the header; the six per-section shortcuts are gone.
	if !strings.Contains(body, "選擇活動") {
		t.Error("gathering list missing 選擇活動 button")
	}
	for _, gone := range []string{"現場總覽", "桌次管理", "賓客管理", "座位安排", "禮物登記", "獎品管理"} {
		if strings.Contains(body, gone) {
			t.Errorf("gathering list still renders the %q shortcut", gone)
		}
	}
}

func TestUpdateGatheringStatus(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	action := "/gatherings/" + g.ID.String() + "/status"

	// Transitions are unrestricted: the host can move forward, back and
	// reset if they started or ended the gathering by mistake.
	for _, status := range []model.GatheringStatus{
		model.GatheringStarted,
		model.GatheringDrawing,
		model.GatheringEnded,
		model.GatheringNotStarted,
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, action, url.Values{"status": {string(status)}}, ownerReq))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != dashboardBase(g.ID) {
			t.Fatalf("set status %q = %d %q, want 303 %s", status, rec.Code, rec.Header().Get("Location"), dashboardBase(g.ID))
		}
		var got model.Gathering
		if err := db.First(&got, g.ID).Error; err != nil {
			t.Fatalf("reload gathering: %v", err)
		}
		if got.Status != status {
			t.Errorf("Status after setting %q = %q", status, got.Status)
		}
	}

	// An unknown status is tampering and leaves the stored value alone.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, action, url.Values{"status": {"cancelled"}}, ownerReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("invalid status = %d, want 404", rec.Code)
	}
	var got model.Gathering
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.Status != model.GatheringNotStarted {
		t.Errorf("Status after invalid submission = %q, want %q", got.Status, model.GatheringNotStarted)
	}
}
