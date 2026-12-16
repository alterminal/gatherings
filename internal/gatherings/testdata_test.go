package gatherings

// Tests for the 測試數據 page, the one place holding the tools that generate
// demo data for a gathering.

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

// testDataBase is the test-data page path of one gathering.
func testDataBase(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/testdata"
}

func TestTestDataRequiresSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))
	path := testDataBase(uuid.New())

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Errorf("GET %s anonymous = %d %q, want 303 /landing", path, rec.Code, rec.Header().Get("Location"))
	}
}

// The page lists both generators — random guests and random prize tiers —
// pointing at the gathering's own create endpoints, and highlights its own
// sidebar link. Another account's gathering is not reachable.
func TestTestDataPageRendersGenerators(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	other, otherReq := signIn(t, db, "other@example.com")

	banquet := model.Gathering{OwnerID: owner.ID, Name: "主人的婚宴"}
	foreign := model.Gathering{OwnerID: other.ID, Name: "別人的活動"}
	for _, g := range []*model.Gathering{&banquet, &foreign} {
		if err := db.Create(g).Error; err != nil {
			t.Fatalf("create gathering %s: %v", g.Name, err)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(testDataBase(banquet.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"測試數據", "主人的婚宴",
		"隨機賓客", "data-random-guests", `data-action="/api/gatherings/` + banquet.ID.String() + `/guests"`, "位賓客",
		"隨機獎項", "data-random-prizes", `data-action="/gatherings/` + banquet.ID.String() + `/prizes"`, "個獎項",
		`class="side-link active" href="/gatherings/` + banquet.ID.String() + `/testdata"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("test-data page missing %q", want)
		}
	}
	if strings.Contains(body, "別人的活動") {
		t.Error("test-data page leaked another gathering's name")
	}

	// Another account cannot open it: the page answers 404 like the other
	// gathering-scoped pages.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(testDataBase(foreign.ID), ownerReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("foreign gathering status = %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(testDataBase(banquet.ID), otherReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("other account status = %d, want 404", rec.Code)
	}
}

// The generators moved off the guest and prize lists: those pages no longer
// render the random-data bars, so the test-data page is their only home.
func TestRandomGeneratorsOnlyOnTestDataPage(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	cases := []struct {
		path    string
		notWant []string
	}{
		{guestsBase(g.ID), []string{"data-random-guests", "隨機生成"}},
		{"/gatherings/" + g.ID.String() + "/prizes", []string{"data-random-prizes", "隨機生成"}},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, get(tc.path, ownerReq))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", tc.path, rec.Code)
		}
		for _, notWant := range tc.notWant {
			if strings.Contains(rec.Body.String(), notWant) {
				t.Errorf("GET %s 不應再包含 %q", tc.path, notWant)
			}
		}
	}

	// The sidebar on a gathering page links to the test-data page.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get("/gatherings/"+g.ID.String()+"/prizes", ownerReq))
	if !strings.Contains(rec.Body.String(), `href="`+testDataBase(g.ID)+`"`) {
		t.Error("gathering sidebar missing the 測試數據 link")
	}
}

// 產生器打的建立端點仍照舊回應 JSON：隨機生成賓客走的
// POST /api/gatherings/{id}/guests 回 201，隨機生成獎項走的
// POST /gatherings/{id}/prizes 仍從測試數據頁呼叫。
func TestTestDataGeneratorsPostToCreateEndpoints(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "年終尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postJSON(t, "/api/gatherings/"+g.ID.String()+"/guests", url.Values{"name": {"陳志豪"}}, ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("隨機生成賓客狀態 = %d，預期 201", rec.Code)
	}
	callPageAPI(t, srv, postJSON(t, "/gatherings/"+g.ID.String()+"/prizes",
		url.Values{"name": {"頭獎 iPhone 17"}, "quantity": {"2"}}, ownerReq))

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
	if prizes != 1 {
		t.Errorf("prizes = %d, want 1", prizes)
	}
}
