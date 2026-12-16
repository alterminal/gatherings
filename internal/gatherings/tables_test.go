package gatherings

// Tests for the table management JSON API; they reuse the helpers from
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

// tablesBase is the table management API path of one gathering.
func tablesBase(gatheringID uuid.UUID) string {
	return "/api/gatherings/" + gatheringID.String() + "/tables"
}

func TestTablesRequireSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))
	base := tablesBase(uuid.New())
	id := uuid.New().String()

	for _, r := range []*http.Request{
		get(base, nil),
		post(t, base, url.Values{"name": {"主桌"}, "seats": {"10"}}, nil),
		post(t, base+"/batch", url.Values{"template": {"第{n}桌"}, "count": {"2"}, "seats": {"10"}}, nil),
		get(base+"/"+id, nil),
		put(t, base+"/"+id, url.Values{"name": {"主桌"}, "seats": {"10"}}, nil),
		deleteReq(t, base+"/"+id, nil),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous = %d, want 401", r.Method, r.URL.Path, rec.Code)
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
	var payload apiTablesResponse
	decode(t, rec, &payload)
	if payload.Gathering.Name != "主人的婚宴" {
		t.Errorf("gathering name = %q, want 主人的婚宴", payload.Gathering.Name)
	}
	if payload.TotalSeats != 32 {
		t.Errorf("totalSeats = %d, want 32", payload.TotalSeats)
	}
	if len(payload.Tables) != 3 {
		t.Fatalf("tables = %d, want 3", len(payload.Tables))
	}
	for i, want := range []string{"主桌", "第二桌", "第三桌"} {
		if payload.Tables[i].Name != want {
			t.Errorf("table[%d] = %q, want %q", i, payload.Tables[i].Name, want)
		}
	}
	for _, tbl := range payload.Tables {
		if tbl.Name == "尾牙的桌" || tbl.Name == "外人的桌" {
			t.Errorf("table list leaked %q from another gathering", tbl.Name)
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
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d %q, want 201", rec.Code, rec.Body.String())
	}
	var created apiTable
	decode(t, rec, &created)
	if created.Name != "第二桌" || created.Seats != 10 || created.Position != 4 {
		t.Errorf("created = %+v, want 第二桌 10 seats position 4", created)
	}
	var got model.Table
	if err := db.First(&got, "gathering_id = ? AND name = ?", banquet.ID, "第二桌").Error; err != nil {
		t.Fatalf("load created table: %v", err)
	}
	if got.Position != 4 {
		t.Errorf("Position = %d, want 4 (max + 1)", got.Position)
	}

	// A gathering with no tables starts at position 1.
	form = url.Values{"name": {"第一桌"}, "seats": {"8"}, "position": {""}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, tablesBase(fresh.ID), form, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("first-table create status = %d, want 201", rec.Code)
	}
	decode(t, rec, &created)
	if created.Position != 1 {
		t.Errorf("first table Position = %d, want 1", created.Position)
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
		if msg := apiError(t, rec); !strings.Contains(msg, tc.error) {
			t.Errorf("%s: error %q, want it to contain %q", tc.name, msg, tc.error)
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

func TestBatchCreateTables(t *testing.T) {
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
	head := model.Table{GatheringID: banquet.ID, Name: "主桌", Seats: 12, Position: 1}
	if err := db.Create(&head).Error; err != nil {
		t.Fatalf("seed head table: %v", err)
	}

	// A batch appends after the gathering's last position and renders {n}
	// to consecutive ordinals from the start number.
	form := url.Values{"template": {"第{n}桌"}, "start": {"2"}, "count": {"3"}, "seats": {"10"}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, tablesBase(banquet.ID)+"/batch", form, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("batch create status = %d %q, want 201", rec.Code, rec.Body.String())
	}
	var batchResult struct {
		Created int `json:"created"`
	}
	decode(t, rec, &batchResult)
	if batchResult.Created != 3 {
		t.Errorf("created = %d, want 3", batchResult.Created)
	}
	var tables []model.Table
	if err := db.Where("gathering_id = ?", banquet.ID).Order("position ASC").Find(&tables).Error; err != nil {
		t.Fatalf("load tables: %v", err)
	}
	want := []struct {
		name     string
		seats    int
		position int
	}{
		{"主桌", 12, 1},
		{"第2桌", 10, 2},
		{"第3桌", 10, 3},
		{"第4桌", 10, 4},
	}
	if len(tables) != len(want) {
		t.Fatalf("tables after batch = %d, want %d", len(tables), len(want))
	}
	for i, w := range want {
		if tables[i].Name != w.name || tables[i].Seats != w.seats || tables[i].Position != w.position {
			t.Errorf("table %d = %q %d seats position %d, want %q %d seats position %d",
				i, tables[i].Name, tables[i].Seats, tables[i].Position, w.name, w.seats, w.position)
		}
	}

	// A blank start number begins at 1, and a table-less gathering starts
	// at position 1. A bare {n} template works too.
	form = url.Values{"template": {"{n} 號桌"}, "start": {""}, "count": {"2"}, "seats": {"8"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, tablesBase(fresh.ID)+"/batch", form, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("fresh batch status = %d, want 201", rec.Code)
	}
	var freshTables []model.Table
	if err := db.Where("gathering_id = ?", fresh.ID).Order("position ASC").Find(&freshTables).Error; err != nil {
		t.Fatalf("load fresh tables: %v", err)
	}
	if len(freshTables) != 2 {
		t.Fatalf("fresh tables = %d, want 2", len(freshTables))
	}
	for i, wantName := range []string{"1 號桌", "2 號桌"} {
		if freshTables[i].Name != wantName || freshTables[i].Position != i+1 || freshTables[i].Seats != 8 {
			t.Errorf("fresh table %d = %q position %d seats %d, want %q position %d seats 8",
				i, freshTables[i].Name, freshTables[i].Position, freshTables[i].Seats, wantName, i+1)
		}
	}
}

func TestBatchCreateTableValidation(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// 255 runes as a template; a 4-digit ordinal pushes the rendered name
	// past the cap.
	longTemplate := strings.Repeat("桌", 252) + "{n}"

	cases := []struct {
		name  string
		form  url.Values
		error string // expected message snippet
	}{
		{
			name:  "missing template",
			form:  url.Values{"template": {"  "}, "count": {"3"}, "seats": {"10"}},
			error: "請輸入名稱範本",
		},
		{
			name:  "template too long",
			form:  url.Values{"template": {strings.Repeat("桌", 253) + "{n}"}, "count": {"1"}, "seats": {"10"}},
			error: "名稱範本不得超過 255 字",
		},
		{
			name:  "template without number",
			form:  url.Values{"template": {"主桌"}, "count": {"3"}, "seats": {"10"}},
			error: "名稱範本需包含 {n}",
		},
		{
			name:  "missing count",
			form:  url.Values{"template": {"第{n}桌"}, "count": {""}, "seats": {"10"}},
			error: "請輸入桌數",
		},
		{
			name:  "zero count",
			form:  url.Values{"template": {"第{n}桌"}, "count": {"0"}, "seats": {"10"}},
			error: "桌數必須是 1 以上的整數",
		},
		{
			name:  "count over cap",
			form:  url.Values{"template": {"第{n}桌"}, "count": {"101"}, "seats": {"10"}},
			error: "單次最多建立 100 桌",
		},
		{
			name:  "missing seats",
			form:  url.Values{"template": {"第{n}桌"}, "count": {"3"}, "seats": {""}},
			error: "請輸入每桌座位數",
		},
		{
			name:  "zero seats",
			form:  url.Values{"template": {"第{n}桌"}, "count": {"3"}, "seats": {"0"}},
			error: "座位數必須是 1 以上的整數",
		},
		{
			name:  "seats over cap",
			form:  url.Values{"template": {"第{n}桌"}, "count": {"3"}, "seats": {"10000"}},
			error: "座位數不得超過 9999",
		},
		{
			name:  "zero start",
			form:  url.Values{"template": {"第{n}桌"}, "count": {"3"}, "seats": {"10"}, "start": {"0"}},
			error: "起始編號必須是 1 以上的整數",
		},
		{
			name:  "non-numeric start",
			form:  url.Values{"template": {"第{n}桌"}, "count": {"3"}, "seats": {"10"}, "start": {"一"}},
			error: "起始編號必須是 1 以上的整數",
		},
		{
			name:  "rendered name too long",
			form:  url.Values{"template": {longTemplate}, "count": {"1"}, "seats": {"10"}, "start": {"1000"}},
			error: "產生的桌次名稱不得超過 255 字",
		},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, tablesBase(g.ID)+"/batch", tc.form, ownerReq))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422", tc.name, rec.Code)
		}
		if msg := apiError(t, rec); !strings.Contains(msg, tc.error) {
			t.Errorf("%s: error %q, want it to contain %q", tc.name, msg, tc.error)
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

	// The edit API returns the stored values for the form.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(tablesBase(g.ID)+"/"+tbl.ID.String(), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("get table status = %d, want 200", rec.Code)
	}
	var got apiTable
	decode(t, rec, &got)
	if got.Name != "主桌" || got.Seats != 12 || got.Position != 1 {
		t.Errorf("get table = %+v, want 主桌 12 seats position 1", got)
	}

	// A blank position keeps the stored one.
	form := url.Values{"name": {"貴賓桌"}, "seats": {"14"}, "position": {""}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, put(t, tablesBase(g.ID)+"/"+tbl.ID.String(), form, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d %q, want 200", rec.Code, rec.Body.String())
	}
	var stored model.Table
	if err := db.First(&stored, tbl.ID).Error; err != nil {
		t.Fatalf("reload table: %v", err)
	}
	if stored.Name != "貴賓桌" || stored.Seats != 14 {
		t.Errorf("after update = %q %d seats, want 貴賓桌 14", stored.Name, stored.Seats)
	}
	if stored.Position != 1 {
		t.Errorf("blank-position update Position = %d, want kept 1", stored.Position)
	}

	// An explicit position is saved.
	form = url.Values{"name": {"貴賓桌"}, "seats": {"14"}, "position": {"5"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, put(t, tablesBase(g.ID)+"/"+tbl.ID.String(), form, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("reorder status = %d, want 200", rec.Code)
	}
	if err := db.First(&stored, tbl.ID).Error; err != nil {
		t.Fatalf("reload table: %v", err)
	}
	if stored.Position != 5 {
		t.Errorf("Position = %d, want 5", stored.Position)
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

	// A foreign account gets plain 404 JSON on every table API, including
	// the whole gathering being unknown to it.
	requests := []*http.Request{
		get(base, intruderReq),
		post(t, base, url.Values{"name": {"搶來的"}, "seats": {"10"}}, intruderReq),
		post(t, base+"/batch", url.Values{"template": {"第{n}桌"}, "count": {"3"}, "seats": {"10"}}, intruderReq),
		get(base+"/"+tbl.ID.String(), intruderReq),
		put(t, base+"/"+tbl.ID.String(), url.Values{"name": {"搶來的"}, "seats": {"10"}}, intruderReq),
		deleteReq(t, base+"/"+tbl.ID.String(), intruderReq),
		get(tablesBase(uuid.New()), intruderReq),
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
		get(base+"/"+elsewhere.ID.String(), ownerReq),
		put(t, base+"/"+elsewhere.ID.String(), url.Values{"name": {"搶來的"}, "seats": {"10"}}, ownerReq),
		deleteReq(t, base+"/"+elsewhere.ID.String(), ownerReq),
		get(base+"/not-a-uuid", ownerReq),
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
	srv.ServeHTTP(rec, deleteReq(t, tablesBase(g.ID)+"/"+doomed.ID.String(), ownerReq))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d %q, want 204", rec.Code, rec.Body.String())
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
