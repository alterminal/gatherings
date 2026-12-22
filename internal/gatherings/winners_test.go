package gatherings

// Tests for the draw itself: the 抽出一位 action on the prize list that
// writes winner records, the cancel (重抽) action, and what the two pages
// show of them. They reuse the helpers from gatherings_test.go within the
// same package.

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

// drawActionPath is the 抽出一位 form action of one prize tier — the route
// the draw control page still posts to.
func drawActionPath(gatheringID, prizeID string) string {
	return "/gatherings/" + gatheringID + "/prizes/" + prizeID + "/draw"
}

// apiWinnerPath is the JSON API path cancelling one winner record (重抽)
// of one prize tier — the React list's ✕.
func apiWinnerPath(gatheringID, prizeID, winnerID string) string {
	return "/api/gatherings/" + gatheringID + "/prizes/" + prizeID + "/winners/" + winnerID
}

func TestDrawWinnerRequiresSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, drawActionPath(uuid.New().String(), uuid.New().String()), url.Values{}, nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Errorf("POST draw anonymous = %d %q, want 303 /landing", rec.Code, rec.Header().Get("Location"))
	}
}

func TestDrawWinnerOwnershipEnforced(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	_, ownerReq := signIn(t, db, "owner@example.com")
	other, _ := signIn(t, db, "other@example.com")
	foreign := model.Gathering{OwnerID: other.ID, Name: "別人的活動"}
	if err := db.Create(&foreign).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: foreign.ID, Name: "別場的獎", Quantity: 1, Status: model.PrizeDrawing}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, drawActionPath(foreign.ID.String(), prize.ID.String()), url.Values{}, ownerReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("foreign draw status = %d, want 404", rec.Code)
	}
}

// The pool is exactly the gathering's checked-in guests who have not won
// anything yet; draws come out of it one winner at a time until it empties.
func TestDrawWinnerDrawsFromCheckedInUnwonPool(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	other, _ := signIn(t, db, "other@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	foreign := model.Gathering{OwnerID: other.ID, Name: "別人的活動"}
	for _, gathering := range []*model.Gathering{&g, &foreign} {
		if err := db.Create(gathering).Error; err != nil {
			t.Fatalf("create gathering %s: %v", gathering.Name, err)
		}
	}
	prize := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 3, Position: 1, Status: model.PrizeDrawing}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}

	// Only 王小明 has checked in here. 李小美 has not, and the foreign
	// guest belongs to another gathering — neither may be drawn.
	arrived := time.Now().Truncate(time.Microsecond)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	lee := model.Guest{GatheringID: g.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB"}
	outsider := model.Guest{GatheringID: foreign.ID, Name: "外人的賓客", Account: "OUTSIDER", Password: "DDDDDD", CheckinAt: &arrived}
	// Created through pointers so the database-generated IDs are
	// backfilled onto the named guests below.
	for _, guest := range []*model.Guest{&wang, &lee, &outsider} {
		if err := db.Create(guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}

	path := drawActionPath(g.ID.String(), prize.ID.String())

	// First draw: 王小明 is the only eligible guest, so the pick is
	// deterministic.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(g.ID) {
		t.Fatalf("first draw = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), prizesBase(g.ID))
	}
	var winners []model.Winner
	if err := db.Where("gathering_id = ?", g.ID).Order("created_at ASC").Find(&winners).Error; err != nil {
		t.Fatalf("list winners: %v", err)
	}
	if len(winners) != 1 {
		t.Fatalf("got %d winners after first draw, want 1", len(winners))
	}
	if winners[0].GuestName != "王小明" || winners[0].PrizeID != prize.ID {
		t.Errorf("first winner = %+v, want 王小明 for the drawing tier", winners[0])
	}
	if winners[0].GuestID == nil || *winners[0].GuestID != wang.ID {
		t.Errorf("first winner GuestID = %v, want %v", winners[0].GuestID, wang.ID)
	}
	if winners[0].GuestAccount != "WANG01" {
		t.Errorf("first winner GuestAccount = %q, want WANG01 written at draw time", winners[0].GuestAccount)
	}

	// 李小美 arrives; the next draw must skip the previous winner.
	leeArrived := time.Now().Add(time.Minute).Truncate(time.Microsecond)
	if err := db.Model(&lee).Update("checkin_at", leeArrived).Error; err != nil {
		t.Fatalf("check in 李小美: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("second draw = %d, want 303", rec.Code)
	}
	winners = nil
	if err := db.Where("gathering_id = ?", g.ID).Order("created_at ASC").Find(&winners).Error; err != nil {
		t.Fatalf("list winners: %v", err)
	}
	if len(winners) != 2 {
		t.Fatalf("got %d winners after second draw, want 2", len(winners))
	}
	if winners[1].GuestName != "李小美" {
		t.Errorf("second winner = %q, want 李小美 (previous winner stays out of the pool)", winners[1].GuestName)
	}

	// Everyone checked in has won: the pool is empty and the draw refuses.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(g.ID)+"?draw=empty" {
		t.Fatalf("empty-pool draw = %d %q, want 303 ?draw=empty", rec.Code, rec.Header().Get("Location"))
	}
	winners = nil
	if err := db.Where("gathering_id = ?", g.ID).Find(&winners).Error; err != nil {
		t.Fatalf("list winners: %v", err)
	}
	if len(winners) != 2 {
		t.Errorf("got %d winners after a refused draw, want 2", len(winners))
	}
}

func TestDrawWinnerQuotaFull(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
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
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(g.ID) {
		t.Fatalf("draw = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), prizesBase(g.ID))
	}

	// The single quota is taken; 李小美 waits in the pool but cannot be
	// drawn for this tier any more.
	lee := model.Guest{GatheringID: g.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB", CheckinAt: &arrived}
	if err := db.Create(&lee).Error; err != nil {
		t.Fatalf("create second guest: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(g.ID)+"?draw=full" {
		t.Fatalf("full-quota draw = %d %q, want 303 ?draw=full", rec.Code, rec.Header().Get("Location"))
	}
	var count int64
	if err := db.Model(&model.Winner{}).Where("prize_id = ?", prize.ID).Count(&count).Error; err != nil {
		t.Fatalf("count winners: %v", err)
	}
	if count != 1 {
		t.Errorf("winners = %d after a refused draw, want 1", count)
	}
}

// A tier that is not 正在抽獎 is not on stage, so nothing may come out of
// it; the refusal comes back as the prize list's banner.
func TestDrawWinnerRequiresDrawingStatus(t *testing.T) {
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
	arrived := time.Now().Truncate(time.Microsecond)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	if err := db.Create(&wang).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, drawActionPath(g.ID.String(), prize.ID.String()), url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != prizesBase(g.ID)+"?draw=idle" {
		t.Fatalf("idle draw = %d %q, want 303 ?draw=idle", rec.Code, rec.Header().Get("Location"))
	}
	var count int64
	if err := db.Model(&model.Winner{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count winners: %v", err)
	}
	if count != 0 {
		t.Errorf("winners = %d after a refused draw, want 0", count)
	}

	// The React list asks the JSON API instead: the refusal travels as
	// the 422's error message.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, apiPrizesBase(g.ID)+"/"+prize.ID.String()+"/draw", url.Values{}, ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("API idle draw = %d, want 422", rec.Code)
	}
	if msg := apiError(t, rec); msg != drawNotStaged.Error() {
		t.Errorf("API idle draw error = %q, want %q", msg, drawNotStaged.Error())
	}
}

// Cancelling a winner record (重抽) puts the guest back in the pool and
// reopens the tier's quota.
func TestDeleteWinnerCancelsRecord(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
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
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("draw = %d, want 303", rec.Code)
	}

	var winner model.Winner
	if err := db.Where("gathering_id = ?", g.ID).First(&winner).Error; err != nil {
		t.Fatalf("load winner: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, deleteReq(t, apiWinnerPath(g.ID.String(), prize.ID.String(), winner.ID.String()), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel winner = %d %s, want 200", rec.Code, rec.Body.String())
	}

	var count int64
	if err := db.Model(&model.Winner{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count winners: %v", err)
	}
	if count != 0 {
		t.Fatalf("winners after cancel = %d, want 0", count)
	}

	// The guest is drawable again: with a pool of one the pick is
	// deterministic.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, path, url.Values{}, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("redraw = %d, want 303", rec.Code)
	}
	var redrawn model.Winner
	if err := db.Where("gathering_id = ?", g.ID).First(&redrawn).Error; err != nil {
		t.Fatalf("load redrawn winner: %v", err)
	}
	if redrawn.GuestName != "王小明" {
		t.Errorf("redrawn winner = %q, want 王小明 back in the pool", redrawn.GuestName)
	}
}

// The prize list API carries each tier's winners under its row in draw
// order, counts its quota down, and gives the React list what it needs to
// offer 抽出一位 only while a tier is on stage with slots open.
func TestPrizesListShowsWinners(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	arrived := time.Now().Truncate(time.Microsecond)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	lee := model.Guest{GatheringID: g.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB", CheckinAt: &arrived}
	// Created through pointers so the database-generated IDs are
	// backfilled onto the named guests below.
	for _, guest := range []*model.Guest{&wang, &lee} {
		if err := db.Create(guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}
	base := time.Now().Truncate(time.Microsecond)
	mugs := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 2, Position: 1, Status: model.PrizeDrawing, CreatedAt: base}
	grand := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 1, Position: 2, Status: model.PrizeDrawing, CreatedAt: base.Add(time.Minute)}
	queued := model.Prize{GatheringID: g.ID, Name: "二獎：耳機", Quantity: 3, Position: 3, Status: model.PrizeWaiting, CreatedAt: base.Add(2 * time.Minute)}
	// Created through pointers so the database-generated IDs are
	// backfilled onto the named tiers below.
	for _, prize := range []*model.Prize{&mugs, &grand, &queued} {
		if err := db.Create(prize).Error; err != nil {
			t.Fatalf("create prize %q: %v", prize.Name, err)
		}
	}
	wonMug := model.Winner{GatheringID: g.ID, PrizeID: mugs.ID, GuestID: &wang.ID, GuestName: wang.Name, GuestAccount: wang.Account, CreatedAt: base.Add(3 * time.Minute)}
	// One win per guest: the covered 頭獎 belongs to someone else.
	wonGrand := model.Winner{GatheringID: g.ID, PrizeID: grand.ID, GuestID: &lee.ID, GuestName: lee.Name, GuestAccount: lee.Account, CreatedAt: base.Add(4 * time.Minute)}
	for _, winner := range []*model.Winner{&wonMug, &wonGrand} {
		if err := db.Create(winner).Error; err != nil {
			t.Fatalf("create winner %q: %v", winner.GuestName, err)
		}
	}

	resp := listPrizes(t, srv, &g, ownerReq)
	if len(resp.Prizes) != 3 {
		t.Fatalf("prizes = %d, want 3", len(resp.Prizes))
	}

	// The partially drawn tier counts down and keeps an open slot; its
	// winner travels with name and account.
	partial := findPrize(t, resp, "三獎：保溫杯")
	if partial.DrawnCount != 1 || partial.Quantity != 2 || partial.Status != "drawing" {
		t.Errorf("partial tier = %+v, want 1/2 drawn while drawing", partial)
	}
	if len(partial.Winners) != 1 || partial.Winners[0].GuestName != "王小明" || partial.Winners[0].GuestAccount != "WANG01" {
		t.Errorf("partial tier winners = %+v, want 王小明 WANG01", partial.Winners)
	}
	if partial.Winners[0].ID != wonMug.ID.String() {
		t.Errorf("winner id = %q, want %q (the record the ✕ cancels)", partial.Winners[0].ID, wonMug.ID)
	}

	// The covered tier shows its full count; the React list hides its
	// 抽出一位 button from exactly these numbers.
	covered := findPrize(t, resp, "頭獎：iPhone")
	if covered.DrawnCount != 1 || covered.Quantity != 1 {
		t.Errorf("covered tier = %+v, want 1/1 drawn", covered)
	}
	if len(covered.Winners) != 1 || covered.Winners[0].GuestName != "李小美" || covered.Winners[0].GuestAccount != "LEE02" {
		t.Errorf("covered tier winners = %+v, want 李小美 LEE02", covered.Winners)
	}

	// A tier with no winners yet carries an empty list, not null.
	waiting := findPrize(t, resp, "二獎：耳機")
	if waiting.DrawnCount != 0 || waiting.Winners == nil || len(waiting.Winners) != 0 {
		t.Errorf("waiting tier = %+v, want an empty winners list", waiting)
	}
	if waiting.Status != "waiting" || waiting.StatusLabel != "等待抽獎" {
		t.Errorf("waiting tier status = %q %q, want waiting 等待抽獎", waiting.Status, waiting.StatusLabel)
	}
}

// The projected screen shows the winners already drawn under the tier being
// drawn, keeps rolling while slots remain, and settles to the winners alone
// once the tier's quota is covered.
func TestDrawScreenShowsDrawnWinners(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	base := time.Now().Truncate(time.Microsecond)
	mugs := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 2, Position: 1, Status: model.PrizeDrawing, CreatedAt: base}
	grand := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 1, Position: 2, Status: model.PrizeDrawing, CreatedAt: base.Add(time.Minute)}
	// Created through pointers so the database-generated IDs are
	// backfilled onto the named tiers below.
	for _, prize := range []*model.Prize{&mugs, &grand} {
		if err := db.Create(prize).Error; err != nil {
			t.Fatalf("create prize %q: %v", prize.Name, err)
		}
	}
	arrived := time.Now().Truncate(time.Microsecond)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	lee := model.Guest{GatheringID: g.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB", CheckinAt: &arrived}
	chen := model.Guest{GatheringID: g.ID, Name: "陳大同", Account: "CHEN03", Password: "CCCCCC", CheckinAt: &arrived}
	// Created through pointers so the database-generated IDs are
	// backfilled onto the named guests below.
	for _, guest := range []*model.Guest{&wang, &lee, &chen} {
		if err := db.Create(guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}
	wonMug := model.Winner{GatheringID: g.ID, PrizeID: mugs.ID, GuestID: &wang.ID, GuestName: wang.Name, GuestAccount: wang.Account, CreatedAt: base.Add(2 * time.Minute)}
	wonGrand := model.Winner{GatheringID: g.ID, PrizeID: grand.ID, GuestID: &lee.ID, GuestName: lee.Name, GuestAccount: lee.Account, CreatedAt: base.Add(3 * time.Minute)}
	for _, winner := range []model.Winner{wonMug, wonGrand} {
		if err := db.Create(&winner).Error; err != nil {
			t.Fatalf("create winner %q: %v", winner.GuestName, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`class="draw-winner-name">王小明`, `class="draw-winner-name">李小美`,
		// 大屏的中獎名單也在姓名下方帶帳號。
		`class="draw-winner-account">WANG01`, `class="draw-winner-account">LEE02`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("draw screen missing winner %q", want)
		}
	}
	// The 三獎 tier still has a slot open and 陳大同 is still drawable, so
	// exactly its card keeps rolling; the covered 頭獎 tier settles to its
	// winner alone. Neither winner is in the rolling pool any more.
	if got := strings.Count(body, `class="draw-roll"`); got != 1 {
		t.Errorf("draw screen has %d rolls, want 1 (only the tier with an open slot)", got)
	}
	if got := strings.Count(body, "李小美"); got != 1 {
		t.Errorf("draw screen shows 李小美 %d times, want 1 (a winner, not a rolling name)", got)
	}
	// The hidden pool the roll draws from holds nobody but the one guest
	// who may still be drawn.
	if !strings.Contains(body, `class="draw-guests"`) {
		t.Errorf("draw screen missing the pool the roll draws from")
	}
	if !strings.Contains(body, "<li>陳大同</li>") {
		t.Errorf("draw screen pool missing 陳大同, the only guest still drawable")
	}
	if strings.Contains(body, "<li>王小明</li>") || strings.Contains(body, "<li>李小美</li>") {
		t.Errorf("draw screen pool still holds an already-drawn winner")
	}
}

// The stream behind the screen pushes a drawn winner the moment the record
// lands, and takes the guest out of the rolling pool.
func TestDrawEventsPushWinnerDrawn(t *testing.T) {
	db := testDB(t)
	srv := newDrawStreamServer(t, db, 20*time.Millisecond)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 1, Position: 1, Status: model.PrizeDrawing}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}
	arrived := time.Now().Truncate(time.Microsecond)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	if err := db.Create(&wang).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+screenPath(g.ID)+"/events", nil)
	if err != nil {
		t.Fatalf("build stream request: %v", err)
	}
	req.Header.Set("Cookie", ownerReq.Header.Get("Cookie"))
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("open draw events: %v", err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)

	initial := readDrawEvent(t, reader)
	if !strings.Contains(initial, `class="draw-roll"`) {
		t.Errorf("initial event missing the roll: %q", initial)
	}

	// The host draws: the winner goes up in a pill, and with the quota
	// covered the roll — and the pool behind it — disappear.
	winner := model.Winner{GatheringID: g.ID, PrizeID: prize.ID, GuestID: &wang.ID, GuestName: wang.Name, GuestAccount: wang.Account}
	if err := db.Create(&winner).Error; err != nil {
		t.Fatalf("create winner: %v", err)
	}
	drawn := readDrawEvent(t, reader)
	for _, want := range []string{`class="draw-winner-name">王小明`, `class="draw-winner-account">WANG01`, "名額 1 名"} {
		if !strings.Contains(drawn, want) {
			t.Errorf("event after the draw missing %q: %q", want, drawn)
		}
	}
	for _, notWant := range []string{`class="draw-roll"`, `class="draw-guests"`} {
		if strings.Contains(drawn, notWant) {
			t.Errorf("event after the draw unexpectedly shows %q: %q", notWant, drawn)
		}
	}

	// A cancelled record (重抽) reopens the tier and brings the roll back.
	if err := db.Delete(&model.Winner{}, winner.ID).Error; err != nil {
		t.Fatalf("cancel winner: %v", err)
	}
	reopened := readDrawEvent(t, reader)
	if !strings.Contains(reopened, `class="draw-roll"`) {
		t.Errorf("event after the cancel missing the roll: %q", reopened)
	}
	if strings.Contains(reopened, `class="draw-winner-name"`) {
		t.Errorf("event after the cancel still shows a winner: %q", reopened)
	}
}
