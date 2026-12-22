package gatherings

// Tests for a prize tier's 限定群組: only the group's members can be drawn
// for it, the pages show the limit, the forms and the import only accept
// the gathering's own groups, and deleting the group opens the tier back
// up to everyone. They reuse the helpers from gatherings_test.go,
// guests_import_test.go and winners_test.go within the same package.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
)

// prizeGroupsFixture is one gathering with a guest group: 王小明 is a
// member, 李小美 is not, and both have checked in. The foreign group
// belongs to another gathering of the same owner.
type prizeGroupsFixture struct {
	db           *gorm.DB
	srv          http.Handler
	ownerReq     *http.Request
	g, other     model.Gathering
	group        model.GuestGroup
	foreignGroup model.GuestGroup
	wang, lee    model.Guest
}

func prizeGroupsSetup(t *testing.T) prizeGroupsFixture {
	t.Helper()
	db := testDB(t)
	owner, ownerReq := signIn(t, db, "owner@example.com")
	f := prizeGroupsFixture{db: db, srv: newServer(t, db), ownerReq: ownerReq,
		g:     model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing},
		other: model.Gathering{OwnerID: owner.ID, Name: "春酒"}}
	for _, g := range []*model.Gathering{&f.g, &f.other} {
		if err := db.Create(g).Error; err != nil {
			t.Fatalf("create gathering %s: %v", g.Name, err)
		}
	}
	arrived := time.Now().Truncate(time.Microsecond)
	f.group = model.GuestGroup{GatheringID: f.g.ID, Name: "新郎親友"}
	f.foreignGroup = model.GuestGroup{GatheringID: f.other.ID, Name: "別場群組"}
	f.wang = model.Guest{GatheringID: f.g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	f.lee = model.Guest{GatheringID: f.g.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB", CheckinAt: &arrived}
	for _, record := range []any{&f.group, &f.foreignGroup, &f.wang, &f.lee} {
		if err := db.Create(record).Error; err != nil {
			t.Fatalf("create fixture: %v", err)
		}
	}
	if err := db.Create(&model.GuestGroupMember{GroupID: f.group.ID, GuestID: f.wang.ID}).Error; err != nil {
		t.Fatalf("add member: %v", err)
	}
	return f
}

// createPrize stores a prize tier straight in the database.
func (f prizeGroupsFixture) createPrize(t *testing.T, prize model.Prize) model.Prize {
	t.Helper()
	prize.GatheringID = f.g.ID
	if err := f.db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize %q: %v", prize.Name, err)
	}
	return prize
}

// storedGroupID reloads the tier's 限定群組 into a fresh struct, so a NULL
// column cannot leave a previously loaded ID in place.
func (f prizeGroupsFixture) storedGroupID(t *testing.T, prizeID uuid.UUID) *uuid.UUID {
	t.Helper()
	var prize model.Prize
	if err := f.db.Take(&prize, "id = ?", prizeID).Error; err != nil {
		t.Fatalf("reload prize: %v", err)
	}
	return prize.GroupID
}

// winnerNames lists the guests drawn for the tier, oldest first.
func (f prizeGroupsFixture) winnerNames(t *testing.T, prizeID uuid.UUID) []string {
	t.Helper()
	var winners []model.Winner
	if err := f.db.Where("prize_id = ?", prizeID).Order("created_at ASC, id ASC").Find(&winners).Error; err != nil {
		t.Fatalf("list winners: %v", err)
	}
	names := make([]string, len(winners))
	for i, winner := range winners {
		names[i] = winner.GuestName
	}
	return names
}

// A tier limited to a group draws only its checked-in members and, once
// they have all won, refuses with its own reason even though guests
// outside the group are still waiting.
func TestDrawWinnerLimitedToGroup(t *testing.T) {
	f := prizeGroupsSetup(t)
	prize := f.createPrize(t, model.Prize{Name: "親友獎", Quantity: 2, Status: model.PrizeDrawing, GroupID: &f.group.ID})
	path := drawActionPath(f.g.ID.String(), prize.ID.String())

	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, path, url.Values{}, f.ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(f.g.ID) {
		t.Fatalf("draw = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), prizesBase(f.g.ID))
	}
	if got := f.winnerNames(t, prize.ID); len(got) != 1 || got[0] != "王小明" {
		t.Fatalf("winners = %v, want [王小明] (the only member)", got)
	}

	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, path, url.Values{}, f.ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(f.g.ID)+"?draw=group-empty" {
		t.Fatalf("group-empty draw = %d %q, want 303 ?draw=group-empty", rec.Code, rec.Header().Get("Location"))
	}
	if got := f.winnerNames(t, prize.ID); len(got) != 1 {
		t.Errorf("winners after a refused draw = %v, want only 王小明", got)
	}

	// The React list asks the JSON API instead: the refusal travels as
	// the 422's error message.
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, apiPrizesBase(f.g.ID)+"/"+prize.ID.String()+"/draw", url.Values{}, f.ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("API group-empty draw = %d, want 422", rec.Code)
	}
	if msg := apiError(t, rec); msg != drawGroupPoolEmpty.Error() {
		t.Errorf("API group-empty draw error = %q, want %q", msg, drawGroupPoolEmpty.Error())
	}

	// A tier without a group still draws from everyone left.
	open := f.createPrize(t, model.Prize{Name: "普通獎", Quantity: 1, Position: 1, Status: model.PrizeDrawing})
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, drawActionPath(f.g.ID.String(), open.ID.String()), url.Values{}, f.ownerReq))
	if got := f.winnerNames(t, open.ID); len(got) != 1 || got[0] != "李小美" {
		t.Errorf("open tier winners = %v, want [李小美]", got)
	}
}

// The screen and the draw control page show each tier's limit, and each
// tier rolls through its own pool.
func TestDrawPagesShowGroupLimit(t *testing.T) {
	f := prizeGroupsSetup(t)
	f.createPrize(t, model.Prize{Name: "親友獎", Quantity: 1, Status: model.PrizeDrawing, GroupID: &f.group.ID})
	f.createPrize(t, model.Prize{Name: "普通獎", Quantity: 1, Position: 1, Status: model.PrizeDrawing})

	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(screenPath(f.g.ID), f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("screen status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "名額 1 名 · 限 新郎親友") {
		t.Error("screen missing the group limit on the quota line")
	}
	if got := strings.Count(body, `class="draw-guests"`); got != 2 {
		t.Errorf("screen has %d name lists, want 2 (one per tier)", got)
	}
	// 王小明 rolls on both tiers, 李小美 only on the open one.
	if got := strings.Count(body, "<li>王小明</li>"); got != 2 {
		t.Errorf("王小明 listed %d times, want 2", got)
	}
	if got := strings.Count(body, "<li>李小美</li>"); got != 1 {
		t.Errorf("李小美 listed %d times, want 1", got)
	}

	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(drawControlPath(f.g.ID), f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw control status = %d, want 200", rec.Code)
	}
	body = rec.Body.String()
	for _, want := range []string{"可抽賓客 2 位", "已抽 0 / 1 名 · 限 新郎親友 · 可抽 1 位"} {
		if !strings.Contains(body, want) {
			t.Errorf("draw control missing %q", want)
		}
	}
}

// Once every member has won, the draw control page disables the limited
// tier's button with the group reason.
func TestDrawControlGroupPoolEmpty(t *testing.T) {
	f := prizeGroupsSetup(t)
	f.createPrize(t, model.Prize{Name: "親友獎", Quantity: 2, Status: model.PrizeDrawing, GroupID: &f.group.ID})
	won := f.createPrize(t, model.Prize{Name: "早先的獎", Quantity: 1, Position: 1, Status: model.PrizeDrawn})
	if err := f.db.Create(&model.Winner{GatheringID: f.g.ID, PrizeID: won.ID, GuestID: &f.wang.ID, GuestName: f.wang.Name}).Error; err != nil {
		t.Fatalf("create winner: %v", err)
	}

	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(drawControlPath(f.g.ID), f.ownerReq))
	body := rec.Body.String()
	if !strings.Contains(body, "限定群組內沒有可抽的賓客") {
		t.Error("draw control missing the group-empty button")
	}
	if strings.Contains(body, "抽出一位") {
		t.Error("draw control still offers a draw for an empty group")
	}
}

// A 群組 tier's group is picked round by round: drawing a winner clears
// it, so the next draw is refused until a group is picked again. A 普通
// tier's 限定群組 is a standing restriction and stays put.
func TestDrawWinnerClearsGroupAfterDraw(t *testing.T) {
	f := prizeGroupsSetup(t)
	friends := model.GuestGroup{GatheringID: f.g.ID, Name: "大學同學"}
	if err := f.db.Create(&friends).Error; err != nil {
		t.Fatalf("create group: %v", err)
	}
	if err := f.db.Create(&model.GuestGroupMember{GroupID: friends.ID, GuestID: f.lee.ID}).Error; err != nil {
		t.Fatalf("add member: %v", err)
	}

	// A 普通 tier's group comes from the prize form: a draw leaves it
	// alone. 王小明 is the only member, so the pick is deterministic.
	plain := f.createPrize(t, model.Prize{Name: "親友獎", Quantity: 2, Position: 1,
		Status: model.PrizeDrawing, GroupID: &f.group.ID})
	f.srv.ServeHTTP(httptest.NewRecorder(), post(t, drawActionPath(f.g.ID.String(), plain.ID.String()), url.Values{}, f.ownerReq))
	if got := f.winnerNames(t, plain.ID); len(got) != 1 || got[0] != "王小明" {
		t.Fatalf("普通 tier winners = %v, want [王小明]", got)
	}
	if got := f.storedGroupID(t, plain.ID); got == nil || *got != f.group.ID {
		t.Errorf("普通 tier GroupID after a draw = %v, want %v", got, f.group.ID)
	}

	// The 群組 tier starts out without a group, so the draw is refused
	// until one is picked.
	prize := f.createPrize(t, model.Prize{Name: "每桌一位", Quantity: 2, Position: 2,
		Status: model.PrizeDrawing, DrawMethod: model.PrizeDrawGroup})
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, drawActionPath(f.g.ID.String(), prize.ID.String()), url.Values{}, f.ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(f.g.ID)+"?draw="+string(drawGroupUnset) {
		t.Fatalf("draw without a group = %d %q, want 303 ?draw=group-unset", rec.Code, rec.Header().Get("Location"))
	}

	// The pick goes through and is spent: the refreshed body asks for a
	// group again.
	f.srv.ServeHTTP(httptest.NewRecorder(), post(t, prizeGroupPath(f.g.ID, prize.ID), url.Values{"group_id": {friends.ID.String()}}, f.ownerReq))
	html := callPageAPI(t, f.srv, post(t, drawActionPath(f.g.ID.String(), prize.ID.String()),
		url.Values{"back": {drawBackControl}}, f.ownerReq))
	for _, want := range []string{"李小美", "尚未選擇群組", "請先選擇群組"} {
		if !strings.Contains(html, want) {
			t.Errorf("body after the draw missing %q", want)
		}
	}
	if strings.Contains(html, "限 大學同學") {
		t.Error("body after the draw still carries the spent group")
	}
	if got := f.storedGroupID(t, prize.ID); got != nil {
		t.Fatalf("GroupID after a draw = %v, want nil", got)
	}

	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, drawActionPath(f.g.ID.String(), prize.ID.String()), url.Values{}, f.ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(f.g.ID)+"?draw="+string(drawGroupUnset) {
		t.Fatalf("second draw without a group = %d %q, want 303 ?draw=group-unset", rec.Code, rec.Header().Get("Location"))
	}
}

// The prize form's 限定群組 select is filled from the groups API and the
// create/update routes only accept the gathering's own groups.
func TestPrizeFormGroup(t *testing.T) {
	f := prizeGroupsSetup(t)

	// The form's select reads the groups API: this gathering's groups
	// only, in the host's order.
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get("/api/gatherings/"+f.g.ID.String()+"/groups", f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("groups status = %d, want 200", rec.Code)
	}
	var groups apiGuestGroupsResponse
	decode(t, rec, &groups)
	if len(groups.Groups) != 1 || groups.Groups[0].Name != "新郎親友" {
		t.Errorf("groups = %+v, want only 新郎親友", groups.Groups)
	}

	// Another gathering's group, a malformed ID and an unknown one are all
	// refused without storing anything.
	for _, groupID := range []string{f.foreignGroup.ID.String(), "not-a-uuid", uuid.New().String()} {
		rec = httptest.NewRecorder()
		f.srv.ServeHTTP(rec, post(t, apiPrizesBase(f.g.ID), url.Values{
			"name": {"親友獎"}, "quantity": {"1"}, "group_id": {groupID},
		}, f.ownerReq))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("group %s: status = %d, want 422", groupID, rec.Code)
		}
		if msg := apiError(t, rec); !strings.Contains(msg, "找不到所選的限定群組，請重新選擇。") {
			t.Errorf("group %s: error = %q, want the group error", groupID, msg)
		}
	}
	if count := countGatheringPrizes(t, f.db, f.g); count != 0 {
		t.Fatalf("prizes stored after refused posts = %d, want 0", count)
	}

	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, apiPrizesBase(f.g.ID), url.Values{
		"name": {"親友獎"}, "quantity": {"1"}, "group_id": {f.group.ID.String()},
	}, f.ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d %s, want 201", rec.Code, rec.Body.String())
	}
	var prize model.Prize
	if err := f.db.Where("gathering_id = ?", f.g.ID).Take(&prize).Error; err != nil {
		t.Fatalf("load prize: %v", err)
	}
	if prize.GroupID == nil || *prize.GroupID != f.group.ID {
		t.Fatalf("stored GroupID = %v, want %v", prize.GroupID, f.group.ID)
	}

	// The list carries the limit's name; the edit form reads the ID back.
	resp := listPrizes(t, f.srv, &f.g, f.ownerReq)
	if got := findPrize(t, resp, "親友獎"); got.GroupID != f.group.ID.String() || got.GroupName != "新郎親友" {
		t.Errorf("listed tier = %+v, want groupId %s 新郎親友", got, f.group.ID)
	}
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(apiPrizesBase(f.g.ID)+"/"+prize.ID.String(), f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("get prize status = %d, want 200", rec.Code)
	}
	var detail apiPrize
	decode(t, rec, &detail)
	if detail.GroupID != f.group.ID.String() {
		t.Errorf("edit form groupId = %q, want %q", detail.GroupID, f.group.ID)
	}

	// Clearing the field opens the tier to everyone again.
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, put(t, apiPrizesBase(f.g.ID)+"/"+prize.ID.String(),
		url.Values{"name": {"親友獎"}, "quantity": {"1"}, "group_id": {""}}, f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, want 200", rec.Code)
	}
	if got := f.storedGroupID(t, prize.ID); got != nil {
		t.Errorf("GroupID after clearing = %v, want nil", got)
	}
}

// Deleting a group opens its tiers to everyone instead of leaving them
// pointing at nothing.
func TestDeleteGroupClearsPrizeGroup(t *testing.T) {
	f := prizeGroupsSetup(t)
	prize := f.createPrize(t, model.Prize{Name: "親友獎", Quantity: 1, GroupID: &f.group.ID})

	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, deleteReq(t, "/api/gatherings/"+f.g.ID.String()+"/groups/"+f.group.ID.String(), f.ownerReq))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete group status = %d, want 204", rec.Code)
	}
	if got := f.storedGroupID(t, prize.ID); got != nil {
		t.Errorf("GroupID after deleting the group = %v, want nil", got)
	}
}

func TestImportPrizesGroup(t *testing.T) {
	f := prizeGroupsSetup(t)
	header := []any{"獎品名稱", "名額", "順序", "抽獎方法", "限定群組"}

	// A group name the gathering does not have — including another
	// gathering's — fails its row and imports nothing.
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, postImport(t, apiPrizeImportBase(f.g.ID), importWorkbook(t, [][]any{
		header,
		{"頭獎", 1, "", "", "新郎親友"},
		{"桌獎", 1, "", "", "別場群組"},
	}), "prizes.xlsx", f.ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown group import status = %d, want 422", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "第 3 列：查無群組「別場群組」，請先到群組管理建立。") {
		t.Error("body missing the unknown group row error")
	}
	if count := countGatheringPrizes(t, f.db, f.g); count != 0 {
		t.Fatalf("prizes stored after failed import = %d, want 0", count)
	}

	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, postImport(t, apiPrizeImportBase(f.g.ID), importWorkbook(t, [][]any{
		header,
		{"頭獎", 1, "", "", "新郎親友"},
		{"安慰獎", 5, "", "", ""},
	}), "prizes.xlsx", f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var prizes []model.Prize
	if err := f.db.Where("gathering_id = ?", f.g.ID).Find(&prizes).Error; err != nil {
		t.Fatalf("load prizes: %v", err)
	}
	if len(prizes) != 2 {
		t.Fatalf("stored prizes = %d, want 2", len(prizes))
	}
	for _, prize := range prizes {
		switch prize.Name {
		case "頭獎":
			if prize.GroupID == nil || *prize.GroupID != f.group.ID {
				t.Errorf("頭獎 GroupID = %v, want %v", prize.GroupID, f.group.ID)
			}
		case "安慰獎":
			if prize.GroupID != nil {
				t.Errorf("安慰獎 GroupID = %v, want nil", prize.GroupID)
			}
		}
	}
}
