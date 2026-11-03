package gatherings

// Tests for the guest list import page; they reuse the helpers from
// gatherings_test.go within the same package.

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"

	"gatherings/internal/model"
)

// importWorkbook builds an in-memory .xlsx whose first sheet carries
// rows, header included, the way a host-maintained list looks.
func importWorkbook(t *testing.T, rows [][]any) []byte {
	t.Helper()
	book := excelize.NewFile()
	sheet := book.GetSheetName(0)
	for i, row := range rows {
		cell, err := excelize.CoordinatesToCellName(1, i+1)
		if err != nil {
			t.Fatalf("cell name of row %d: %v", i+1, err)
		}
		if err := book.SetSheetRow(sheet, cell, &row); err != nil {
			t.Fatalf("set row %d: %v", i+1, err)
		}
	}
	buf, err := book.WriteToBuffer()
	if err != nil {
		t.Fatalf("write workbook: %v", err)
	}
	return buf.Bytes()
}

// importHeader is the header row every import workbook must start with.
var importHeader = []any{"姓名", "帳號", "密碼", "桌次"}

// postImport builds a multipart POST of workbook to the import path with
// the session cookie from base. filename defaults to guests.xlsx.
func postImport(t *testing.T, path string, workbook []byte, filename string, base *http.Request) *http.Request {
	t.Helper()
	if filename == "" {
		filename = "guests.xlsx"
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(workbook); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	r := httptest.NewRequest(http.MethodPost, path, &body)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	if base != nil {
		r.Header.Set("Cookie", base.Header.Get("Cookie"))
	}
	return r
}

// importBase is the import path of one gathering.
func importBase(gatheringID uuid.UUID) string {
	return guestsBase(gatheringID) + "/import"
}

// countGatheringGuests reports how many guests the gathering has.
func countGatheringGuests(t *testing.T, db *gorm.DB, g model.Gathering) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&model.Guest{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count guests: %v", err)
	}
	return count
}

func TestImportGuests(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// Row 3 is a spacer: it must be skipped without shifting the rows
	// after it, and blank credentials must come back generated.
	workbook := importWorkbook(t, [][]any{
		importHeader,
		{"王小明", "WANG01", "AAAAAA"},
		{},
		{"李小美", "", ""},
		{"陳大同", "CHEN99", ""},
	})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, importBase(g.ID), workbook, "", ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != guestsBase(g.ID) {
		t.Fatalf("import status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), guestsBase(g.ID))
	}

	var guests []model.Guest
	if err := db.Where("gathering_id = ?", g.ID).Find(&guests).Error; err != nil {
		t.Fatalf("load guests: %v", err)
	}
	if len(guests) != 3 {
		t.Fatalf("imported guests = %d, want 3", len(guests))
	}
	byName := make(map[string]model.Guest, len(guests))
	for _, guest := range guests {
		byName[guest.Name] = guest
	}
	for field, value := range map[string]string{"account": byName["李小美"].Account, "password": byName["李小美"].Password} {
		if len(value) != 6 {
			t.Errorf("generated %s = %q, want 6 characters", field, value)
		}
		for _, c := range value {
			if !strings.ContainsRune(guestCodeCharset, c) {
				t.Errorf("generated %s %q contains ambiguous character %q", field, value, c)
			}
		}
	}
	if byName["陳大同"].Account != "CHEN99" {
		t.Errorf("host account = %q, want CHEN99", byName["陳大同"].Account)
	}
	if len(byName["陳大同"].Password) != 6 {
		t.Errorf("generated password for 陳大同 = %q, want 6 characters", byName["陳大同"].Password)
	}

	// The credentials are unique within the gathering: three guests, six
	// distinct codes.
	seen := map[string]bool{}
	for _, guest := range guests {
		if seen[guest.Account] {
			t.Errorf("duplicate account %q after import", guest.Account)
		}
		seen[guest.Account] = true
		if seen[guest.Password] {
			t.Errorf("duplicate password %q after import", guest.Password)
		}
		seen[guest.Password] = true
	}
}

func TestImportGuestsAtomicOnRowErrors(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	workbook := importWorkbook(t, [][]any{
		importHeader,
		{"王小明", "WANG01", "AAAAAA"},
		{"", "ORPHAN", ""},    // row 3: name missing but account present, so not a spacer
		{"李小美", "WANG01", ""}, // row 4: repeats row 2's account
	})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, importBase(g.ID), workbook, "", ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("import status = %d, want 422", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"第 3 列：請輸入賓客姓名。",
		"第 4 列：帳號與第 2 列重複",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing row error %q", want)
		}
	}
	if count := countGatheringGuests(t, db, g); count != 0 {
		t.Errorf("guests stored after failed import = %d, want 0", count)
	}
}

func TestImportGuestsRejectsTakenCredentials(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	stored := model.Guest{GatheringID: g.ID, Name: "既有賓客", Account: "TAKEN", Password: "SECRE7"}
	if err := db.Create(&stored).Error; err != nil {
		t.Fatalf("create stored guest: %v", err)
	}

	workbook := importWorkbook(t, [][]any{
		importHeader,
		{"王小明", "TAKEN", ""},
		{"李小美", "", "SECRE7"},
	})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, importBase(g.ID), workbook, "", ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("import status = %d, want 422", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"第 2 列：此帳號已經被這場活動的其他賓客使用",
		"第 3 列：此密碼已經被這場活動的其他賓客使用",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing row error %q", want)
		}
	}
	if count := countGatheringGuests(t, db, g); count != 1 {
		t.Errorf("guests after rejected import = %d, want the 1 stored", count)
	}
}

func TestImportGuestsFileProblems(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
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
				return postImport(t, importBase(g.ID), importWorkbook(t, [][]any{{"Name", "Account", "Password"}, {"王小明", "", ""}}), "", ownerReq)
			},
			error: "第一列欄位須為「姓名、帳號、密碼、桌次」",
		},
		{
			name: "header only",
			build: func() *http.Request {
				return postImport(t, importBase(g.ID), importWorkbook(t, [][]any{importHeader}), "", ownerReq)
			},
			error: "檔案中沒有可匯入的賓客",
		},
		{
			name:  "no file field",
			build: func() *http.Request { return post(t, importBase(g.ID), nil, ownerReq) },
			error: "請選擇要上傳的 Excel 檔案",
		},
		{
			name: "wrong extension",
			build: func() *http.Request {
				return postImport(t, importBase(g.ID), []byte("irrelevant"), "list.csv", ownerReq)
			},
			error: "請上傳 .xlsx 格式",
		},
		{
			name: "not a workbook",
			build: func() *http.Request {
				return postImport(t, importBase(g.ID), []byte("this is not a zip archive"), "", ownerReq)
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
	if count := countGatheringGuests(t, db, g); count != 0 {
		t.Errorf("guests stored after file problems = %d, want 0", count)
	}
}

func TestImportGuestsRowLimit(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rows := [][]any{importHeader}
	for i := 0; i < maxImportRows+1; i++ {
		rows = append(rows, []any{fmt.Sprintf("賓客%d", i+1), "", ""})
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, importBase(g.ID), importWorkbook(t, rows), "", ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("import status = %d, want 422", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "單次最多匯入 1000 位賓客") {
		t.Error("body missing the row-limit message")
	}
	if count := countGatheringGuests(t, db, g); count != 0 {
		t.Errorf("guests stored after over-limit import = %d, want 0", count)
	}
}

func TestImportGuestsCapsListedRowErrors(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	rows := [][]any{importHeader}
	for i := 0; i < maxImportRowErrors+2; i++ {
		// Every data row carries an account but misses its name, so none
		// is a spacer and each collects one message.
		rows = append(rows, []any{"", fmt.Sprintf("A%d", i+1), ""})
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, importBase(g.ID), importWorkbook(t, rows), "", ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("import status = %d, want 422", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "…以及其他 2 個問題") {
		t.Error("body missing the overflow count of row errors")
	}
}

func TestImportGuestsSeatsAtNamedTables(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	head := model.Table{GatheringID: g.ID, Name: "主桌", Seats: 12, Position: 1}
	// Two tables deliberately share a name: the import must seat their
	// guests at the first in seating order, deterministically.
	twinA := model.Table{GatheringID: g.ID, Name: "同名桌", Seats: 8, Position: 2}
	twinB := model.Table{GatheringID: g.ID, Name: "同名桌", Seats: 8, Position: 3}
	for _, tbl := range []*model.Table{&head, &twinA, &twinB} {
		if err := db.Create(tbl).Error; err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	workbook := importWorkbook(t, [][]any{
		importHeader,
		{"王小明", "WANG01", "AAAAAA", "主桌"},
		{"李小美", "", "", ""}, // blank 桌次: stays in the unseated pool
		{"陳大同", "CHEN03", "", "同名桌"},
	})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, importBase(g.ID), workbook, "", ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("import status = %d, want 303", rec.Code)
	}

	var guests []model.Guest
	if err := db.Where("gathering_id = ?", g.ID).Find(&guests).Error; err != nil {
		t.Fatalf("load guests: %v", err)
	}
	byName := make(map[string]model.Guest, len(guests))
	for _, guest := range guests {
		byName[guest.Name] = guest
	}
	for name, want := range map[string]*uuid.UUID{"王小明": &head.ID, "陳大同": &twinA.ID} {
		got := byName[name].TableID
		if got == nil || *got != *want {
			t.Errorf("%s tableID = %v, want %s", name, got, *want)
		}
	}
	if byName["李小美"].TableID != nil {
		t.Errorf("blank 桌次 seated the guest at %v, want unseated", byName["李小美"].TableID)
	}
}

func TestImportGuestsRejectsUnknownTable(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	head := model.Table{GatheringID: g.ID, Name: "主桌", Seats: 12, Position: 1}
	if err := db.Create(&head).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}

	workbook := importWorkbook(t, [][]any{
		importHeader,
		{"王小明", "WANG01", "AAAAAA", "主桌"},
		{"李小美", "LEE02", "BBBBBB", "第三桌"}, // row 3: no such table
	})
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImport(t, importBase(g.ID), workbook, "", ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("import status = %d, want 422", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "第 3 列：查無桌次「第三桌」，請先到桌次管理建立。") {
		t.Error("body missing the unknown-table row error")
	}
	if count := countGatheringGuests(t, db, g); count != 0 {
		t.Errorf("guests stored after rejected import = %d, want 0", count)
	}
}

func TestImportGuestsAccessControl(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, _ := signIn(t, db, "owner@example.com")
	_, intruderReq := signIn(t, db, "intruder@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "主人的婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// Anonymous visitors are redirected to the login page.
	for _, r := range []*http.Request{
		get(importBase(g.ID), nil),
		postImport(t, importBase(g.ID), importWorkbook(t, [][]any{importHeader}), "", nil),
		get(importBase(g.ID)+"/template", nil),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
			t.Errorf("%v %s anonymous = %d %q, want 303 /login", r.Method, r.URL.Path, rec.Code, rec.Header().Get("Location"))
		}
	}

	// A foreign account gets plain 404s on every import route.
	for _, r := range []*http.Request{
		get(importBase(g.ID), intruderReq),
		postImport(t, importBase(g.ID), importWorkbook(t, [][]any{importHeader}), "", intruderReq),
		get(importBase(g.ID)+"/template", intruderReq),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%v %s foreign = %d, want 404", r.Method, r.URL.Path, rec.Code)
		}
	}
}

func TestGuestImportTemplateDownload(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)

	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// The upload form carries the multipart form and the template link.
	form := httptest.NewRecorder()
	srv.ServeHTTP(form, get(importBase(g.ID), ownerReq))
	if form.Code != http.StatusOK {
		t.Fatalf("import form status = %d, want 200", form.Code)
	}
	for _, want := range []string{
		`action="` + importBase(g.ID) + `"`,
		`enctype="multipart/form-data"`,
		`href="` + importBase(g.ID) + `/template"`,
	} {
		if !strings.Contains(form.Body.String(), want) {
			t.Errorf("import form missing %q", want)
		}
	}

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(importBase(g.ID)+"/template", ownerReq))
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
	// guest would risk being imported verbatim.
	book, err := excelize.OpenReader(rec.Body)
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}
	rows, err := book.GetRows(book.GetSheetList()[0])
	if err != nil {
		t.Fatalf("read template rows: %v", err)
	}
	if len(rows) != 1 || len(rows[0]) < 4 || rows[0][0] != "姓名" || rows[0][1] != "帳號" || rows[0][2] != "密碼" || rows[0][3] != "桌次" {
		t.Errorf("template rows = %v, want the single header row", rows)
	}
}
