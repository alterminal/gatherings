package gatherings

// Tests for the prize import behind the React 匯入獎品 page: the upload
// posts to the JSON API, the template download stays a plain Go file
// response. They reuse the helpers from gatherings_test.go and the
// workbook builders from guests_import_test.go within the same package.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"

	"gatherings/internal/model"
)

// prizeImportHeader is the header row every prize import workbook must
// start with. It leaves out the optional 抽獎方法 column, so the tests
// using it also check that three-column files keep importing.
var prizeImportHeader = []any{"獎品名稱", "名額", "順序"}

// prizeImportBase is the prize import page path of one gathering — a
// route the React front end owns.
func prizeImportBase(gatheringID uuid.UUID) string {
	return prizesBase(gatheringID) + "/import"
}

// apiPrizeImportBase is the prize import's JSON API path.
func apiPrizeImportBase(gatheringID uuid.UUID) string {
	return apiPrizesBase(gatheringID) + "/import"
}

// countGatheringPrizes reports how many prize tiers the gathering has.
func countGatheringPrizes(t *testing.T, db *gorm.DB, g model.Gathering) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&model.Prize{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count prizes: %v", err)
	}
	return count
}

func TestImportPrizes(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	for _, prize := range []model.Prize{
		{GatheringID: g.ID, Name: "既有獎", Quantity: 1, Position: 2},
		{GatheringID: g.ID, Name: "既有頭獎", Quantity: 1, Position: 5},
	} {
		if err := db.Create(&prize).Error; err != nil {
			t.Fatalf("create stored prize %s: %v", prize.Name, err)
		}
	}

	// Row 4 is a spacer: it must be skipped without shifting the rows
	// after it. Blank positions append after the stored maximum (5) in
	// file order; an explicit position wins and pushes later blanks
	// behind it.
	workbook := importWorkbook(t, [][]any{
		prizeImportHeader,
		{"頭獎：iPhone 17", 1, ""}, // row 2 → position 6
		{"三獎：保溫杯", 10, ""},      // row 3 → position 7
		{},                      // spacer
		{"特別獎：禮券", 3, "0"},      // row 5 → position 0
		{"二獎：AirPods", 2, ""},   // row 6 → position 8
	})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, apiPrizeImportBase(g.ID), workbook, "prizes.xlsx", ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var result struct {
		Imported int `json:"imported"`
	}
	decode(t, rec, &result)
	if result.Imported != 4 {
		t.Errorf("imported = %d, want 4", result.Imported)
	}

	var prizes []model.Prize
	if err := db.Where("gathering_id = ?", g.ID).Order("position ASC").Find(&prizes).Error; err != nil {
		t.Fatalf("load prizes: %v", err)
	}
	if len(prizes) != 6 {
		t.Fatalf("stored prizes = %d, want 6 (2 stored + 4 imported)", len(prizes))
	}
	want := map[string]struct{ quantity, position int }{
		"既有獎":          {1, 2},
		"既有頭獎":         {1, 5},
		"頭獎：iPhone 17": {1, 6},
		"三獎：保溫杯":       {10, 7},
		"特別獎：禮券":       {3, 0},
		"二獎：AirPods":   {2, 8},
	}
	for _, prize := range prizes {
		w, ok := want[prize.Name]
		if !ok {
			t.Errorf("unexpected prize %q stored", prize.Name)
			continue
		}
		if prize.Quantity != w.quantity || prize.Position != w.position {
			t.Errorf("prize %q = quantity %d position %d, want %d/%d",
				prize.Name, prize.Quantity, prize.Position, w.quantity, w.position)
		}
	}
}

func TestImportPrizesDrawMethod(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	header := []any{"獎品名稱", "名額", "順序", "抽獎方法"}

	// An unknown method fails its row and imports nothing.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, apiPrizeImportBase(g.ID), importWorkbook(t, [][]any{
		header,
		{"頭獎", 1, "", "普通"},
		{"桌獎", 1, "", "group"}, // row 3: the value, not the label
	}), "prizes.xlsx", ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad method import status = %d, want 422", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "第 3 列：抽獎方法必須是普通或群組。") {
		t.Error("body missing the draw method row error")
	}
	if count := countGatheringPrizes(t, db, g); count != 0 {
		t.Fatalf("prizes stored after failed import = %d, want 0", count)
	}

	// The labels map to their methods; a blank cell is 普通.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, apiPrizeImportBase(g.ID), importWorkbook(t, [][]any{
		header,
		{"頭獎", 1, "", "普通"},
		{"桌獎", 1, "", "群組"},
		{"安慰獎", 5, "", ""},
	}), "prizes.xlsx", ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var prizes []model.Prize
	if err := db.Where("gathering_id = ?", g.ID).Find(&prizes).Error; err != nil {
		t.Fatalf("load prizes: %v", err)
	}
	want := map[string]model.PrizeDrawMethod{
		"頭獎":  model.PrizeDrawNormal,
		"桌獎":  model.PrizeDrawGroup,
		"安慰獎": model.PrizeDrawNormal,
	}
	if len(prizes) != len(want) {
		t.Fatalf("stored prizes = %d, want %d", len(prizes), len(want))
	}
	for _, prize := range prizes {
		if prize.DrawMethod != want[prize.Name] {
			t.Errorf("prize %q DrawMethod = %q, want %q", prize.Name, prize.DrawMethod, want[prize.Name])
		}
	}
}

func TestImportPrizesAtomicOnRowErrors(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	workbook := importWorkbook(t, [][]any{
		prizeImportHeader,
		{"頭獎：iPhone 17", 1, ""}, // row 2: valid
		{"", 5, ""},             // row 3: name missing but quantity present, so not a spacer
		{"無名額獎", "", ""},        // row 4: quantity missing
		{"零名額獎", 0, ""},         // row 5: quantity below one
		{"爆量獎", 10000, ""},      // row 6: quantity over the cap
		{"負順序獎", 1, "-1"},       // row 7: negative position
		{"文字名額獎", "很多", ""},     // row 8: non-numeric quantity
	})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, apiPrizeImportBase(g.ID), workbook, "prizes.xlsx", ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("import status = %d, want 422", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"第 3 列：請輸入獎品名稱。",
		"第 4 列：請輸入名額。",
		"第 5 列：名額必須是 1 以上的整數。",
		"第 6 列：名額不得超過 9999。",
		"第 7 列：順序必須是 0 以上的整數。",
		"第 8 列：名額必須是 1 以上的整數。",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing row error %q", want)
		}
	}
	if count := countGatheringPrizes(t, db, g); count != 0 {
		t.Errorf("prizes stored after failed import = %d, want 0", count)
	}
}

func TestImportPrizesFileProblems(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	cases := []struct {
		name  string
		build func() *http.Request
		error string // expected message snippet
	}{
		{
			name: "wrong header",
			build: func() *http.Request {
				return postImport(t, apiPrizeImportBase(g.ID), importWorkbook(t, [][]any{{"Name", "Quantity", "Position"}, {"獎", 1, ""}}), "prizes.xlsx", ownerReq)
			},
			error: "第一列欄位須為「獎品名稱、名額、順序」",
		},
		{
			name: "header only",
			build: func() *http.Request {
				return postImport(t, apiPrizeImportBase(g.ID), importWorkbook(t, [][]any{prizeImportHeader}), "prizes.xlsx", ownerReq)
			},
			error: "檔案中沒有可匯入的獎品",
		},
		{
			name:  "no file field",
			build: func() *http.Request { return post(t, apiPrizeImportBase(g.ID), nil, ownerReq) },
			error: "請選擇要上傳的 Excel 檔案",
		},
		{
			name: "wrong extension",
			build: func() *http.Request {
				return postImport(t, apiPrizeImportBase(g.ID), []byte("irrelevant"), "prizes.csv", ownerReq)
			},
			error: "請上傳 .xlsx 格式",
		},
		{
			name: "not a workbook",
			build: func() *http.Request {
				return postImport(t, apiPrizeImportBase(g.ID), []byte("this is not a zip archive"), "prizes.xlsx", ownerReq)
			},
			error: "無法解析 Excel 檔案",
		},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, tc.build())
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422", tc.name, rec.Code)
		}
		if body := rec.Body.String(); !strings.Contains(body, tc.error) {
			t.Errorf("%s: body missing error %q", tc.name, tc.error)
		}
	}
	if count := countGatheringPrizes(t, db, g); count != 0 {
		t.Errorf("prizes stored after file problems = %d, want 0", count)
	}
}

func TestImportPrizesRowLimit(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rows := [][]any{prizeImportHeader}
	for i := 0; i < maxImportRows+1; i++ {
		rows = append(rows, []any{fmt.Sprintf("獎項%d", i+1), 1, ""})
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, apiPrizeImportBase(g.ID), importWorkbook(t, rows), "prizes.xlsx", ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("import status = %d, want 422", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "單次最多匯入 1000 個獎項") {
		t.Error("body missing the row-limit message")
	}
	if count := countGatheringPrizes(t, db, g); count != 0 {
		t.Errorf("prizes stored after over-limit import = %d, want 0", count)
	}
}

func TestImportPrizesCapsListedRowErrors(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rows := [][]any{prizeImportHeader}
	for i := 0; i < maxImportRowErrors+2; i++ {
		// Every data row carries a quantity but misses its name, so none
		// is a spacer and each collects one message.
		rows = append(rows, []any{"", i + 1, ""})
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, apiPrizeImportBase(g.ID), importWorkbook(t, rows), "prizes.xlsx", ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("import status = %d, want 422", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "…以及其他 2 個問題") {
		t.Error("body missing the overflow count of row errors")
	}
}

func TestImportPrizesAccessControl(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, _ := signIn(t, db, "owner@example.com")
	_, intruderReq := signIn(t, db, "intruder@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "主人的尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// Anonymous visitors get a 401 from the API; the template download
	// still redirects them to the landing page.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, apiPrizeImportBase(g.ID), importWorkbook(t, [][]any{prizeImportHeader}), "prizes.xlsx", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous import = %d, want 401", rec.Code)
	}
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, get(prizeImportBase(g.ID)+"/template", nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
		t.Errorf("anonymous template = %d %q, want 303 /landing", rec.Code, rec.Header().Get("Location"))
	}

	// A foreign account gets 404s on both routes.
	for _, r := range []*http.Request{
		postImport(t, apiPrizeImportBase(g.ID), importWorkbook(t, [][]any{prizeImportHeader}), "prizes.xlsx", intruderReq),
		get(prizeImportBase(g.ID)+"/template", intruderReq),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%v %s foreign = %d, want 404", r.Method, r.URL.Path, rec.Code)
		}
	}

	// The import page route itself serves the SPA shell for everyone;
	// the React app handles the sign-in redirect.
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, prizeImportBase(g.ID), nil))
	if rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GET import page = %d, want 200 (built) or 503 (front end not built)", rec.Code)
	}
}

func TestPrizeImportTemplateDownload(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(prizeImportBase(g.ID)+"/template", ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("template status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != xlsxContentType {
		t.Errorf("template Content-Type = %q, want %q", got, xlsxContentType)
	}
	if disp := rec.Header().Get("Content-Disposition"); !strings.Contains(disp, "attachment") {
		t.Errorf("template Content-Disposition = %q, want attachment", disp)
	}

	// The template parses back to exactly its header row — an example
	// tier would risk being imported verbatim.
	book, err := excelize.OpenReader(rec.Body)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}
	rows, err := book.GetRows(book.GetSheetList()[0])
	if err != nil {
		t.Fatalf("read template rows: %v", err)
	}
	if len(rows) != 1 || len(rows[0]) < 4 || rows[0][0] != "獎品名稱" || rows[0][1] != "名額" || rows[0][2] != "順序" || rows[0][3] != "抽獎方法" {
		t.Errorf("template rows = %v, want the single header row", rows)
	}
}
