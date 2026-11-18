package gatherings

// This file serves the prize (獎品) import page nested under one of the
// account's gatherings: uploading an Excel workbook that creates many
// prize tiers at once, and downloading the template the workbook must
// follow. It mirrors the guest import — the whole file is validated
// before anything is written — but a blank 順序 appends the tier after
// everything before it instead of generating a code.

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// prizeImportHeaders are the column titles the prize workbook's first row
// must carry, in order. The download template ships exactly these, so a
// file that disagrees was not built from it.
var prizeImportHeaders = []string{"獎品名稱", "名額", "順序"}

// prizeImportMethodHeader titles the optional fourth column, 抽獎方法.
// The template ships it, but a workbook built before the column existed
// still imports, its tiers all drawn 普通.
const prizeImportMethodHeader = "抽獎方法"

// prizeImportGroupHeader titles the optional fifth column, 限定群組: the
// name of the guest group a tier is limited to, blank for everyone. It is
// read only after the 抽獎方法 column, so older files still import with
// every tier open to all guests.
const prizeImportGroupHeader = "限定群組"

// prizeImportTemplateName is the filename the prize template download
// suggests, carried as filename* for browsers that understand RFC 5987.
const prizeImportTemplateName = "獎品匯入範本.xlsx"

// prizeImportRow is one prize tier candidate read from the workbook. row
// is the row's 1-based number in the sheet — the header is row 1 — so
// messages point at the row Excel itself displays. position is nil when
// the cell was left blank; so is group, blank meaning everyone.
type prizeImportRow struct {
	row        int
	name       string
	quantity   int
	position   *int
	drawMethod model.PrizeDrawMethod
	group      string
}

// importPrizesForm renders the upload form.
func (h *Handler) importPrizesForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	view := prizeImportView(g.ID)
	view.Nav = h.navGathering(acc, g, "prizes")
	h.render.Render(w, http.StatusOK, "prize_import", view)
}

// importPrizes stores the prize tiers of an uploaded workbook. The whole
// file is validated before anything is written and inserted with one
// Create, so a file with any bad row imports nothing — the host fixes
// the listed rows and re-uploads rather than winding up with a
// half-imported list. A blank 順序 appends the tier after the gathered
// rows before it, mirroring the create form's blank-position behaviour.
func (h *Handler) importPrizes(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxImportUploadBytes)
	rows, rowErrs, msg := readPrizeImportRows(r)
	if msg == "" {
		switch {
		case len(rows) == 0:
			msg = "檔案中沒有可匯入的獎品。"
		case len(rows) > maxImportRows:
			msg = fmt.Sprintf("單次最多匯入 %d 個獎項，請分批上傳。", maxImportRows)
		}
	}
	if msg != "" || len(rowErrs) > 0 {
		h.renderPrizeImportError(w, acc, g, prizeImportView(g.ID), msg, rowErrs)
		return
	}

	// 限定群組 names resolve against the gathering's existing groups. An
	// unknown name is the row's fault rather than a group to create: a
	// fresh group has no members, so the tier could never be drawn.
	var groups []model.GuestGroup
	if err := h.db.WithContext(r.Context()).Select("id", "name").
		Where("gathering_id = ?", g.ID).Find(&groups).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	groupIDs := make(map[string]uuid.UUID, len(groups))
	for _, group := range groups {
		groupIDs[group.Name] = group.ID
	}
	for _, row := range rows {
		if _, ok := groupIDs[row.group]; row.group != "" && !ok {
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：查無群組「%s」，請先到群組管理建立。", row.row, row.group))
		}
	}
	if len(rowErrs) > 0 {
		h.renderPrizeImportError(w, acc, g, prizeImportView(g.ID), "", rowErrs)
		return
	}

	// Blank positions append in file order after the gathering's current
	// last tier — and after any explicit position an earlier row carried,
	// so blank rows still land behind the file's own explicit ones.
	var maxPos int
	err := h.db.WithContext(r.Context()).Model(&model.Prize{}).
		Where("gathering_id = ?", g.ID).
		Select("COALESCE(MAX(position), 0)").
		Scan(&maxPos).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	next := maxPos + 1
	prizes := make([]model.Prize, len(rows))
	used := make(map[uuid.UUID]bool)
	for i, row := range rows {
		pos := next
		if row.position != nil {
			pos = *row.position
			if pos >= next {
				next = pos + 1
			}
		} else {
			next++
		}
		prizes[i] = model.Prize{
			GatheringID: g.ID,
			Name:        row.name,
			Quantity:    row.quantity,
			Position:    pos,
			DrawMethod:  row.drawMethod,
		}
		if row.group != "" {
			id := groupIDs[row.group]
			prizes[i].GroupID = &id
			used[id] = true
		}
	}
	// One transaction inserts the whole batch atomically. Prize tiers
	// carry no unique constraints (a label may repeat), so unlike the
	// guest import there is no race to translate. The groups the tiers
	// are limited to are re-checked under a share lock after the insert,
	// as on the prize form, so a group deleted meanwhile fails the import
	// instead of leaving tiers pointing at nothing.
	err = h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&prizes).Error; err != nil {
			return err
		}
		if len(used) == 0 {
			return nil
		}
		ids := make([]uuid.UUID, 0, len(used))
		for id := range used {
			ids = append(ids, id)
		}
		// PostgreSQL refuses FOR SHARE beside an aggregate, so the rows
		// themselves are locked and counted here.
		var found []model.GuestGroup
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").
			Where("gathering_id = ? AND id IN ?", g.ID, ids).Find(&found).Error; err != nil {
			return err
		}
		if len(found) != len(ids) {
			return errPrizeGroupMissing
		}
		return nil
	})
	if errors.Is(err, errPrizeGroupMissing) {
		h.renderPrizeImportError(w, acc, g, prizeImportView(g.ID), "檔案中的部分群組已被刪除，請確認後重新上傳。", nil)
		return
	}
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, prizesPath(g.ID), http.StatusSeeOther)
}

// prizesImportTemplate streams the .xlsx template the upload must
// follow: one header row of the five column titles and nothing else —
// an example tier would risk being imported verbatim.
func (h *Handler) prizesImportTemplate(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	if _, ok := h.ownedGathering(w, r, acc); !ok {
		return
	}

	book := excelize.NewFile()
	sheet := book.GetSheetName(0)
	if err := book.SetSheetRow(sheet, "A1", &[]any{"獎品名稱", "名額", "順序", prizeImportMethodHeader, prizeImportGroupHeader}); err != nil {
		h.serverError(w, r, acc)
		return
	}
	for col, width := range map[string]float64{"A": 28, "B": 10, "C": 10, "D": 12, "E": 16} {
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
	w.Header().Set("Content-Type", xlsxContentType)
	w.Header().Set("Content-Disposition",
		`attachment; filename="prizes.xlsx"; filename*=UTF-8''`+url.PathEscape(prizeImportTemplateName))
	if _, err := w.Write(buf.Bytes()); err != nil {
		// The response has started; nothing to do but fail silently.
		_ = err
	}
}

// readPrizeImportRows extracts and validates the prize rows of the
// uploaded workbook, independent of any stored state. It returns the
// candidates (spacer rows skipped) and per-row messages for rows that
// break the create form's rules; msg carries a whole-file problem —
// missing file, unreadable content, wrong header — instead, when set.
// The caller still checks the candidate count: too few and too many
// rows are file-level problems, not any single row's fault.
func readPrizeImportRows(r *http.Request) (rows []prizeImportRow, rowErrs []string, msg string) {
	sheetRows, msg := readImportSheet(r)
	if msg != "" {
		return nil, nil, msg
	}
	if len(sheetRows) == 0 || !importHeaderMatches(sheetRows[0], prizeImportHeaders) {
		return nil, nil, "第一列欄位須為「獎品名稱、名額、順序」，建議先下載範本填寫。"
	}
	// The 抽獎方法 column is read only when its header is present, so an
	// older three-column file is not misread from whatever follows; the
	// 限定群組 column likewise, and only behind 抽獎方法.
	hasMethod := importCell(sheetRows[0], 3) == prizeImportMethodHeader
	hasGroup := hasMethod && importCell(sheetRows[0], 4) == prizeImportGroupHeader

	// GetRows indexes rows by their sheet number — skipped spacer rows
	// come back as empty rows — so i+2 is the row's number as Excel
	// shows it, the header being row 1.
	for i, cells := range sheetRows[1:] {
		name := importCell(cells, 0)
		quantityText := importCell(cells, 1)
		positionText := importCell(cells, 2)
		methodText := ""
		if hasMethod {
			methodText = importCell(cells, 3)
		}
		group := ""
		if hasGroup {
			group = importCell(cells, 4)
		}
		if name == "" && quantityText == "" && positionText == "" && methodText == "" && group == "" {
			continue // a spacer row between entries is harmless
		}
		row := i + 2
		switch {
		case name == "":
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：請輸入獎品名稱。", row))
			continue
		case utf8.RuneCountInString(name) > maxNameRunes:
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：獎品名稱不得超過 255 字。", row))
			continue
		case quantityText == "":
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：請輸入名額。", row))
			continue
		}
		quantity, err := strconv.Atoi(quantityText)
		if err != nil || quantity < 1 {
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：名額必須是 1 以上的整數。", row))
			continue
		}
		if quantity > maxQuantity {
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：名額不得超過 %d。", row, maxQuantity))
			continue
		}
		var position *int
		if positionText != "" {
			pos, err := strconv.Atoi(positionText)
			if err != nil || pos < 0 {
				rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：順序必須是 0 以上的整數。", row))
				continue
			}
			position = &pos
		}
		method, ok := prizeImportDrawMethod(methodText)
		if !ok {
			rowErrs = append(rowErrs, fmt.Sprintf("第 %d 列：抽獎方法必須是普通或群組。", row))
			continue
		}
		rows = append(rows, prizeImportRow{row: row, name: name, quantity: quantity, position: position, drawMethod: method, group: group})
	}
	return rows, rowErrs, ""
}

// prizeImportDrawMethod resolves a 抽獎方法 cell. The workbook carries the
// display labels the host reads on the prize list (普通／群組), blank
// meaning 普通; ok is false for anything else.
func prizeImportDrawMethod(text string) (model.PrizeDrawMethod, bool) {
	if text == "" {
		return prizeDrawMethods[0], true
	}
	for _, known := range prizeDrawMethods {
		if text == known.Label() {
			return known, true
		}
	}
	return "", false
}

// prizeImportView builds the view for the import form.
func prizeImportView(gatheringID uuid.UUID) web.PrizeImportView {
	return web.PrizeImportView{
		GatheringID:    gatheringID,
		Action:         prizesPath(gatheringID) + "/import",
		TemplateAction: prizesPath(gatheringID) + "/import/template",
	}
}

// renderPrizeImportError re-renders the import form with a whole-file
// message and the leading per-row messages; a long list is capped with a
// count so a systematically broken file stays readable.
func (h *Handler) renderPrizeImportError(w http.ResponseWriter, acc *model.Account, g *model.Gathering, view web.PrizeImportView, msg string, rowErrs []string) {
	view.Nav = h.navGathering(acc, g, "prizes")
	view.Error = msg
	view.RowErrors = rowErrs
	if len(view.RowErrors) > maxImportRowErrors {
		hidden := len(rowErrs) - maxImportRowErrors
		view.RowErrors = append(view.RowErrors[:maxImportRowErrors:maxImportRowErrors],
			fmt.Sprintf("…以及其他 %d 個問題。", hidden))
	}
	h.render.Render(w, http.StatusUnprocessableEntity, "prize_import", view)
}
