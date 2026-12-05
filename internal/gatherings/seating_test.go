package gatherings

// Tests for the seating page; they reuse the helpers from
// gatherings_test.go within the same package.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

// seatingBase is the seating page path of one gathering.
func seatingBase(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/seating"
}

func TestSeatingRequireSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, seatingBase(uuid.New()), nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Errorf("GET seating anonymous = %d %q, want 303 /landing", rec.Code, rec.Header().Get("Location"))
	}
}

func TestSeatingPageShowsTablesAndGuests(t *testing.T) {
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
	// Insert the head table out of order to check the seating chart keeps
	// position order, plus a foreign table that must not leak in.
	head := model.Table{GatheringID: banquet.ID, Name: "主桌", Seats: 12, Position: 2}
	second := model.Table{GatheringID: banquet.ID, Name: "第二桌", Seats: 10, Position: 1}
	outsider := model.Table{GatheringID: foreign.ID, Name: "外人的桌", Seats: 8, Position: 1}
	for _, tbl := range []*model.Table{&head, &second, &outsider} {
		if err := db.Create(tbl).Error; err != nil {
			t.Fatalf("create table %q: %v", tbl.Name, err)
		}
	}
	for _, guest := range []model.Guest{
		{GatheringID: banquet.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", TableID: &head.ID},
		{GatheringID: banquet.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB"},
		{GatheringID: foreign.ID, Name: "外人的賓客", Account: "OUTSIDER", Password: "CCCCCC"},
	} {
		if err := db.Create(&guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(seatingBase(banquet.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"主人的婚宴", "已入座 1 / 2 人",
		"主桌", "1/12 座", "王小明",
		"第二桌", "0/10 座",
		"未入座（1）", "李小美",
		"action=\"" + seatingBase(banquet.ID) + "/", // per-guest seat forms
		"登出", // the nav bar renders — a view without Nav truncates the page
	} {
		if !strings.Contains(body, want) {
			t.Errorf("seating page missing %q", want)
		}
	}
	// The head table has position 2, so it must render after 第二桌.
	if i, j := strings.Index(body, "第二桌"), strings.Index(body, "主桌"); i > j {
		t.Error("seating page does not order tables by position")
	}
	if strings.Contains(body, "外人的桌") || strings.Contains(body, "外人的賓客") {
		t.Error("seating page leaked another gathering's table or guest")
	}
}

func TestSeatMoveAndUnseatGuest(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	head := model.Table{GatheringID: g.ID, Name: "主桌", Seats: 12, Position: 1}
	second := model.Table{GatheringID: g.ID, Name: "第二桌", Seats: 10, Position: 2}
	for _, tbl := range []*model.Table{&head, &second} {
		if err := db.Create(tbl).Error; err != nil {
			t.Fatalf("create table %q: %v", tbl.Name, err)
		}
	}
	guest := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA"}
	if err := db.Create(&guest).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}
	base := seatingBase(g.ID)

	// Seat the guest at the head table.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base+"/"+guest.ID.String(), url.Values{"table_id": {head.ID.String()}}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != base {
		t.Fatalf("seat status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), base)
	}
	var seated model.Guest
	if err := db.First(&seated, guest.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if seated.TableID == nil || *seated.TableID != head.ID {
		t.Errorf("TableID after seating = %v, want %s", seated.TableID, head.ID)
	}

	// Move them to the second table.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base+"/"+guest.ID.String(), url.Values{"table_id": {second.ID.String()}}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("move status = %d, want 303", rec.Code)
	}
	var moved model.Guest
	if err := db.First(&moved, guest.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if moved.TableID == nil || *moved.TableID != second.ID {
		t.Errorf("TableID after move = %v, want %s", moved.TableID, second.ID)
	}

	// A blank table_id returns them to the unseated pool. The reload uses
	// a fresh struct: scanning a NULL column leaves a pre-filled pointer
	// field untouched.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base+"/"+guest.ID.String(), url.Values{"table_id": {""}}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("unseat status = %d, want 303", rec.Code)
	}
	var unseated model.Guest
	if err := db.First(&unseated, guest.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if unseated.TableID != nil {
		t.Errorf("TableID after unseating = %v, want nil", unseated.TableID)
	}
}

func TestSeatGuestOverfullAllowed(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	small := model.Table{GatheringID: g.ID, Name: "小桌", Seats: 1, Position: 1}
	if err := db.Create(&small).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	first := model.Guest{GatheringID: g.ID, Name: "第一位", Account: "FIRST", Password: "AAAAAA", TableID: &small.ID}
	second := model.Guest{GatheringID: g.ID, Name: "第二位", Account: "SECOND", Password: "BBBBBB"}
	for _, guest := range []*model.Guest{&first, &second} {
		if err := db.Create(guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}

	// Seats are advisory: seating a second guest at a one-seat table is
	// stored, and the page flags the table rather than refusing.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, seatingBase(g.ID)+"/"+second.ID.String(), url.Values{"table_id": {small.ID.String()}}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("overfull seat status = %d, want 303", rec.Code)
	}
	var got model.Guest
	if err := db.First(&got, second.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.TableID == nil || *got.TableID != small.ID {
		t.Errorf("TableID after overfull seating = %v, want %s", got.TableID, small.ID)
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(seatingBase(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("page status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"2/1 座", "超額", "table-card over"} {
		if !strings.Contains(body, want) {
			t.Errorf("overfull table missing %q", want)
		}
	}
}

func TestSeatingCountsPeople(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatal(err)
	}
	table := model.Table{GatheringID: g.ID, Name: "家庭桌", Seats: 4}
	if err := db.Create(&table).Error; err != nil {
		t.Fatal(err)
	}
	family := model.Guest{GatheringID: g.ID, Name: "一家三口", Account: "FAMILY", Password: "FAMILY", PersonCount: 3, TableID: &table.ID}
	other := model.Guest{GatheringID: g.ID, Name: "一家兩口", Account: "OTHER", Password: "OTHER", PersonCount: 2}
	for _, guest := range []*model.Guest{&family, &other} {
		if err := db.Create(guest).Error; err != nil {
			t.Fatal(err)
		}
	}
	base := seatingBase(g.ID)
	for _, tc := range []struct {
		tableID, summary, capacity, pool string
		over                             bool
	}{
		{"", "已入座 3 / 5 人", "3/4 座", "未入座（2）", false},
		{table.ID.String(), "已入座 5 / 5 人", "5/4 座", "", true},
		{"", "已入座 3 / 5 人", "3/4 座", "未入座（2）", false},
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, base+"/"+other.ID.String(), url.Values{"table_id": {tc.tableID}}, ownerReq))
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("安排座位：%d", rec.Code)
		}
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, get(base, ownerReq))
		if rec.Code != http.StatusOK {
			t.Fatalf("座位頁：%d", rec.Code)
		}
		body := rec.Body.String()
		for _, want := range []string{tc.summary, tc.capacity, tc.pool, "一家三口（3 人）", "一家兩口（2 人）"} {
			if !strings.Contains(body, want) {
				t.Errorf("座位頁缺少 %q", want)
			}
		}
		if strings.Contains(body, `class="table-card over"`) != tc.over {
			t.Errorf("超額提示不符：%t", tc.over)
		}
	}
	// 編輯已入座賓客的人數後，容量統計即跟著改變。
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsBase(g.ID)+"/"+family.ID.String(), url.Values{"name": {family.Name}, "person_count": {"4"}}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("更新人數：%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(base, ownerReq))
	if !strings.Contains(rec.Body.String(), "已入座 4 / 6 人") || !strings.Contains(rec.Body.String(), "4/4 座") || strings.Contains(rec.Body.String(), `class="table-card over"`) {
		t.Error("編輯人數後未正確更新座位統計，或滿桌被誤判超額")
	}
}

func TestSeatGuestOwnershipEnforced(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	_, intruderReq := signIn(t, db, "intruder@example.com")
	banquet := model.Gathering{OwnerID: owner.ID, Name: "主人的婚宴"}
	tailgate := model.Gathering{OwnerID: owner.ID, Name: "主人的尾牙"}
	for _, g := range []*model.Gathering{&banquet, &tailgate} {
		if err := db.Create(g).Error; err != nil {
			t.Fatalf("create gathering %s: %v", g.Name, err)
		}
	}
	head := model.Table{GatheringID: banquet.ID, Name: "主桌", Seats: 12, Position: 1}
	elsewhere := model.Table{GatheringID: tailgate.ID, Name: "別場的桌", Seats: 8, Position: 1}
	for _, tbl := range []*model.Table{&head, &elsewhere} {
		if err := db.Create(tbl).Error; err != nil {
			t.Fatalf("create table %q: %v", tbl.Name, err)
		}
	}
	guest := model.Guest{GatheringID: banquet.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA"}
	stranger := model.Guest{GatheringID: tailgate.ID, Name: "別場的賓客", Account: "WANG01", Password: "BBBBBB"}
	for _, gu := range []*model.Guest{&guest, &stranger} {
		if err := db.Create(gu).Error; err != nil {
			t.Fatalf("create guest %q: %v", gu.Name, err)
		}
	}
	base := seatingBase(banquet.ID)

	// A foreign account, a foreign gathering's table, a malformed table
	// ID and another gathering's guest all get plain 404s.
	requests := []*http.Request{
		get(base, intruderReq),
		post(t, base+"/"+guest.ID.String(), url.Values{"table_id": {elsewhere.ID.String()}}, intruderReq),
		post(t, base+"/"+guest.ID.String(), url.Values{"table_id": {elsewhere.ID.String()}}, ownerReq),
		post(t, base+"/"+guest.ID.String(), url.Values{"table_id": {"not-a-uuid"}}, ownerReq),
		post(t, base+"/"+stranger.ID.String(), url.Values{"table_id": {head.ID.String()}}, ownerReq),
		post(t, base+"/"+uuid.New().String(), url.Values{"table_id": {head.ID.String()}}, ownerReq),
	}
	for i, r := range requests {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("request %d (%v %s): status = %d, want 404", i, r.Method, r.URL.Path, rec.Code)
		}
	}

	var got model.Guest
	if err := db.First(&got, guest.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.TableID != nil {
		t.Errorf("guest was seated despite rejected submissions: TableID = %v", got.TableID)
	}
}

func TestDashboardLinksToSeating(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(dashboardBase(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if want := "href=\"" + seatingBase(g.ID) + "\""; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("dashboard missing seating link %q", want)
	}
}
