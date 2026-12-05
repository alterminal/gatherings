package gatherings

// Tests for the prize management pages; they reuse the helpers from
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

// prizesBase is the prize management path of one gathering.
func prizesBase(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/prizes"
}

func TestPrizesRequireSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))
	base := prizesBase(uuid.New())

	for _, path := range []string{base, base + "/new"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
			t.Errorf("GET %s anonymous = %d %q, want 303 /landing", path, rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestPrizesListSortedAndIsolated(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	other, _ := signIn(t, db, "other@example.com")

	tailgate := model.Gathering{OwnerID: owner.ID, Name: "主人的尾牙"}
	wedding := model.Gathering{OwnerID: owner.ID, Name: "主人的婚宴"}
	foreign := model.Gathering{OwnerID: other.ID, Name: "別人的活動"}
	for _, g := range []*model.Gathering{&tailgate, &wedding, &foreign} {
		if err := db.Create(g).Error; err != nil {
			t.Fatalf("create gathering %s: %v", g.Name, err)
		}
	}

	// Insert out of draw order, interleaved with other gatherings'
	// prizes, to check the sort, the per-gathering isolation and the
	// quota total. CreatedAt is set explicitly (GORM only autofills it
	// when zero) so same-position ties resolve deterministically.
	base := time.Now().Truncate(time.Microsecond)
	for _, prize := range []model.Prize{
		{GatheringID: tailgate.ID, Name: "頭獎：iPhone 17", Quantity: 1, Position: 3, CreatedAt: base.Add(2 * time.Minute)},
		{GatheringID: wedding.ID, Name: "婚宴的獎", Quantity: 2, Position: 1, CreatedAt: base},
		{GatheringID: tailgate.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 1, CreatedAt: base},
		{GatheringID: foreign.ID, Name: "外人的獎", Quantity: 1, Position: 1, CreatedAt: base},
		{GatheringID: tailgate.ID, Name: "二獎：耳機", Quantity: 3, Position: 2, CreatedAt: base.Add(time.Minute)},
	} {
		if err := db.Create(&prize).Error; err != nil {
			t.Fatalf("create prize %q: %v", prize.Name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(prizesBase(tailgate.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	// 1 + 3 + 10 with the count and total the list header formats.
	for _, want := range []string{"主人的尾牙", "共 3 個獎項", "總名額 14 名", "10 名 · 順序 1", prizesBase(tailgate.ID) + "/new"} {
		if !strings.Contains(body, want) {
			t.Errorf("prize list missing %q", want)
		}
	}
	last := 0
	for _, name := range []string{"三獎：保溫杯", "二獎：耳機", "頭獎：iPhone 17"} {
		i := strings.Index(body, name)
		if i < 0 || i < last {
			t.Errorf("prize %q out of order or missing (index %d, previous %d)", name, i, last)
		}
		last = i
	}
	for _, leak := range []string{"婚宴的獎", "外人的獎"} {
		if strings.Contains(body, leak) {
			t.Errorf("prize list leaked %q from another gathering", leak)
		}
	}
}

func TestPrizesListLinksToScreen(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("建立活動失敗：%v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(prizesBase(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("獎品管理頁面狀態 = %d，預期 200", rec.Code)
	}
	path := screenPath(g.ID)
	want := `href="` + path + `" target="_blank" rel="noopener">大屏</a>`
	if !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("獎品管理頁面缺少正確的大屏連結 %q", want)
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(path, ownerReq))
	if rec.Code != http.StatusOK {
		t.Errorf("大屏頁面狀態 = %d，預期 200", rec.Code)
	}
}

func TestCreatePrize(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	existing := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 1}
	if err := db.Create(&existing).Error; err != nil {
		t.Fatalf("create existing prize: %v", err)
	}

	// A blank position appends the tier after the gathering's current
	// last one, like a blank position on the table form.
	form := url.Values{"name": {"頭獎：iPhone 17"}, "quantity": {"1"}}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, prizesBase(g.ID), form, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(g.ID) {
		t.Fatalf("create status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), prizesBase(g.ID))
	}
	var got model.Prize
	if err := db.First(&got, "gathering_id = ? AND name = ?", g.ID, "頭獎：iPhone 17").Error; err != nil {
		t.Fatalf("load created prize: %v", err)
	}
	if got.Quantity != 1 {
		t.Errorf("Quantity = %d, want 1", got.Quantity)
	}
	if got.Position != 2 {
		t.Errorf("Position after blank submit = %d, want 2 (appended after the last tier)", got.Position)
	}
	if got.DrawMethod != model.PrizeDrawNormal {
		t.Errorf("DrawMethod after blank submit = %q, want %q", got.DrawMethod, model.PrizeDrawNormal)
	}

	// An explicit position is stored verbatim, and so is the draw method.
	form = url.Values{"name": {"二獎：耳機"}, "quantity": {"3"}, "position": {"5"}, "draw_method": {"group"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, prizesBase(g.ID), form, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("second create status = %d, want 303", rec.Code)
	}
	// A dest carrying the first query's primary key would poison First's
	// conditions; query into a clean value.
	var explicit model.Prize
	if err := db.First(&explicit, "gathering_id = ? AND name = ?", g.ID, "二獎：耳機").Error; err != nil {
		t.Fatalf("load second prize: %v", err)
	}
	if explicit.Position != 5 {
		t.Errorf("Position = %d, want 5 (stored verbatim)", explicit.Position)
	}
	if explicit.DrawMethod != model.PrizeDrawGroup {
		t.Errorf("DrawMethod = %q, want %q", explicit.DrawMethod, model.PrizeDrawGroup)
	}

	// The list shows each tier's draw method.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(prizesBase(g.ID), ownerReq))
	body := rec.Body.String()
	for _, want := range []string{"普通抽獎", "群組抽獎"} {
		if !strings.Contains(body, want) {
			t.Errorf("prize list missing %q", want)
		}
	}
}

func TestCreatePrizeValidation(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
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
			form:  url.Values{"name": {"  "}, "quantity": {"1"}},
			error: "請輸入獎品名稱",
		},
		{
			name:  "name too long",
			form:  url.Values{"name": {strings.Repeat("獎", 256)}, "quantity": {"1"}},
			error: "獎品名稱不得超過 255 字",
		},
		{
			name:  "missing quantity",
			form:  url.Values{"name": {"頭獎"}},
			error: "請輸入名額",
		},
		{
			name:  "non-numeric quantity",
			form:  url.Values{"name": {"頭獎"}, "quantity": {"一位"}},
			error: "名額必須是 1 以上的整數",
		},
		{
			name:  "zero quantity",
			form:  url.Values{"name": {"頭獎"}, "quantity": {"0"}},
			error: "名額必須是 1 以上的整數",
		},
		{
			name:  "negative quantity",
			form:  url.Values{"name": {"頭獎"}, "quantity": {"-3"}},
			error: "名額必須是 1 以上的整數",
		},
		{
			name:  "quantity over the cap",
			form:  url.Values{"name": {"頭獎"}, "quantity": {"10000"}},
			error: "名額不得超過 9999",
		},
		{
			name:  "non-numeric position",
			form:  url.Values{"name": {"頭獎"}, "quantity": {"1"}, "position": {"最後"}},
			error: "順序必須是 0 以上的整數",
		},
		{
			name:  "negative position",
			form:  url.Values{"name": {"頭獎"}, "quantity": {"1"}, "position": {"-1"}},
			error: "順序必須是 0 以上的整數",
		},
		{
			name:  "unknown draw method",
			form:  url.Values{"name": {"頭獎"}, "quantity": {"1"}, "draw_method": {"lucky"}},
			error: "抽獎方法必須是普通或群組",
		},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, prizesBase(g.ID), tc.form, ownerReq))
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
	if err := db.Model(&model.Prize{}).Count(&count).Error; err != nil {
		t.Fatalf("count prizes: %v", err)
	}
	if count != 0 {
		t.Errorf("prizes stored after invalid submissions = %d, want 0", count)
	}
}

func TestEditAndUpdatePrize(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 1, DrawMethod: model.PrizeDrawGroup}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}

	// The edit form is prefilled with the stored values.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(prizesBase(g.ID)+"/"+prize.ID.String()+"/edit", ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("edit form status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"value=\"三獎：保溫杯\"", "value=\"10\"", "value=\"1\"",
		"<option value=\"group\" selected>群組</option>",
		"/prizes/" + prize.ID.String() + "/delete",
		"刪除獎品", "登出",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("edit form missing %q", want)
		}
	}

	// A blank position keeps the stored one, like the table form.
	form := url.Values{"name": {"三獎：保溫杯"}, "quantity": {"5"}, "position": {""}, "draw_method": {"normal"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, prizesBase(g.ID)+"/"+prize.ID.String(), form, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(g.ID) {
		t.Fatalf("update status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), prizesBase(g.ID))
	}
	var got model.Prize
	if err := db.First(&got, prize.ID).Error; err != nil {
		t.Fatalf("reload prize: %v", err)
	}
	if got.Name != "三獎：保溫杯" || got.Quantity != 5 {
		t.Errorf("after update = %q %d, want 三獎：保溫杯 5", got.Name, got.Quantity)
	}
	if got.Position != 1 {
		t.Errorf("Position after blanking = %d, want 1 (kept)", got.Position)
	}
	if got.DrawMethod != model.PrizeDrawNormal {
		t.Errorf("DrawMethod after update = %q, want %q", got.DrawMethod, model.PrizeDrawNormal)
	}

	// Explicit values are saved, including the position.
	form = url.Values{"name": {"二獎：耳機"}, "quantity": {"3"}, "position": {"4"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, prizesBase(g.ID)+"/"+prize.ID.String(), form, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("second update status = %d, want 303", rec.Code)
	}
	if err := db.First(&got, prize.ID).Error; err != nil {
		t.Fatalf("reload prize: %v", err)
	}
	if got.Name != "二獎：耳機" || got.Quantity != 3 || got.Position != 4 {
		t.Errorf("after explicit update = %q %d %d, want 二獎：耳機 3 4", got.Name, got.Quantity, got.Position)
	}
}

func TestPrizeOwnershipEnforced(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	_, intruderReq := signIn(t, db, "intruder@example.com")
	tailgate := model.Gathering{OwnerID: owner.ID, Name: "主人的尾牙"}
	wedding := model.Gathering{OwnerID: owner.ID, Name: "主人的婚宴"}
	for _, g := range []*model.Gathering{&tailgate, &wedding} {
		if err := db.Create(g).Error; err != nil {
			t.Fatalf("create gathering %s: %v", g.Name, err)
		}
	}
	prize := model.Prize{GatheringID: tailgate.ID, Name: "頭獎：iPhone 17", Quantity: 1, Position: 1}
	elsewhere := model.Prize{GatheringID: wedding.ID, Name: "別場的獎", Quantity: 1, Position: 1}
	for _, p := range []*model.Prize{&prize, &elsewhere} {
		if err := db.Create(p).Error; err != nil {
			t.Fatalf("create prize %q: %v", p.Name, err)
		}
	}
	base := prizesBase(tailgate.ID)

	// A foreign account gets plain 404s on every prize route, including
	// the whole gathering being unknown to it.
	requests := []*http.Request{
		get(base, intruderReq),
		get(base+"/new", intruderReq),
		post(t, base, url.Values{"name": {"搶來的"}, "quantity": {"1"}}, intruderReq),
		get(base+"/"+prize.ID.String()+"/edit", intruderReq),
		post(t, base+"/"+prize.ID.String(), url.Values{"name": {"搶來的"}, "quantity": {"1"}}, intruderReq),
		post(t, base+"/"+prize.ID.String()+"/delete", url.Values{}, intruderReq),
		post(t, base+"/"+prize.ID.String()+"/status", url.Values{"status": {"drawn"}}, intruderReq),
		get(prizesBase(uuid.New())+"/new", intruderReq),
	}
	for i, r := range requests {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("request %d (%v %s): status = %d, want 404", i, r.Method, r.URL.Path, rec.Code)
		}
	}

	// Even the owner cannot address another gathering's prize through
	// this gathering's path, and a malformed prize ID is a 404.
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
	if err := db.Model(&model.Prize{}).Where("gathering_id = ?", tailgate.ID).Count(&count).Error; err != nil {
		t.Fatalf("count prizes: %v", err)
	}
	if count != 1 {
		t.Errorf("tailgate prizes after foreign access = %d rows, want 1", count)
	}
}

func TestUpdatePrizeStatus(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 1}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}
	base := prizesBase(g.ID) + "/" + prize.ID.String() + "/status"

	// A new tier waits for its draw; the list shows the badge and the
	// switcher disables the button of the current status.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(prizesBase(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"status-badge pending", "等待",
		`name="status" value="pending"`, `type="submit" disabled>等待</button>`, `action="` + base + `"`,
		`name="status" value="waiting"`, `type="submit">等待抽獎</button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("prize list missing %q", want)
		}
	}

	// Switching to waiting redirects back, persists and disables its own
	// button while showing the waiting badge.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base, url.Values{"status": {"waiting"}}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(g.ID) {
		t.Fatalf("switch to waiting = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), prizesBase(g.ID))
	}
	var waited model.Prize
	if err := db.First(&waited, prize.ID).Error; err != nil {
		t.Fatalf("reload prize: %v", err)
	}
	if waited.Status != model.PrizeWaiting {
		t.Errorf("Status after waiting switch = %q, want %q", waited.Status, model.PrizeWaiting)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(prizesBase(g.ID), ownerReq))
	body = rec.Body.String()
	for _, want := range []string{"status-badge waiting", "等待抽獎", `type="submit" disabled>等待抽獎</button>`} {
		if !strings.Contains(body, want) {
			t.Errorf("prize list while waiting missing %q", want)
		}
	}

	// Switching to drawing redirects back and persists.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base, url.Values{"status": {"drawing"}}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(g.ID) {
		t.Fatalf("switch to drawing = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), prizesBase(g.ID))
	}
	var got model.Prize
	if err := db.First(&got, prize.ID).Error; err != nil {
		t.Fatalf("reload prize: %v", err)
	}
	if got.Status != model.PrizeDrawing {
		t.Errorf("Status after switch = %q, want %q", got.Status, model.PrizeDrawing)
	}

	// A drawn tier renders the drawn badge and its button disabled.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, base, url.Values{"status": {"drawn"}}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("switch to drawn status = %d, want 303", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(prizesBase(g.ID), ownerReq))
	body = rec.Body.String()
	for _, want := range []string{"status-badge drawn", "已抽完", `type="submit" disabled>已抽完</button>`} {
		if !strings.Contains(body, want) {
			t.Errorf("prize list after drawing missing %q", want)
		}
	}

	// Anything outside the model's statuses is tampering and gets a
	// plain 404, like the gathering status route.
	for _, value := range []string{"paused", "", "pending "} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, base, url.Values{"status": {value}}, ownerReq))
		if rec.Code != http.StatusNotFound {
			t.Errorf("switch to %q: status = %d, want 404", value, rec.Code)
		}
	}
	if err := db.First(&got, prize.ID).Error; err != nil {
		t.Fatalf("reload prize: %v", err)
	}
	if got.Status != model.PrizeDrawn {
		t.Errorf("Status after invalid submissions = %q, want %q (unchanged)", got.Status, model.PrizeDrawn)
	}
}

func TestUpdatePrizeStatusOnlyOneDrawing(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	other := model.Gathering{OwnerID: owner.ID, Name: "春酒"}
	for _, gg := range []*model.Gathering{&g, &other} {
		if err := db.Create(gg).Error; err != nil {
			t.Fatalf("create gathering: %v", err)
		}
	}
	open := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 3, Position: 1, Status: model.PrizeDrawing}
	full := model.Prize{GatheringID: g.ID, Name: "貳獎：iPad", Quantity: 1, Position: 2, Status: model.PrizeDrawing}
	next := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 1, Position: 3, Status: model.PrizeWaiting}
	elsewhere := model.Prize{GatheringID: other.ID, Name: "別場的獎", Quantity: 1, Status: model.PrizeDrawing}
	for _, p := range []*model.Prize{&open, &full, &next, &elsewhere} {
		if err := db.Create(p).Error; err != nil {
			t.Fatalf("create prize %q: %v", p.Name, err)
		}
	}
	winner := model.Winner{GatheringID: g.ID, PrizeID: full.ID, GuestName: "王小明"}
	if err := db.Create(&winner).Error; err != nil {
		t.Fatalf("create winner: %v", err)
	}

	// Putting the next tier on stage takes every other tier of the same
	// gathering off: one with open slots goes back to waiting, one whose
	// quota is covered becomes drawn. Other gatherings are untouched.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, prizesBase(g.ID)+"/"+next.ID.String()+"/status", url.Values{"status": {"drawing"}}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("switch to drawing = %d, want 303", rec.Code)
	}
	for _, tc := range []struct {
		prize model.Prize
		want  model.PrizeStatus
	}{
		{next, model.PrizeDrawing},
		{open, model.PrizeWaiting},
		{full, model.PrizeDrawn},
		{elsewhere, model.PrizeDrawing},
	} {
		var got model.Prize
		if err := db.First(&got, tc.prize.ID).Error; err != nil {
			t.Fatalf("reload prize %q: %v", tc.prize.Name, err)
		}
		if got.Status != tc.want {
			t.Errorf("%q status = %q, want %q", tc.prize.Name, got.Status, tc.want)
		}
	}

	// Switching a tier to any other status leaves the one on stage alone.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, prizesBase(g.ID)+"/"+open.ID.String()+"/status", url.Values{"status": {"pending"}}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("switch to pending = %d, want 303", rec.Code)
	}
	var count int64
	if err := db.Model(&model.Prize{}).
		Where("gathering_id = ? AND status = ?", g.ID, model.PrizeDrawing).
		Count(&count).Error; err != nil {
		t.Fatalf("count drawing prizes: %v", err)
	}
	if count != 1 {
		t.Errorf("drawing prizes = %d, want 1", count)
	}
}

// 獎品管理頁的操作走 API：回應帶 Accept: application/json 時回傳換新後的
// 清單片段，而不是重導；表單本身仍是沒有 JavaScript 時的後備。
func TestPrizesActionsAPI(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 1}
	doomed := model.Prize{GatheringID: g.ID, Name: "將被刪除", Quantity: 1, Position: 2}
	for _, p := range []*model.Prize{&prize, &doomed} {
		if err := db.Create(p).Error; err != nil {
			t.Fatalf("create prize %q: %v", p.Name, err)
		}
	}
	base := prizesBase(g.ID)

	// 切換狀態：回應就是最新的清單，帶著新的狀態標籤與抽出一位的按鈕。
	html := callPageAPI(t, srv, post(t, base+"/"+prize.ID.String()+"/status", url.Values{"status": {"drawing"}}, ownerReq))
	for _, want := range []string{"status-badge drawing", "共 2 個獎項", "將被刪除",
		`action="` + base + "/" + prize.ID.String() + `/draw"`} {
		if !strings.Contains(html, want) {
			t.Errorf("refreshed list after status switch missing %q", want)
		}
	}
	var switched model.Prize
	if err := db.First(&switched, prize.ID).Error; err != nil {
		t.Fatalf("reload prize: %v", err)
	}
	if switched.Status != model.PrizeDrawing {
		t.Errorf("Status after API switch = %q, want %q", switched.Status, model.PrizeDrawing)
	}

	// 刪除：回應是櫃掉該列之後的清單，總額也跟著減少。
	html = callPageAPI(t, srv, post(t, base+"/"+doomed.ID.String()+"/delete", url.Values{}, ownerReq))
	if strings.Contains(html, "將被刪除") {
		t.Error("refreshed list still shows the deleted prize")
	}
	for _, want := range []string{"共 1 個獎項", "總名額 10 名"} {
		if !strings.Contains(html, want) {
			t.Errorf("refreshed list after delete missing %q", want)
		}
	}
	var count int64
	if err := db.Model(&model.Prize{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count prizes: %v", err)
	}
	if count != 1 {
		t.Errorf("prizes after API delete = %d, want 1", count)
	}
}

// 清單的「抽出一位」也走 API：回應是獎品清單本身（不是抽獎控制頁），
// 新中獎者直接出現在該獎項的中獎名單下；名額已滿時以橫幅回報。
func TestPrizesDrawAPI(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙", Status: model.GatheringDrawing}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 1, Status: model.PrizeDrawing}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}
	arrived := time.Now().Truncate(time.Microsecond)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	if err := db.Create(&wang).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}

	path := drawActionPath(g.ID.String(), prize.ID.String())
	html := callPageAPI(t, srv, post(t, path, url.Values{}, ownerReq))
	for _, want := range []string{"中獎名單", "王小明", "已抽 1/1"} {
		if !strings.Contains(html, want) {
			t.Errorf("refreshed list after draw missing %q", want)
		}
	}
	for _, unwanted := range []string{"滑動抽出一位", `id="draw-ctl-body"`} {
		if strings.Contains(html, unwanted) {
			t.Errorf("refreshed list unexpectedly contains %q", unwanted)
		}
	}

	// 名額已滿：拒絕原因變成清單上的橫幅，仍不重導。
	html = callPageAPI(t, srv, post(t, path, url.Values{}, ownerReq))
	if !strings.Contains(html, drawQuotaFull.Error()) {
		t.Errorf("refused draw missing banner %q", drawQuotaFull.Error())
	}
}

// 清單的「✕」取消中獎紀錄後，回應裡的名單就少掉該位，名額也回到未抽。
func TestPrizesDeleteWinnerAPI(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙", Status: model.GatheringDrawing}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 1, Status: model.PrizeDrawing}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}
	winner := model.Winner{GatheringID: g.ID, PrizeID: prize.ID, GuestName: "王小明"}
	if err := db.Create(&winner).Error; err != nil {
		t.Fatalf("create winner: %v", err)
	}

	path := prizesBase(g.ID) + "/" + prize.ID.String() + "/winners/" + winner.ID.String() + "/delete"
	html := callPageAPI(t, srv, post(t, path, url.Values{}, ownerReq))
	if strings.Contains(html, "王小明") {
		t.Error("refreshed list still shows the cancelled winner")
	}
	for _, want := range []string{"共 1 個獎項", `action="` + prizesBase(g.ID) + "/" + prize.ID.String() + `/draw"`} {
		if !strings.Contains(html, want) {
			t.Errorf("refreshed list after cancelling missing %q", want)
		}
	}
}

// 獎品清單的「重新整理」與隨機生成也走 API：狀態 API 回傳本頁片段，
// 生成則以 create 端點逐筆寫入，回應同樣是換新後的清單。
func TestPrizesStateAndCreateAPI(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 1}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}
	base := prizesBase(g.ID)

	html := callPageAPI(t, srv, get(base+"/state", ownerReq))
	for _, want := range []string{"共 1 個獎項", "總名額 10 名", "三獎：保溫杯", `data-prizes-form`} {
		if !strings.Contains(html, want) {
			t.Errorf("state body missing %q", want)
		}
	}
	// 片段只帶清單本身，容器（data-state-url）留在頁面上。
	for _, unwanted := range []string{`class="sidebar"`, `id="prizes-body"`} {
		if strings.Contains(html, unwanted) {
			t.Errorf("state body unexpectedly contains %q", unwanted)
		}
	}

	html = callPageAPI(t, srv, post(t, base, url.Values{"name": {"頭獎：iPhone 17"}, "quantity": {"1"}}, ownerReq))
	for _, want := range []string{"頭獎：iPhone 17", "共 2 個獎項", "總名額 11 名"} {
		if !strings.Contains(html, want) {
			t.Errorf("refreshed list after API create missing %q", want)
		}
	}

	// 驗證失敗時，訊息以清單橫幅回傳，不落在獎品表單頁。
	html = callPageAPI(t, srv, post(t, base, url.Values{"name": {" "}, "quantity": {"1"}}, ownerReq))
	if !strings.Contains(html, "請輸入獎品名稱") {
		t.Error("refused API create missing the banner")
	}
}

func TestDeletePrize(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	doomed := model.Prize{GatheringID: g.ID, Name: "將被刪除", Quantity: 1, Position: 1}
	keep := model.Prize{GatheringID: g.ID, Name: "保留的", Quantity: 2, Position: 2}
	for _, p := range []*model.Prize{&doomed, &keep} {
		if err := db.Create(p).Error; err != nil {
			t.Fatalf("create prize %q: %v", p.Name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, prizesBase(g.ID)+"/"+doomed.ID.String()+"/delete", url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(g.ID) {
		t.Fatalf("delete status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), prizesBase(g.ID))
	}

	var count int64
	if err := db.Model(&model.Prize{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count prizes: %v", err)
	}
	if count != 1 {
		t.Errorf("prizes after delete = %d, want 1", count)
	}
	if err := db.First(&model.Prize{}, "gathering_id = ? AND name = ?", g.ID, "保留的").Error; err != nil {
		t.Errorf("surviving prize missing: %v", err)
	}
}

func TestDashboardLinksToPrizes(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(dashboardBase(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if want := "href=\"" + prizesBase(g.ID) + "\""; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("dashboard missing prizes link %q", want)
	}
}
