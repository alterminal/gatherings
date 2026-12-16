package gatherings

// Tests for the dashboard (現場總覽) JSON API; they reuse the helpers from
// gatherings_test.go within the same package.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

// dashboardBase is the dashboard API path of one gathering.
func dashboardBase(gatheringID uuid.UUID) string {
	return "/api/gatherings/" + gatheringID.String() + "/dashboard"
}

func TestDashboardRequiresSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, dashboardBase(uuid.New()), nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("GET dashboard anonymous = %d, want 401", rec.Code)
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/api/gatherings/"+uuid.New().String()+"/status", url.Values{"status": {"started"}}, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("POST status anonymous = %d, want 401", rec.Code)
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
	var data apiDashboardResponse
	decode(t, rec, &data)
	if data.Gathering.ID != banquet.ID.String() || data.Gathering.Name != "主人的婚宴" || data.Gathering.Status != string(model.GatheringNotStarted) || data.Gathering.StatusLabel != "未開始" {
		t.Errorf("gathering = %+v, want 主人的婚宴 not_started 未開始", data.Gathering)
	}
	if data.GuestTotal != 3 || data.CheckedIn != 2 || data.NotCheckedIn != 1 || data.CheckinPercent != 66 {
		t.Errorf("check-in = %d/%d (not %d, %d%%), want 2/3 (not 1, 66%%)", data.CheckedIn, data.GuestTotal, data.NotCheckedIn, data.CheckinPercent)
	}
	if data.TableCount != 2 || data.TotalSeats != 6 || data.PersonTotal != 8 || data.Seated != 4 || data.Unseated != 4 || data.OverfullTables != 1 {
		t.Errorf("seating = %+v, want 2 tables/6 seats, 4 seated of 8 persons, 4 unseated, 1 overfull", data)
	}
	if data.GiftCount != 2 || data.CashGiftCount != 1 || data.GiftTotal != 6000 {
		t.Errorf("gifts = count %d, cash %d, total %d, want 2/1/6000", data.GiftCount, data.CashGiftCount, data.GiftTotal)
	}
	if data.PrizeCount != 2 || data.PrizeQuantity != 4 || data.WinnerCount != 1 {
		t.Errorf("prizes = %d tiers, %d quota, %d winners, want 2/4/1", data.PrizeCount, data.PrizeQuantity, data.WinnerCount)
	}
	// The feed is newest first and only covers this gathering.
	if len(data.RecentCheckins) != 2 || data.RecentCheckins[0].Name != "李小美" || data.RecentCheckins[1].Name != "王小明" {
		t.Errorf("recent check-ins = %+v, want 李小美 then 王小明", data.RecentCheckins)
	}
	if data.UpdatedAt == "" {
		t.Error("UpdatedAt is empty")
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
	var data apiDashboardResponse
	decode(t, rec, &data)
	if data.GuestTotal != 0 || data.CheckedIn != 0 || data.CheckinPercent != 0 || data.NotCheckedIn != 0 {
		t.Errorf("empty check-in stats = %+v, want zeros", data)
	}
	if data.TableCount != 0 || data.TotalSeats != 0 || data.Unseated != 0 || data.OverfullTables != 0 {
		t.Errorf("empty seating stats = %+v, want zeros", data)
	}
	if data.RecentCheckins == nil || len(data.RecentCheckins) != 0 {
		t.Errorf("RecentCheckins = %#v, want an empty array", data.RecentCheckins)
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
	action := "/api/gatherings/" + g.ID.String() + "/status"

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
		if rec.Code != http.StatusOK {
			t.Fatalf("set status %q = %d, want 200", status, rec.Code)
		}
		var body struct {
			Status string `json:"status"`
		}
		decode(t, rec, &body)
		if body.Status != string(status) {
			t.Errorf("response status = %q, want %q", body.Status, status)
		}
		var got model.Gathering
		if err := db.First(&got, g.ID).Error; err != nil {
			t.Fatalf("reload gathering: %v", err)
		}
		if got.Status != status {
			t.Errorf("stored status = %q, want %q", got.Status, status)
		}
	}

	// An unknown value is refused and leaves the stored status alone.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, action, url.Values{"status": {"shipped"}}, ownerReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown status = %d, want 404", rec.Code)
	}
	var got model.Gathering
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.Status != model.GatheringNotStarted {
		t.Errorf("Status after invalid submission = %q, want %q", got.Status, model.GatheringNotStarted)
	}
}
