package gatherings

// 座位安排 JSON API 的測試；共用 gatherings_test.go 的輔助函式。

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

// seatingBase is the seating API path of one gathering.
func seatingBase(gatheringID uuid.UUID) string {
	return "/api/gatherings/" + gatheringID.String() + "/seating"
}

func TestSeatingRequireSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))
	base := seatingBase(uuid.New())
	for _, req := range []*http.Request{
		get(base, nil),
		put(t, base+"/"+uuid.NewString(), url.Values{"table_id": {""}}, nil),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous = %d, want 401", req.Method, req.URL.Path, rec.Code)
		}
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
	var payload apiSeatingResponse
	decode(t, rec, &payload)
	if payload.Gathering.Name != "主人的婚宴" {
		t.Errorf("gathering name = %q, want 主人的婚宴", payload.Gathering.Name)
	}
	if payload.SeatedCount != 1 || payload.UnseatedCount != 1 || payload.GuestTotal != 2 {
		t.Errorf("counts = seated %d / unseated %d / total %d, want 1/1/2", payload.SeatedCount, payload.UnseatedCount, payload.GuestTotal)
	}
	if len(payload.Tables) != 2 {
		t.Fatalf("tables = %d, want 2", len(payload.Tables))
	}
	if payload.Tables[0].Name != "第二桌" || payload.Tables[0].PersonCount != 0 || payload.Tables[0].Overfull || len(payload.Tables[0].Guests) != 0 {
		t.Errorf("tables[0] = %+v", payload.Tables[0])
	}
	if payload.Tables[1].Name != "主桌" || payload.Tables[1].PersonCount != 1 || payload.Tables[1].Seats != 12 || len(payload.Tables[1].Guests) != 1 || payload.Tables[1].Guests[0].Name != "王小明" {
		t.Errorf("tables[1] = %+v", payload.Tables[1])
	}
	if len(payload.Unseated) != 1 || payload.Unseated[0].Name != "李小美" {
		t.Errorf("unseated = %+v", payload.Unseated)
	}
	for _, tbl := range payload.Tables {
		if tbl.Name == "外人的桌" {
			t.Error("seating leaked another gathering's table")
		}
	}
	for _, guest := range payload.Unseated {
		if guest.Name == "外人的賓客" {
			t.Error("seating leaked another gathering's guest")
		}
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
	srv.ServeHTTP(rec, put(t, base+"/"+guest.ID.String(), url.Values{"table_id": {head.ID.String()}}, ownerReq))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("seat status = %d %s, want 204", rec.Code, rec.Body.String())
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
	srv.ServeHTTP(rec, put(t, base+"/"+guest.ID.String(), url.Values{"table_id": {second.ID.String()}}, ownerReq))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("move status = %d, want 204", rec.Code)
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
	srv.ServeHTTP(rec, put(t, base+"/"+guest.ID.String(), url.Values{"table_id": {""}}, ownerReq))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("unseat status = %d, want 204", rec.Code)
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
	srv.ServeHTTP(rec, put(t, seatingBase(g.ID)+"/"+second.ID.String(), url.Values{"table_id": {small.ID.String()}}, ownerReq))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("overfull seat status = %d, want 204", rec.Code)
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
	var payload apiSeatingResponse
	decode(t, rec, &payload)
	if len(payload.Tables) != 1 || payload.Tables[0].PersonCount != 2 || !payload.Tables[0].Overfull {
		t.Errorf("overfull table = %+v, want 2/1 overfull", payload.Tables)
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
		tableID          string
		seated, unseated int
		total, cap       int
		overfull         bool
	}{
		{"", 3, 2, 5, 3, false},
		{table.ID.String(), 5, 0, 5, 5, true},
		{"", 3, 2, 5, 3, false},
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, put(t, base+"/"+other.ID.String(), url.Values{"table_id": {tc.tableID}}, ownerReq))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("安排座位：%d", rec.Code)
		}
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, get(base, ownerReq))
		if rec.Code != http.StatusOK {
			t.Fatalf("座位頁：%d", rec.Code)
		}
		var payload apiSeatingResponse
		decode(t, rec, &payload)
		if payload.SeatedCount != tc.seated || payload.UnseatedCount != tc.unseated || payload.GuestTotal != tc.total {
			t.Errorf("統計 = 已入座 %d / 未入座 %d / 總計 %d，預期 %d/%d/%d", payload.SeatedCount, payload.UnseatedCount, payload.GuestTotal, tc.seated, tc.unseated, tc.total)
		}
		if len(payload.Tables) != 1 || payload.Tables[0].PersonCount != tc.cap || payload.Tables[0].Overfull != tc.overfull {
			t.Errorf("桌次 = %+v，預期 %d 人 overfull=%t", payload.Tables, tc.cap, tc.overfull)
		}
		if len(payload.Tables[0].Guests) == 0 || payload.Tables[0].Guests[0].Name != "一家三口" || payload.Tables[0].Guests[0].PersonCount != 3 {
			t.Errorf("入座賓客 = %+v", payload.Tables[0].Guests)
		}
	}
	// 編輯已入座賓客的人數後，容量統計即跟著改變。
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, put(t, "/api/gatherings/"+g.ID.String()+"/guests/"+family.ID.String(),
		url.Values{"name": {family.Name}, "person_count": {"4"}}, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("更新人數：%d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(base, ownerReq))
	var payload apiSeatingResponse
	decode(t, rec, &payload)
	if payload.SeatedCount != 4 || payload.GuestTotal != 6 || payload.Tables[0].PersonCount != 4 || payload.Tables[0].Overfull {
		t.Errorf("編輯人數後統計 = %+v，預期已入座 4/6、滿桌不超額", payload)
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
		put(t, base+"/"+guest.ID.String(), url.Values{"table_id": {elsewhere.ID.String()}}, intruderReq),
		put(t, base+"/"+guest.ID.String(), url.Values{"table_id": {elsewhere.ID.String()}}, ownerReq),
		put(t, base+"/"+guest.ID.String(), url.Values{"table_id": {"not-a-uuid"}}, ownerReq),
		put(t, base+"/"+stranger.ID.String(), url.Values{"table_id": {head.ID.String()}}, ownerReq),
		put(t, base+"/"+uuid.New().String(), url.Values{"table_id": {head.ID.String()}}, ownerReq),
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
