package gatherings

// Tests for the projected draw screen; they reuse the helpers from
// gatherings_test.go within the same package.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

func TestDrawScreenRequiresSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, drawPath(uuid.New()), nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("GET draw anonymous = %d %q, want 303 /login", rec.Code, rec.Header().Get("Location"))
	}
}

func TestDrawScreenShowsOnlyDrawingPrizes(t *testing.T) {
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

	base := time.Now().Truncate(time.Microsecond)
	for _, prize := range []model.Prize{
		{GatheringID: g.ID, Name: "等待中的頭獎", Quantity: 1, Position: 0, Status: model.PrizePending, CreatedAt: base},
		{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 1, Status: model.PrizeDrawing, CreatedAt: base},
		{GatheringID: g.ID, Name: "加碼獎：耳機", Quantity: 2, Position: 2, Status: model.PrizeDrawing, CreatedAt: base},
		{GatheringID: g.ID, Name: "已抽完的獎", Quantity: 1, Position: 3, Status: model.PrizeDrawn, CreatedAt: base},
		{GatheringID: foreign.ID, Name: "別場進行中的獎", Quantity: 1, Position: 1, Status: model.PrizeDrawing, CreatedAt: base},
	} {
		if err := db.Create(&prize).Error; err != nil {
			t.Fatalf("create prize %q: %v", prize.Name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(drawPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"年終尾牙", "抽獎進行中", "三獎：保溫杯", "名額 10 名", "加碼獎：耳機", "名額 2 名"} {
		if !strings.Contains(body, want) {
			t.Errorf("draw screen missing %q", want)
		}
	}
	for _, notWant := range []string{"等待中的頭獎", "已抽完的獎", "別場進行中的獎"} {
		if strings.Contains(body, notWant) {
			t.Errorf("draw screen unexpectedly shows %q", notWant)
		}
	}
	first := strings.Index(body, "三獎：保溫杯")
	second := strings.Index(body, "加碼獎：耳機")
	if first < 0 || second < 0 || first > second {
		t.Errorf("draw prizes out of order (三獎 index %d, 加碼獎 index %d)", first, second)
	}
	// The screen is projected, so it must not offer navigation or controls.
	for _, notWant := range []string{`<aside class="sidebar">`, `<header class="nav">`, `class="side-link`, "登出", "<form", "<button", "<a "} {
		if strings.Contains(body, notWant) {
			t.Errorf("draw screen unexpectedly contains %q", notWant)
		}
	}
}

func TestDrawScreenEmptyWhenNothingIsDrawing(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "等待中的頭獎", Quantity: 1, Position: 1, Status: model.PrizePending}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(drawPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "目前沒有進行中的抽獎") {
		t.Errorf("empty draw screen missing empty message")
	}
	if strings.Contains(body, "等待中的頭獎") {
		t.Errorf("empty draw screen leaked pending prize")
	}
}

func TestDrawScreenOwnershipEnforced(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	_, ownerReq := signIn(t, db, "owner@example.com")
	other, _ := signIn(t, db, "other@example.com")
	foreign := model.Gathering{OwnerID: other.ID, Name: "別人的活動"}
	if err := db.Create(&foreign).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	if err := db.Create(&model.Prize{GatheringID: foreign.ID, Name: "別場的獎", Quantity: 1, Status: model.PrizeDrawing}).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(drawPath(foreign.ID), ownerReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("foreign draw screen status = %d, want 404", rec.Code)
	}
}
