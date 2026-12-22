package gatherings

// Tests for 隨機下一份 (draw_next.go): the draw control page's button that
// puts a randomly chosen tier on stage, and the marks it leaves for the
// screen's random-prize reveal. They reuse the helpers from
// gatherings_test.go within the same package.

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

// nextPrizePath is the 隨機下一份 action of one gathering.
func nextPrizePath(gatheringID uuid.UUID) string {
	return drawControlPath(gatheringID) + "/next"
}

// stageFixture is one gathering whose status is 抽獎中 with two guests
// checked in, so a tier with an open slot always has a pool to draw from.
func stageFixture(t *testing.T) (*gorm.DB, http.Handler, *http.Request, model.Gathering) {
	t.Helper()
	db := testDB(t)
	srv := newServer(t, db)
	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	arrived := time.Now().Truncate(time.Microsecond)
	for _, guest := range []*model.Guest{
		{Name: "王小明", Account: "WANG01", Password: "AAAAAA"},
		{Name: "李小美", Account: "LEE02", Password: "BBBBBB"},
	} {
		guest.GatheringID = g.ID
		guest.CheckinAt = &arrived
		if err := db.Create(guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}
	return db, srv, ownerReq, g
}

// createPrizes stores the tiers of one gathering in the order given.
func createPrizes(t *testing.T, db *gorm.DB, prizes ...*model.Prize) {
	t.Helper()
	for _, prize := range prizes {
		if err := db.Create(prize).Error; err != nil {
			t.Fatalf("create prize %q: %v", prize.Name, err)
		}
	}
}

// prizesOf reloads a gathering's tiers in draw order.
func prizesOf(t *testing.T, db *gorm.DB, gatheringID uuid.UUID) []model.Prize {
	t.Helper()
	var prizes []model.Prize
	if err := db.Where("gathering_id = ?", gatheringID).
		Order("position ASC, created_at ASC").Find(&prizes).Error; err != nil {
		t.Fatalf("load prizes: %v", err)
	}
	return prizes
}

// The control page carries the random pick as a normal form, so it works
// with and without the page script; the empty state points at it instead
// of sending the host to the prize list first.
func TestDrawControlOffersRandomNext(t *testing.T) {
	db, srv, ownerReq, g := stageFixture(t)
	prize := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 2, Status: model.PrizeWaiting}
	createPrizes(t, db, &prize)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(drawControlPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw control status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`action="` + nextPrizePath(g.ID) + `"`,
		`data-next-form`,
		"隨機下一份",
		// 沒有 JavaScript 時照舊提交，有腳本時走 API 原地換上。
		"form[data-draw-form], form[data-group-form], form[data-next-form]",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("draw control missing %q", want)
		}
	}
	// 台上沒有獎項時，空狀態也要告訴主辦方可以按隨機下一份。
	if !strings.Contains(body, "目前沒有正在抽獎的獎項") {
		t.Fatal("empty state missing")
	}
	if !strings.Contains(body, "按上方「隨機下一份」隨機挑一份上台") {
		t.Error("empty state does not point at the random pick")
	}
}

// One tap puts a randomly picked tier on stage — 正在抽獎, like the prize
// list's own switch — takes the tier already there off, and lands back on
// the control page.
func TestStageNextPrizeSwitchesTier(t *testing.T) {
	db, srv, ownerReq, g := stageFixture(t)
	current := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 2, Position: 1, Status: model.PrizeDrawing}
	second := model.Prize{GatheringID: g.ID, Name: "二獎：耳機", Quantity: 1, Position: 2, Status: model.PrizeWaiting}
	third := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 1, Position: 3, Status: model.PrizePending}
	createPrizes(t, db, &current, &second, &third)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, nextPrizePath(g.ID), url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != drawControlPath(g.ID) {
		t.Fatalf("random next = %d %q, want 303 %q", rec.Code, rec.Header().Get("Location"), drawControlPath(g.ID))
	}

	var staged []model.Prize
	for _, prize := range prizesOf(t, db, g.ID) {
		if prize.Status == model.PrizeDrawing {
			staged = append(staged, prize)
		}
	}
	if len(staged) != 1 {
		t.Fatalf("tiers on stage = %d, want 1", len(staged))
	}
	picked := staged[0]
	if picked.ID == current.ID {
		t.Fatalf("random pick staged the tier already on stage (%q)", picked.Name)
	}
	if picked.Status != model.PrizeDrawing {
		t.Errorf("picked tier status = %q, want drawing", picked.Status)
	}
	// 32 hex characters: the nonce the screen plays the reveal for.
	if len(picked.RandomToken) != 32 {
		t.Errorf("picked tier random token = %q, want 32 hex characters", picked.RandomToken)
	}
	// The tier taken off stage had open slots, so it goes back to 等待抽獎.
	if got := prizesOf(t, db, g.ID)[0]; got.Status != model.PrizeWaiting {
		t.Errorf("demoted tier status = %q, want waiting", got.Status)
	}
}

// A pick only stages a tier that can actually be drawn: a tier whose quota
// is covered, one marked 已抽完 and one whose 限定群組 has nobody left are
// all left alone.
func TestStageNextPrizeOnlyPicksPlayableTiers(t *testing.T) {
	db, srv, ownerReq, g := stageFixture(t)
	// 名額已滿：一位中獎者已佔滿 1 個名額。
	full := model.Prize{GatheringID: g.ID, Name: "已抽完但仍有名額的二獎", Quantity: 1, Position: 1, Status: model.PrizeWaiting}
	done := model.Prize{GatheringID: g.ID, Name: "標記已抽完的三獎", Quantity: 3, Position: 2, Status: model.PrizeDrawn}
	createPrizes(t, db, &full, &done)
	var wang model.Guest
	if err := db.First(&wang, "gathering_id = ? AND account = ?", g.ID, "WANG01").Error; err != nil {
		t.Fatalf("load guest: %v", err)
	}
	winner := model.Winner{GatheringID: g.ID, PrizeID: full.ID, GuestID: &wang.ID, GuestName: wang.Name, GuestAccount: wang.Account}
	if err := db.Create(&winner).Error; err != nil {
		t.Fatalf("create winner: %v", err)
	}
	// 限定群組裡沒有人：成員一位都沒有，抽獎池就是空的。
	empty := model.GuestGroup{GatheringID: g.ID, Name: "空的群組"}
	if err := db.Create(&empty).Error; err != nil {
		t.Fatalf("create group: %v", err)
	}
	groupPrize := model.Prize{GatheringID: g.ID, Name: "限定空群組的頭獎", Quantity: 1, Position: 3,
		Status: model.PrizeWaiting, DrawMethod: model.PrizeDrawGroup, GroupID: &empty.ID}
	viable := model.Prize{GatheringID: g.ID, Name: "還有賓客可抽的四獎", Quantity: 2, Position: 4, Status: model.PrizePending}
	createPrizes(t, db, &groupPrize, &viable)

	// Repeat: the pick is random, so a candidate list that wrongly included
	// an unplayable tier would show up over a few rounds.
	for i := 0; i < 8; i++ {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, nextPrizePath(g.ID), url.Values{}, ownerReq))
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("random next = %d, want 303", rec.Code)
		}
		for _, prize := range prizesOf(t, db, g.ID) {
			if prize.Status != model.PrizeDrawing {
				continue
			}
			if prize.ID != viable.ID {
				t.Fatalf("random pick staged %q, want only %q", prize.Name, viable.Name)
			}
		}
	}
}

// With nothing else to draw the pick refuses and leaves the stage as it
// was: the tier on stage keeps its place and gets no random nonce.
func TestStageNextPrizeWithoutCandidates(t *testing.T) {
	db, srv, ownerReq, g := stageFixture(t)
	current := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 2, Position: 1, Status: model.PrizeDrawing}
	full := model.Prize{GatheringID: g.ID, Name: "已抽完的二獎", Quantity: 1, Position: 2, Status: model.PrizeDrawn}
	createPrizes(t, db, &current, &full)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, nextPrizePath(g.ID), url.Values{}, ownerReq))
	want := drawControlPath(g.ID) + "?draw=" + string(errNextNone)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
		t.Fatalf("random next without candidates = %d %q, want 303 %q", rec.Code, rec.Header().Get("Location"), want)
	}
	var stored model.Prize
	if err := db.First(&stored, "id = ?", current.ID).Error; err != nil {
		t.Fatalf("reload tier: %v", err)
	}
	if stored.Status != model.PrizeDrawing || stored.RandomToken != "" {
		t.Errorf("tier after refused pick = %q token %q, want drawing with no token", stored.Status, stored.RandomToken)
	}
	// The refusal reads as a banner when the page asks for JSON.
	html := callPageAPI(t, srv, post(t, nextPrizePath(g.ID), url.Values{}, ownerReq))
	if !strings.Contains(html, errNextNone.Error()) {
		t.Errorf("refreshed body missing banner %q", errNextNone.Error())
	}
}

// The page script asks for JSON: a pick answers with the refreshed body
// carrying the new tier, so the phone swaps it in place.
func TestStageNextPrizeAPI(t *testing.T) {
	db, srv, ownerReq, g := stageFixture(t)
	current := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 2, Position: 1, Status: model.PrizeDrawing}
	only := model.Prize{GatheringID: g.ID, Name: "二獎：耳機", Quantity: 1, Position: 2, Status: model.PrizeWaiting}
	createPrizes(t, db, &current, &only)

	html := callPageAPI(t, srv, post(t, nextPrizePath(g.ID), url.Values{}, ownerReq))
	for _, want := range []string{
		"二獎：耳機",
		"正在抽獎",
		`action="` + drawActionPath(g.ID.String(), only.ID.String()) + `"`,
		`action="` + nextPrizePath(g.ID) + `"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("refreshed body missing %q", want)
		}
	}
	if strings.Contains(html, "三獎：保溫杯") {
		t.Error("refreshed body still shows the tier taken off stage")
	}
}

// The screen tells a random pick from a hand switch by the nonce, and
// carries the tiers still to be drawn for the entrance to roll through.
func TestDrawScreenShowsRandomPick(t *testing.T) {
	db, srv, ownerReq, g := stageFixture(t)
	current := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 2, Position: 1, Status: model.PrizeDrawing}
	second := model.Prize{GatheringID: g.ID, Name: "二獎：耳機", Quantity: 1, Position: 2, Status: model.PrizeWaiting}
	third := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 1, Position: 3, Status: model.PrizePending}
	createPrizes(t, db, &current, &second, &third)

	// A hand switch carries no nonce: the screen shows the card as it is.
	// 狀態切換走 React 清單使用的 JSON API。
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, apiPrizesBase(g.ID)+"/"+second.ID.String()+"/status",
		url.Values{"status": {string(model.PrizeDrawing)}}, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status switch = %d, want 200", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if body := rec.Body.String(); strings.Contains(body, `data-random-token="`) ||
		strings.Contains(body, `class="draw-random-names"`) {
		t.Error("screen marks a hand switch as a random pick")
	}

	// A random pick does: the card carries the nonce and the names of the
	// tiers still to be drawn, never the one already on stage.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, nextPrizePath(g.ID), url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("random next = %d, want 303", rec.Code)
	}
	var staged model.Prize
	for _, prize := range prizesOf(t, db, g.ID) {
		if prize.Status == model.PrizeDrawing {
			staged = prize
		}
	}
	if staged.Status != model.PrizeDrawing {
		t.Fatalf("no tier on stage after the random pick")
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	body := rec.Body.String()
	if !strings.Contains(body, `data-random-token="`+staged.RandomToken+`"`) {
		t.Errorf("screen card missing the random token %q", staged.RandomToken)
	}
	if !strings.Contains(body, `class="draw-random-names" hidden`) {
		t.Error("screen card missing the names of the tiers still to be drawn")
	}
	if !strings.Contains(body, `class="draw-prize-name">`+staged.Name) {
		t.Errorf("screen card missing the picked tier %q", staged.Name)
	}
	// The tier taken off stage is 等待抽獎 again, so it is one of the names
	// the entrance rolls through.
	if !strings.Contains(body, current.Name) {
		t.Errorf("screen does not carry %q for the reveal to roll through", current.Name)
	}
}

// A manual switch takes the random mark away: the screen later treats the
// tier as the host's own pick.
func TestManualSwitchClearsRandomToken(t *testing.T) {
	db, srv, ownerReq, g := stageFixture(t)
	current := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 2, Position: 1, Status: model.PrizeDrawing}
	next := model.Prize{GatheringID: g.ID, Name: "二獎：耳機", Quantity: 1, Position: 2, Status: model.PrizeWaiting}
	createPrizes(t, db, &current, &next)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, nextPrizePath(g.ID), url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("random next = %d, want 303", rec.Code)
	}
	picked := prizesOf(t, db, g.ID)[1]
	if picked.Status != model.PrizeDrawing || picked.RandomToken == "" {
		t.Fatalf("staged tier = %q token %q, want drawing with a token", picked.Status, picked.RandomToken)
	}

	// Switching the same tier by hand (off stage, then back on) drops the
	// nonce, so the screen will not replay the random reveal. 狀態切換走
	// React 清單使用的 JSON API。
	for _, status := range []model.PrizeStatus{model.PrizeWaiting, model.PrizeDrawing} {
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, post(t, apiPrizesBase(g.ID)+"/"+picked.ID.String()+"/status",
			url.Values{"status": {string(status)}}, ownerReq))
		if rec.Code != http.StatusOK {
			t.Fatalf("status switch = %d, want 200", rec.Code)
		}
	}
	var stored model.Prize
	if err := db.First(&stored, "id = ?", picked.ID).Error; err != nil {
		t.Fatalf("reload tier: %v", err)
	}
	if stored.RandomToken != "" {
		t.Errorf("random token after a hand switch = %q, want blank", stored.RandomToken)
	}
}
