package gatherings

// Tests for the hand-held draw control page (抽獎控制); they reuse the
// helpers from gatherings_test.go and winners_test.go within the same
// package.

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

func TestDrawControlRequiresSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, drawControlPath(uuid.New()), nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("GET draw control anonymous = %d %q, want 303 /login", rec.Code, rec.Header().Get("Location"))
	}
}

func TestDrawControlOwnershipEnforced(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	_, ownerReq := signIn(t, db, "owner@example.com")
	other, _ := signIn(t, db, "other@example.com")
	foreign := model.Gathering{OwnerID: other.ID, Name: "別人的活動"}
	if err := db.Create(&foreign).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(drawControlPath(foreign.ID), ownerReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("foreign draw control status = %d, want 404", rec.Code)
	}
}

// The page shows only the tier being drawn, with its winners and a draw
// button, a way back to the dashboard and no sidebar.
func TestDrawControlShowsDrawingPrize(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	waiting := model.Prize{GatheringID: g.ID, Name: "等待抽獎的二獎", Quantity: 1, Position: 1, Status: model.PrizeWaiting}
	drawing := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 3, Position: 2, Status: model.PrizeDrawing}
	for _, prize := range []*model.Prize{&waiting, &drawing} {
		if err := db.Create(prize).Error; err != nil {
			t.Fatalf("create prize %q: %v", prize.Name, err)
		}
	}
	arrived := time.Now().Truncate(time.Microsecond)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	lee := model.Guest{GatheringID: g.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB", CheckinAt: &arrived}
	for _, guest := range []*model.Guest{&wang, &lee} {
		if err := db.Create(guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}
	winner := model.Winner{GatheringID: g.ID, PrizeID: drawing.ID, GuestID: &wang.ID, GuestName: wang.Name}
	if err := db.Create(&winner).Error; err != nil {
		t.Fatalf("create winner: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(drawControlPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw control status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`href="` + dashboardPath(g.ID) + `"`,
		"返回控制面板",
		"三獎：保溫杯",
		"已抽 1 / 3 名",
		"王小明",
		"可抽賓客 1 位",
		// 與大屏相同的跑馬燈：卡片帶著候選賓客，抽出後在原地揭曉。
		`data-prize-id="` + drawing.ID.String() + `"`,
		`class="draw-roll draw-ctl-roll" aria-hidden="true"`,
		`class="draw-guests" hidden`,
		">李小美<",
		`action="` + drawActionPath(g.ID.String(), drawing.ID.String()) + `"`,
		`name="back" value="` + drawBackControl + `"`,
		`class="draw-ctl-slide" data-slide`,
		`class="draw-ctl-slide-thumb" type="submit"`,
		"滑動抽出一位",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("draw control missing %q", want)
		}
	}
	for _, unwanted := range []string{"等待抽獎的二獎", `class="sidebar"`, `class="draw-ctl-hint"`} {
		if strings.Contains(body, unwanted) {
			t.Errorf("draw control unexpectedly contains %q", unwanted)
		}
	}
}

// The prize list links to the draw control page, so the host can pick up
// the phone-sized draw page from where the tiers are switched on stage.
func TestPrizesListLinksDrawControl(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(prizesBase(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("prize list status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `href="`+drawControlPath(g.ID)+`"`) {
		t.Errorf("prize list missing the link to %s", drawControlPath(g.ID))
	}
}

// Without a tier on stage there is nothing to draw: the page points the
// host at the prize list instead of offering a button.
func TestDrawControlWithoutDrawingPrize(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 1, Status: model.PrizeWaiting}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(drawControlPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw control status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"目前沒有正在抽獎的獎項", `href="` + prizesBase(g.ID) + `"`, `class="draw-ctl-hint"`} {
		if !strings.Contains(body, want) {
			t.Errorf("draw control missing %q", want)
		}
	}
	for _, unwanted := range []string{"頭獎：iPhone", `action="` + drawActionPath(g.ID.String(), prize.ID.String()) + `"`} {
		if strings.Contains(body, unwanted) {
			t.Errorf("draw control unexpectedly contains %q", unwanted)
		}
	}
}

// A draw posted from the control page lands back on it, refusals included;
// one posted without the back field keeps landing on the prize list.
func TestDrawControlDrawRedirectsBack(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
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
	back := url.Values{"back": {drawBackControl}}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, back, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != drawControlPath(g.ID) {
		t.Fatalf("draw = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), drawControlPath(g.ID))
	}

	// The quota is now full: the refusal comes back to the control page.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, back, ownerReq))
	want := drawControlPath(g.ID) + "?draw=full"
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
		t.Fatalf("full draw = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), want)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(want, ownerReq))
	body := rec.Body.String()
	for _, want := range []string{"此獎項的名額已抽完", "名額已抽完", "王小明"} {
		if !strings.Contains(body, want) {
			t.Errorf("draw control after full draw missing %q", want)
		}
	}
	if strings.Contains(body, `action="`+path+`"`) {
		t.Error("draw control offers a draw button for a full tier")
	}

	// Without the back field the prize list stays the landing page.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(g.ID)+"?draw=full" {
		t.Errorf("list draw = %d %q, want 303 %s?draw=full", rec.Code, rec.Header().Get("Location"), prizesBase(g.ID))
	}
}

// prizeGroupPath is the action of the draw control page's group buttons.
func prizeGroupPath(gatheringID, prizeID uuid.UUID) string {
	return prizesBase(gatheringID) + "/" + prizeID.String() + "/group"
}

// A 群組 tier keeps its 抽出一位 button and adds one button per guest group
// of the gathering, the tier's current group marked as pressed.
func TestDrawControlGroupPrizeShowsGroups(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	family := model.GuestGroup{GatheringID: g.ID, Name: "新郎親友"}
	friends := model.GuestGroup{GatheringID: g.ID, Name: "大學同學"}
	for _, group := range []*model.GuestGroup{&family, &friends} {
		if err := db.Create(group).Error; err != nil {
			t.Fatalf("create group %q: %v", group.Name, err)
		}
	}
	prize := model.Prize{GatheringID: g.ID, Name: "群組大獎", Quantity: 1, Status: model.PrizeDrawing,
		DrawMethod: model.PrizeDrawGroup, GroupID: &friends.ID}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}
	arrived := time.Now().Truncate(time.Microsecond)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	if err := db.Create(&wang).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}
	if err := db.Create(&model.GuestGroupMember{GroupID: friends.ID, GuestID: wang.ID}).Error; err != nil {
		t.Fatalf("create member: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(drawControlPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw control status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"群組大獎",
		"限 大學同學 · 可抽 1 位",
		`action="` + prizeGroupPath(g.ID, prize.ID) + `"`,
		`name="group_id" value="` + family.ID.String() + `"`,
		`name="group_id" value="` + friends.ID.String() + `"`,
		`class="btn-ghost draw-ctl-group active" type="submit" aria-pressed="true">大學同學<`,
		`class="btn-ghost draw-ctl-group" type="submit" aria-pressed="false">新郎親友<`,
		"長按群組切換",
		`action="` + drawActionPath(g.ID.String(), prize.ID.String()) + `"`,
		"抽出一位",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("draw control missing %q", want)
		}
	}
	if strings.Contains(body, "尚未選擇群組") {
		t.Error("draw control says no group is picked for a tier with one")
	}
}

// A 群組 tier without a group keeps its draw button disabled, and a
// gathering without groups points the host at the group management page.
// The server refuses the draw on its own too.
func TestDrawControlGroupPrizeWithoutGroups(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "群組大獎", Quantity: 1, Status: model.PrizeDrawing, DrawMethod: model.PrizeDrawGroup}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}
	arrived := time.Now().Truncate(time.Microsecond)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	if err := db.Create(&wang).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(drawControlPath(g.ID), ownerReq))
	body := rec.Body.String()
	for _, want := range []string{
		"尚未選擇群組",
		"此活動尚未建立群組",
		`href="/gatherings/` + g.ID.String() + `/groups"`,
		`<button class="btn draw-ctl-btn" type="button" disabled>請先選擇群組</button>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("draw control missing %q", want)
		}
	}
	path := drawActionPath(g.ID.String(), prize.ID.String())
	if strings.Contains(body, `action="`+path+`"`) {
		t.Error("draw control offers a live draw button for a 群組 tier without a group")
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, url.Values{"back": {drawBackControl}}, ownerReq))
	want := drawControlPath(g.ID) + "?draw=" + string(drawGroupUnset)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
		t.Fatalf("draw without group = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), want)
	}
	var count int64
	if err := db.Model(&model.Winner{}).Where("prize_id = ?", prize.ID).Count(&count).Error; err != nil {
		t.Fatalf("count winners: %v", err)
	}
	if count != 0 {
		t.Errorf("winners after refused draw = %d, want 0", count)
	}
}

// A group button sets the tier's group and lands back on the control
// page; foreign groups, 普通 tiers and malformed IDs are refused.
func TestSetPrizeGroup(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	foreign := model.Gathering{OwnerID: owner.ID, Name: "別場活動"}
	for _, gathering := range []*model.Gathering{&g, &foreign} {
		if err := db.Create(gathering).Error; err != nil {
			t.Fatalf("create gathering: %v", err)
		}
	}
	group := model.GuestGroup{GatheringID: g.ID, Name: "新郎親友"}
	foreignGroup := model.GuestGroup{GatheringID: foreign.ID, Name: "別場群組"}
	for _, gg := range []*model.GuestGroup{&group, &foreignGroup} {
		if err := db.Create(gg).Error; err != nil {
			t.Fatalf("create group: %v", err)
		}
	}
	groupPrize := model.Prize{GatheringID: g.ID, Name: "群組大獎", Quantity: 1, Status: model.PrizeDrawing, DrawMethod: model.PrizeDrawGroup}
	normalPrize := model.Prize{GatheringID: g.ID, Name: "普通獎", Quantity: 1, Status: model.PrizeDrawing}
	for _, prize := range []*model.Prize{&groupPrize, &normalPrize} {
		if err := db.Create(prize).Error; err != nil {
			t.Fatalf("create prize: %v", err)
		}
	}
	reload := func(id uuid.UUID) model.Prize {
		t.Helper()
		var prize model.Prize
		if err := db.First(&prize, "id = ?", id).Error; err != nil {
			t.Fatalf("reload prize: %v", err)
		}
		return prize
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, prizeGroupPath(g.ID, groupPrize.ID), url.Values{"group_id": {group.ID.String()}}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != drawControlPath(g.ID) {
		t.Fatalf("set group = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), drawControlPath(g.ID))
	}
	if got := reload(groupPrize.ID).GroupID; got == nil || *got != group.ID {
		t.Errorf("group after set = %v, want %s", got, group.ID)
	}

	// Another gathering's group is refused with a banner and the tier
	// keeps its group.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, prizeGroupPath(g.ID, groupPrize.ID), url.Values{"group_id": {foreignGroup.ID.String()}}, ownerReq))
	want := drawControlPath(g.ID) + "?draw=" + string(drawGroupMissing)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
		t.Fatalf("foreign group = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), want)
	}
	if got := reload(groupPrize.ID).GroupID; got == nil || *got != group.ID {
		t.Errorf("group after foreign set = %v, want %s", got, group.ID)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(want, ownerReq))
	if !strings.Contains(rec.Body.String(), drawGroupMissing.Error()) {
		t.Errorf("draw control missing banner %q", drawGroupMissing.Error())
	}

	for name, tc := range map[string]struct {
		prize uuid.UUID
		group string
	}{
		"normal tier":   {normalPrize.ID, group.ID.String()},
		"malformed id":  {groupPrize.ID, "not-a-uuid"},
		"missing group": {groupPrize.ID, ""},
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, prizeGroupPath(g.ID, tc.prize), url.Values{"group_id": {tc.group}}, ownerReq))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", name, rec.Code)
		}
	}
	if got := reload(normalPrize.ID).GroupID; got != nil {
		t.Errorf("normal tier group = %v, want nil", got)
	}
}

// callDrawControlAPI runs one control action the way the page's fetch
// calls do — Accept: application/json — and returns the refreshed body it
// answers with instead of a redirect.
func callDrawControlAPI(t *testing.T, srv http.Handler, r *http.Request) string {
	t.Helper()
	r.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s %s = %d, want 200", r.Method, r.URL.Path, rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content type = %q, want application/json", ct)
	}
	var body struct {
		HTML string `json:"html"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.HTML == "" {
		t.Fatal("refreshed body is empty")
	}
	return body.HTML
}

// The control page's 抽出一位 calls the draw action as an API call: the
// response is the refreshed page body — the new winner, the count and the
// now-full button — instead of a redirect, and a refused draw comes back
// as the banner in the same body.
func TestDrawControlDrawAPI(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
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
	form := url.Values{"back": {drawBackControl}}
	html := callDrawControlAPI(t, srv, post(t, path, form, ownerReq))
	for _, want := range []string{"王小明", "已抽 1 / 1 名", "名額已抽完", "可抽賓客 0 位"} {
		if !strings.Contains(html, want) {
			t.Errorf("refreshed body missing %q", want)
		}
	}
	if strings.Contains(html, `action="`+path+`"`) {
		t.Error("refreshed body offers a draw button for a full tier")
	}
	// 名額已滿：不再輪播候選名單，也就沒有揭曉動畫。
	if strings.Contains(html, `draw-roll draw-ctl-roll`) {
		t.Error("refreshed body rolls candidates for a full tier")
	}

	// The quota is full: the refusal arrives as the banner, still without
	// a redirect.
	html = callDrawControlAPI(t, srv, post(t, path, form, ownerReq))
	if !strings.Contains(html, drawQuotaFull.Error()) {
		t.Errorf("refused draw missing banner %q", drawQuotaFull.Error())
	}
	var count int64
	if err := db.Model(&model.Winner{}).Where("prize_id = ?", prize.ID).Count(&count).Error; err != nil {
		t.Fatalf("count winners: %v", err)
	}
	if count != 1 {
		t.Errorf("winners after refused draw = %d, want 1", count)
	}
}

// The 重新整理 button asks the state API for the page body, so a tier the
// host switched on stage elsewhere shows up without a reload.
func TestDrawControlStateAPI(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 2, Status: model.PrizeDrawing}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}

	html := callDrawControlAPI(t, srv, get(drawControlPath(g.ID)+"/state", ownerReq))
	for _, want := range []string{"三獎：保溫杯", "已抽 0 / 2 名", "可抽賓客 0 位"} {
		if !strings.Contains(html, want) {
			t.Errorf("state body missing %q", want)
		}
	}
	if strings.Contains(html, `class="sidebar"`) {
		t.Error("state body carries the site navigation")
	}
}

// A group button also goes through the API: the response marks the chosen
// group and offers the draw button without a reload.
func TestSetPrizeGroupAPI(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	group := model.GuestGroup{GatheringID: g.ID, Name: "大學同學"}
	if err := db.Create(&group).Error; err != nil {
		t.Fatalf("create group: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "群組大獎", Quantity: 1, Status: model.PrizeDrawing, DrawMethod: model.PrizeDrawGroup}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}
	arrived := time.Now().Truncate(time.Microsecond)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	if err := db.Create(&wang).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}
	if err := db.Create(&model.GuestGroupMember{GroupID: group.ID, GuestID: wang.ID}).Error; err != nil {
		t.Fatalf("create member: %v", err)
	}

	html := callDrawControlAPI(t, srv, post(t, prizeGroupPath(g.ID, prize.ID), url.Values{"group_id": {group.ID.String()}}, ownerReq))
	for _, want := range []string{
		`class="btn-ghost draw-ctl-group active" type="submit" aria-pressed="true">大學同學<`,
		"抽出一位",
		"限 大學同學 · 可抽 1 位",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("refreshed body missing %q", want)
		}
	}
	if strings.Contains(html, "請先選擇群組") {
		t.Error("refreshed body still asks for a group after picking one")
	}
	var reloaded model.Prize
	if err := db.First(&reloaded, "id = ?", prize.ID).Error; err != nil {
		t.Fatalf("reload prize: %v", err)
	}
	if reloaded.GroupID == nil || *reloaded.GroupID != group.ID {
		t.Errorf("group after set = %v, want %s", reloaded.GroupID, group.ID)
	}
}
