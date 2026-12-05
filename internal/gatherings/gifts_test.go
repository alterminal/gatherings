package gatherings

// Tests for the gift ledger pages; they reuse the helpers from
// gatherings_test.go within the same package.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

// giftsBase is the gift ledger path of one gathering.
func giftsBase(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/gifts"
}

// strptr seeds a gift's optional description column.
func strptr(s string) *string { return &s }

func TestGiftsRequireSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))
	base := giftsBase(uuid.New())

	for _, path := range []string{base, base + "/new"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
			t.Errorf("GET %s anonymous = %d %q, want 303 /landing", path, rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestGiftsListSortedAndIsolated(t *testing.T) {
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

	// Insert out of arrival order, interleaved with other gatherings'
	// gifts, to check the sort, the per-gathering isolation and the cash
	// total. CreatedAt is set explicitly (GORM only autofills it when
	// zero) so the order does not depend on insert timing.
	base := time.Now().Truncate(time.Microsecond)
	sixThousand := int64(6000)
	thirtySixHundred := int64(3600)
	twelveHundred := int64(1200)
	for _, gift := range []model.Gift{
		{GatheringID: banquet.ID, Name: "後來的", Amount: &thirtySixHundred, CreatedAt: base.Add(2 * time.Minute)},
		{GatheringID: tailgate.ID, Name: "尾牙的禮", Amount: &twelveHundred, CreatedAt: base.Add(time.Minute)},
		{GatheringID: banquet.ID, Name: "最早的", Amount: &sixThousand, CreatedAt: base},
		{GatheringID: foreign.ID, Name: "外人的禮", Description: strptr("花瓶一對"), CreatedAt: base},
		{GatheringID: banquet.ID, Name: "中間的", Description: strptr("花瓶一對"), CreatedAt: base.Add(time.Minute)},
	} {
		if err := db.Create(&gift).Error; err != nil {
			t.Fatalf("create gift %q: %v", gift.Name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(giftsBase(banquet.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	// 6,000 + 3,600 with the comma the ledger header formats.
	for _, want := range []string{"主人的婚宴", "共 3 筆", "禮金合計 9,600 元", "禮金 6,000 元", "花瓶一對", giftsBase(banquet.ID) + "/new"} {
		if !strings.Contains(body, want) {
			t.Errorf("gift list missing %q", want)
		}
	}
	last := 0
	for _, name := range []string{"最早的", "中間的", "後來的"} {
		i := strings.Index(body, name)
		if i < 0 || i < last {
			t.Errorf("gift %q out of order or missing (index %d, previous %d)", name, i, last)
		}
		last = i
	}
	for _, leak := range []string{"尾牙的禮", "外人的禮"} {
		if strings.Contains(body, leak) {
			t.Errorf("gift list leaked %q from another gathering", leak)
		}
	}
}

func TestCreateGift(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	guest := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "1111"}
	if err := db.Create(&guest).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}

	// The cash shape: giver linked to the guest list.
	form := url.Values{"name": {"王小明"}, "guest_id": {guest.ID.String()}, "amount": {"6000"}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, giftsBase(g.ID), form, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != giftsBase(g.ID) {
		t.Fatalf("create status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), giftsBase(g.ID))
	}
	var got model.Gift
	if err := db.First(&got, "gathering_id = ? AND name = ?", g.ID, "王小明").Error; err != nil {
		t.Fatalf("load created gift: %v", err)
	}
	if got.GuestID == nil || *got.GuestID != guest.ID {
		t.Errorf("GuestID = %v, want %s", got.GuestID, guest.ID)
	}
	if got.Amount == nil || *got.Amount != 6000 {
		t.Errorf("Amount = %v, want 6000", got.Amount)
	}
	if got.Description != nil {
		t.Errorf("Description = %v, want nil", got.Description)
	}

	// The non-cash shape: unlinked, description only; a blank guest_id
	// and amount store NULL, not the previous entry's values.
	form = url.Values{"name": {"陳大同"}, "guest_id": {""}, "amount": {""}, "description": {"花瓶一對"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, giftsBase(g.ID), form, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("second create status = %d, want 303", rec.Code)
	}
	// A dest carrying the first query's primary key would poison First's
	// conditions; query into a clean value.
	var present model.Gift
	if err := db.First(&present, "gathering_id = ? AND name = ?", g.ID, "陳大同").Error; err != nil {
		t.Fatalf("load created present: %v", err)
	}
	if present.GuestID != nil || present.Amount != nil {
		t.Errorf("present GuestID, Amount = %v, %v; want nil, nil", present.GuestID, present.Amount)
	}
	if present.Description == nil || *present.Description != "花瓶一對" {
		t.Errorf("Description = %v, want 花瓶一對", present.Description)
	}
}

func TestCreateGiftValidation(t *testing.T) {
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
			form:  url.Values{"name": {"  "}, "amount": {"6000"}},
			error: "請輸入送禮人姓名",
		},
		{
			name:  "name too long",
			form:  url.Values{"name": {strings.Repeat("王", 256)}, "amount": {"6000"}},
			error: "送禮人姓名不得超過 255 字",
		},
		{
			name:  "non-numeric amount",
			form:  url.Values{"name": {"王小明"}, "amount": {"六千"}},
			error: "禮金金額必須是 1 以上的整數",
		},
		{
			name:  "zero amount",
			form:  url.Values{"name": {"王小明"}, "amount": {"0"}},
			error: "禮金金額必須是 1 以上的整數",
		},
		{
			name:  "negative amount",
			form:  url.Values{"name": {"王小明"}, "amount": {"-6000"}},
			error: "禮金金額必須是 1 以上的整數",
		},
		{
			name:  "amount beyond int64",
			form:  url.Values{"name": {"王小明"}, "amount": {"99999999999999999999"}},
			error: "禮金金額必須是 1 以上的整數",
		},
		{
			name:  "neither amount nor description",
			form:  url.Values{"name": {"王小明"}},
			error: "請輸入禮金金額或禮物描述",
		},
		{
			name:  "description too long",
			form:  url.Values{"name": {"王小明"}, "description": {strings.Repeat("瓶", 1025)}},
			error: "禮物描述不得超過 1024 字",
		},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, giftsBase(g.ID), tc.form, ownerReq))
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
	if err := db.Model(&model.Gift{}).Count(&count).Error; err != nil {
		t.Fatalf("count gifts: %v", err)
	}
	if count != 0 {
		t.Errorf("gifts stored after invalid submissions = %d, want 0", count)
	}
}

func TestGiftGuestLinkRejectsForeignGuest(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	banquet := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	other := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	for _, g := range []*model.Gathering{&banquet, &other} {
		if err := db.Create(g).Error; err != nil {
			t.Fatalf("create gathering %s: %v", g.Name, err)
		}
	}
	elsewhere := model.Guest{GatheringID: other.ID, Name: "別場的賓客", Account: "LEE01", Password: "2222"}
	if err := db.Create(&elsewhere).Error; err != nil {
		t.Fatalf("create foreign guest: %v", err)
	}

	// The giver select lists only this gathering's guests, so a guest of
	// another gathering, an unknown UUID and a malformed value are all
	// tampering: plain 404s, like the seating route's table select.
	for _, raw := range []string{elsewhere.ID.String(), uuid.New().String(), "not-a-uuid"} {
		form := url.Values{"name": {"王小明"}, "amount": {"6000"}, "guest_id": {raw}}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, giftsBase(banquet.ID), form, ownerReq))
		if rec.Code != http.StatusNotFound {
			t.Errorf("create with guest_id %q: status = %d, want 404", raw, rec.Code)
		}
	}

	var count int64
	if err := db.Model(&model.Gift{}).Where("gathering_id = ?", banquet.ID).Count(&count).Error; err != nil {
		t.Fatalf("count gifts: %v", err)
	}
	if count != 0 {
		t.Errorf("banquet gifts after tampered guest links = %d, want 0", count)
	}
}

func TestEditAndUpdateGift(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	guest := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "1111"}
	if err := db.Create(&guest).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}
	sixThousand := int64(6000)
	gift := model.Gift{GatheringID: g.ID, GuestID: &guest.ID, Name: "王小明", Amount: &sixThousand}
	if err := db.Create(&gift).Error; err != nil {
		t.Fatalf("create gift: %v", err)
	}

	// The edit form is prefilled with the stored values, the giver
	// select marking the linked guest.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(giftsBase(g.ID)+"/"+gift.ID.String()+"/edit", ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("edit form status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"value=\"王小明\"", "value=\"6000\"",
		`value="` + guest.ID.String() + `" selected`,
		"/gifts/" + gift.ID.String() + "/delete",
		"刪除禮物", "登出",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("edit form missing %q", want)
		}
	}

	// Blanking the amount and filling the description switches the entry
	// from cash to a present, and blanking the guest select unlinks it.
	form := url.Values{"name": {"王小明"}, "guest_id": {""}, "amount": {""}, "description": {"花瓶一對"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, giftsBase(g.ID)+"/"+gift.ID.String(), form, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != giftsBase(g.ID) {
		t.Fatalf("update status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), giftsBase(g.ID))
	}
	var got model.Gift
	if err := db.First(&got, gift.ID).Error; err != nil {
		t.Fatalf("reload gift: %v", err)
	}
	if got.Amount != nil {
		t.Errorf("Amount after blanking = %v, want nil", got.Amount)
	}
	if got.Description == nil || *got.Description != "花瓶一對" {
		t.Errorf("Description after update = %v, want 花瓶一對", got.Description)
	}
	if got.GuestID != nil {
		t.Errorf("GuestID after unlinking = %v, want nil", got.GuestID)
	}

	// Explicit values are saved, both cash and description at once.
	form = url.Values{"name": {"王小明全家"}, "guest_id": {guest.ID.String()}, "amount": {"12000"}, "description": {"另送花瓶"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, giftsBase(g.ID)+"/"+gift.ID.String(), form, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("second update status = %d, want 303", rec.Code)
	}
	if err := db.First(&got, gift.ID).Error; err != nil {
		t.Fatalf("reload gift: %v", err)
	}
	if got.Name != "王小明全家" || got.Amount == nil || *got.Amount != 12000 ||
		got.Description == nil || *got.Description != "另送花瓶" || got.GuestID == nil || *got.GuestID != guest.ID {
		t.Errorf("after explicit update = %+v %+v %+v %+v, want 王小明全家 12000 另送花瓶 linked", got.Name, got.Amount, got.Description, got.GuestID)
	}
}

func TestGiftOwnershipEnforced(t *testing.T) {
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
	gift := model.Gift{GatheringID: banquet.ID, Name: "王小明", Description: strptr("花瓶一對")}
	elsewhere := model.Gift{GatheringID: other.ID, Name: "別場的禮", Description: strptr("畫一幅")}
	for _, gf := range []*model.Gift{&gift, &elsewhere} {
		if err := db.Create(gf).Error; err != nil {
			t.Fatalf("create gift %q: %v", gf.Name, err)
		}
	}
	base := giftsBase(banquet.ID)

	// A foreign account gets plain 404s on every gift route, including
	// the whole gathering being unknown to it.
	requests := []*http.Request{
		get(base, intruderReq),
		get(base+"/new", intruderReq),
		post(t, base, url.Values{"name": {"搶來的"}, "amount": {"6000"}}, intruderReq),
		get(base+"/"+gift.ID.String()+"/edit", intruderReq),
		post(t, base+"/"+gift.ID.String(), url.Values{"name": {"搶來的"}, "amount": {"6000"}}, intruderReq),
		post(t, base+"/"+gift.ID.String()+"/delete", url.Values{}, intruderReq),
		get(giftsBase(uuid.New())+"/new", intruderReq),
	}
	for i, r := range requests {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("request %d (%v %s): status = %d, want 404", i, r.Method, r.URL.Path, rec.Code)
		}
	}

	// Even the owner cannot address another gathering's gift through
	// this gathering's path, and a malformed gift ID is a 404.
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
	if err := db.Model(&model.Gift{}).Where("gathering_id = ?", banquet.ID).Count(&count).Error; err != nil {
		t.Fatalf("count gifts: %v", err)
	}
	if count != 1 {
		t.Errorf("banquet gifts after foreign access = %d rows, want 1", count)
	}
}

func TestDeleteGift(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	doomed := model.Gift{GatheringID: g.ID, Name: "將被刪除", Description: strptr("花瓶一對")}
	keep := model.Gift{GatheringID: g.ID, Name: "保留的", Description: strptr("畫一幅")}
	for _, gf := range []*model.Gift{&doomed, &keep} {
		if err := db.Create(gf).Error; err != nil {
			t.Fatalf("create gift %q: %v", gf.Name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, giftsBase(g.ID)+"/"+doomed.ID.String()+"/delete", url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != giftsBase(g.ID) {
		t.Fatalf("delete status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), giftsBase(g.ID))
	}

	var count int64
	if err := db.Model(&model.Gift{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count gifts: %v", err)
	}
	if count != 1 {
		t.Errorf("gifts after delete = %d, want 1", count)
	}
	if err := db.First(&model.Gift{}, "gathering_id = ? AND name = ?", g.ID, "保留的").Error; err != nil {
		t.Errorf("surviving gift missing: %v", err)
	}
}

func TestDashboardLinksToGifts(t *testing.T) {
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
	if want := "href=\"" + giftsBase(g.ID) + "\""; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("dashboard missing gifts link %q", want)
	}
}
