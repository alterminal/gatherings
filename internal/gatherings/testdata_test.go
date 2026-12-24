package gatherings

// Tests for the 測試數據 page after its migration to the React front end:
// the page route serves the SPA shell, and the generators' create
// endpoints keep answering the browser-side tools.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

// testDataBase is the test-data page path of one gathering — a route the
// React front end owns.
func testDataBase(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/testdata"
}

// The page route answers with the SPA shell for everyone; the React app
// sends anonymous visitors to /landing and scopes the generators to the
// gathering's own API routes.
func TestTestDataPageServesSPA(t *testing.T) {
	srv := newServer(t, testDB(t))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, testDataBase(uuid.New()), nil))
	if rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET testdata = %d, want 200 (built) or 503 (front end not built)", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("GET testdata Content-Type = %q, want text/html", ct)
	}
	if !strings.Contains(rec.Body.String(), "Gatherings") {
		t.Error("GET testdata body does not look like the app shell")
	}
}

// 產生器打的建立端點仍照舊回應 JSON：隨機生成賓客走
// POST /api/gatherings/{id}/guests，隨機生成獎項改走
// POST /api/gatherings/{id}/prizes，順序留空由伺服器接在最後；
// 隨機生成禮物走 POST /api/gatherings/{id}/gifts，禮金與描述擇一。
func TestTestDataGeneratorsPostToCreateEndpoints(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	existing := model.Prize{GatheringID: g.ID, Name: "既有獎", Quantity: 1, Position: 2}
	if err := db.Create(&existing).Error; err != nil {
		t.Fatalf("create existing prize: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postJSON(t, "/api/gatherings/"+g.ID.String()+"/guests", url.Values{"name": {"陳志豪"}}, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("隨機生成賓客狀態 = %d，預期 201", rec.Code)
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, apiPrizesBase(g.ID),
		url.Values{"name": {"頭獎 iPhone 17"}, "quantity": {"2"}}, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("隨機生成獎項狀態 = %d %s，預期 201", rec.Code, rec.Body.String())
	}
	var created apiPrize
	decode(t, rec, &created)
	if created.Position != 3 {
		t.Errorf("隨機生成的獎項順序 = %d，預期 3（接在既有獎項之後）", created.Position)
	}

	// 隨機禮物產生器：禮金走 amount，實物禮物走 description，兩者擇一。
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/api/gatherings/"+g.ID.String()+"/gifts",
		url.Values{"name": {"王小明"}, "amount": {"6000"}}, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("隨機生成禮物（禮金）狀態 = %d %s，預期 201", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/api/gatherings/"+g.ID.String()+"/gifts",
		url.Values{"name": {"陳大同"}, "description": {"花瓶一對"}}, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("隨機生成禮物（實物）狀態 = %d %s，預期 201", rec.Code, rec.Body.String())
	}

	var guests int64
	if err := db.Model(&model.Guest{}).Where("gathering_id = ?", g.ID).Count(&guests).Error; err != nil {
		t.Fatalf("count guests: %v", err)
	}
	if guests != 1 {
		t.Errorf("guests = %d, want 1", guests)
	}
	var prizes int64
	if err := db.Model(&model.Prize{}).Where("gathering_id = ?", g.ID).Count(&prizes).Error; err != nil {
		t.Fatalf("count prizes: %v", err)
	}
	if prizes != 2 {
		t.Errorf("prizes = %d, want 2", prizes)
	}
	var gifts int64
	if err := db.Model(&model.Gift{}).Where("gathering_id = ?", g.ID).Count(&gifts).Error; err != nil {
		t.Fatalf("count gifts: %v", err)
	}
	if gifts != 2 {
		t.Errorf("gifts = %d, want 2（禮金與實物各一筆）", gifts)
	}
}
