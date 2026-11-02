package gatherings

// Tests for the table management pages; they reuse the helpers from
// gatherings_test.go within the same package.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

// tablesBase is the table management path of one gathering.
func tablesBase(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/tables"
}

func TestTablesRequireSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))
	base := tablesBase(uuid.New())

	for _, path := range []string{base, base + "/new"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
			t.Errorf("GET %s anonymous = %d %q, want 303 /login", path, rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestTablesListSortedAndIsolated(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	other, _ := signIn(t, db, "other@example.com")

	banquet := model.Gathering{OwnerID: owner.ID, Name: "主人的婚宴"}
	tailgate := model.Gathering{OwnerID: owner.ID, Name: "主人的尾牙"}
	foreign := model.Gathering{OwnerID: other.ID, Name: "別人的活動"}
	for _, g := range []*model.Gathering{&banquet, &tailgate, &foreign} {
		if err := db.Create(g).Error; err != nil {
			t.Fatalf("create gathering %s: %v", g.Name, err)
		}
	}

	// Insert out of order, interleaved with other gatherings' tables, to
	// check the sort and the per-gathering isolation.
	for _, tbl := range []model.Table{
		{GatheringID: banquet.ID, Name: "第三桌", Seats: 10, Position: 3},
		{GatheringID: tailgate.ID, Name: "尾牙的桌", Seats: 8, Position: 1},
		{GatheringID: banquet.ID, Name: "主桌", Seats: 12, Position: 1},
		{GatheringID: foreign.ID, Name: "外人的桌", Seats: 8, Position: 1},
		{GatheringID: banquet.ID, Name: "第二桌", Seats: 10, Position: 2},
	} {
		if err := db.Create(&tbl).Error; err != nil {
			t.Fatalf("create table %q: %v", tbl.Name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(tablesBase(banquet.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"主人的婚宴", "共 3 桌", "總座位數 32 座", tablesBase(banquet.ID) + "/new"} {
		if !strings.Contains(body, want) {
			t.Errorf("table list missing %q", want)
		}
	}
	last := 0
	for _, name := range []string{"主桌", "第二桌", "第三桌"} {
		i := strings.Index(body, name)
		if i < 0 || i < last {
			t.Errorf("table %q out of order or missing (index %d, previous %d)", name, i, last)
		}
		last = i
	}
	for _, leak := range []string{"尾牙的桌", "外人的桌"} {
		if strings.Contains(body, leak) {
			t.Errorf("table list leaked %q from another gathering", leak)
		}
	}
}

func TestCreateTableAppendsPosition(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	banquet := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	fresh := model.Gathering{OwnerID: owner.ID, Name: "新活動"}
	for _, g := range []*model.Gathering{&banquet, &fresh} {
		if err := db.Create(g).Error; err != nil {
			t.Fatalf("create gathering %s: %v", g.Name, err)
		}
	}
	for _, tbl := range []model.Table{
		{GatheringID: banquet.ID, Name: "主桌", Seats: 12, Position: 1},
		{GatheringID: banquet.ID, Name: "第三桌", Seats: 10, Position: 3},
	} {
		if err := db.Create(&tbl).Error; err != nil {
			t.Fatalf("seed table %q: %v", tbl.Name, err)
		}
	}

	// A blank position appends after the gathering's highest position.
	form := url.Values{"name": {"第二桌"}, "seats": {"10"}, "position": {""}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, tablesBase(banquet.ID), form, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != tablesBase(banquet.ID) {
		t.Fatalf("create status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), tablesBase(banquet.ID))
	}
	var got model.Table
	if err := db.First(&got, "gathering_id = ? AND name = ?", banquet.ID, "第二桌").Error; err != nil {
		t.Fatalf("load created table: %v", err)
	}
	if got.Seats != 10 {
		t.Errorf("Seats = %d, want 10", got.Seats)
	}
	if got.Position != 4 {
		t.Errorf("Position = %d, want 4 (max + 1)", got.Position)
	}

	// A gathering with no tables starts at position 1.
	form = url.Values{"name": {"第一桌"}, "seats": {"8"}, "position": {""}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, tablesBase(fresh.ID), form, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("first-table create status = %d, want 303", rec.Code)
	}
	// A dest fresh from the banquet query above would carry that table's
	// ID into the WHERE clause (GORM merges a set primary key on First),
	// so query into a clean value.
	var first model.Table
	if err := db.First(&first, "gathering_id = ? AND name = ?", fresh.ID, "第一桌").Error; err != nil {
		t.Fatalf("load first table: %v", err)
	}
	if first.Position != 1 {
		t.Errorf("first table Position = %d, want 1", first.Position)
	}
}

func TestCreateTableValidation(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	cases := []struct {
		name  string
		form  url.Values
		error string // expected message snippet
	}{
		{
			name:  "missing name",
			form:  url.Values{"name": {"  "}, "seats": {"10"}},
			error: "請輸入桌次名稱",
		},
		{
			name:  "name too long",
			form:  url.Values{"name": {strings.Repeat("桌", 256)}, "seats": {"10"}},
			error: "桌次名稱不得超過 255 字",
		},
		{
			name:  "missing seats",
			form:  url.Values{"name": {"主桌"}, "seats": {""}},
			error: "請輸入座位數",
		},
		{
			name:  "non-numeric seats",
			form:  url.Values{"name": {"主桌"}, "seats": {"十"}},
			error: "座位數必須是 1 以上的整數",
		},
		{
			name:  "zero seats",
			form:  url.Values{"name": {"主桌"}, "seats": {"0"}},
			error: "座位數必須是 1 以上的整數",
		},
		{
			name:  "seats over cap",
			form:  url.Values{"name": {"主桌"}, "seats": {"10000"}},
			error: "座位數不得超過 9999",
		},
		{
			name:  "non-numeric position",
			form:  url.Values{"name": {"主桌"}, "seats": {"10"}, "position": {"第一"}},
			error: "順序必須是 0 以上的整數",
		},
		{
			name:  "negative position",
			form:  url.Values{"name": {"主桌"}, "seats": {"10"}, "position": {"-1"}},
			error: "順序必須是 0 以上的整數",
		},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, tablesBase(g.ID), tc.form, ownerReq))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422", tc.name, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, tc.error) {
			t.Errorf("%s: body missing error %q", tc.name, tc.error)
		}
		// The submitted name is echoed back so the user does not retype it.
		if name := tc.form.Get("name"); name != "" && utf8.RuneCountInString(name) <= 255 && !strings.Contains(body, name) {
			t.Errorf("%s: body missing echoed name %q", tc.name, name)
		}
	}

	var count int64
	if err := db.Model(&model.Table{}).Count(&count).Error; err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if count != 0 {
		t.Errorf("tables stored after invalid submissions = %d, want 0", count)
	}
}

func TestEditAndUpdateTable(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	tbl := model.Table{GatheringID: g.ID, Name: "主桌", Seats: 12, Position: 1}
	if err := db.Create(&tbl).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}

	// The edit form is prefilled with the stored values.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(tablesBase(g.ID)+"/"+tbl.ID.String()+"/edit", ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("edit form status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"value=\"主桌\"", "value=\"12\"", "value=\"1\"",
		"/tables/" + tbl.ID.String() + "/delete",
		"刪除桌次", "登出",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("edit form missing %q", want)
		}
	}

	// A blank position keeps the stored one.
	form := url.Values{"name": {"貴賓桌"}, "seats": {"14"}, "position": {""}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, tablesBase(g.ID)+"/"+tbl.ID.String(), form, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != tablesBase(g.ID) {
		t.Fatalf("update status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), tablesBase(g.ID))
	}
	var got model.Table
	if err := db.First(&got, tbl.ID).Error; err != nil {
		t.Fatalf("reload table: %v", err)
	}
	if got.Name != "貴賓桌" || got.Seats != 14 {
		t.Errorf("after update = %q %d seats, want 貴賓桌 14", got.Name, got.Seats)
	}
	if got.Position != 1 {
		t.Errorf("blank-position update Position = %d, want kept 1", got.Position)
	}

	// An explicit position is saved.
	form = url.Values{"name": {"貴賓桌"}, "seats": {"14"}, "position": {"5"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, tablesBase(g.ID)+"/"+tbl.ID.String(), form, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("reorder status = %d, want 303", rec.Code)
	}
	if err := db.First(&got, tbl.ID).Error; err != nil {
		t.Fatalf("reload table: %v", err)
	}
	if got.Position != 5 {
		t.Errorf("Position = %d, want 5", got.Position)
	}
}

func TestTableOwnershipEnforced(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	_, intruderReq := signIn(t, db, "intruder@example.com")
	banquet := model.Gathering{OwnerID: owner.ID, Name: "主人的婚宴"}
	other := model.Gathering{OwnerID: owner.ID, Name: "主人的尾牙"}
	for _, g := range []*model.Gathering{&banquet, &other} {
		if err := db.Create(g).Error; err != nil {
			t.Fatalf("create gathering %s: %v", g.Name, err)
		}
	}
	tbl := model.Table{GatheringID: banquet.ID, Name: "主桌", Seats: 12, Position: 1}
	elsewhere := model.Table{GatheringID: other.ID, Name: "別場的桌", Seats: 8, Position: 1}
	for _, t2 := range []*model.Table{&tbl, &elsewhere} {
		if err := db.Create(t2).Error; err != nil {
			t.Fatalf("create table %q: %v", t2.Name, err)
		}
	}
	base := tablesBase(banquet.ID)

	// A foreign account gets plain 404s on every table route, including
	// the whole gathering being unknown to it.
	requests := []*http.Request{
		get(base, intruderReq),
		get(base+"/new", intruderReq),
		post(t, base, url.Values{"name": {"搶來的"}, "seats": {"10"}}, intruderReq),
		get(base+"/"+tbl.ID.String()+"/edit", intruderReq),
		post(t, base+"/"+tbl.ID.String(), url.Values{"name": {"搶來的"}, "seats": {"10"}}, intruderReq),
		post(t, base+"/"+tbl.ID.String()+"/delete", url.Values{}, intruderReq),
		get(tablesBase(uuid.New())+"/new", intruderReq),
	}
	for i, r := range requests {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("request %d (%v %s): status = %d, want 404", i, r.Method, r.URL.Path, rec.Code)
		}
	}

	// Even the owner cannot address another gathering's table through
	// this gathering's path, and a malformed table ID is a 404.
	for _, r := range []*http.Request{
		get(base+"/"+elsewhere.ID.String()+"/edit", ownerReq),
		post(t, base+"/"+elsewhere.ID.String()+"/delete", url.Values{}, ownerReq),
		get(base+"/not-a-uuid/edit", ownerReq),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", r.URL.Path, rec.Code)
		}
	}

	var count int64
	if err := db.Model(&model.Table{}).Where("gathering_id = ?", banquet.ID).Count(&count).Error; err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if count != 1 {
		t.Errorf("banquet tables after foreign access = %d rows, want 1", count)
	}
}

func TestTablesListHasDeleteButtons(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	tbl := model.Table{GatheringID: g.ID, Name: "主桌", Seats: 12, Position: 1}
	if err := db.Create(&tbl).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(tablesBase(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"action=\"" + tablesBase(g.ID) + "/" + tbl.ID.String() + "/delete\"",
		">刪除</button>",
		"確定要刪除「主桌」嗎",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("table list missing %q", want)
		}
	}
}

func TestDeleteTable(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	doomed := model.Table{GatheringID: g.ID, Name: "將被刪除", Seats: 10, Position: 2}
	keep := model.Table{GatheringID: g.ID, Name: "保留桌", Seats: 12, Position: 1}
	for _, tbl := range []*model.Table{&doomed, &keep} {
		if err := db.Create(tbl).Error; err != nil {
			t.Fatalf("create table %q: %v", tbl.Name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, tablesBase(g.ID)+"/"+doomed.ID.String()+"/delete", url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != tablesBase(g.ID) {
		t.Fatalf("delete status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), tablesBase(g.ID))
	}

	var count int64
	if err := db.Model(&model.Table{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if count != 1 {
		t.Errorf("tables after delete = %d, want 1", count)
	}
	if err := db.First(&model.Table{}, "gathering_id = ? AND name = ?", g.ID, "保留桌").Error; err != nil {
		t.Errorf("surviving table missing: %v", err)
	}
}

func TestGatheringListLinksToTables(t *testing.T) {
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
	if want := "href=\"" + tablesBase(g.ID) + "\""; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("gathering list missing tables link %q", want)
	}
}
