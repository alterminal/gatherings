package gatherings

// Tests for the projected draw screen; they reuse the helpers from
// gatherings_test.go within the same package.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/session"
	"gatherings/internal/web"
)

func TestDrawScreenRequiresSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, screenPath(uuid.New()), nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("GET draw anonymous = %d %q, want 303 /login", rec.Code, rec.Header().Get("Location"))
	}
}

// The screen is projected onto the venue's big screen, so the host's
// uploaded 大屏背景 is what the audience sees behind the draw.
func TestDrawScreenUsesUploadedBackground(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// Backgrounds of other purposes belong to other pages: only the
	// draw_background image decorates the screen.
	uploadImage(t, db, srv, g, string(model.GatheringImageCheckinBackground), "簽到背景.png", pngBytes, ownerReq)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `class="draw-bg"`) {
		t.Error("draw screen used an image uploaded for another purpose")
	}

	bg := uploadImage(t, db, srv, g, string(model.GatheringImageDrawBackground), "大屏背景.png", pngBytes, ownerReq)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	wantSrc := `src="` + imagesBase(g.ID) + "/" + bg.ID.String() + `"`
	for _, want := range []string{`class="draw-bg"`, wantSrc} {
		if !strings.Contains(body, want) {
			t.Errorf("draw screen missing %q", want)
		}
	}

	// The background URL the page embeds must actually serve the bytes,
	// otherwise the projector shows an empty screen.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(imagesBase(g.ID)+"/"+bg.ID.String(), ownerReq))
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Errorf("background bytes = %d %d, want 200 with the uploaded image", rec.Code, rec.Body.Len())
	}
}

func TestDrawScreenShowsStagedPrizes(t *testing.T) {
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
		{GatheringID: g.ID, Name: "未登場的頭獎", Quantity: 1, Position: 0, Status: model.PrizePending, CreatedAt: base},
		{GatheringID: g.ID, Name: "等待抽獎的二獎", Quantity: 3, Position: 1, Status: model.PrizeWaiting, CreatedAt: base},
		{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 2, Status: model.PrizeDrawing, CreatedAt: base},
		{GatheringID: g.ID, Name: "加碼獎：耳機", Quantity: 2, Position: 3, Status: model.PrizeDrawing, CreatedAt: base},
		{GatheringID: g.ID, Name: "已抽完的獎", Quantity: 1, Position: 4, Status: model.PrizeDrawn, CreatedAt: base},
		{GatheringID: foreign.ID, Name: "別場進行中的獎", Quantity: 1, Position: 1, Status: model.PrizeDrawing, CreatedAt: base},
	} {
		if err := db.Create(&prize).Error; err != nil {
			t.Fatalf("create prize %q: %v", prize.Name, err)
		}
	}

	// Only the guests who signed in at the door feed the rolling names.
	arrived := time.Now().Truncate(time.Microsecond)
	for _, guest := range []model.Guest{
		{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived},
		{GatheringID: g.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB"},
		{GatheringID: foreign.ID, Name: "外人的賓客", Account: "OUTSIDER", Password: "DDDDDD", CheckinAt: &arrived},
	} {
		if err := db.Create(&guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"年終尾牙", "抽獎進行中",
		// The waiting tier is announced alongside the ones being drawn,
		// as a card without a rolling name.
		"等待抽獎的二獎", "名額 3 名", `class="draw-prize waiting"`, `class="draw-prize-waiting"`, "等待抽獎",
		"三獎：保溫杯", "名額 10 名", "加碼獎：耳機", "名額 2 名",
		// The checked-in guest is the pool the drawing cards roll through.
		"王小明", `class="draw-roll"`, `class="draw-guests"`,
		`data-events-url="` + screenPath(g.ID) + `/events"`, "EventSource",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("draw screen missing %q", want)
		}
	}
	// Only the tiers being drawn roll a guest name; the waiting card must
	// not grow one.
	if got := strings.Count(body, `class="draw-roll"`); got != 2 {
		t.Errorf("draw screen has %d rolling names, want 2 (one per drawing tier)", got)
	}
	for _, notWant := range []string{"未登場的頭獎", "已抽完的獎", "別場進行中的獎", "李小美", "外人的賓客"} {
		if strings.Contains(body, notWant) {
			t.Errorf("draw screen unexpectedly shows %q", notWant)
		}
	}
	first := strings.Index(body, "等待抽獎的二獎")
	second := strings.Index(body, "三獎：保溫杯")
	third := strings.Index(body, "加碼獎：耳機")
	if first < 0 || second < 0 || third < 0 || first > second || second > third {
		t.Errorf("draw prizes out of order (等待 index %d, 三獎 index %d, 加碼 index %d)", first, second, third)
	}
	// The screen is projected, so it must not offer navigation or controls.
	for _, notWant := range []string{`<aside class="sidebar">`, `<header class="nav">`, `class="side-link`, "登出", "<form", "<button", "<a "} {
		if strings.Contains(body, notWant) {
			t.Errorf("draw screen unexpectedly contains %q", notWant)
		}
	}
}

// A screen with only waiting tiers is the announcement of the draws to
// come: the cards show, but no guest name is loaded or rolled at all.
func TestDrawScreenAnnouncesWaitingWithoutNames(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 1, Position: 1, Status: model.PrizeWaiting}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}
	arrived := time.Now().Truncate(time.Microsecond)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	if err := db.Create(&wang).Error; err != nil {
		t.Fatalf("create checked-in guest: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"即將抽獎", "頭獎：iPhone", "名額 1 名", `class="draw-prize waiting"`, `class="draw-prize-waiting"`, "等待抽獎",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("waiting draw screen missing %q", want)
		}
	}
	// Nothing is being drawn, so the checked-in names stay off the screen
	// entirely — no roll and no pool to roll from.
	for _, notWant := range []string{"抽獎進行中", "王小明", `class="draw-roll"`, `class="draw-guests"`, "目前沒有進行中的抽獎"} {
		if strings.Contains(body, notWant) {
			t.Errorf("waiting draw screen unexpectedly shows %q", notWant)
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
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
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
	srv.ServeHTTP(rec, get(screenPath(foreign.ID), ownerReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("foreign draw screen status = %d, want 404", rec.Code)
	}
}

func TestDrawEventsRequiresSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, screenPath(uuid.New())+"/events", nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("GET draw events anonymous = %d %q, want 303 /login", rec.Code, rec.Header().Get("Location"))
	}
}

func TestDrawEventsOwnershipEnforced(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	_, ownerReq := signIn(t, db, "owner@example.com")
	other, _ := signIn(t, db, "other@example.com")
	foreign := model.Gathering{OwnerID: other.ID, Name: "別人的活動"}
	if err := db.Create(&foreign).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(foreign.ID)+"/events", ownerReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("foreign draw events status = %d, want 404", rec.Code)
	}
}

// newDrawStreamServer builds the handler stack with a short draw refresh so
// stream tests do not wait for the production interval.
func newDrawStreamServer(t *testing.T, db *gorm.DB, refresh time.Duration) *httptest.Server {
	t.Helper()
	render, err := web.NewRenderer()
	if err != nil {
		t.Fatalf("renderer: %v", err)
	}
	h := NewHandler(db, session.New("test-secret"), render)
	h.screenRefresh = refresh
	mux := http.NewServeMux()
	h.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// readDrawEvent reads the next draw event's HTML fragment, skipping the
// retry/keep-alive blocks that carry no data.
func readDrawEvent(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	var data strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read draw event stream: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if data.Len() == 0 {
				continue
			}
			var update struct {
				HTML string `json:"html"`
			}
			if err := json.Unmarshal([]byte(data.String()), &update); err != nil {
				t.Fatalf("decode draw event %q: %v", data.String(), err)
			}
			return update.HTML
		case strings.HasPrefix(line, "data: "):
			data.WriteString(strings.TrimPrefix(line, "data: "))
		}
	}
}

func TestDrawEventsPushStatusChanges(t *testing.T) {
	db := testDB(t)
	srv := newDrawStreamServer(t, db, 20*time.Millisecond)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	drawing := model.Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 1, Status: model.PrizeDrawing}
	pending := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 1, Position: 2, Status: model.PrizePending}
	for _, prize := range []*model.Prize{&drawing, &pending} {
		if err := db.Create(prize).Error; err != nil {
			t.Fatalf("create prize %q: %v", prize.Name, err)
		}
	}
	arrived := time.Now().Truncate(time.Microsecond)
	wang := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	if err := db.Create(&wang).Error; err != nil {
		t.Fatalf("create checked-in guest: %v", err)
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
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("draw events status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("draw events content type = %q, want text/event-stream", ct)
	}
	reader := bufio.NewReader(resp.Body)

	initial := readDrawEvent(t, reader)
	if !strings.Contains(initial, "三獎：保溫杯") || !strings.Contains(initial, "名額 10 名") {
		t.Errorf("initial event missing the drawing tier: %q", initial)
	}
	if !strings.Contains(initial, "王小明") {
		t.Errorf("initial event missing the checked-in guest: %q", initial)
	}
	if strings.Contains(initial, "頭獎：iPhone") {
		t.Errorf("initial event leaked a pending tier: %q", initial)
	}

	// The host finishes this tier and puts the next one on stage. Both
	// updates commit together so the stream never sees a half-switched
	// state.
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&drawing).Update("status", model.PrizeDrawn).Error; err != nil {
			return err
		}
		return tx.Model(&pending).Update("status", model.PrizeDrawing).Error
	})
	if err != nil {
		t.Fatalf("switch drawing tier: %v", err)
	}

	updated := readDrawEvent(t, reader)
	if !strings.Contains(updated, "頭獎：iPhone") || !strings.Contains(updated, "名額 1 名") {
		t.Errorf("updated event missing the new drawing tier: %q", updated)
	}
	if strings.Contains(updated, "三獎：保溫杯") {
		t.Errorf("updated event still shows the drawn tier: %q", updated)
	}

	// A guest checking in at the door joins the pool the cards roll through,
	// so the screen hears about it without a reload.
	lee := model.Guest{GatheringID: g.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB", CheckinAt: &arrived}
	if err := db.Create(&lee).Error; err != nil {
		t.Fatalf("create checked-in guest: %v", err)
	}
	enlarged := readDrawEvent(t, reader)
	if !strings.Contains(enlarged, "王小明") || !strings.Contains(enlarged, "李小美") {
		t.Errorf("event after a check-in missing the guest pool: %q", enlarged)
	}

	// Switching the tier back to waiting turns the screen into an
	// announcement again: the card stays, but the names — roll and pool —
	// disappear since nothing is being drawn.
	if err := db.Model(&pending).Update("status", model.PrizeWaiting).Error; err != nil {
		t.Fatalf("pause drawing tier: %v", err)
	}
	announced := readDrawEvent(t, reader)
	for _, want := range []string{"即將抽獎", "頭獎：iPhone", "等待抽獎", `class="draw-prize-waiting"`} {
		if !strings.Contains(announced, want) {
			t.Errorf("waiting event missing %q: %q", want, announced)
		}
	}
	for _, notWant := range []string{"王小明", "李小美", `class="draw-roll"`, `class="draw-guests"`} {
		if strings.Contains(announced, notWant) {
			t.Errorf("waiting event unexpectedly shows %q: %q", notWant, announced)
		}
	}

	if err := db.Model(&pending).Update("status", model.PrizeDrawn).Error; err != nil {
		t.Fatalf("finish drawing tier: %v", err)
	}
	empty := readDrawEvent(t, reader)
	if !strings.Contains(empty, "目前沒有進行中的抽獎") {
		t.Errorf("empty event missing the empty message: %q", empty)
	}
}
