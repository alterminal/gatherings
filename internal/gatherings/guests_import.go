package gatherings

// 提供活動的賓客 Excel 匯入與範本下載，依列資料安排桌次及多個群組。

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
	"gorm.io/gorm"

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

// importHeaders 是範本第一列的固定欄位順序。桌次填活動內既有名稱，
// 群組以逗號分隔；桌次、群組與人數均可留空，人數預設為 1。
var importHeaders = []string{"姓名", "帳號", "密碼", "桌次", "群組", "人數"}

// 同時接受半形及全形逗號，方便中文輸入。
const importGroupSeparators = ",，"

// importRow 保留 Excel 列號，讓錯誤訊息對應原始位置。
// table 是桌次名稱，groups 是拆分並去重後的群組名稱。
type importRow struct {
	row         int
	name        string
	account     string
	password    string
	table       string
	groups      []string
	personCount int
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

// importGuests 先驗證整份檔案，再以單一交易新增群組、賓客及成員關聯，
// 任一列錯誤或任一步寫入失敗，整批都不匯入。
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
	groupIDs, newGroups, err := h.resolveImportGroups(r.Context(), g, rows)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}

	// 預先產生賓客 ID，讓同批成員關聯直接引用。
	guests := make([]model.Guest, len(rows))
	var members []model.GuestGroupMember
	for i, row := range rows {
		guests[i] = model.Guest{ID: uuid.New(), GatheringID: g.ID, Name: row.name, Account: row.account, Password: row.password, PersonCount: row.personCount}
		if row.table != "" {
			id := tableIDs[row.table]
			guests[i].TableID = &id
		}
		for _, name := range row.groups {
			members = append(members, model.GuestGroupMember{GroupID: groupIDs[name], GuestID: guests[i].ID})
		}
	}
	// 群組、賓客與成員關聯一併提交；驗證後若發生併發衝突，
	// 回滾整批並請使用者重新上傳。
	err = h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		if len(newGroups) > 0 {
			if err := tx.CreateInBatches(&newGroups, 100).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(&guests).Error; err != nil {
			return err
		}
		if len(members) > 0 {
			return tx.CreateInBatches(&members, 500).Error
		}
		return nil
	})
	if err != nil {
		if isForeignKeyViolation(err) {
			h.renderGuestImportError(w, acc, g, guestImportView(g.ID),
				"上傳時指定的桌次或群組已被刪除（可能有其他人同時編輯），請重新上傳。", nil)
			return
		}
		switch uniqueConstraint(err) {
		case accountUniqueIndex, passwordUniqueIndex:
			h.renderGuestImportError(w, acc, g, guestImportView(g.ID),
				"上傳時帳號或密碼與其他賓客重複（可能有其他人同時編輯），請重新上傳。", nil)
		case groupNameUniqueIndex:
			h.renderGuestImportError(w, acc, g, guestImportView(g.ID),
				"上傳時有同名群組被建立（可能有其他人同時編輯），請重新上傳。", nil)
		default:
			h.serverError(w, r, acc)
		}
		return
	}
	http.Redirect(w, r, guestsPath(g.ID), http.StatusSeeOther)
}

// guestsImportTemplate 只提供六欄標題，避免範例賓客被誤匯入。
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
	header := make([]any, len(importHeaders))
	for i, title := range importHeaders {
		header[i] = title
	}
	if err := book.SetSheetRow(sheet, "A1", &header); err != nil {
		h.serverError(w, r, acc)
		return
	}
	for col, width := range map[string]float64{"A": 18, "B": 16, "C": 16, "D": 18, "E": 28, "F": 12} {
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
	// 相容舊五欄範本；若有第六欄，標題必須為「人數」。
	if len(sheetRows) == 0 || !importHeaderMatches(sheetRows[0], importHeaders[:5]) ||
		(importCell(sheetRows[0], 5) != "" && importCell(sheetRows[0], 5) != "人數") {
		return nil, nil, "第一列欄位須為「姓名、帳號、密碼、桌次、群組、人數」（人數欄可省略），建議先下載範本填寫。"
	}
	hasPersonCount := importCell(sheetRows[0], 5) == "人數"

	// GetRows indexes rows by their sheet number — skipped spacer rows
	// come back as empty rows — so i+2 is the row's number as Excel
	// shows it, the header being row 1.
	for i, cells := range sheetRows[1:] {
		groups := importCell(cells, 4)
		personCount := ""
		if hasPersonCount {
			personCount = importCell(cells, 5)
		}
		row := importRow{
			row:      i + 2,
			name:     importCell(cells, 0),
			account:  importCell(cells, 1),
			password: importCell(cells, 2),
			table:    importCell(cells, 3),
			groups:   splitImportGroups(groups),
		}
		if row.name == "" && row.account == "" && row.password == "" && row.table == "" && groups == "" && personCount == "" {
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
		if name, ok := longGroupName(row.groups); ok {
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：群組名稱「%s…」不得超過 255 字。", row.row, string([]rune(name)[:10])))
			continue
		}
		var countMsg string
		row.personCount, countMsg = parseGuestPersonCount(personCount)
		if countMsg != "" {
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：%s", row.row, countMsg))
			continue
		}
		rows = append(rows, row)
	}
	return rows, rowErrs, ""
}

// splitImportGroups 以逗號拆分群組名稱，去除前後空白、空項與重複名稱。
func splitImportGroups(cell string) []string {
	var names []string
	seen := make(map[string]bool)
	for _, name := range strings.FieldsFunc(cell, func(r rune) bool {
		return strings.ContainsRune(importGroupSeparators, r)
	}) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

// longGroupName 回傳第一個超過群組表單長度限制的名稱。
func longGroupName(names []string) (string, bool) {
	for _, name := range names {
		if utf8.RuneCountInString(name) > maxNameRunes {
			return name, true
		}
	}
	return "", false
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

// resolveImportGroups 只匹配同場活動的群組；不存在的名稱預先分配 ID，
// 回傳待新增群組，由呼叫端與賓客一併交易寫入。新群組接在現有順序之後。
func (h *Handler) resolveImportGroups(ctx context.Context, g *model.Gathering, rows []importRow) (ids map[string]uuid.UUID, newGroups []model.GuestGroup, err error) {
	var groups []model.GuestGroup
	if err := h.db.WithContext(ctx).
		Where("gathering_id = ?", g.ID).
		Select("id", "name").
		Find(&groups).Error; err != nil {
		return nil, nil, err
	}
	var maxPos int
	if err := h.db.WithContext(ctx).Model(&model.GuestGroup{}).
		Where("gathering_id = ?", g.ID).
		Select("COALESCE(MAX(position), 0)").
		Scan(&maxPos).Error; err != nil {
		return nil, nil, err
	}
	ids = make(map[string]uuid.UUID, len(groups))
	for _, group := range groups {
		ids[group.Name] = group.ID
	}
	for _, row := range rows {
		for _, name := range row.groups {
			if _, ok := ids[name]; ok {
				continue
			}
			group := model.GuestGroup{ID: uuid.New(), GatheringID: g.ID, Name: name,
				Position: maxPos + len(newGroups) + 1}
			ids[name] = group.ID
			newGroups = append(newGroups, group)
		}
	}
	return ids, newGroups, nil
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
