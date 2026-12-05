package gatherings

// Tests for the guest list import page; they reuse the helpers from
// gatherings_test.go within the same package.

import (
	"bytes"
	"errors"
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
var importHeader = []any{"姓名", "帳號", "密碼", "桌次", "群組", "人數"}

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

func TestImportGuestsPersonCount(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprintf("舊範本=%t", legacy), func(t *testing.T) {
			db := testDB(t)
			srv := newServer(t, db)
			owner, ownerReq := signIn(t, db, "owner@example.com")
			g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
			if err := db.Create(&g).Error; err != nil {
				t.Fatal(err)
			}
			header := importHeader
			count, want := any(" 3 "), 3
			if legacy {
				header = importHeader[:5]
				count, want = "", 1
			}
			workbook := importWorkbook(t, [][]any{header, {"家庭", "", "", "", "親友", count}, {}, {"單人"}})
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, postImport(t, importBase(g.ID), workbook, "", ownerReq))
			if rec.Code != http.StatusSeeOther {
				t.Fatalf("匯入狀態 = %d：%s", rec.Code, rec.Body.String())
			}
			var guests []model.Guest
			if err := db.Where("gathering_id = ?", g.ID).Order("name").Find(&guests).Error; err != nil {
				t.Fatal(err)
			}
			if len(guests) != 2 {
				t.Fatalf("匯入筆數 = %d，預期 2", len(guests))
			}
			for _, guest := range guests {
				expected := 1
				if guest.Name == "家庭" {
					expected = want
				}
				if guest.PersonCount != expected {
					t.Errorf("%s 人數 = %d，預期 %d", guest.Name, guest.PersonCount, expected)
				}
			}
		})
	}
}

func TestImportGuestsPersonCountErrorsAreAtomic(t *testing.T) {
	f := guestGroupsSetup(t)
	for _, raw := range []any{0, -1, 1.5, "abc", "999999999999999999999999"} {
		workbook := importWorkbook(t, [][]any{
			importHeader,
			{"合法賓客", "", "", "", "不應建立", 3},
			{},
			{"非法人數", "", "", "", "", raw},
			{"", "", "", "", "", 2},
		})
		rec := httptest.NewRecorder()
		f.srv.ServeHTTP(rec, postImport(t, importBase(f.g.ID), workbook, "", f.ownerReq))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("非法人數 %v：%d", raw, rec.Code)
		}
		for _, want := range []string{"第 4 列：人數須為大於或等於 1 的整數", "第 5 列：請輸入賓客姓名"} {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("缺少錯誤 %q", want)
			}
		}
		if count := countGatheringGuests(t, f.db, f.g); count != 2 {
			t.Errorf("非法匯入改變賓客數：%d", count)
		}
		var groups int64
		if err := f.db.Model(&model.GuestGroup{}).Where("gathering_id = ?", f.g.ID).Count(&groups).Error; err != nil {
			t.Fatal(err)
		}
		if groups != 2 {
			t.Errorf("非法匯入建立群組：%d", groups)
		}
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
			error: "第一列欄位須為「姓名、帳號、密碼、桌次、群組、人數」",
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
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
			t.Errorf("%v %s anonymous = %d %q, want 303 /landing", r.Method, r.URL.Path, rec.Code, rec.Header().Get("Location"))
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
		"姓名、帳號、密碼、桌次、群組",
		"半形逗號（,）分隔",
		"不存在的群組會自動建立",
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
	if len(rows) != 1 || len(rows[0]) != 6 || rows[0][0] != "姓名" || rows[0][1] != "帳號" || rows[0][2] != "密碼" || rows[0][3] != "桌次" || rows[0][4] != "群組" || rows[0][5] != "人數" {
		t.Errorf("template rows = %v, want the single header row", rows)
	}
}

func TestSplitImportGroups(t *testing.T) {
	cases := []struct {
		name, cell string
		want       []string
	}{
		{"留空", "", nil},
		{"單一群組", "  親友  ", []string{"親友"}},
		{"多個群組", "親友,同事", []string{"親友", "同事"}},
		{"空白與重複", " , 親友 ,, 同事 ,親友,  ", []string{"親友", "同事"}},
		{"全形逗號", "親友，同事,同學", []string{"親友", "同事", "同學"}},
		{"只有分隔符", " , ， , ", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := splitImportGroups(tc.cell)
			if len(got) != len(tc.want) {
				t.Fatalf("群組 = %v，預期 %v", got, tc.want)
			}
			for i, name := range got {
				if name != tc.want[i] {
					t.Errorf("第 %d 個群組 = %q，預期 %q", i, name, tc.want[i])
				}
			}
		})
	}
}

func TestImportGuestsJoinsNamedGroups(t *testing.T) {
	f := guestGroupsSetup(t)
	f.seedMember(t, f.group.ID, f.ming.ID)
	foreign := model.GuestGroup{GatheringID: f.other.ID, Name: "別場群組"}
	if err := f.db.Create(&foreign).Error; err != nil {
		t.Fatal(err)
	}
	f.seedMember(t, foreign.ID, f.outsider.ID)
	table := model.Table{GatheringID: f.g.ID, Name: "主桌", Seats: 12}
	if err := f.db.Create(&table).Error; err != nil {
		t.Fatal(err)
	}
	workbook := importWorkbook(t, [][]any{
		importHeader,
		{"新增甲", "NEW001", "PASS01", "主桌", " 新郎親友, 公司同事,同學, 新郎親友,, "},
		{"新增乙", "NEW002", "PASS02", "", "同學，別場群組"},
		{"未分組", "", "", "", ""},
		{"只有逗號", "", "", "", ", ，,"},
	})
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, postImport(t, importBase(f.g.ID), workbook, "", f.ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != guestsBase(f.g.ID) {
		t.Fatalf("匯入狀態 = %d：%s", rec.Code, rec.Body.String())
	}
	var guests []model.Guest
	if err := f.db.Where("gathering_id = ?", f.g.ID).Find(&guests).Error; err != nil {
		t.Fatal(err)
	}
	if len(guests) != 6 {
		t.Fatalf("賓客數 = %d，預期 6", len(guests))
	}
	byName := make(map[string]model.Guest)
	for _, guest := range guests {
		byName[guest.Name] = guest
	}
	first, second := byName["新增甲"], byName["新增乙"]
	if first.TableID == nil || *first.TableID != table.ID {
		t.Errorf("新增甲桌次 = %v，預期 %s", first.TableID, table.ID)
	}
	f.assertMembers(t, f.group.ID, f.ming.ID, first.ID)
	f.assertMembers(t, f.peers.ID, first.ID)
	var groups []model.GuestGroup
	if err := f.db.Where("gathering_id = ?", f.g.ID).Find(&groups).Error; err != nil {
		t.Fatal(err)
	}
	if len(groups) != 4 {
		t.Fatalf("群組數 = %d，預期 4", len(groups))
	}
	for _, group := range groups {
		switch group.Name {
		case "同學":
			f.assertMembers(t, group.ID, first.ID, second.ID)
		case "別場群組":
			if group.ID == foreign.ID {
				t.Error("錯誤使用其他活動的群組")
			}
			f.assertMembers(t, group.ID, second.ID)
		}
	}
	f.assertMembers(t, foreign.ID, f.outsider.ID)
	for _, name := range []string{"未分組", "只有逗號"} {
		var count int64
		if err := f.db.Model(&model.GuestGroupMember{}).Where("guest_id = ?", byName[name].ID).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("%s 成員關聯數 = %d，預期 0", name, count)
		}
	}
}

func TestImportGuestsGroupNameLength(t *testing.T) {
	// 每個名稱各自限制 255 字；多個合法名稱的總長度可以超過 255 字。
	name := strings.Repeat("組", maxNameRunes)
	workbook := importWorkbook(t, [][]any{importHeader, {"賓客", "", "", "", name + "," + strings.Repeat("友", maxNameRunes)}})
	rows, rowErrs, msg := readImportRows(postImport(t, "/", workbook, "", nil))
	if msg != "" || len(rowErrs) != 0 || len(rows) != 1 || len(rows[0].groups) != 2 {
		t.Fatalf("合法群組未通過驗證：rows=%v errors=%v msg=%q", rows, rowErrs, msg)
	}
}

func TestImportGuestsGroupErrorsAreAtomic(t *testing.T) {
	f := guestGroupsSetup(t)
	f.seedMember(t, f.group.ID, f.ming.ID)
	workbook := importWorkbook(t, [][]any{
		importHeader,
		{"合法賓客", "", "", "", "不應建立"},
		{"過長群組", "", "", "", "合法群組," + strings.Repeat("組", maxNameRunes+1)},
		{"", "", "", "", "群組而無姓名"},
		{"", "", "", "", ",,"},
	})
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, postImport(t, importBase(f.g.ID), workbook, "", f.ownerReq))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("匯入狀態 = %d，預期 422", rec.Code)
	}
	for _, want := range []string{"第 3 列：群組名稱", "不得超過 255 字", "第 4 列：請輸入賓客姓名", "第 5 列：請輸入賓客姓名"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("缺少錯誤訊息 %q", want)
		}
	}
	if count := countGatheringGuests(t, f.db, f.g); count != 2 {
		t.Errorf("驗證失敗後賓客數 = %d，預期 2", count)
	}
	var groups int64
	if err := f.db.Model(&model.GuestGroup{}).Where("gathering_id = ?", f.g.ID).Count(&groups).Error; err != nil {
		t.Fatal(err)
	}
	if groups != 2 {
		t.Errorf("驗證失敗後群組數 = %d，預期 2", groups)
	}
	f.assertMembers(t, f.group.ID, f.ming.ID)
}

func TestImportGuestsGroupWritesRollback(t *testing.T) {
	for _, schema := range []string{"GuestGroup", "Guest", "GuestGroupMember"} {
		t.Run(schema, func(t *testing.T) {
			f := guestGroupsSetup(t)
			old := f.seedMember(t, f.group.ID, f.ming.ID)
			callback := "test:reject_import_" + schema
			if err := f.db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
				if tx.Statement.Schema != nil && tx.Statement.Schema.Name == schema {
					tx.AddError(errors.New("模擬匯入寫入失敗"))
				}
			}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { f.db.Callback().Create().Remove(callback) })
			workbook := importWorkbook(t, [][]any{
				importHeader,
				{"新增賓客", "NEW001", "PASS01", "", "新郎親友,新群組"},
			})
			rec := httptest.NewRecorder()
			f.srv.ServeHTTP(rec, postImport(t, importBase(f.g.ID), workbook, "", f.ownerReq))
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("寫入失敗狀態 = %d，預期 500", rec.Code)
			}
			if count := countGatheringGuests(t, f.db, f.g); count != 2 {
				t.Errorf("回滾後賓客數 = %d，預期 2", count)
			}
			var groups int64
			if err := f.db.Model(&model.GuestGroup{}).Where("gathering_id = ?", f.g.ID).Count(&groups).Error; err != nil {
				t.Fatal(err)
			}
			if groups != 2 {
				t.Errorf("回滾後群組數 = %d，預期 2", groups)
			}
			f.assertMembers(t, f.group.ID, f.ming.ID)
			f.assertMembers(t, f.peers.ID)
			var kept model.GuestGroupMember
			if err := f.db.First(&kept, "group_id = ? AND guest_id = ?", old.GroupID, old.GuestID).Error; err != nil || !kept.CreatedAt.Equal(old.CreatedAt) {
				t.Fatalf("回滾後既有加入時間被改動：%v", err)
			}
		})
	}
}
