package gatherings

// 賓客管理 JSON API 的測試；共用 gatherings_test.go 的輔助函式。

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

// guestsBase is the guest management page path of one gathering.
func guestsBase(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/guests"
}

// guestsAPIBase is the guest management API path of one gathering.
func guestsAPIBase(gatheringID uuid.UUID) string {
	return "/api/gatherings/" + gatheringID.String() + "/guests"
}

func TestGuestsRequireSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))
	base := guestsAPIBase(uuid.New())
	id := uuid.New().String()

	for _, r := range []*http.Request{
		get(base, nil),
		post(t, base, url.Values{"name": {"王小明"}}, nil),
		get(base+"/"+id, nil),
		put(t, base+"/"+id, url.Values{"name": {"王小明"}}, nil),
		deleteReq(t, base+"/"+id, nil),
		post(t, base+"/"+id+"/checkin", url.Values{}, nil),
		post(t, base+"/"+id+"/uncheckin", url.Values{}, nil),
		post(t, base+"/checkin", url.Values{"guest_id": {id}}, nil),
		post(t, base+"/import", url.Values{}, nil),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous = %d, want 401", r.Method, r.URL.Path, rec.Code)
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
	srv.ServeHTTP(rec, get(guestsAPIBase(banquet.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var payload apiGuestsResponse
	decode(t, rec, &payload)
	if payload.Gathering.Name != "主人的婚宴" {
		t.Errorf("gathering name = %q, want 主人的婚宴", payload.Gathering.Name)
	}
	if payload.TotalCount != 2 || payload.CheckedInCount != 0 {
		t.Errorf("totals = %d/%d, want 2/0", payload.TotalCount, payload.CheckedInCount)
	}
	if len(payload.Guests) != 2 {
		t.Fatalf("guests = %d, want 2", len(payload.Guests))
	}
	first, second := payload.Guests[0], payload.Guests[1]
	if first.Name != "王小明" || first.Account != "WANG01" || first.Password != "AAAAAA" || first.PersonCount != 3 {
		t.Errorf("guest[0] = %+v, want 王小明 WANG01 AAAAAA 3", first)
	}
	if second.Name != "李小美" || second.Account != "LEE02" || second.Password != "BBBBBB" || second.PersonCount != 1 {
		t.Errorf("guest[1] = %+v, want 李小美 LEE02 BBBBBB 1", second)
	}
	for _, guest := range payload.Guests {
		if guest.Name == "外人的賓客" || guest.Password == "CCCCCC" {
			t.Error("guest list leaked another gathering's guest")
		}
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
	srv.ServeHTTP(rec, post(t, guestsAPIBase(g.ID), form, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d %s, want 201", rec.Code, rec.Body.String())
	}
	var created apiGuest
	decode(t, rec, &created)
	for field, value := range map[string]string{"account": created.Account, "password": created.Password} {
		if len(value) != 6 {
			t.Errorf("generated %s = %q, want 6 characters", field, value)
		}
		for _, c := range value {
			if !strings.ContainsRune("23456789ABCDEFGHJKMNPQRSTUVWXYZ", c) {
				t.Errorf("generated %s %q contains ambiguous character %q", field, value, c)
			}
		}
	}
	var got model.Guest
	if err := db.First(&got, "gathering_id = ? AND name = ?", g.ID, "王小明").Error; err != nil {
		t.Fatalf("load created guest: %v", err)
	}
	if got.Account != created.Account || got.Password != created.Password {
		t.Errorf("stored credentials = %q/%q, response = %q/%q", got.Account, got.Password, created.Account, created.Password)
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
	base := guestsAPIBase(g.ID)

	for _, tc := range []struct {
		raw  string
		want int
	}{{"", 1}, {" 3 ", 3}} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, base, url.Values{"name": {"家庭"}, "person_count": {tc.raw}}, ownerReq))
		if rec.Code != http.StatusCreated {
			t.Fatalf("新增人數 %q：%d %s", tc.raw, rec.Code, rec.Body.String())
		}
		var created apiGuest
		decode(t, rec, &created)
		if created.PersonCount != tc.want {
			t.Fatalf("人數 = %d，預期 %d", created.PersonCount, tc.want)
		}
	}
	var guest model.Guest
	if err := db.First(&guest, "person_count = ?", 3).Error; err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(base+"/"+guest.ID.String(), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("讀取賓客：%d", rec.Code)
	}
	var fetched apiGuest
	decode(t, rec, &fetched)
	if fetched.PersonCount != 3 || fetched.Account != guest.Account || fetched.Password != guest.Password {
		t.Error("單筆讀取未帶出原有人數或憑證")
	}
	for _, tc := range []struct {
		raw  string
		want int
	}{{"5", 5}, {"", 1}} {
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, put(t, base+"/"+guest.ID.String(), url.Values{"name": {"家庭"}, "person_count": {tc.raw}}, ownerReq))
		if rec.Code != http.StatusOK {
			t.Fatalf("更新人數 %q：%d %s", tc.raw, rec.Code, rec.Body.String())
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
		for _, tc := range []struct {
			method string
			path   string
		}{{"POST", base}, {"PUT", base + "/" + guest.ID.String()}} {
			rec := httptest.NewRecorder()
			var req *http.Request
			if tc.method == http.MethodPut {
				req = put(t, tc.path, url.Values{"name": {"不應儲存"}, "person_count": {raw}}, ownerReq)
			} else {
				req = post(t, tc.path, url.Values{"name": {"不應儲存"}, "person_count": {raw}}, ownerReq)
			}
			srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(apiError(t, rec), "人數須為大於或等於 1 的整數") {
				t.Errorf("非法人數 %q 未驗證：%d", raw, rec.Code)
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
	srv.ServeHTTP(rec, post(t, guestsAPIBase(g.ID), form, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", rec.Code)
	}
	var got model.Guest
	if err := db.First(&got, "gathering_id = ?", g.ID).Error; err != nil {
		t.Fatalf("load created guest: %v", err)
	}
	if got.Password != "105" {
		t.Errorf("Password = %q, want %q", got.Password, "105")
	}

	// A code already claimed in this gathering answers 422 with a message.
	dup := url.Values{"name": {"李小美"}, "password": {"105"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsAPIBase(g.ID), dup, ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("duplicate status = %d, want 422", rec.Code)
	}
	if msg := apiError(t, rec); !strings.Contains(msg, "此密碼已經被這場活動的其他賓客使用") {
		t.Errorf("duplicate error = %q, want friendly message", msg)
	}

	// The same code is fine under another gathering.
	other := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create other gathering: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsAPIBase(other.ID), url.Values{"name": {"陳大同"}, "password": {"105"}}, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("cross-gathering create status = %d, want 201", rec.Code)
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
	srv.ServeHTTP(rec, post(t, guestsAPIBase(g.ID), form, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", rec.Code)
	}
	var got model.Guest
	if err := db.First(&got, "gathering_id = ?", g.ID).Error; err != nil {
		t.Fatalf("load created guest: %v", err)
	}
	if got.Account != "wang01" {
		t.Errorf("Account = %q, want %q", got.Account, "wang01")
	}

	// An account already claimed in this gathering answers 422 with a
	// message even with a different password.
	dup := url.Values{"name": {"李小美"}, "account": {"wang01"}, "password": {""}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsAPIBase(g.ID), dup, ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("duplicate status = %d, want 422", rec.Code)
	}
	if msg := apiError(t, rec); !strings.Contains(msg, "此帳號已經被這場活動的其他賓客使用") {
		t.Errorf("duplicate error = %q, want friendly message", msg)
	}

	// The same account is fine under another gathering.
	other := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create other gathering: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, guestsAPIBase(other.ID), url.Values{"name": {"陳大同"}, "account": {"wang01"}}, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("cross-gathering create status = %d, want 201", rec.Code)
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
		srv.ServeHTTP(rec, post(t, guestsAPIBase(g.ID), tc.form, ownerReq))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422", tc.name, rec.Code)
		}
		if msg := apiError(t, rec); !strings.Contains(msg, tc.error) {
			t.Errorf("%s: error = %q, want %q", tc.name, msg, tc.error)
		}
	}

	if count := countGatheringGuests(t, db, g); count != 0 {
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
	base := guestsAPIBase(g.ID)

	// 單筆讀取帶出既有的姓名、帳號與密碼。
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(base+"/"+guest.ID.String(), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("get guest status = %d, want 200", rec.Code)
	}
	var fetched apiGuest
	decode(t, rec, &fetched)
	if fetched.Name != "王小明" || fetched.Account != "WANG01" || fetched.Password != "AAAAAA" {
		t.Errorf("fetched guest = %+v, want stored values", fetched)
	}

	// A blank account or password keeps the stored one.
	form := url.Values{"name": {"王大明"}, "account": {""}, "password": {""}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, put(t, base+"/"+guest.ID.String(), form, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, want 200", rec.Code)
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
	srv.ServeHTTP(rec, put(t, base+"/"+guest.ID.String(), form, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("recredential status = %d, want 200", rec.Code)
	}
	if err := db.First(&got, guest.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.Account != "WMING" || got.Password != "ZZZZ99" {
		t.Errorf("credentials = %q/%q, want WMING/ZZZZ99", got.Account, got.Password)
	}

	// Changing onto another guest's credentials answers 422 with a message.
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
		srv.ServeHTTP(rec, put(t, base+"/"+guest.ID.String(), tc.form, ownerReq))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: update status = %d, want 422", tc.name, rec.Code)
		}
		if msg := apiError(t, rec); !strings.Contains(msg, tc.errMsg) {
			t.Errorf("%s: error = %q, want %q", tc.name, msg, tc.errMsg)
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
	base := guestsAPIBase(g.ID)

	// The list shows each guest's check-in state and the header count; a
	// past-date check-in renders date and clock time.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(base, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200", rec.Code)
	}
	var list apiGuestsResponse
	decode(t, rec, &list)
	if list.CheckedInCount != 1 {
		t.Errorf("CheckedInCount = %d, want 1", list.CheckedInCount)
	}
	byName := map[string]apiGuest{}
	for _, guest := range list.Guests {
		byName[guest.Name] = guest
	}
	if byName["遲到中"].CheckedIn || byName["遲到中"].CheckinTime != "" {
		t.Errorf("unchecked guest = %+v, want unchecked", byName["遲到中"])
	}
	if !byName["已到場"].CheckedIn || byName["已到場"].CheckinTime != "2024-06-15 18:30" {
		t.Errorf("checked-in guest = %+v, want 2024-06-15 18:30", byName["已到場"])
	}

	// Checking in stamps the current time.
	unchecked := model.Guest{}
	if err := db.First(&unchecked, "gathering_id = ? AND name = ?", g.ID, "遲到中").Error; err != nil {
		t.Fatalf("load unchecked guest: %v", err)
	}
	before := time.Now()
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base+"/"+unchecked.ID.String()+"/checkin", url.Values{}, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("checkin status = %d, want 200", rec.Code)
	}
	var checked apiGuest
	decode(t, rec, &checked)
	if !checked.CheckedIn || checked.CheckinTime == "" {
		t.Errorf("checkin payload = %+v, want checked in", checked)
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
	if rec.Code != http.StatusOK {
		t.Fatalf("re-checkin status = %d, want 200", rec.Code)
	}
	if err := db.First(&got, unchecked.ID).Error; err != nil {
		t.Fatalf("reload guest: %v", err)
	}
	if got.CheckinAt == nil || !got.CheckinAt.Equal(first) {
		t.Errorf("re-checkin CheckinAt = %v, want kept %v", got.CheckinAt, first)
	}

	// Unchecking clears the column; a nil CheckinAt scans back as NULL.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base+"/"+unchecked.ID.String()+"/uncheckin", url.Values{}, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("uncheckin status = %d, want 200", rec.Code)
	}
	var cleared apiGuest
	decode(t, rec, &cleared)
	if cleared.CheckedIn || cleared.CheckinTime != "" {
		t.Errorf("uncheckin payload = %+v, want unchecked", cleared)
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
	decode(t, rec, &list)
	if list.CheckedInCount != 1 {
		t.Errorf("CheckedInCount after uncheckin = %d, want 1", list.CheckedInCount)
	}
}

// TestBatchCheckinGuest covers the list's batch action: the ticked guests
// are checked in with one time, an already checked-in guest keeps the time
// they arrived, an unticked guest stays unchecked, and IDs of another
// gathering's guests are ignored. An empty selection is a harmless no-op.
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
	base := guestsAPIBase(g.ID)

	// One batch checks in the ticked guests; the unticked one and the
	// other gathering's guest stay untouched.
	before := time.Now()
	form := url.Values{"guest_id": {wang.ID.String(), lee.ID.String(), foreign.ID.String()}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base+"/checkin", form, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("batch check-in status = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var result struct {
		CheckedIn int64 `json:"checkedIn"`
	}
	decode(t, rec, &result)
	if result.CheckedIn != 1 {
		t.Errorf("checkedIn = %d, want 1 (only the unchecked ticked guest)", result.CheckedIn)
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

	// An empty selection is a harmless no-op.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base+"/checkin", url.Values{}, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("empty batch status = %d, want 200", rec.Code)
	}
	decode(t, rec, &result)
	if result.CheckedIn != 0 {
		t.Errorf("empty batch checkedIn = %d, want 0", result.CheckedIn)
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
	base := guestsAPIBase(banquet.ID)

	// A foreign account gets plain 404s on every guest API route, including
	// the whole gathering being unknown to it.
	requests := []*http.Request{
		get(base, intruderReq),
		post(t, base, url.Values{"name": {"搶來的"}}, intruderReq),
		get(base+"/"+guest.ID.String(), intruderReq),
		put(t, base+"/"+guest.ID.String(), url.Values{"name": {"搶來的"}}, intruderReq),
		deleteReq(t, base+"/"+guest.ID.String(), intruderReq),
		post(t, base+"/"+guest.ID.String()+"/checkin", url.Values{}, intruderReq),
		post(t, base+"/"+guest.ID.String()+"/uncheckin", url.Values{}, intruderReq),
		post(t, base+"/checkin", url.Values{"guest_id": {guest.ID.String()}}, intruderReq),
		get(guestsAPIBase(uuid.New())+"/"+guest.ID.String(), intruderReq),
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
		get(base+"/"+elsewhere.ID.String(), ownerReq),
		put(t, base+"/"+elsewhere.ID.String(), url.Values{"name": {"改到"}}, ownerReq),
		deleteReq(t, base+"/"+elsewhere.ID.String(), ownerReq),
		post(t, base+"/"+elsewhere.ID.String()+"/checkin", url.Values{}, ownerReq),
		post(t, base+"/"+elsewhere.ID.String()+"/uncheckin", url.Values{}, ownerReq),
		get(base+"/not-a-uuid", ownerReq),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: status = %d, want 404", r.Method, r.URL.Path, rec.Code)
		}
	}

	if count := countGatheringGuests(t, db, banquet); count != 1 {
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
	srv.ServeHTTP(rec, deleteReq(t, guestsAPIBase(g.ID)+"/"+doomed.ID.String(), ownerReq))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", rec.Code)
	}

	if count := countGatheringGuests(t, db, g); count != 1 {
		t.Errorf("guests after delete = %d, want 1", count)
	}
	if err := db.First(&model.Guest{}, "gathering_id = ? AND name = ?", g.ID, "保留賓客").Error; err != nil {
		t.Errorf("surviving guest missing: %v", err)
	}
}

// 賓客管理 API 的搜尋：以簽到帳號關鍵字（不分大小寫的部分比對）與簽到
// 狀態篩選名單，兩者可以單獨或同時使用；回應裡的總數與已簽到數仍是整場
// 活動的統計。不認得的狀態當作沒篩選，LIKE 萬用字元照字面比對。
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
	base := guestsAPIBase(g.ID)

	cases := []struct {
		name      string
		query     string
		wantNames []string
		notWant   []string
		wantCount int
		filtered  bool
	}{
		{
			name:      "帳號關鍵字不分大小寫",
			query:     "?q=wang",
			wantNames: []string{"王小明", "王大明"},
			notWant:   []string{"陳大同"},
			wantCount: 2,
			filtered:  true,
		},
		{
			name:      "帳號關鍵字加已簽到",
			query:     "?q=wang&status=checked-in",
			wantNames: []string{"王小明"},
			notWant:   []string{"王大明", "陳大同"},
			wantCount: 1,
			filtered:  true,
		},
		{
			name:      "只篩已簽到",
			query:     "?status=checked-in",
			wantNames: []string{"王小明", "陳大同"},
			notWant:   []string{"王大明"},
			wantCount: 2,
			filtered:  true,
		},
		{
			name:      "只篩未簽到",
			query:     "?status=not-checked-in",
			wantNames: []string{"王大明"},
			notWant:   []string{"王小明", "陳大同"},
			wantCount: 1,
			filtered:  true,
		},
		{
			name:      "LIKE 萬用字元照字面比對",
			query:     "?q=%25",
			notWant:   []string{"王小明", "王大明", "陳大同"},
			wantCount: 0,
			filtered:  true,
		},
		{
			name:      "不認得的狀態當作沒篩選",
			query:     "?status=bogus",
			wantNames: []string{"王小明", "王大明", "陳大同"},
			wantCount: 3,
			filtered:  false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, get(base+tc.query, ownerReq))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200", tc.query, rec.Code)
			}
			var payload apiGuestsResponse
			decode(t, rec, &payload)
			if payload.TotalCount != 3 || payload.CheckedInCount != 2 {
				t.Errorf("totals = %d/%d, want 3/2 (whole gathering)", payload.TotalCount, payload.CheckedInCount)
			}
			if payload.Filtered != tc.filtered {
				t.Errorf("Filtered = %t, want %t", payload.Filtered, tc.filtered)
			}
			if len(payload.Guests) != tc.wantCount {
				t.Errorf("guests = %d, want %d", len(payload.Guests), tc.wantCount)
			}
			for _, want := range tc.wantNames {
				found := false
				for _, guest := range payload.Guests {
					if guest.Name == want {
						found = true
					}
				}
				if !found {
					t.Errorf("guest list missing %q", want)
				}
			}
			for _, guest := range payload.Guests {
				for _, notWant := range tc.notWant {
					if guest.Name == notWant {
						t.Errorf("guest list unexpectedly contains %q", notWant)
					}
				}
			}
		})
	}
}
