package gatherings

// Tests for the guest management pages; they reuse the helpers from
// gatherings_test.go within the same package.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

// guestsBase is the guest management path of one gathering.
func guestsBase(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/guests"
}

func TestGuestsRequireSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))
	base := guestsBase(uuid.New())

	for _, path := range []string{base, base + "/new"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
			t.Errorf("GET %s anonymous = %d %q, want 303 /landing", path, rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestGuestsListShowsCredentialsAndIsolated(t *testing.T) {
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
	for _, guest := range []model.Guest{
		{GatheringID: banquet.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", PersonCount: 3},
		{GatheringID: banquet.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB"},
		{GatheringID: foreign.ID, Name: "外人的賓客", Account: "OUTSIDER", Password: "CCCCCC"},
	} {
		if err := db.Create(&guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(guestsBase(banquet.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"主人的婚宴", "共 2 位賓客",
		"王小明", "WANG01", "AAAAAA", "座位人數 3 人", // 憑證與座位人數可在列表查看。
		"李小美", "LEE02", "BBBBBB",
		guestsBase(banquet.ID) + "/new",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("guest list missing %q", want)
		}
	}
	if strings.Contains(body, "外人的賓客") || strings.Contains(body, "CCCCCC") {
		t.Error("guest list leaked another gathering's guest")
	}
}

func TestCreateGuestGeneratesAccountAndPassword(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	form := url.Values{"name": {"王小明"}, "account": {""}, "password": {""}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsBase(g.ID), form, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != guestsBase(g.ID) {
		t.Fatalf("create status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), guestsBase(g.ID))
	}

	var got model.Guest
	if err := db.First(&got, "gathering_id = ? AND name = ?", g.ID, "王小明").Error; err != nil {
		t.Fatalf("load created guest: %v", err)
	}
	for field, value := range map[string]string{"account": got.Account, "password": got.Password} {
		if len(value) != 6 {
			t.Errorf("generated %s = %q, want 6 characters", field, value)
		}
		for _, c := range value {
			if !strings.ContainsRune("23456789ABCDEFGHJKMNPQRSTUVWXYZ", c) {
				t.Errorf("generated %s %q contains ambiguous character %q", field, value, c)
			}
		}
	}
}

func TestGuestPersonCount(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatal(err)
	}
	base := guestsBase(g.ID)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(base+"/new", ownerReq))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `name="person_count" type="number" value="1"`) {
		t.Fatalf("新增表單未顯示預設人數：%d", rec.Code)
	}

	for _, tc := range []struct {
		raw  string
		want int
	}{{"", 1}, {" 3 ", 3}} {
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, base, url.Values{"name": {"家庭"}, "person_count": {tc.raw}}, ownerReq))
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("新增人數 %q：%d", tc.raw, rec.Code)
		}
		var guest model.Guest
		if err := db.Order("created_at DESC").First(&guest).Error; err != nil {
			t.Fatal(err)
		}
		if guest.PersonCount != tc.want {
			t.Fatalf("人數 = %d，預期 %d", guest.PersonCount, tc.want)
		}
	}
	var guest model.Guest
	if err := db.First(&guest, "person_count = ?", 3).Error; err != nil {
		t.Fatal(err)
	}
	action := base + "/" + guest.ID.String()
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(action+"/edit", ownerReq))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `name="person_count" type="number" value="3"`) {
		t.Fatal("編輯表單未帶出原有人數")
	}
	for _, tc := range []struct {
		raw  string
		want int
	}{{"5", 5}, {"", 1}} {
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, action, url.Values{"name": {"家庭"}, "person_count": {tc.raw}}, ownerReq))
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("更新人數 %q：%d", tc.raw, rec.Code)
		}
		var got model.Guest
		if err := db.First(&got, guest.ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.PersonCount != tc.want || got.Account != guest.Account || got.Password != guest.Password {
			t.Errorf("更新人數失敗或改動簽到憑證：%+v", got)
		}
	}
	for _, raw := range []string{"0", "-1", "1.5", "abc", "999999999999999999999999"} {
		for _, path := range []string{base, action} {
			rec = httptest.NewRecorder()
			srv.ServeHTTP(rec, post(t, path, url.Values{"name": {"不應儲存"}, "person_count": {raw}}, ownerReq))
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "人數須為大於或等於 1 的整數") || !strings.Contains(rec.Body.String(), `value="`+raw+`"`) {
				t.Errorf("非法人數 %q 未驗證或回填：%d", raw, rec.Code)
			}
		}
	}
	if count := countGatheringGuests(t, db, g); count != 2 {
		t.Errorf("非法新增改變賓客數：%d", count)
	}
	var got model.Guest
	if err := db.First(&got, guest.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Name != "家庭" || got.PersonCount != 1 {
		t.Error("非法更新改變原有資料")
	}
}

func TestCreateGuestWithHostPassword(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// The host's own code is stored as-is; surrounding spaces are trimmed.
	form := url.Values{"name": {"王小明"}, "password": {" 105 "}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsBase(g.ID), form, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create status = %d, want 303", rec.Code)
	}
	var got model.Guest
	if err := db.First(&got, "gathering_id = ?", g.ID).Error; err != nil {
		t.Fatalf("load created guest: %v", err)
	}
	if got.Password != "105" {
		t.Errorf("Password = %q, want %q", got.Password, "105")
	}

	// A code already claimed in this gathering re-renders the form with a
	// message instead of storing a second guest.
	dup := url.Values{"name": {"李小美"}, "password": {"105"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsBase(g.ID), dup, ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("duplicate status = %d, want 422", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "此密碼已經被這場活動的其他賓客使用") {
		t.Error("duplicate submission missing the friendly message")
	}

	// The same code is fine under another gathering.
	other := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create other gathering: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsBase(other.ID), url.Values{"name": {"陳大同"}, "password": {"105"}}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("cross-gathering create status = %d, want 303", rec.Code)
	}
}

func TestCreateGuestWithHostAccount(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// The host's own account is stored as-is; surrounding spaces are trimmed.
	form := url.Values{"name": {"王小明"}, "account": {" wang01 "}, "password": {""}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsBase(g.ID), form, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create status = %d, want 303", rec.Code)
	}
	var got model.Guest
	if err := db.First(&got, "gathering_id = ?", g.ID).Error; err != nil {
		t.Fatalf("load created guest: %v", err)
	}
	if got.Account != "wang01" {
		t.Errorf("Account = %q, want %q", got.Account, "wang01")
	}

	// An account already claimed in this gathering re-renders the form
	// with a message instead of storing a second guest — even with a
	// different password.
	dup := url.Values{"name": {"李小美"}, "account": {"wang01"}, "password": {""}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsBase(g.ID), dup, ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("duplicate status = %d, want 422", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "此帳號已經被這場活動的其他賓客使用") {
		t.Error("duplicate submission missing the friendly message")
	}

	// The same account is fine under another gathering.
	other := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create other gathering: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsBase(other.ID), url.Values{"name": {"陳大同"}, "account": {"wang01"}}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("cross-gathering create status = %d, want 303", rec.Code)
	}
}

func TestCreateGuestValidation(t *testing.T) {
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
			form:  url.Values{"name": {"  "}, "password": {"105"}},
			error: "請輸入賓客姓名",
		},
		{
			name:  "name too long",
			form:  url.Values{"name": {strings.Repeat("賓", 256)}, "password": {"105"}},
			error: "賓客姓名不得超過 255 字",
		},
		{
			name:  "account too long",
			form:  url.Values{"name": {"王小明"}, "account": {strings.Repeat("號", 256)}, "password": {"105"}},
			error: "簽到帳號不得超過 255 字",
		},
		{
			name:  "password too long",
			form:  url.Values{"name": {"王小明"}, "password": {strings.Repeat("碼", 256)}},
			error: "簽到密碼不得超過 255 字",
		},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, guestsBase(g.ID), tc.form, ownerReq))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422", tc.name, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, tc.error) {
			t.Errorf("%s: body missing error %q", tc.name, tc.error)
		}
		// The submitted name is echoed back so the user does not retype it.
		if name := tc.form.Get("name"); name != "" && len([]rune(name)) <= 255 && !strings.Contains(body, name) {
			t.Errorf("%s: body missing echoed name %q", tc.name, name)
		}
	}

	var count int64
	if err := db.Model(&model.Guest{}).Count(&count).Error; err != nil {
		t.Fatalf("count guests: %v", err)
	}
	if count != 0 {
		t.Errorf("guests stored after invalid submissions = %d, want 0", count)
	}
}

func TestEditAndUpdateGuest(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	guest := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA"}
	if err := db.Create(&guest).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}

	// The edit form is prefilled with the stored values, account and
	// password included.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(guestsBase(g.ID)+"/"+guest.ID.String()+"/edit", ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("edit form status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"value=\"王小明\"", "value=\"WANG01\"", "value=\"AAAAAA\"",
		"/guests/" + guest.ID.String() + "/delete",
		"刪除賓客", "登出",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("edit form missing %q", want)
		}
	}

	// A blank account or password keeps the stored one.
	form := url.Values{"name": {"王大明"}, "account": {""}, "password": {""}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsBase(g.ID)+"/"+guest.ID.String(), form, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != guestsBase(g.ID) {
		t.Fatalf("update status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), guestsBase(g.ID))
	}
	var got model.Guest
	if err := db.First(&got, guest.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.Name != "王大明" {
		t.Errorf("Name = %q, want 王大明", got.Name)
	}
	if got.Account != "WANG01" {
		t.Errorf("blank-account update Account = %q, want kept WANG01", got.Account)
	}
	if got.Password != "AAAAAA" {
		t.Errorf("blank-password update Password = %q, want kept AAAAAA", got.Password)
	}

	// An explicit new account and password are saved.
	form = url.Values{"name": {"王大明"}, "account": {"WMING"}, "password": {"ZZZZ99"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsBase(g.ID)+"/"+guest.ID.String(), form, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("recredential status = %d, want 303", rec.Code)
	}
	if err := db.First(&got, guest.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.Account != "WMING" {
		t.Errorf("Account = %q, want WMING", got.Account)
	}
	if got.Password != "ZZZZ99" {
		t.Errorf("Password = %q, want ZZZZ99", got.Password)
	}

	// Changing onto another guest's credentials re-renders the form.
	other := model.Guest{GatheringID: g.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB"}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create other guest: %v", err)
	}
	for _, tc := range []struct {
		name   string
		form   url.Values
		errMsg string
	}{
		{
			name:   "duplicate password",
			form:   url.Values{"name": {"王大明"}, "password": {"BBBBBB"}},
			errMsg: "此密碼已經被這場活動的其他賓客使用",
		},
		{
			name:   "duplicate account",
			form:   url.Values{"name": {"王大明"}, "account": {"LEE02"}},
			errMsg: "此帳號已經被這場活動的其他賓客使用",
		},
	} {
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, guestsBase(g.ID)+"/"+guest.ID.String(), tc.form, ownerReq))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: update status = %d, want 422", tc.name, rec.Code)
		}
		if body := rec.Body.String(); !strings.Contains(body, tc.errMsg) {
			t.Errorf("%s: body missing friendly message %q", tc.name, tc.errMsg)
		}
	}
}

func TestCheckinAndUncheckinGuest(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	arrived := time.Date(2024, 6, 15, 18, 30, 0, 0, time.Local)
	for _, guest := range []*model.Guest{
		{GatheringID: g.ID, Name: "遲到中", Account: "LATE01", Password: "AAAAAA"},
		{GatheringID: g.ID, Name: "已到場", Account: "HERE01", Password: "BBBBBB", CheckinAt: &arrived},
	} {
		if err := db.Create(guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}

	// The list shows each guest's check-in state and the header count; a
	// past-date check-in renders date and clock time.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(guestsBase(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"已簽到 1",
		"未簽到",                  // 遲到中
		"已簽到 2024-06-15 18:30", // 已到場
		"/checkin\" data-guests-form", "/uncheckin\" data-guests-form",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("guest list missing %q", want)
		}
	}

	// Checking in stamps the current time.
	base := guestsBase(g.ID)
	unchecked := model.Guest{}
	if err := db.First(&unchecked, "gathering_id = ? AND name = ?", g.ID, "遲到中").Error; err != nil {
		t.Fatalf("load unchecked guest: %v", err)
	}
	before := time.Now()
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base+"/"+unchecked.ID.String()+"/checkin", url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != base {
		t.Fatalf("checkin status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), base)
	}
	var got model.Guest
	if err := db.First(&got, unchecked.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.CheckinAt == nil || got.CheckinAt.Before(before) {
		t.Errorf("CheckinAt = %v, want a stamp at or after %v", got.CheckinAt, before)
	}

	// Checking in again keeps the original time.
	first := *got.CheckinAt
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base+"/"+unchecked.ID.String()+"/checkin", url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("re-checkin status = %d, want 303", rec.Code)
	}
	if err := db.First(&got, unchecked.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.CheckinAt == nil || !got.CheckinAt.Equal(first) {
		t.Errorf("re-checkin CheckinAt = %v, want kept %v", got.CheckinAt, first)
	}

	// Unchecking clears the column; a nil CheckinAt scans back as NULL.
	// The reload uses a fresh struct: First into the reused one would keep
	// its stale non-nil pointer.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base+"/"+unchecked.ID.String()+"/uncheckin", url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != base {
		t.Fatalf("uncheckin status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), base)
	}
	var after model.Guest
	if err := db.First(&after, unchecked.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if after.CheckinAt != nil {
		t.Errorf("CheckinAt after uncheckin = %v, want nil", after.CheckinAt)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(base, ownerReq))
	if body := rec.Body.String(); !strings.Contains(body, "已簽到 1") {
		t.Error("header count after uncheckin does not show 已簽到 1")
	}
}

// 賓客管理頁的操作走 API：回應帶 Accept: application/json 時回傳換新後的
// 名單片段，而不是重導；表單本身仍是沒有 JavaScript 時的後備。
func TestGuestActionsAPI(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	guest := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", PersonCount: 2}
	doomed := model.Guest{GatheringID: g.ID, Name: "將被刪除", Account: "GONE01", Password: "BBBBBB", PersonCount: 1}
	for _, x := range []*model.Guest{&guest, &doomed} {
		if err := db.Create(x).Error; err != nil {
			t.Fatalf("create guest %q: %v", x.Name, err)
		}
	}
	base := guestsBase(g.ID)

	// 簽到：回應就是最新的名單，帶著已簽到的時間與取消簽到按鈕。
	html := callPageAPI(t, srv, post(t, base+"/"+guest.ID.String()+"/checkin", url.Values{}, ownerReq))
	for _, want := range []string{"共 2 位賓客", "已簽到 1", base + "/" + guest.ID.String() + "/uncheckin"} {
		if !strings.Contains(html, want) {
			t.Errorf("refreshed list after check-in missing %q", want)
		}
	}
	var arrived model.Guest
	if err := db.First(&arrived, guest.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if arrived.CheckinAt == nil {
		t.Error("CheckinAt after API check-in is nil")
	}

	// 取消簽到：同一份名單換回未簽到，計數也歸零。
	html = callPageAPI(t, srv, post(t, base+"/"+guest.ID.String()+"/uncheckin", url.Values{}, ownerReq))
	for _, want := range []string{"已簽到 0", "未簽到", base + "/" + guest.ID.String() + "/checkin"} {
		if !strings.Contains(html, want) {
			t.Errorf("refreshed list after undo missing %q", want)
		}
	}

	// 刪除：回應是拿掉該列之後的名單，人數也跟著減少。
	html = callPageAPI(t, srv, post(t, base+"/"+doomed.ID.String()+"/delete", url.Values{}, ownerReq))
	if strings.Contains(html, "將被刪除") {
		t.Error("refreshed list still shows the deleted guest")
	}
	if !strings.Contains(html, "共 1 位賓客") {
		t.Error("refreshed list after delete missing the updated count")
	}

	// 隨機生成走的建立端點同樣以名單回應，新賓客直接出現在回應裡。
	html = callPageAPI(t, srv, post(t, base, url.Values{"name": {"新賓客"}}, ownerReq))
	for _, want := range []string{"新賓客", "共 2 位賓客"} {
		if !strings.Contains(html, want) {
			t.Errorf("refreshed list after create missing %q", want)
		}
	}

	// 重新整理：GET 狀態端點回傳同一份名單。
	if html := callPageAPI(t, srv, get(base+"/state", ownerReq)); !strings.Contains(html, "新賓客") {
		t.Error("state endpoint body missing the guest added last")
	}

	// 驗證失敗時，fetch 呼叫拿到 JSON 錯誤而不是整頁的表單。
	rec := httptest.NewRecorder()
	bad := post(t, base, url.Values{}, ownerReq)
	bad.Header.Set("Accept", "application/json")
	srv.ServeHTTP(rec, bad)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid create = %d, want 422", rec.Code)
	}
	var payload struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if payload.Error == "" {
		t.Error("JSON error body is empty")
	}
}

// TestBatchCheckinGuest covers the list's batch action: the ticked
// guests are checked in with one time, an already checked-in guest keeps
// the time they arrived, an unticked guest stays unchecked, and IDs of
// another gathering's guests are ignored. The plain post redirects back
// to the list; the API variant answers with the refreshed body.
func TestBatchCheckinGuest(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	other := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	for _, x := range []*model.Gathering{&g, &other} {
		if err := db.Create(x).Error; err != nil {
			t.Fatalf("create gathering %s: %v", x.Name, err)
		}
	}
	arrived := time.Date(2024, 6, 15, 18, 30, 0, 0, time.Local)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	lee := model.Guest{GatheringID: g.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB"}
	chen := model.Guest{GatheringID: g.ID, Name: "陳大同", Account: "CHEN03", Password: "CCCCCC"}
	foreign := model.Guest{GatheringID: other.ID, Name: "別場的賓客", Account: "OTHER01", Password: "DDDDDD"}
	for _, x := range []*model.Guest{&wang, &lee, &chen, &foreign} {
		if err := db.Create(x).Error; err != nil {
			t.Fatalf("create guest %q: %v", x.Name, err)
		}
	}
	base := guestsBase(g.ID)

	// The list offers the batch controls and one checkbox per guest.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(base, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200", rec.Code)
	}
	for _, want := range []string{
		base + "/checkin\" data-guests-batch",
		`id="guests-batch"`,
		`name="guest_id" value="` + lee.ID.String() + `" form="guests-batch"`,
		"全選", "勾選者簽到",
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("guest list missing %q", want)
		}
	}

	// One batch checks in the ticked guests; the unticked one and the
	// other gathering's guest stay untouched.
	before := time.Now()
	rec = httptest.NewRecorder()
	form := url.Values{"guest_id": {wang.ID.String(), lee.ID.String(), foreign.ID.String()}}
	srv.ServeHTTP(rec, post(t, base+"/checkin", form, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != base {
		t.Fatalf("batch check-in status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), base)
	}

	states := map[string]struct {
		guest *model.Guest
		want  *time.Time
	}{
		"already checked in": {&wang, &arrived},
		"newly checked in":   {&lee, nil},
	}
	for name, tc := range states {
		var got model.Guest
		if err := db.First(&got, tc.guest.ID).Error; err != nil {
			t.Fatalf("%s: reload guest: %v", name, err)
		}
		if tc.want != nil {
			if got.CheckinAt == nil || !got.CheckinAt.Equal(*tc.want) {
				t.Errorf("%s: CheckinAt = %v, want kept %v", name, got.CheckinAt, tc.want)
			}
			continue
		}
		if got.CheckinAt == nil || got.CheckinAt.Before(before) {
			t.Errorf("%s: CheckinAt = %v, want a stamp at or after %v", name, got.CheckinAt, before)
		}
	}
	for _, untouched := range []*model.Guest{&chen, &foreign} {
		var got model.Guest
		if err := db.First(&got, untouched.ID).Error; err != nil {
			t.Fatalf("reload untouched guest: %v", err)
		}
		if got.CheckinAt != nil {
			t.Errorf("guest %q was checked in without being ticked", got.Name)
		}
	}

	// The API variant answers with the refreshed list; the new count is
	// already in it. An empty selection is a harmless no-op.
	if err := db.Model(&model.Guest{}).Where("id = ?", lee.ID).Update("checkin_at", nil).Error; err != nil {
		t.Fatalf("undo check-in: %v", err)
	}
	html := callPageAPI(t, srv, post(t, base+"/checkin", url.Values{"guest_id": {lee.ID.String()}}, ownerReq))
	if !strings.Contains(html, "已簽到 2") {
		t.Error("refreshed list after batch check-in missing the new count")
	}
	if html := callPageAPI(t, srv, post(t, base+"/checkin", url.Values{}, ownerReq)); !strings.Contains(html, "已簽到 2") {
		t.Error("empty batch selection must leave the list unchanged")
	}
}

func TestGuestOwnershipEnforced(t *testing.T) {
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
	guest := model.Guest{GatheringID: banquet.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA"}
	elsewhere := model.Guest{GatheringID: other.ID, Name: "別場的賓客", Account: "OTHER01", Password: "BBBBBB"}
	for _, gu := range []*model.Guest{&guest, &elsewhere} {
		if err := db.Create(gu).Error; err != nil {
			t.Fatalf("create guest %q: %v", gu.Name, err)
		}
	}
	base := guestsBase(banquet.ID)

	// A foreign account gets plain 404s on every guest route, including
	// the whole gathering being unknown to it.
	requests := []*http.Request{
		get(base, intruderReq),
		get(base+"/new", intruderReq),
		post(t, base, url.Values{"name": {"搶來的"}}, intruderReq),
		get(base+"/"+guest.ID.String()+"/edit", intruderReq),
		post(t, base+"/"+guest.ID.String(), url.Values{"name": {"搶來的"}}, intruderReq),
		post(t, base+"/"+guest.ID.String()+"/delete", url.Values{}, intruderReq),
		post(t, base+"/"+guest.ID.String()+"/checkin", url.Values{}, intruderReq),
		post(t, base+"/"+guest.ID.String()+"/uncheckin", url.Values{}, intruderReq),
		post(t, base+"/checkin", url.Values{"guest_id": {guest.ID.String()}}, intruderReq),
		get(guestsBase(uuid.New())+"/new", intruderReq),
	}
	for i, r := range requests {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("request %d (%v %s): status = %d, want 404", i, r.Method, r.URL.Path, rec.Code)
		}
	}

	// Even the owner cannot address another gathering's guest through
	// this gathering's path, and a malformed guest ID is a 404.
	for _, r := range []*http.Request{
		get(base+"/"+elsewhere.ID.String()+"/edit", ownerReq),
		post(t, base+"/"+elsewhere.ID.String()+"/delete", url.Values{}, ownerReq),
		post(t, base+"/"+elsewhere.ID.String()+"/checkin", url.Values{}, ownerReq),
		post(t, base+"/"+elsewhere.ID.String()+"/uncheckin", url.Values{}, ownerReq),
		get(base+"/not-a-uuid/edit", ownerReq),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", r.URL.Path, rec.Code)
		}
	}

	var count int64
	if err := db.Model(&model.Guest{}).Where("gathering_id = ?", banquet.ID).Count(&count).Error; err != nil {
		t.Fatalf("count guests: %v", err)
	}
	if count != 1 {
		t.Errorf("banquet guests after foreign access = %d rows, want 1", count)
	}
}

func TestDeleteGuest(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	doomed := model.Guest{GatheringID: g.ID, Name: "將被刪除", Account: "DOOMED", Password: "AAAAAA"}
	keep := model.Guest{GatheringID: g.ID, Name: "保留賓客", Account: "KEEPER", Password: "BBBBBB"}
	for _, guest := range []*model.Guest{&doomed, &keep} {
		if err := db.Create(guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsBase(g.ID)+"/"+doomed.ID.String()+"/delete", url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != guestsBase(g.ID) {
		t.Fatalf("delete status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), guestsBase(g.ID))
	}

	var count int64
	if err := db.Model(&model.Guest{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count guests: %v", err)
	}
	if count != 1 {
		t.Errorf("guests after delete = %d, want 1", count)
	}
	if err := db.First(&model.Guest{}, "gathering_id = ? AND name = ?", g.ID, "保留賓客").Error; err != nil {
		t.Errorf("surviving guest missing: %v", err)
	}
}

func TestDashboardLinksToGuests(t *testing.T) {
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
	if want := "href=\"" + guestsBase(g.ID) + "\""; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("dashboard missing guests link %q", want)
	}
}

// 賓客管理頁的搜尋：以簽到帳號關鍵字（不分大小寫的部分比對）與簽到狀態
// 篩選名單，兩者可以單獨或同時使用；頁首的總數與已簽到數仍是整場活動的
// 統計。重新整理與操作 API 帶著同樣的 query string 時，換上的名單維持
// 篩選；沒有 JavaScript 的表單提交也把 query string 留在重導的網址上。
func TestGuestsListSearch(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	arrived := time.Date(2024, 6, 15, 18, 30, 0, 0, time.Local)
	guests := []*model.Guest{
		{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived},
		{GatheringID: g.ID, Name: "王大明", Account: "WANG02", Password: "BBBBBB"},
		{GatheringID: g.ID, Name: "陳大同", Account: "CHEN03", Password: "CCCCCC", CheckinAt: &arrived},
	}
	for _, guest := range guests {
		if err := db.Create(guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}
	base := guestsBase(g.ID)

	cases := []struct {
		name    string
		query   string
		want    []string
		notWant []string
	}{
		{
			name:    "帳號關鍵字不分大小寫",
			query:   "?q=wang",
			want:    []string{"王小明", "王大明", "符合 2 位", "共 3 位賓客", "已簽到 2"},
			notWant: []string{"陳大同", "沒有符合條件的賓客"},
		},
		{
			name:    "帳號關鍵字加已簽到",
			query:   "?q=wang&status=checked-in",
			want:    []string{"王小明", "符合 1 位"},
			notWant: []string{"王大明", "陳大同", "沒有符合條件的賓客"},
		},
		{
			name:    "只篩已簽到",
			query:   "?status=checked-in",
			want:    []string{"王小明", "陳大同", "符合 2 位"},
			notWant: []string{"王大明"},
		},
		{
			name:    "只篩未簽到",
			query:   "?status=not-checked-in",
			want:    []string{"王大明", "符合 1 位"},
			notWant: []string{"王小明", "陳大同"},
		},
		{
			name:    "LIKE 萬用字元照字面比對",
			query:   "?q=%25",
			want:    []string{"沒有符合條件的賓客", "共 3 位賓客", "已簽到 2", "符合 0 位"},
			notWant: []string{"王小明", "王大明", "陳大同"},
		},
		{
			name:    "不認得的狀態當作沒篩選",
			query:   "?status=bogus",
			want:    []string{"王小明", "王大明", "陳大同", "共 3 位賓客"},
			notWant: []string{"清除條件"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, get(base+tc.query, ownerReq))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200", tc.query, rec.Code)
			}
			body := rec.Body.String()
			for _, want := range tc.want {
				if !strings.Contains(body, want) {
					t.Errorf("body missing %q", want)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(body, notWant) {
					t.Errorf("body unexpectedly contains %q", notWant)
				}
			}
		})
	}

	// 表單保留送出的條件：輸入框的值與選中的狀態都留在頁面上。
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(base+"?q=wang&status=not-checked-in", ownerReq))
	body := rec.Body.String()
	for _, want := range []string{
		`value="wang"`,
		`<option value="not-checked-in" selected>未簽到</option>`,
		`href="` + base + `">清除條件</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("search form missing %q", want)
		}
	}

	// 重新整理（狀態端點）帶著篩選：換上的名單仍只有未簽到的。
	html := callPageAPI(t, srv, get(base+"/state?status=not-checked-in", ownerReq))
	if !strings.Contains(html, "王大明") || strings.Contains(html, "王小明") {
		t.Error("state endpoint with filter did not keep the list filtered")
	}

	// 沒有 JavaScript 的表單提交（已帶篩選的網址）重導回同樣篩選的列表。
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base+"/"+guests[1].ID.String()+"/checkin?status=not-checked-in", url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != base+"?status=not-checked-in" {
		t.Errorf("filtered checkin redirect = %d %q, want 303 %s?status=not-checked-in",
			rec.Code, rec.Header().Get("Location"), base)
	}
}
