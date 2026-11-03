package gatherings

// This file serves the guest list import page nested under one of the
// account's gatherings: uploading an Excel workbook that creates many
// guests at once — seating each at a named table of the gathering when
// the row asks for one — and downloading the template the workbook must
// follow.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

const (
	// xlsxContentType is the media type of an .xlsx workbook, used by the
	// template download response.
	xlsxContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

	// importTemplateName is the filename the template download suggests,
	// carried as filename* for browsers that understand RFC 5987.
	importTemplateName = "賓客匯入範本.xlsx"

	// maxImportUploadBytes caps the uploaded workbook. A list of the
	// maximum 1000 rows occupies a few dozen KiB, so 2 MiB leaves ample
	// headroom for formatting while bounding what one request may make
	// the server buffer.
	maxImportUploadBytes = 2 << 20

	// maxImportRows bounds one import so a stray paste cannot mint an
	// unbounded guest list in a single request, mirroring maxBatchTables.
	maxImportRows = 1000

	// maxImportRowErrors caps how many per-row messages the re-rendered
	// form shows; beyond that a count replaces the tail, keeping the page
	// readable for a systematically broken file.
	maxImportRowErrors = 10
)

// importHeaders are the column titles the workbook's first row must
// carry, in order. The download template ships exactly these, so a file
// that disagrees was not built from it. The 桌次 column names one of the
// gathering's tables; blank leaves the guest unseated for the seating
// page.
var importHeaders = []string{"姓名", "帳號", "密碼", "桌次"}

// importRow is one guest candidate read from the workbook. row is the
// row's 1-based number in the sheet — the header is row 1 — so messages
// point at the row Excel itself displays. table is the raw 桌次 cell,
// settled against the gathering's tables by resolveImportTables.
type importRow struct {
	row      int
	name     string
	account  string
	password string
	table    string
}

// importGuestsForm renders the upload form.
func (h *Handler) importGuestsForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	view := guestImportView(g.ID)
	view.Nav = h.navGathering(acc, g, "guests")
	h.render.Render(w, http.StatusOK, "guest_import", view)
}

// importGuests stores the guests of an uploaded workbook. The whole file
// is validated before anything is written and inserted with one Create,
// so a file with any bad row imports nothing — the host fixes the listed
// rows and re-uploads rather than winding up with a half-imported list.
func (h *Handler) importGuests(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxImportUploadBytes)
	rows, rowErrs, msg := readImportRows(r)
	if msg == "" {
		switch {
		case len(rows) == 0:
			msg = "檔案中沒有可匯入的賓客。"
		case len(rows) > maxImportRows:
			msg = fmt.Sprintf("單次最多匯入 %d 位賓客，請分批上傳。", maxImportRows)
		}
	}
	if msg == "" {
		credErrs, err := h.resolveImportCredentials(r.Context(), g, rows)
		if err != nil {
			h.serverError(w, r, acc)
			return
		}
		rowErrs = append(rowErrs, credErrs...)
	}
	var tableIDs map[string]uuid.UUID
	if msg == "" {
		tableErrs, ids, err := h.resolveImportTables(r.Context(), g, rows)
		if err != nil {
			h.serverError(w, r, acc)
			return
		}
		tableIDs = ids
		rowErrs = append(rowErrs, tableErrs...)
	}
	if msg != "" || len(rowErrs) > 0 {
		h.renderGuestImportError(w, acc, g, guestImportView(g.ID), msg, rowErrs)
		return
	}

	guests := make([]model.Guest, len(rows))
	for i, row := range rows {
		guests[i] = model.Guest{GatheringID: g.ID, Name: row.name, Account: row.account, Password: row.password}
		if row.table != "" {
			id := tableIDs[row.table]
			guests[i].TableID = &id
		}
	}
	// One Create call inserts the whole batch atomically. Validation ran
	// against a preloaded snapshot, so a violation here means another
	// request changed the gathered state in between — ask for a retry
	// rather than guessing which row lost the race.
	if err := h.db.WithContext(r.Context()).Create(&guests).Error; err != nil {
		if isForeignKeyViolation(err) {
			h.renderGuestImportError(w, acc, g, guestImportView(g.ID),
				"上傳時指定的桌次已被刪除（可能有其他人同時編輯），請重新上傳。", nil)
			return
		}
		switch uniqueConstraint(err) {
		case accountUniqueIndex, passwordUniqueIndex:
			h.renderGuestImportError(w, acc, g, guestImportView(g.ID),
				"上傳時帳號或密碼與其他賓客重複（可能有其他人同時編輯），請重新上傳。", nil)
		default:
			h.serverError(w, r, acc)
		}
		return
	}
	http.Redirect(w, r, guestsPath(g.ID), http.StatusSeeOther)
}

// guestsImportTemplate streams the .xlsx template the upload must
// follow: one header row of the four column titles and nothing else —
// an example guest row would risk being imported verbatim.
func (h *Handler) guestsImportTemplate(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	if _, ok := h.ownedGathering(w, r, acc); !ok {
		return
	}

	book := excelize.NewFile()
	sheet := book.GetSheetName(0)
	if err := book.SetSheetRow(sheet, "A1", &[]any{"姓名", "帳號", "密碼", "桌次"}); err != nil {
		h.serverError(w, r, acc)
		return
	}
	for col, width := range map[string]float64{"A": 18, "B": 16, "C": 16, "D": 18} {
		if err := book.SetColWidth(sheet, col, col, width); err != nil {
			h.serverError(w, r, acc)
			return
		}
	}
	buf, err := book.WriteToBuffer()
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	// The plain filename keeps old browsers happy; filename* carries the
	// Chinese display name for the ones that understand RFC 5987.
	w.Header().Set("Content-Type", xlsxContentType)
	w.Header().Set("Content-Disposition",
		`attachment; filename="guests.xlsx"; filename*=UTF-8''`+url.PathEscape(importTemplateName))
	if _, err := w.Write(buf.Bytes()); err != nil {
		// The response has started; nothing to do but fail silently.
		_ = err
	}
}

// readImportRows extracts and validates the guest rows of the uploaded
// workbook, independent of any stored state. It returns the candidates
// (spacer rows skipped) and per-row messages for rows that break the
// create form's rules; msg carries a whole-file problem — missing file,
// unreadable content, wrong header — instead, when set. The caller still
// checks the candidate count: too few and too many rows are file-level
// problems, not any single row's fault.
func readImportRows(r *http.Request) (rows []importRow, rowErrs []string, msg string) {
	sheetRows, msg := readImportSheet(r)
	if msg != "" {
		return nil, nil, msg
	}
	if len(sheetRows) == 0 || !importHeaderMatches(sheetRows[0], importHeaders) {
		return nil, nil, "第一列欄位須為「姓名、帳號、密碼、桌次」，建議先下載範本填寫。"
	}

	// GetRows indexes rows by their sheet number — skipped spacer rows
	// come back as empty rows — so i+2 is the row's number as Excel
	// shows it, the header being row 1.
	for i, cells := range sheetRows[1:] {
		row := importRow{
			row:      i + 2,
			name:     importCell(cells, 0),
			account:  importCell(cells, 1),
			password: importCell(cells, 2),
			table:    importCell(cells, 3),
		}
		if row.name == "" && row.account == "" && row.password == "" && row.table == "" {
			continue // a spacer row between entries is harmless
		}
		switch {
		case row.name == "":
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：請輸入賓客姓名。", row.row))
			continue
		case utf8.RuneCountInString(row.name) > maxNameRunes:
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：賓客姓名不得超過 255 字。", row.row))
			continue
		case utf8.RuneCountInString(row.account) > maxNameRunes:
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：簽到帳號不得超過 255 字。", row.row))
			continue
		case utf8.RuneCountInString(row.password) > maxNameRunes:
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：簽到密碼不得超過 255 字。", row.row))
			continue
		case utf8.RuneCountInString(row.table) > maxNameRunes:
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：桌次名稱不得超過 255 字。", row.row))
			continue
		}
		rows = append(rows, row)
	}
	return rows, rowErrs, ""
}

// resolveImportCredentials settles every row's account and password
// against the gathering's existing guests. A value already claimed — by
// an earlier row of the same file or by a stored guest — collects a
// message naming the row (and, for in-file repeats, the row it repeats);
// a blank is filled with a generated code drawn past every value the
// import has seen. The returned error signals a database failure, not a
// validation problem.
func (h *Handler) resolveImportCredentials(ctx context.Context, g *model.Gathering, rows []importRow) ([]string, error) {
	// Preloading the gathering's codes in one query turns every check
	// below into a map lookup; a gathering's list is bounded by the same
	// order of magnitude as this import, so it fits comfortably.
	var stored []model.Guest
	if err := h.db.WithContext(ctx).
		Where("gathering_id = ?", g.ID).
		Select("account", "password").
		Find(&stored).Error; err != nil {
		return nil, err
	}
	// Each map remembers the first row a value appeared on; 0 means a
	// stored guest, which the messages word differently.
	accountRow := make(map[string]int, len(stored)+len(rows))
	passwordRow := make(map[string]int, len(stored)+len(rows))
	for _, guest := range stored {
		accountRow[guest.Account] = 0
		passwordRow[guest.Password] = 0
	}

	var msgs []string
	for i := range rows {
		row := &rows[i]
		if row.account == "" {
			code, err := generateImportCode(accountRow)
			if err != nil {
				return nil, err
			}
			row.account = code
		} else if first, ok := accountRow[row.account]; ok {
			if first > 0 {
				msgs = append(msgs, fmt.Sprintf("第 %d 列：帳號與第 %d 列重複，請換一組。", row.row, first))
			} else {
				msgs = append(msgs, fmt.Sprintf("第 %d 列：%s", row.row, dupAccountMsg))
			}
		}
		accountRow[row.account] = row.row

		if row.password == "" {
			code, err := generateImportCode(passwordRow)
			if err != nil {
				return nil, err
			}
			row.password = code
		} else if first, ok := passwordRow[row.password]; ok {
			if first > 0 {
				msgs = append(msgs, fmt.Sprintf("第 %d 列：密碼與第 %d 列重複，請換一組。", row.row, first))
			} else {
				msgs = append(msgs, fmt.Sprintf("第 %d 列：%s", row.row, dupPasswordMsg))
			}
		}
		passwordRow[row.password] = row.row
	}
	return msgs, nil
}

// resolveImportTables settles every row's 桌次 cell against the
// gathering's tables, matching by name: the IDs it returns seat the
// import's guests. A name no table carries collects a message naming the
// row — the host creates the table (or fixes the typo) and re-uploads
// rather than the import silently inventing tables whose seat count it
// would have to guess. Duplicate table names resolve to the first in
// seating order, keeping the pick deterministic. The returned error
// signals a database failure, not a validation problem.
func (h *Handler) resolveImportTables(ctx context.Context, g *model.Gathering, rows []importRow) ([]string, map[string]uuid.UUID, error) {
	var tables []model.Table
	if err := h.db.WithContext(ctx).
		Where("gathering_id = ?", g.ID).
		Order("position ASC, created_at ASC").
		Find(&tables).Error; err != nil {
		return nil, nil, err
	}
	ids := make(map[string]uuid.UUID, len(tables))
	for _, tbl := range tables {
		if _, ok := ids[tbl.Name]; !ok {
			ids[tbl.Name] = tbl.ID
		}
	}
	var msgs []string
	for _, row := range rows {
		if row.table == "" {
			continue
		}
		if _, ok := ids[row.table]; !ok {
			msgs = append(msgs, fmt.Sprintf("第 %d 列：查無桌次「%s」，請先到桌次管理建立。", row.row, row.table))
		}
	}
	return msgs, ids, nil
}

// generateImportCode draws a code that misses every value the import has
// already seen, for a blank account or password. Collisions are possible
// only against other generated codes of the same batch (stored ones are
// preloaded), so the bounded retries never realistically run out.
func generateImportCode(taken map[string]int) (string, error) {
	for attempt := 0; attempt < guestCreateAttempts; attempt++ {
		code, err := randomCode(guestCodeLength)
		if err != nil {
			return "", err
		}
		if _, ok := taken[code]; !ok {
			return code, nil
		}
	}
	return "", errors.New("import code generation exhausted")
}

// readImportSheet reads the uploaded workbook and returns the rows of
// its first sheet, header included. It carries the checks every Excel
// import shares: a file must be present, named .xlsx, parseable, and
// have at least one sheet. msg holds the user-facing problem, empty
// when the sheet was read.
func readImportSheet(r *http.Request) ([][]string, string) {
	file, header, err := r.FormFile("file")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, "檔案大小超過上限，請縮小後重試。"
		}
		return nil, "請選擇要上傳的 Excel 檔案。"
	}
	defer file.Close()
	if !strings.HasSuffix(strings.ToLower(header.Filename), ".xlsx") {
		return nil, "請上傳 .xlsx 格式的 Excel 檔案。"
	}
	data, err := io.ReadAll(file)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, "檔案大小超過上限，請縮小後重試。"
		}
		return nil, "無法讀取上傳的檔案，請重試。"
	}
	book, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		// Anything from a renamed .csv to a corrupted zip fails here.
		return nil, "無法解析 Excel 檔案，請確認檔案內容未損毀。"
	}
	defer book.Close()

	sheets := book.GetSheetList()
	if len(sheets) == 0 {
		return nil, "Excel 檔案中沒有工作表。"
	}
	// RawCellValue returns stored values instead of display formatting,
	// which keeps a numeric account like 0123 from coming back as
	// whatever number format the cell happens to carry.
	sheetRows, err := book.GetRows(sheets[0], excelize.Options{RawCellValue: true})
	if err != nil {
		return nil, "無法解析 Excel 檔案，請確認檔案內容未損毀。"
	}
	return sheetRows, ""
}

// importHeaderMatches reports whether the workbook's first row is the
// given import template's header.
func importHeaderMatches(cells []string, headers []string) bool {
	for i, want := range headers {
		if importCell(cells, i) != want {
			return false
		}
	}
	return true
}

// importCell reads cell i of a GetRows row — absent trailing cells
// included — trimmed of surrounding whitespace, mirroring the form
// parsers.
func importCell(cells []string, i int) string {
	if i >= len(cells) {
		return ""
	}
	return strings.TrimSpace(cells[i])
}

// guestImportView builds the view for the import form.
func guestImportView(gatheringID uuid.UUID) web.GuestImportView {
	return web.GuestImportView{
		GatheringID:    gatheringID,
		Action:         guestsPath(gatheringID) + "/import",
		TemplateAction: guestsPath(gatheringID) + "/import/template",
	}
}

// renderGuestImportError re-renders the import form with a whole-file
// message and the leading per-row messages; a long list is capped with a
// count so a systematically broken file stays readable.
func (h *Handler) renderGuestImportError(w http.ResponseWriter, acc *model.Account, g *model.Gathering, view web.GuestImportView, msg string, rowErrs []string) {
	view.Nav = h.navGathering(acc, g, "guests")
	view.Error = msg
	view.RowErrors = rowErrs
	if len(view.RowErrors) > maxImportRowErrors {
		hidden := len(rowErrs) - maxImportRowErrors
		view.RowErrors = append(view.RowErrors[:maxImportRowErrors:maxImportRowErrors],
			fmt.Sprintf("…以及其他 %d 個問題。", hidden))
	}
	h.render.Render(w, http.StatusUnprocessableEntity, "guest_import", view)
}
