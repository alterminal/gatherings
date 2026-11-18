package gatherings

// Tests for the hand-held draw control page (抽獎控制); they reuse the
// helpers from gatherings_test.go and winners_test.go within the same
// package.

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
		`action="` + drawActionPath(g.ID.String(), drawing.ID.String()) + `"`,
		`name="back" value="` + drawBackControl + `"`,
		"抽出一位",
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
