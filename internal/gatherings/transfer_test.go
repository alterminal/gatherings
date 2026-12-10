package gatherings

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
)

// upload posts a file as the multipart form the import page submits,
// carrying the session cookie from base.
func upload(t *testing.T, path string, name string, data []byte, base *http.Request) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	r := httptest.NewRequest(http.MethodPost, path, &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	if base != nil {
		r.Header.Set("Cookie", base.Header.Get("Cookie"))
	}
	return r
}

// seededActivity builds one gathering with every kind of row the export
// carries: settings, a table, a group, a seated member guest, a plain
// guest and a linked gift.
func seededActivity(t *testing.T, db *gorm.DB, ownerID uuid.UUID) *model.Gathering {
	t.Helper()
	start := time.Date(2026, 12, 24, 18, 0, 0, 0, time.Local)
	end := start.Add(4 * time.Hour)
	desc := "年終尾牙"
	g := model.Gathering{
		OwnerID:              ownerID,
		Name:                 "尾牙晚宴",
		Description:          &desc,
		TimeZone:             "Asia/Taipei",
		TextColor:            "#123456",
		FireworksScale:       1.4,
		FireworksSparks:      96,
		FireworksSparkScale:  1.5,
		ScreenQRCode:         true,
		CheckinAccountLabel:  "姓名",
		CheckinPasswordLabel: "手機末四碼",
		StartsAt:             &start,
		EndsAt:               &end,
	}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	table := model.Table{GatheringID: g.ID, Name: "主桌", Seats: 10, Position: 1}
	if err := db.Create(&table).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	group := model.GuestGroup{GatheringID: g.ID, Name: "同事"}
	if err := db.Create(&group).Error; err != nil {
		t.Fatalf("create group: %v", err)
	}
	seated := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "wang123", Password: "pass123", PersonCount: 2, TableID: &table.ID}
	plain := model.Guest{GatheringID: g.ID, Name: "陳大同", Account: "chen456", Password: "pass456", PersonCount: 1}
	if err := db.Create(&seated).Error; err != nil {
		t.Fatalf("create seated guest: %v", err)
	}
	if err := db.Create(&plain).Error; err != nil {
		t.Fatalf("create plain guest: %v", err)
	}
	if err := db.Create(&model.GuestGroupMember{GroupID: group.ID, GuestID: seated.ID}).Error; err != nil {
		t.Fatalf("create membership: %v", err)
	}
	amount := int64(6000)
	gift := model.Gift{GatheringID: g.ID, GuestID: &seated.ID, Name: "王小明", Amount: &amount}
	if err := db.Create(&gift).Error; err != nil {
		t.Fatalf("create gift: %v", err)
	}
	return &g
}

func TestExportActivity(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	acc, req := signIn(t, db, "owner@example.com")
	g := seededActivity(t, db, acc.ID)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings/"+g.ID.String()+"/export", req))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("content type = %q, want application/json", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || !strings.Contains(cd, ".json") {
		t.Errorf("content disposition = %q, want a .json attachment", cd)
	}

	var file activityFile
	if err := json.Unmarshal(rec.Body.Bytes(), &file); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	if file.Format != activityFormat || file.Version != activityVersion {
		t.Errorf("format = %q v%d, want %q v%d", file.Format, file.Version, activityFormat, activityVersion)
	}
	if file.Gathering.Name != "尾牙晚宴" || file.Gathering.TextColor != "#123456" ||
		file.Gathering.FireworksScale != 1.4 || file.Gathering.FireworksSparks != 96 ||
		file.Gathering.FireworksSparkScale != 1.5 || !file.Gathering.ScreenQRCode ||
		file.Gathering.CheckinAccountLabel != "姓名" || file.Gathering.CheckinPasswordLabel != "手機末四碼" ||
		file.Gathering.TimeZone != "Asia/Taipei" {
		t.Errorf("gathering settings = %+v", file.Gathering)
	}
	if file.Gathering.Description == nil || *file.Gathering.Description != "年終尾牙" {
		t.Errorf("description = %v, want 年終尾牙", file.Gathering.Description)
	}
	if file.Gathering.StartsAt == nil || file.Gathering.EndsAt == nil {
		t.Error("export dropped the schedule")
	}
	if len(file.Tables) != 1 || file.Tables[0].Name != "主桌" || file.Tables[0].Seats != 10 {
		t.Errorf("tables = %+v", file.Tables)
	}
	if len(file.GuestGroups) != 1 || file.GuestGroups[0].Name != "同事" {
		t.Errorf("groups = %+v", file.GuestGroups)
	}
	if len(file.Guests) != 2 {
		t.Fatalf("guests = %+v, want 2", file.Guests)
	}
	var seated activityGuest
	for _, guest := range file.Guests {
		if guest.Name == "王小明" {
			seated = guest
		}
		if guest.Account == "" || guest.Password == "" {
			t.Errorf("guest %q lost its credentials: %+v", guest.Name, guest)
		}
	}
	if seated.PersonCount != 2 || seated.Table == nil || *seated.Table != "主桌" ||
		len(seated.Groups) != 1 || seated.Groups[0] != "同事" {
		t.Errorf("seated guest = %+v", seated)
	}
	if len(file.Gifts) != 1 || file.Gifts[0].Amount == nil || *file.Gifts[0].Amount != 6000 ||
		file.Gifts[0].GuestAccount == nil || *file.Gifts[0].GuestAccount != "wang123" {
		t.Errorf("gifts = %+v", file.Gifts)
	}
}

func TestExportActivityRejectsForeignGathering(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	owner, _ := signIn(t, db, "owner@example.com")
	_, otherReq := signIn(t, db, "other@example.com")
	g := seededActivity(t, db, owner.ID)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings/"+g.ID.String()+"/export", otherReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "尾牙晚宴") {
		t.Error("foreign export leaked the gathering")
	}
}

// importBody builds one valid import file with every kind of row.
func importBody(t *testing.T) []byte {
	t.Helper()
	start := "2027-01-08T18:30:00+08:00"
	end := "2027-01-08T22:00:00+08:00"
	desc := "春酒"
	table := "第二桌"
	plainGift := "紅酒一箱"
	file := activityFile{
		Format:  activityFormat,
		Version: activityVersion,
		Gathering: activityGathering{
			Name:                 "春酒宴",
			Description:          &desc,
			TimeZone:             "Asia/Taipei",
			TextColor:            "#abcdef",
			FireworksScale:       0.8,
			FireworksSparks:      120,
			FireworksSparkScale:  2.5,
			ScreenQRCode:         true,
			CheckinAccountLabel:  "姓名",
			CheckinPasswordLabel: "生日",
			StartsAt:             &start,
			EndsAt:               &end,
		},
		Tables:      []activityTable{{Name: "第二桌", Seats: 8, Position: 1}},
		GuestGroups: []activityGroup{{Name: "親友"}},
		Guests: []activityGuest{
			{Name: "林小美", Account: "lin789", Password: "pwd789", PersonCount: 2, Table: &table, Groups: []string{"親友"}},
			{Name: "張三", PersonCount: 0},
		},
		Gifts: []activityGift{
			{Name: "林小美", Amount: int64Ptr(3600), GuestAccount: strPtr("lin789")},
			{Name: "路人甲", Description: &plainGift},
		},
	}
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatalf("marshal import file: %v", err)
	}
	return data
}

func strPtr(s string) *string { return &s }
func int64Ptr(i int64) *int64 { return &i }

func TestImportActivity(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	acc, req := signIn(t, db, "owner@example.com")

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, upload(t, "/gatherings/import", "activity.json", importBody(t), req))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303: %s", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "/gatherings/") || !strings.HasSuffix(loc, "/dashboard") {
		t.Fatalf("redirect = %q, want the new gathering's dashboard", loc)
	}

	var g model.Gathering
	if err := db.First(&g, "owner_id = ?", acc.ID).Error; err != nil {
		t.Fatalf("load imported gathering: %v", err)
	}
	if loc != "/gatherings/"+g.ID.String()+"/dashboard" {
		t.Errorf("redirect = %q, want dashboard of %s", loc, g.ID)
	}
	if g.Name != "春酒宴" || g.TextColor != "#abcdef" || g.FireworksScale != 0.8 || g.FireworksSparks != 120 || g.FireworksSparkScale != 2.5 || !g.ScreenQRCode {
		t.Errorf("settings = %+v", g)
	}
	if g.TimeZone != "Asia/Taipei" {
		t.Errorf("TimeZone = %q, want the file's Asia/Taipei", g.TimeZone)
	}
	if g.Status != model.GatheringNotStarted {
		t.Errorf("status = %q, want not_started", g.Status)
	}
	if g.Description == nil || *g.Description != "春酒" || g.StartsAt == nil {
		t.Errorf("description/starts_at not imported: %+v", g)
	}

	var tables []model.Table
	db.Where("gathering_id = ?", g.ID).Find(&tables)
	if len(tables) != 1 || tables[0].Name != "第二桌" || tables[0].Seats != 8 {
		t.Errorf("tables = %+v", tables)
	}
	var groups []model.GuestGroup
	db.Where("gathering_id = ?", g.ID).Find(&groups)
	if len(groups) != 1 || groups[0].Name != "親友" {
		t.Errorf("groups = %+v", groups)
	}
	var guests []model.Guest
	db.Where("gathering_id = ?", g.ID).Order("name ASC").Find(&guests)
	if len(guests) != 2 {
		t.Fatalf("guests = %+v, want 2", guests)
	}
	var lins []model.Guest
	db.Where("gathering_id = ? AND name = ?", g.ID, "林小美").Find(&lins)
	if len(lins) != 1 {
		t.Fatalf("林小美 = %+v", lins)
	}
	lin := lins[0]
	if lin.Account != "lin789" || lin.Password != "pwd789" || lin.PersonCount != 2 {
		t.Errorf("guest = %+v", lin)
	}
	if lin.TableID == nil || *lin.TableID != tables[0].ID {
		t.Errorf("guest table = %v, want 第二桌", lin.TableID)
	}
	var zhang model.Guest
	db.First(&zhang, "gathering_id = ? AND name = ?", g.ID, "張三")
	if zhang.Account == "" || zhang.Password == "" {
		t.Errorf("blank credentials were not generated: %+v", zhang)
	}
	if zhang.PersonCount != 1 {
		t.Errorf("person count = %d, want 1", zhang.PersonCount)
	}
	var members []model.GuestGroupMember
	db.Where("guest_id = ?", lin.ID).Find(&members)
	if len(members) != 1 || members[0].GroupID != groups[0].ID {
		t.Errorf("memberships = %+v", members)
	}
	var gifts []model.Gift
	db.Where("gathering_id = ?", g.ID).Order("created_at ASC").Find(&gifts)
	if len(gifts) != 2 {
		t.Fatalf("gifts = %+v, want 2", gifts)
	}
	linked := 0
	for _, gift := range gifts {
		if gift.GuestID != nil {
			linked++
			if *gift.GuestID != lin.ID {
				t.Errorf("gift linked to %v, want 林小美", *gift.GuestID)
			}
		}
	}
	if linked != 1 {
		t.Errorf("linked gifts = %d, want 1", linked)
	}
}

func TestImportActivityRejectsBadFiles(t *testing.T) {
	base := func(t *testing.T) activityFile {
		var file activityFile
		if err := json.Unmarshal(importBody(t), &file); err != nil {
			t.Fatalf("decode base file: %v", err)
		}
		return file
	}
	tests := []struct {
		name string
		file func(t *testing.T) activityFile
		want string
	}{
		{
			name: "wrong format",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Format = "something/else"
				return f
			},
			want: "不是本系統匯出的活動檔案",
		},
		{
			name: "unknown version",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Version = 99
				return f
			},
			want: "不支援的檔案版本",
		},
		{
			name: "missing name",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Gathering.Name = ""
				return f
			},
			want: "檔案沒有活動名稱",
		},
		{
			name: "fireworks scale out of range",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Gathering.FireworksScale = 3
				return f
			},
			want: "煙花大小必須是 0.5 到 2",
		},
		{
			name: "fireworks sparks out of range",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Gathering.FireworksSparks = 5
				return f
			},
			want: "火花數必須是 12 到 200",
		},
		{
			name: "fireworks spark size out of range",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Gathering.FireworksSparkScale = 4
				return f
			},
			want: "火花大小必須是 0.5 到 3",
		},
		{
			name: "ends before starts",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Gathering.EndsAt = f.Gathering.StartsAt
				return f
			},
			want: "結束時間必須晚於開始時間",
		},
		{
			name: "unknown time zone",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Gathering.TimeZone = "Mars/Olympus"
				return f
			},
			want: "時區代碼不正確",
		},
		{
			name: "duplicate account",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Guests[1].Account = f.Guests[0].Account
				return f
			},
			want: "與第 1 位重複",
		},
		{
			name: "unknown table",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Guests[0].Table = strPtr("不存在的桌")
				return f
			},
			want: "查無桌次「不存在的桌」",
		},
		{
			name: "unknown group",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Guests[0].Groups = []string{"不存在的群組"}
				return f
			},
			want: "查無群組「不存在的群組」",
		},
		{
			name: "negative group position",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.GuestGroups[0].Position = -1
				return f
			},
			want: "第 1 個群組：順序不可為負數",
		},
		{
			name: "gift without amount or description",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Gifts[1].Description = nil
				return f
			},
			want: "請填寫金額或禮物描述",
		},
		{
			name: "gift linked to a stranger",
			file: func(t *testing.T) activityFile {
				f := base(t)
				f.Gifts[0].GuestAccount = strPtr("nobody")
				return f
			},
			want: "查無帳號「nobody」的賓客",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := testDB(t)
			srv := newServer(t, db)
			acc, req := signIn(t, db, "owner@example.com")
			data, err := json.Marshal(tt.file(t))
			if err != nil {
				t.Fatalf("marshal file: %v", err)
			}
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, upload(t, "/gatherings/import", "activity.json", data, req))
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tt.want) {
				t.Errorf("body missing %q", tt.want)
			}
			var count int64
			db.Model(&model.Gathering{}).Where("owner_id = ?", acc.ID).Count(&count)
			if count != 0 {
				t.Errorf("gathering count = %d, want 0 after a rejected import", count)
			}
		})
	}
}

func TestImportActivityRejectsBrokenJSON(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	_, req := signIn(t, db, "owner@example.com")

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, upload(t, "/gatherings/import", "activity.json", []byte("{not json"), req))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "無法解析 JSON 檔案") {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestImportActivityRequiresSignIn(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, upload(t, "/gatherings/import", "activity.json", importBody(t), nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Errorf("anonymous import = %d %q, want 303 /landing", rec.Code, rec.Header().Get("Location"))
	}
}

func TestImportFormRequiresSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/gatherings/import", nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Errorf("anonymous form = %d %q, want 303 /landing", rec.Code, rec.Header().Get("Location"))
	}
}

func TestActivityRoundTrip(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	acc, req := signIn(t, db, "owner@example.com")
	original := seededActivity(t, db, acc.ID)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings/"+original.ID.String()+"/export", req))
	if rec.Code != http.StatusOK {
		t.Fatalf("export status = %d", rec.Code)
	}
	data := rec.Body.Bytes()

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, upload(t, "/gatherings/import", "activity.json", data, req))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("import status = %d: %s", rec.Code, rec.Body.String())
	}

	var imported model.Gathering
	if err := db.First(&imported, "owner_id = ? AND id <> ?", acc.ID, original.ID).Error; err != nil {
		t.Fatalf("load imported gathering: %v", err)
	}
	if imported.Name != original.Name {
		t.Errorf("name = %q, want %q", imported.Name, original.Name)
	}
	if imported.FireworksScale != original.FireworksScale {
		t.Errorf("fireworks scale = %v, want %v", imported.FireworksScale, original.FireworksScale)
	}
	if imported.FireworksSparks != original.FireworksSparks {
		t.Errorf("fireworks sparks = %v, want %v", imported.FireworksSparks, original.FireworksSparks)
	}
	if imported.FireworksSparkScale != original.FireworksSparkScale {
		t.Errorf("fireworks spark size = %v, want %v", imported.FireworksSparkScale, original.FireworksSparkScale)
	}
	if !imported.ScreenQRCode {
		t.Error("大屏簽到 QR 碼 = false, want the exported switch imported")
	}
	var tables, groups, guests, gifts int64
	db.Model(&model.Table{}).Where("gathering_id = ?", imported.ID).Count(&tables)
	db.Model(&model.GuestGroup{}).Where("gathering_id = ?", imported.ID).Count(&groups)
	db.Model(&model.Guest{}).Where("gathering_id = ?", imported.ID).Count(&guests)
	db.Model(&model.Gift{}).Where("gathering_id = ?", imported.ID).Count(&gifts)
	if tables != 1 || groups != 1 || guests != 2 || gifts != 1 {
		t.Errorf("imported counts = tables %d, groups %d, guests %d, gifts %d; want 1/1/2/1", tables, groups, guests, gifts)
	}
	var members int64
	db.Model(&model.GuestGroupMember{}).
		Joins("JOIN gathering_guests ON gathering_guests.id = gathering_guest_group_members.guest_id").
		Where("gathering_guests.gathering_id = ?", imported.ID).
		Count(&members)
	if members != 1 {
		t.Errorf("memberships = %d, want 1", members)
	}
}

// TestActivityGroupOrderRoundTrip proves the groups keep the host's order
// through export and import: the file carries the position (not the
// database's creation order), and a file written before groups had a
// position is numbered by the order its groups appear in.
func TestActivityGroupOrderRoundTrip(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	acc, req := signIn(t, db, "owner@example.com")
	original := model.Gathering{OwnerID: acc.ID, Name: "婚宴"}
	if err := db.Create(&original).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	// 建立順序與顯示順序不同，才驗得出排的是 position 而不是 created_at。
	for _, spec := range []struct {
		name     string
		position int
	}{{"甲組", 2}, {"乙組", 3}, {"丙組", 1}} {
		group := model.GuestGroup{GatheringID: original.ID, Name: spec.name, Position: spec.position}
		if err := db.Create(&group).Error; err != nil {
			t.Fatalf("create group %q: %v", spec.name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings/"+original.ID.String()+"/export", req))
	if rec.Code != http.StatusOK {
		t.Fatalf("export status = %d", rec.Code)
	}
	data := rec.Body.Bytes()

	var file activityFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	want := []struct {
		name     string
		position int
	}{{"丙組", 1}, {"甲組", 2}, {"乙組", 3}}
	if len(file.GuestGroups) != len(want) {
		t.Fatalf("exported groups = %+v", file.GuestGroups)
	}
	for i, w := range want {
		if file.GuestGroups[i].Name != w.name || file.GuestGroups[i].Position != w.position {
			t.Fatalf("匯出第 %d 個群組 = %+v，預期 %s/%d", i+1, file.GuestGroups[i], w.name, w.position)
		}
	}

	// importGroups uploads payload and returns the groups of the gathering
	// it just created, in display order.
	importGroups := func(label string, payload []byte) []model.GuestGroup {
		t.Helper()
		var before []model.Gathering
		if err := db.Where("owner_id = ?", acc.ID).Find(&before).Error; err != nil {
			t.Fatalf("%s: list gatherings: %v", label, err)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, upload(t, "/gatherings/import", "activity.json", payload, req))
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("%s 匯入狀態 = %d: %s", label, rec.Code, rec.Body.String())
		}
		seen := make(map[uuid.UUID]bool, len(before))
		for _, g := range before {
			seen[g.ID] = true
		}
		var all []model.Gathering
		if err := db.Where("owner_id = ?", acc.ID).Find(&all).Error; err != nil {
			t.Fatalf("%s: list gatherings after import: %v", label, err)
		}
		var imported uuid.UUID
		for _, g := range all {
			if !seen[g.ID] {
				imported = g.ID
			}
		}
		if imported == uuid.Nil {
			t.Fatalf("%s 匯入後找不到新活動", label)
		}
		var groups []model.GuestGroup
		if err := db.Where("gathering_id = ?", imported).
			Order("position ASC, created_at ASC, id ASC").Find(&groups).Error; err != nil {
			t.Fatalf("%s: list imported groups: %v", label, err)
		}
		return groups
	}

	check := func(t *testing.T, label string, groups []model.GuestGroup) {
		t.Helper()
		if len(groups) != len(want) {
			t.Fatalf("%s 群組數 = %d，預期 %d", label, len(groups), len(want))
		}
		for i, w := range want {
			if groups[i].Name != w.name || groups[i].Position != w.position {
				t.Errorf("%s 第 %d 個群組 = %s/%d，預期 %s/%d",
					label, i+1, groups[i].Name, groups[i].Position, w.name, w.position)
			}
		}
	}

	t.Run("new file", func(t *testing.T) {
		check(t, "新版檔案", importGroups("新版檔案", data))
	})

	t.Run("file from before positions", func(t *testing.T) {
		var legacy map[string]any
		if err := json.Unmarshal(data, &legacy); err != nil {
			t.Fatalf("decode legacy file: %v", err)
		}
		rows, ok := legacy["guest_groups"].([]any)
		if !ok || len(rows) != len(want) {
			t.Fatalf("legacy guest_groups = %v", legacy["guest_groups"])
		}
		for _, raw := range rows {
			delete(raw.(map[string]any), "position")
		}
		stripped, err := json.Marshal(legacy)
		if err != nil {
			t.Fatalf("marshal legacy file: %v", err)
		}
		check(t, "舊版檔案", importGroups("舊版檔案", stripped))
	})
}
