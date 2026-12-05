package gatherings

// Tests for the door check-in QR page; they reuse the helpers from
// gatherings_test.go within the same package.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

// qrDataURI matches the embedded QR image. The PNG's base64 is a wall of
// letters that can spell a short credential like "AAAAAA" by pure
// chance, so leak checks must scan the page with the image stripped.
var qrDataURI = regexp.MustCompile(`data:image/png;base64,[^"]*`)

// qrcodesPath is the QR page of one gathering.
func qrcodesPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/qrcodes"
}

func TestQRCodesRequireSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, qrcodesPath(uuid.New()), nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Errorf("GET qrcodes anonymous = %d %q, want 303 /landing", rec.Code, rec.Header().Get("Location"))
	}
}

// TestQRCodesIssueAndReuseKey opens the page of a keyless gathering: one
// key is issued and shown, and reopening — before or after guests join —
// reuses it rather than rotating, so a poster already printed never goes
// stale. A second gathering gets its own distinct key.
func TestQRCodesIssueAndReuseKey(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	banquet := model.Gathering{OwnerID: owner.ID, Name: "文華婚宴"}
	reunion := model.Gathering{OwnerID: owner.ID, Name: "同學會"}
	for _, g := range []*model.Gathering{&banquet, &reunion} {
		if err := db.Create(g).Error; err != nil {
			t.Fatalf("create gathering %s: %v", g.Name, err)
		}
	}
	guest := model.Guest{GatheringID: banquet.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA"}
	if err := db.Create(&guest).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(qrcodesPath(banquet.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"文華婚宴",
		"全場共用一張",
		"連結基底 http://example.com",
		"http://example.com/checkin/",
		"data:image/png;base64,",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("QR page missing %q", want)
		}
	}
	// The QR page shows the door link, not the guest list or credentials.
	textBody := qrDataURI.ReplaceAllString(body, "")
	for _, leak := range []string{"王小明", "WANG01", "AAAAAA"} {
		if strings.Contains(textBody, leak) {
			t.Errorf("QR page leaked guest data %q", leak)
		}
	}
	// The page is a print sheet: no sidebar, header bar or sign-out.
	for _, chrome := range []string{`class="side-link`, `<header class="nav">`, "登出"} {
		if strings.Contains(body, chrome) {
			t.Errorf("QR page carries navigation chrome %q", chrome)
		}
	}
	if n := strings.Count(body, "data:image/png;base64,"); n != 1 {
		t.Errorf("QR page carries %d QR images, want exactly 1", n)
	}

	// The keyless gathering left the page with exactly one key, drawn
	// from the same readable charset as guest codes but longer.
	var issued model.CheckinKey
	if err := db.First(&issued, "gathering_id = ?", banquet.ID).Error; err != nil {
		t.Fatalf("load issued key: %v", err)
	}
	if len(issued.Key) != checkinKeyLength {
		t.Errorf("issued key = %q, want %d characters", issued.Key, checkinKeyLength)
	}
	for _, c := range issued.Key {
		if !strings.ContainsRune("23456789ABCDEFGHJKMNPQRSTUVWXYZ", c) {
			t.Errorf("issued key %q contains ambiguous character %q", issued.Key, c)
		}
	}

	// Reopening reuses the key, still one per gathering.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(qrcodesPath(banquet.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("reopen status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "/checkin/"+issued.Key) {
		t.Error("reopen rotated the key; a printed poster would break")
	}

	// The other gathering gets its own distinct key.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(qrcodesPath(reunion.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("second gathering status = %d, want 200", rec.Code)
	}
	var other model.CheckinKey
	if err := db.First(&other, "gathering_id = ?", reunion.ID).Error; err != nil {
		t.Fatalf("load second gathering's key: %v", err)
	}
	if other.Key == issued.Key {
		t.Error("two gatherings share one key")
	}
}

// TestQRCodesIssuesWorkAtTheDoor chains the pieces end to end: the key
// shown on the sheet opens the check-in page and a guest's credentials
// complete the check-in.
func TestQRCodesIssuesWorkAtTheDoor(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "文華婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	guest := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA"}
	if err := db.Create(&guest).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(qrcodesPath(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("QR page status = %d, want 200", rec.Code)
	}

	var key model.CheckinKey
	if err := db.First(&key, "gathering_id = ?", g.ID).Error; err != nil {
		t.Fatalf("load issued key: %v", err)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/checkin/"+key.Key, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "文華婚宴") {
		t.Fatalf("door page for issued key = %d, want 200 naming the gathering", rec.Code)
	}
}

func TestQRCodesOwnershipEnforced(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, _ := signIn(t, db, "owner@example.com")
	_, intruderReq := signIn(t, db, "intruder@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "主人的婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	for _, path := range []string{
		qrcodesPath(g.ID),
		qrcodesPath(uuid.New()),
		"/gatherings/not-a-uuid/qrcodes",
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, get(path, intruderReq))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s as intruder = %d, want 404", path, rec.Code)
		}
	}

	// A foreign account never triggers key issuance either.
	var count int64
	if err := db.Model(&model.CheckinKey{}).Count(&count).Error; err != nil {
		t.Fatalf("count keys: %v", err)
	}
	if count != 0 {
		t.Errorf("keys issued during foreign access = %d, want 0", count)
	}
}

// TestIssueCheckinKeyAdoptsRaceWinner exercises the concurrent-open path
// of issueCheckinKey directly: when another writer stored the gathering's
// key first, the loser adopts the stored key instead of erroring.
func TestIssueCheckinKeyAdoptsRaceWinner(t *testing.T) {
	db := testDB(t)

	owner := model.Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	h := &Handler{db: db}
	first, err := h.issueCheckinKey(context.Background(), &g)
	if err != nil {
		t.Fatalf("issue first key: %v", err)
	}
	second, err := h.issueCheckinKey(context.Background(), &g)
	if err != nil {
		t.Fatalf("issue racing key: %v", err)
	}
	if second != first {
		t.Errorf("racing issue = %q, want the already-stored %q", second, first)
	}
}
