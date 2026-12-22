package gatherings

// Tests for the prize management JSON API the React front end drives;
// they reuse the helpers from gatherings_test.go within the same package.
// The pages themselves (/gatherings/{id}/prizes 系列與 /testdata) are SPA
// routes, covered by TestSPARoutesServeTheAppShell.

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

// prizesBase is the prize management page path of one gathering — a route
// the React front end owns.
func prizesBase(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/prizes"
}

// apiPrizesBase is the prize JSON API path of one gathering.
func apiPrizesBase(gatheringID uuid.UUID) string {
	return "/api/gatherings/" + gatheringID.String() + "/prizes"
}

// listPrizes reads the gathering's prize list over the API.
func listPrizes(t *testing.T, srv http.Handler, g *model.Gathering, base *http.Request) apiPrizesResponse {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(apiPrizesBase(g.ID), base))
	if rec.Code != http.StatusOK {
		t.Fatalf("prize list status = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var resp apiPrizesResponse
	decode(t, rec, &resp)
	return resp
}

// findPrize returns the listed tier with the given name.
func findPrize(t *testing.T, resp apiPrizesResponse, name string) apiPrize {
	t.Helper()
	for _, prize := range resp.Prizes {
		if prize.Name == name {
			return prize
		}
	}
	t.Fatalf("prize list missing %q", name)
	return apiPrize{}
}

func TestPrizesRequireSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))
	base := apiPrizesBase(uuid.New())
	id := uuid.NewString()

	for _, req := range []*http.Request{
		get(base, nil),
		post(t, base, url.Values{"name": {"頭獎"}, "quantity": {"1"}}, nil),
		get(base+"/"+id, nil),
		put(t, base+"/"+id, url.Values{"name": {"頭獎"}, "quantity": {"1"}}, nil),
		deleteReq(t, base+"/"+id, nil),
		post(t, base+"/"+id+"/status", url.Values{"status": {"drawing"}}, nil),
		post(t, base+"/"+id+"/draw", url.Values{}, nil),
		deleteReq(t, base+"/"+id+"/winners/"+uuid.NewString(), nil),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s anonymous = %d, want 401", req.Method, req.URL.Path, rec.Code)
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

	resp := listPrizes(t, srv, &tailgate, ownerReq)
	if resp.Gathering.Name != "主人的尾牙" {
		t.Errorf("gathering name = %q, want 主人的尾牙", resp.Gathering.Name)
	}
	if resp.TotalQuantity != 14 {
		t.Errorf("total quantity = %d, want 14", resp.TotalQuantity)
	}
	if len(resp.Prizes) != 3 {
		t.Fatalf("prizes = %d, want 3", len(resp.Prizes))
	}
	for i, want := range []string{"三獎：保溫杯", "二獎：耳機", "頭獎：iPhone 17"} {
		if resp.Prizes[i].Name != want {
			t.Errorf("prizes[%d] = %q, want %q", i, resp.Prizes[i].Name, want)
		}
	}
	if got := resp.Prizes[0]; got.Quantity != 10 || got.Position != 1 || got.StatusLabel != "等待" || got.DrawMethodLabel != "普通" {
		t.Errorf("prizes[0] = %+v, want 10 名、順序 1、等待、普通", got)
	}
	for _, prize := range resp.Prizes {
		if prize.Name == "婚宴的獎" || prize.Name == "外人的獎" {
			t.Errorf("prize list leaked %q from another gathering", prize.Name)
		}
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
	srv.ServeHTTP(rec, post(t, apiPrizesBase(g.ID), form, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d %s, want 201", rec.Code, rec.Body.String())
	}
	var created apiPrize
	decode(t, rec, &created)
	if created.Name != "頭獎：iPhone 17" || created.Quantity != 1 || created.Position != 2 ||
		created.Status != "pending" || created.DrawMethod != "normal" {
		t.Errorf("created = %+v, want 頭獎：iPhone 17 1 名、順序 2、pending、normal", created)
	}
	var got model.Prize
	if err := db.First(&got, "gathering_id = ? AND name = ?", g.ID, "頭獎：iPhone 17").Error; err != nil {
		t.Fatalf("load created prize: %v", err)
	}
	if got.Quantity != 1 || got.Position != 2 {
		t.Errorf("stored = quantity %d position %d, want 1/2 (appended after the last tier)", got.Quantity, got.Position)
	}
	if got.DrawMethod != model.PrizeDrawNormal {
		t.Errorf("DrawMethod after blank submit = %q, want %q", got.DrawMethod, model.PrizeDrawNormal)
	}

	// An explicit position is stored verbatim, and so is the draw method.
	form = url.Values{"name": {"二獎：耳機"}, "quantity": {"3"}, "position": {"5"}, "draw_method": {"group"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, apiPrizesBase(g.ID), form, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("second create status = %d, want 201", rec.Code)
	}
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

	// The list carries each tier's draw method label.
	resp := listPrizes(t, srv, &g, ownerReq)
	methods := map[string]string{}
	for _, prize := range resp.Prizes {
		methods[prize.Name] = prize.DrawMethodLabel
	}
	if methods["三獎：保溫杯"] != "普通" || methods["二獎：耳機"] != "群組" {
		t.Errorf("list draw methods = %v, want 普通／群組", methods)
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
		srv.ServeHTTP(rec, post(t, apiPrizesBase(g.ID), tc.form, ownerReq))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422", tc.name, rec.Code)
		}
		if msg := apiError(t, rec); !strings.Contains(msg, tc.error) {
			t.Errorf("%s: error = %q, want it to contain %q", tc.name, msg, tc.error)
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

	// The edit form reads the stored values.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(apiPrizesBase(g.ID)+"/"+prize.ID.String(), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("get prize status = %d, want 200", rec.Code)
	}
	var detail apiPrize
	decode(t, rec, &detail)
	if detail.Name != "三獎：保溫杯" || detail.Quantity != 10 || detail.Position != 1 || detail.DrawMethod != "group" {
		t.Errorf("detail = %+v, want the stored values", detail)
	}

	// A blank position keeps the stored one, like the table form.
	form := url.Values{"name": {"三獎：保溫杯"}, "quantity": {"5"}, "position": {""}, "draw_method": {"normal"}}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, put(t, apiPrizesBase(g.ID)+"/"+prize.ID.String(), form, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d %s, want 200", rec.Code, rec.Body.String())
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
	srv.ServeHTTP(rec, put(t, apiPrizesBase(g.ID)+"/"+prize.ID.String(), form, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("second update status = %d, want 200", rec.Code)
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
	base := apiPrizesBase(tailgate.ID)

	// A foreign account gets 404s on every prize route, including the
	// whole gathering being unknown to it.
	requests := []*http.Request{
		get(base, intruderReq),
		post(t, base, url.Values{"name": {"搶來的"}, "quantity": {"1"}}, intruderReq),
		get(base+"/"+prize.ID.String(), intruderReq),
		put(t, base+"/"+prize.ID.String(), url.Values{"name": {"搶來的"}, "quantity": {"1"}}, intruderReq),
		deleteReq(t, base+"/"+prize.ID.String(), intruderReq),
		post(t, base+"/"+prize.ID.String()+"/status", url.Values{"status": {"drawn"}}, intruderReq),
		post(t, base+"/"+prize.ID.String()+"/draw", url.Values{}, intruderReq),
		get(apiPrizesBase(uuid.New()), intruderReq),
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
		get(base+"/"+elsewhere.ID.String(), ownerReq),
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
	base := apiPrizesBase(g.ID) + "/" + prize.ID.String() + "/status"

	// A new tier waits for its draw; the list answers with the pending
	// status and its label.
	resp := listPrizes(t, srv, &g, ownerReq)
	if got := findPrize(t, resp, "三獎：保溫杯"); got.Status != "pending" || got.StatusLabel != "等待" {
		t.Errorf("new tier = %q %q, want pending 等待", got.Status, got.StatusLabel)
	}

	// Each switch persists and the refreshed list carries the new badge.
	for _, tc := range []struct{ value, status, label string }{
		{"waiting", "waiting", "等待抽獎"},
		{"drawing", "drawing", "正在抽獎"},
		{"drawn", "drawn", "已抽完"},
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, base, url.Values{"status": {tc.value}}, ownerReq))
		if rec.Code != http.StatusOK {
			t.Fatalf("switch to %s = %d %s, want 200", tc.value, rec.Code, rec.Body.String())
		}
		var refreshed apiPrizesResponse
		decode(t, rec, &refreshed)
		if got := findPrize(t, refreshed, "三獎：保溫杯"); got.Status != tc.status || got.StatusLabel != tc.label {
			t.Errorf("refreshed tier after %s = %q %q, want %q %q", tc.value, got.Status, got.StatusLabel, tc.status, tc.label)
		}
		var stored model.Prize
		if err := db.First(&stored, prize.ID).Error; err != nil {
			t.Fatalf("reload prize: %v", err)
		}
		if string(stored.Status) != tc.status {
			t.Errorf("stored status after %s = %q, want %q", tc.value, stored.Status, tc.status)
		}
	}

	// Anything outside the model's statuses is tampering and gets a 404,
	// like the gathering status route.
	for _, value := range []string{"paused", "", "pending "} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, base, url.Values{"status": {value}}, ownerReq))
		if rec.Code != http.StatusNotFound {
			t.Errorf("switch to %q: status = %d, want 404", value, rec.Code)
		}
	}
	var got model.Prize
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
	srv.ServeHTTP(rec, post(t, apiPrizesBase(g.ID)+"/"+next.ID.String()+"/status", url.Values{"status": {"drawing"}}, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("switch to drawing = %d %s, want 200", rec.Code, rec.Body.String())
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
	srv.ServeHTTP(rec, post(t, apiPrizesBase(g.ID)+"/"+open.ID.String()+"/status", url.Values{"status": {"pending"}}, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("switch to pending = %d, want 200", rec.Code)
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

// 清單的「抽出一位」走 JSON API：成功的回應就是換新後的清單，新中獎者直接
// 出現在該獎項的中獎名單下；名額已滿時以 422 回報拒絕原因。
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

	path := apiPrizesBase(g.ID) + "/" + prize.ID.String() + "/draw"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, url.Values{}, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw status = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var resp apiPrizesResponse
	decode(t, rec, &resp)
	drawn := findPrize(t, resp, "頭獎：iPhone")
	if drawn.DrawnCount != 1 || len(drawn.Winners) != 1 {
		t.Fatalf("drawn tier = %+v, want one winner", drawn)
	}
	if drawn.Winners[0].GuestName != "王小明" || drawn.Winners[0].GuestAccount != "WANG01" {
		t.Errorf("winner = %+v, want 王小明 WANG01", drawn.Winners[0])
	}

	// 名額已滿：拒絕原因以 422 的錯誤訊息回傳，清單不變。
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, url.Values{}, ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("refused draw status = %d, want 422", rec.Code)
	}
	if msg := apiError(t, rec); msg != drawQuotaFull.Error() {
		t.Errorf("refused draw error = %q, want %q", msg, drawQuotaFull.Error())
	}

	// 不在台上的獎項不能抽。
	waiting := model.Prize{GatheringID: g.ID, Name: "二獎：耳機", Quantity: 1, Position: 2, Status: model.PrizeWaiting}
	if err := db.Create(&waiting).Error; err != nil {
		t.Fatalf("create waiting prize: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, apiPrizesBase(g.ID)+"/"+waiting.ID.String()+"/draw", url.Values{}, ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("idle draw status = %d, want 422", rec.Code)
	}
	if msg := apiError(t, rec); msg != drawNotStaged.Error() {
		t.Errorf("idle draw error = %q, want %q", msg, drawNotStaged.Error())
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

	path := apiPrizesBase(g.ID) + "/" + prize.ID.String() + "/winners/" + winner.ID.String()
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, deleteReq(t, path, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel winner status = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var resp apiPrizesResponse
	decode(t, rec, &resp)
	if got := findPrize(t, resp, "頭獎：iPhone"); got.DrawnCount != 0 || len(got.Winners) != 0 {
		t.Errorf("tier after cancel = %+v, want no winners", got)
	}
	var count int64
	if err := db.Model(&model.Winner{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count winners: %v", err)
	}
	if count != 0 {
		t.Errorf("winners after cancel = %d, want 0", count)
	}

	// 別場的中獎紀錄 ID 在這條路徑下不存在：刪除不影響任何列，仍回清單。
	foreign := uuid.NewString()
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, deleteReq(t, apiPrizesBase(g.ID)+"/"+prize.ID.String()+"/winners/"+foreign, ownerReq))
	if rec.Code != http.StatusOK {
		t.Errorf("foreign winner cancel = %d, want 200 (affects no row)", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, deleteReq(t, apiPrizesBase(g.ID)+"/"+prize.ID.String()+"/winners/not-a-uuid", ownerReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("malformed winner cancel = %d, want 404", rec.Code)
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
	srv.ServeHTTP(rec, deleteReq(t, apiPrizesBase(g.ID)+"/"+doomed.ID.String(), ownerReq))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", rec.Code)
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

	// 刪除獎項連帶刪除它的中獎紀錄（資料庫級聯）。
	winner := model.Winner{GatheringID: g.ID, PrizeID: keep.ID, GuestName: "王小明"}
	if err := db.Create(&winner).Error; err != nil {
		t.Fatalf("create winner: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, deleteReq(t, apiPrizesBase(g.ID)+"/"+keep.ID.String(), ownerReq))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("second delete status = %d, want 204", rec.Code)
	}
	if err := db.Model(&model.Winner{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count winners: %v", err)
	}
	if count != 0 {
		t.Errorf("winners after deleting their tier = %d, want 0", count)
	}
}
