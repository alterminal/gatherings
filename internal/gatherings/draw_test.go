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

func TestDrawPoolIgnoresPersonCount(t *testing.T) {
	db := testDB(t)
	owner, _ := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	family := model.Guest{GatheringID: g.ID, Name: "家庭", Account: "FAMILY", Password: "FAMILY", PersonCount: 5, CheckinAt: &now}
	solo := model.Guest{GatheringID: g.ID, Name: "單人", Account: "SOLO", Password: "SOLO", CheckinAt: &now}
	absent := model.Guest{GatheringID: g.ID, Name: "未簽到", Account: "ABSENT", Password: "ABSENT", PersonCount: 10}
	for _, guest := range []*model.Guest{&family, &solo, &absent} {
		if err := db.Create(guest).Error; err != nil {
			t.Fatal(err)
		}
	}
	pool, err := drawPool(db, g.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pool) != 2 {
		t.Fatalf("抽獎池筆數 = %d，預期 2", len(pool))
	}
	seen := make(map[uuid.UUID]int)
	for _, guest := range pool {
		seen[guest.ID]++
	}
	if seen[family.ID] != 1 || seen[solo.ID] != 1 || seen[absent.ID] != 0 {
		t.Error("人數改變抽獎池權重或簽到資格")
	}
	prize := model.Prize{GatheringID: g.ID, Name: "頭獎", Quantity: 1}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Winner{GatheringID: g.ID, PrizeID: prize.ID, GuestID: &family.ID, GuestName: family.Name}).Error; err != nil {
		t.Fatal(err)
	}
	pool, err = drawPool(db, g.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pool) != 1 || pool[0].ID != solo.ID {
		t.Error("多人賓客中獎後未以整筆賓客排除")
	}
}

func TestDrawScreenRequiresSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, screenPath(uuid.New()), nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Errorf("GET draw anonymous = %d %q, want 303 /landing", rec.Code, rec.Header().Get("Location"))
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

// The host's chosen 大屏文字顏色 travels to the screen as the --draw-text
// variable its large type reads; a gathering without one keeps the default
// palette.
func TestDrawScreenUsesTextColor(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	// The stylesheet always mentions the variable; only the inline style
	// on .draw-screen sets it.
	if strings.Contains(rec.Body.String(), `style="--draw-text`) {
		t.Error("draw screen set a text colour the gathering never chose")
	}

	g.TextColor = "#ffcc00"
	if err := db.Save(&g).Error; err != nil {
		t.Fatalf("store text colour: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	if want := `style="--draw-text: #ffcc00"`; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("draw screen missing %q", want)
	}
}

func TestDrawScreenShowsTiersBeingDrawn(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	other, _ := signIn(t, db, "other@example.com")

	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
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
		"抽獎進行中",
		"三獎：保溫杯", "名額 10 名", "加碼獎：耳機", "名額 2 名",
		// The checked-in guest is the pool the drawing cards roll through.
		"王小明", `class="draw-roll"`, `class="draw-guests"`,
		// Check-in bubbles pop up in the screen's corner on arrivals.
		`id="screen-bubbles"`, `class="draw-bubbles"`, "showBubble",
		`data-events-url="` + screenPath(g.ID) + `/events"`, "EventSource",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("draw screen missing %q", want)
		}
	}
	// Every tier being drawn rolls a guest name of its own.
	if got := strings.Count(body, `class="draw-roll"`); got != 2 {
		t.Errorf("draw screen has %d rolling names, want 2 (one per drawing tier)", got)
	}
	// A tier that is only 等待抽獎 stays off the screen entirely, as does
	// every other status and the gathering's name: only what is being drawn
	// right now shows.
	for _, notWant := range []string{
		"年終尾牙",
		"未登場的頭獎", "等待抽獎的二獎", "名額 3 名", "已抽完的獎", "別場進行中的獎",
		"即將抽獎", "等待抽獎", `class="draw-prize waiting"`, `class="draw-prize-waiting"`,
		"李小美", "外人的賓客",
	} {
		if strings.Contains(body, notWant) {
			t.Errorf("draw screen unexpectedly shows %q", notWant)
		}
	}
	first := strings.Index(body, "三獎：保溫杯")
	second := strings.Index(body, "加碼獎：耳機")
	if first < 0 || second < 0 || first > second {
		t.Errorf("draw prizes out of order (三獎 index %d, 加碼 index %d)", first, second)
	}
	// The screen is projected, so it must not offer navigation or controls.
	for _, notWant := range []string{`<aside class="sidebar">`, `<header class="nav">`, `class="side-link`, "登出", "<form", "<button", "<a "} {
		if strings.Contains(body, notWant) {
			t.Errorf("draw screen unexpectedly contains %q", notWant)
		}
	}
}

// The screen only carries the tiers the host has switched to 正在抽獎, and
// only while the gathering itself is 抽獎中: a tier that is merely waiting —
// or still pending, or already drawn — puts nothing on the projector, not
// even the prize's name, so the audience never sees a prize before it is
// drawn.
func TestDrawScreenBlankUnlessATierIsDrawing(t *testing.T) {
	for _, status := range []model.PrizeStatus{model.PrizePending, model.PrizeWaiting, model.PrizeDrawn} {
		t.Run(string(status), func(t *testing.T) {
			db := testDB(t)
			srv := newServer(t, db)

			owner, ownerReq := signIn(t, db, "owner@example.com")
			g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
			if err := db.Create(&g).Error; err != nil {
				t.Fatalf("create gathering: %v", err)
			}
			prize := model.Prize{GatheringID: g.ID, Name: "頭獎：iPhone", Quantity: 1, Position: 1, Status: status}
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
			// The page itself stays — the wrapper and the stream the live
			// block arrives on — but the live block has nothing to show, and
			// not even the gathering's name is on screen.
			for _, want := range []string{`class="draw-screen"`, `data-events-url="` + screenPath(g.ID) + `/events"`} {
				if !strings.Contains(body, want) {
					t.Errorf("%s screen missing %q", status, want)
				}
			}
			for _, notWant := range []string{
				"年終尾牙",
				"頭獎：iPhone", "名額 1 名", "抽獎進行中", "即將抽獎", "等待抽獎",
				"王小明", `class="draw-prize"`, `class="draw-roll"`, `class="draw-guests"`,
				"目前沒有進行中的抽獎",
			} {
				if strings.Contains(body, notWant) {
					t.Errorf("%s screen unexpectedly shows %q", status, notWant)
				}
			}
		})
	}
}

// The draw goes on stage only while the gathering itself is 抽獎中: with the
// event merely 未開始、已開始 or 已結束 a tier left 正在抽獎 still stays off the
// projector, so the hall never sees the draw before the lottery starts or
// after it is called off. Switching the gathering to 抽獎中 is what puts the
// draw elements on the screen.
func TestDrawScreenOnlyDuringDrawingPhase(t *testing.T) {
	for _, phase := range []model.GatheringStatus{model.GatheringNotStarted, model.GatheringStarted, model.GatheringEnded} {
		t.Run(string(phase), func(t *testing.T) {
			db := testDB(t)
			srv := newServer(t, db)

			owner, ownerReq := signIn(t, db, "owner@example.com")
			g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: phase}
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
				t.Fatalf("create checked-in guest: %v", err)
			}

			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
			if rec.Code != http.StatusOK {
				t.Fatalf("%s screen status = %d, want 200", phase, rec.Code)
			}
			body := rec.Body.String()
			// The page and its stream stay; the draw elements do not.
			for _, want := range []string{`class="draw-screen"`, `data-events-url="` + screenPath(g.ID) + `/events"`} {
				if !strings.Contains(body, want) {
					t.Errorf("%s screen missing %q", phase, want)
				}
			}
			for _, notWant := range []string{
				"抽獎進行中", "頭獎：iPhone", "名額 1 名", "王小明",
				`class="draw-prize"`, `class="draw-roll"`, `class="draw-guests"`,
			} {
				if strings.Contains(body, notWant) {
					t.Errorf("%s screen unexpectedly shows %q", phase, notWant)
				}
			}

			// The host moves the event into its 抽獎中 phase: the tier that
			// was left 正在抽獎 now shows, on the next load of the screen.
			if err := db.Model(&g).Update("status", model.GatheringDrawing).Error; err != nil {
				t.Fatalf("switch gathering to drawing: %v", err)
			}
			rec = httptest.NewRecorder()
			srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
			if rec.Code != http.StatusOK {
				t.Fatalf("drawing screen status = %d, want 200", rec.Code)
			}
			body = rec.Body.String()
			for _, want := range []string{"抽獎進行中", "頭獎：iPhone", "名額 1 名", "王小明", `class="draw-prize"`} {
				if !strings.Contains(body, want) {
					t.Errorf("drawing screen missing %q", want)
				}
			}
		})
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
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Errorf("GET draw events anonymous = %d %q, want 303 /landing", rec.Code, rec.Header().Get("Location"))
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
// check-in announcements and the retry/keep-alive blocks that carry no
// draw payload.
func readDrawEvent(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	event := ""
	var data strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read draw event stream: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if event == "draw" && data.Len() > 0 {
				var update struct {
					HTML string `json:"html"`
				}
				if err := json.Unmarshal([]byte(data.String()), &update); err != nil {
					t.Fatalf("decode draw event %q: %v", data.String(), err)
				}
				return update.HTML
			}
			event = ""
			data.Reset()
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data.WriteString(strings.TrimPrefix(line, "data: "))
		}
	}
}

// readCheckinEvent reads the next check-in announcement's guest name,
// skipping the draw events and keep-alive blocks in between.
func readCheckinEvent(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	event := ""
	var data strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read check-in event stream: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if event == "checkin" && data.Len() > 0 {
				var arrival struct {
					Name string `json:"name"`
				}
				if err := json.Unmarshal([]byte(data.String()), &arrival); err != nil {
					t.Fatalf("decode check-in event %q: %v", data.String(), err)
				}
				return arrival.Name
			}
			event = ""
			data.Reset()
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data.WriteString(strings.TrimPrefix(line, "data: "))
		}
	}
}

func TestDrawEventsPushStatusChanges(t *testing.T) {
	db := testDB(t)
	srv := newDrawStreamServer(t, db, 20*time.Millisecond)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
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

	// The gathering's phase gates the whole draw: moving the event out of
	// 抽獎中 clears the stage without touching the tier, and moving it back
	// brings the same tier — still 正在抽獎 — back on screen. The projector
	// follows both by itself.
	if err := db.Model(&g).Update("status", model.GatheringStarted).Error; err != nil {
		t.Fatalf("end the drawing phase: %v", err)
	}
	paused := readDrawEvent(t, reader)
	for _, notWant := range []string{
		"頭獎：iPhone", "名額 1 名", "抽獎進行中", "王小明", "李小美",
		`class="draw-prize"`, `class="draw-roll"`, `class="draw-guests"`,
	} {
		if strings.Contains(paused, notWant) {
			t.Errorf("event after leaving the drawing phase unexpectedly shows %q: %q", notWant, paused)
		}
	}
	if err := db.Model(&g).Update("status", model.GatheringDrawing).Error; err != nil {
		t.Fatalf("return to the drawing phase: %v", err)
	}
	resumed := readDrawEvent(t, reader)
	for _, want := range []string{"頭獎：iPhone", "名額 1 名", "抽獎進行中", "王小明", "李小美"} {
		if !strings.Contains(resumed, want) {
			t.Errorf("event after returning to the drawing phase missing %q: %q", want, resumed)
		}
	}

	// Switching the tier back to waiting takes it off the stage: the live
	// block empties out — no card, no prize name, no names — and the
	// projector goes back to just its backdrop.
	if err := db.Model(&pending).Update("status", model.PrizeWaiting).Error; err != nil {
		t.Fatalf("pause drawing tier: %v", err)
	}
	cleared := readDrawEvent(t, reader)
	for _, notWant := range []string{
		"頭獎：iPhone", "名額 1 名", "抽獎進行中", "等待抽獎",
		"王小明", "李小美", `class="draw-prize"`, `class="draw-roll"`, `class="draw-guests"`,
	} {
		if strings.Contains(cleared, notWant) {
			t.Errorf("event after the draw stopped unexpectedly shows %q: %q", notWant, cleared)
		}
	}
}

// Each guest who checks in at the door is announced by name, the bubble the
// screen pops up and fades on its own. Whoever was already in when the
// screen opened stays quiet — the projector must not replay the backlog —
// and a check-in the host undid is announced again on the next arrival.
func TestDrawEventsAnnounceCheckins(t *testing.T) {
	db := testDB(t)
	srv := newDrawStreamServer(t, db, 20*time.Millisecond)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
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
	reader := bufio.NewReader(resp.Body)

	// 王小明 was already in when the screen went up, so the stream must
	// not announce them: the first bubble is the next guest's. Nothing is
	// on stage here, so the live block stays empty and the stream carries
	// no draw event at all.
	lee := model.Guest{GatheringID: g.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB", CheckinAt: &arrived}
	if err := db.Create(&lee).Error; err != nil {
		t.Fatalf("create checked-in guest: %v", err)
	}
	if got := readCheckinEvent(t, reader); got != "李小美" {
		t.Errorf("check-in announcement = %q, want 李小美", got)
	}

	// Undoing the check-in drops the guest from the announced set, so
	// checking them in again bubbles again.
	if err := db.Model(&lee).Update("checkin_at", nil).Error; err != nil {
		t.Fatalf("undo check-in: %v", err)
	}
	// Give the stream a tick to see the guest leave before they return.
	time.Sleep(100 * time.Millisecond)
	again := time.Now().Truncate(time.Microsecond)
	if err := db.Model(&lee).Update("checkin_at", again).Error; err != nil {
		t.Fatalf("re-check-in: %v", err)
	}
	if got := readCheckinEvent(t, reader); got != "李小美" {
		t.Errorf("re-check-in announcement = %q, want 李小美", got)
	}
}

// The 中獎煙花大小 travels to the screen as the spread multiplier the
// reveal reads from its fireworks canvas; a gathering that never chose one
// keeps the default size.
func TestDrawScreenUsesFireworksScale(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringDrawing}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	for _, want := range []string{`data-fireworks-scale="1"`, `data-fireworks-sparks="48"`, `data-fireworks-spark-scale="1"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("draw screen missing %q", want)
		}
	}

	g.FireworksScale = 1.7
	g.FireworksSparks = 120
	g.FireworksSparkScale = 2.4
	if err := db.Save(&g).Error; err != nil {
		t.Fatalf("store fireworks scale: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	for _, want := range []string{`data-fireworks-scale="1.7"`, `data-fireworks-sparks="120"`, `data-fireworks-spark-scale="2.4"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("draw screen missing %q", want)
		}
	}
}

// 大屏簽到 QR 碼：主辦方開啟後，門口那張全場共用的簽到 QR 也會出現在
// 投影幕角落，讓晚到的賓客對著大屏掃碼。它跟門口海報是同一條連結（同
// 一把金鑰），而且屬於背景的一部分——活動不在抽獎中時仍留在幕上，因為
// 賓客是進場時掃碼，不是抽獎時。
func TestDrawScreenShowsCheckinQRCode(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", Status: model.GatheringNotStarted}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// Switched off: no QR card, and no door key is minted behind the
	// host's back just because the projector is open.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `class="draw-qr"`) {
		t.Error("draw screen shows a 大屏簽到 QR the host never switched on")
	}
	var keys int64
	if err := db.Model(&model.CheckinKey{}).Count(&keys).Error; err != nil {
		t.Fatalf("count check-in keys: %v", err)
	}
	if keys != 0 {
		t.Errorf("check-in keys issued while the QR is off = %d, want 0", keys)
	}

	if err := db.Model(&g).Update("screen_qr_code", true).Error; err != nil {
		t.Fatalf("switch the QR on: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`class="draw-qr"`, "data:image/png;base64,", "掃碼簽到"} {
		if !strings.Contains(body, want) {
			t.Errorf("draw screen missing %q", want)
		}
	}
	if n := strings.Count(body, "data:image/png;base64,"); n != 1 {
		t.Errorf("draw screen carries %d QR images, want exactly 1", n)
	}
	// The QR encodes the gathering's own door link — the same key the
	// printed poster page shows.
	var key model.CheckinKey
	if err := db.First(&key, "gathering_id = ?", g.ID).Error; err != nil {
		t.Fatalf("load issued key: %v", err)
	}
	if len(key.Key) != checkinKeyLength {
		t.Errorf("issued key = %q, want %d characters", key.Key, checkinKeyLength)
	}
	if want := `data-checkin-url="http://example.com/checkin/` + key.Key + `"`; !strings.Contains(body, want) {
		t.Errorf("draw screen QR missing %q", want)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(qrcodesPath(g.ID), ownerReq))
	if !strings.Contains(rec.Body.String(), "/checkin/"+key.Key) {
		t.Error("the poster page rotated the key the 大屏 QR already carries")
	}

	// Switched off again: the corner empties with the next load.
	if err := db.Model(&g).Update("screen_qr_code", false).Error; err != nil {
		t.Fatalf("switch the QR off: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(screenPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("draw screen status = %d, want 200", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `class="draw-qr"`) {
		t.Error("draw screen still shows the QR after the host switched it off")
	}
}

// 大屏簽到 QR 碼 跟獎項狀態一樣走 SSE：投影幕開著時勾選或取消，數秒內
// 幕上角落跟著出現或消失，不必重新載入。
func TestDrawEventsPushScreenQRCodeToggle(t *testing.T) {
	db := testDB(t)
	srv := newDrawStreamServer(t, db, 20*time.Millisecond)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙", ScreenQRCode: true}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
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
	reader := bufio.NewReader(resp.Body)

	shown := readDrawEvent(t, reader)
	for _, want := range []string{`class="draw-qr"`, "data:image/png;base64,", "掃碼簽到"} {
		if !strings.Contains(shown, want) {
			t.Errorf("first push missing %q: %q", want, shown)
		}
	}

	if err := db.Model(&g).Update("screen_qr_code", false).Error; err != nil {
		t.Fatalf("switch the QR off: %v", err)
	}
	hidden := readDrawEvent(t, reader)
	if strings.Contains(hidden, `class="draw-qr"`) || strings.Contains(hidden, "data:image/png;base64,") {
		t.Errorf("push after switching the QR off still carries it: %q", hidden)
	}

	if err := db.Model(&g).Update("screen_qr_code", true).Error; err != nil {
		t.Fatalf("switch the QR back on: %v", err)
	}
	back := readDrawEvent(t, reader)
	if !strings.Contains(back, `class="draw-qr"`) {
		t.Errorf("push after switching the QR back on missing it: %q", back)
	}
}
