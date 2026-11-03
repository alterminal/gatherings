package gatherings

// This file serves the table (桌) management pages nested under one of
// the account's gatherings: listing, creating, editing and deleting the
// gathering's tables.

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// maxSeats is the upper bound on a table's seat count. It stays well
// below the int4 column range so a syntactically valid form can never
// overflow at the database and surface as a 500.
const maxSeats = 9999

// numberToken marks where a table's ordinal goes in the batch name
// template: "第{n}桌" renders as 第1桌, 第2桌, …
const numberToken = "{n}"

// defaultTableTemplate prefills the batch form with the common shape.
const defaultTableTemplate = "第{n}桌"

// maxBatchTables bounds one batch submission so a mistyped 桌數 cannot
// mint thousands of rows in a single request.
const maxBatchTables = 100

// registerTableRoutes mounts the table routes on mux. They nest under
// /gatherings/{id} and reuse the {id} segment name the gathering routes
// already registered; the table's own segment is {tid}.
func (h *Handler) registerTableRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/tables", h.listTables)
	mux.HandleFunc("GET /gatherings/{id}/tables/new", h.newTableForm)
	mux.HandleFunc("POST /gatherings/{id}/tables", h.createTable)
	// The literal "batch" segment outranks the {tid} wildcard of the
	// update/delete routes, so these two take precedence for it.
	mux.HandleFunc("GET /gatherings/{id}/tables/batch", h.batchTablesForm)
	mux.HandleFunc("POST /gatherings/{id}/tables/batch", h.createTables)
	mux.HandleFunc("GET /gatherings/{id}/tables/{tid}/edit", h.editTableForm)
	mux.HandleFunc("POST /gatherings/{id}/tables/{tid}", h.updateTable)
	mux.HandleFunc("POST /gatherings/{id}/tables/{tid}/delete", h.deleteTable)
}

// listTables renders the gathering's tables in seating order.
func (h *Handler) listTables(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	var tables []model.Table
	err := h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("position ASC, created_at ASC").
		Find(&tables).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	total := 0
	for _, tbl := range tables {
		total += tbl.Seats
	}
	h.render.Render(w, http.StatusOK, "tables", web.TablesView{
		Nav:        h.navGathering(acc, g, "tables"),
		Gathering:  *g,
		Tables:     tables,
		TotalSeats: total,
	})
}

// newTableForm renders the blank create form.
func (h *Handler) newTableForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	view := createTableView(g.ID, web.TableForm{})
	view.Nav = h.navGathering(acc, g, "tables")
	h.render.Render(w, http.StatusOK, "table_form", view)
}

// createTable stores a table submitted from the create form. A blank
// position appends the table after the gathering's current last one.
func (h *Handler) createTable(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	f, msg := parseTableForm(r)
	if msg != "" {
		h.renderTableFormError(w, acc, g, createTableView(g.ID, f.TableForm), msg)
		return
	}
	position := f.position
	if position == nil {
		var maxPos int
		err := h.db.WithContext(r.Context()).Model(&model.Table{}).
			Where("gathering_id = ?", g.ID).
			Select("COALESCE(MAX(position), 0)").
			Scan(&maxPos).Error
		if err != nil {
			h.serverError(w, r, acc)
			return
		}
		next := maxPos + 1
		position = &next
	}
	tbl := model.Table{
		GatheringID: g.ID,
		Name:        f.Name,
		Seats:       f.seats,
		Position:    *position,
	}
	if err := h.db.WithContext(r.Context()).Create(&tbl).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, tablesPath(g.ID), http.StatusSeeOther)
}

// batchTablesForm renders the blank batch create form, prefilled with
// the common 第{n}桌 name template.
func (h *Handler) batchTablesForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	view := batchTableView(g.ID, web.TableBatchForm{Template: defaultTableTemplate})
	view.Nav = h.navGathering(acc, g, "tables")
	h.render.Render(w, http.StatusOK, "table_batch", view)
}

// createTables stores the batch submitted from the batch form. Positions
// run consecutively after the gathering's current last table, like a
// blank position on the single-create form.
func (h *Handler) createTables(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	f, msg := parseBatchTableForm(r)
	if msg != "" {
		h.renderTableBatchFormError(w, acc, g, batchTableView(g.ID, f.TableBatchForm), msg)
		return
	}
	var maxPos int
	err := h.db.WithContext(r.Context()).Model(&model.Table{}).
		Where("gathering_id = ?", g.ID).
		Select("COALESCE(MAX(position), 0)").
		Scan(&maxPos).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	tables := make([]model.Table, f.count)
	for i := range tables {
		tables[i] = model.Table{
			GatheringID: g.ID,
			Name:        batchTableName(f.Template, f.start+i),
			Seats:       f.seats,
			Position:    maxPos + 1 + i,
		}
	}
	// One Create call inserts the whole batch atomically; a failure
	// leaves none of it behind.
	if err := h.db.WithContext(r.Context()).Create(&tables).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, tablesPath(g.ID), http.StatusSeeOther)
}

// editTableForm renders the edit form pre-filled with the table.
func (h *Handler) editTableForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	tbl, ok := h.ownedTable(w, r, acc, g)
	if !ok {
		return
	}
	view := editTableView(g.ID, tbl.ID, formFromTable(tbl))
	view.Nav = h.navGathering(acc, g, "tables")
	h.render.Render(w, http.StatusOK, "table_form", view)
}

// updateTable saves the edit form over an existing table. A blank
// position keeps the stored one.
func (h *Handler) updateTable(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	tbl, ok := h.ownedTable(w, r, acc, g)
	if !ok {
		return
	}
	f, msg := parseTableForm(r)
	if msg != "" {
		h.renderTableFormError(w, acc, g, editTableView(g.ID, tbl.ID, f.TableForm), msg)
		return
	}
	tbl.Name = f.Name
	tbl.Seats = f.seats
	if f.position != nil {
		tbl.Position = *f.position
	}
	if err := h.db.WithContext(r.Context()).Save(tbl).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, tablesPath(g.ID), http.StatusSeeOther)
}

// deleteTable removes one of the gathering's tables.
func (h *Handler) deleteTable(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	tbl, ok := h.ownedTable(w, r, acc, g)
	if !ok {
		return
	}
	if err := h.db.WithContext(r.Context()).Delete(&model.Table{}, tbl.ID).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, tablesPath(g.ID), http.StatusSeeOther)
}

// ownedTable loads the table addressed by the route, provided it belongs
// to the given gathering. A missing or foreign ID is a plain 404 so the
// response does not reveal whether the table exists.
func (h *Handler) ownedTable(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering) (*model.Table, bool) {
	id, err := uuid.Parse(r.PathValue("tid"))
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	var tbl model.Table
	err = h.db.WithContext(r.Context()).First(&tbl, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &tbl, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		http.NotFound(w, r)
		return nil, false
	default:
		h.serverError(w, r, acc)
		return nil, false
	}
}

// tableForm is one parsed table submission. Invalid submissions keep
// their raw field strings so the form can be re-rendered with the user's
// input.
type tableForm struct {
	web.TableForm
	seats    int
	position *int
}

// parseTableForm reads and validates the create/edit form. It returns
// the form (always, for re-rendering) and a user-facing error message,
// empty when the submission is valid.
func parseTableForm(r *http.Request) (tableForm, string) {
	var f tableForm
	f.Name = strings.TrimSpace(r.FormValue("name"))
	f.Seats = strings.TrimSpace(r.FormValue("seats"))
	f.Position = strings.TrimSpace(r.FormValue("position"))

	if f.Name == "" {
		return f, "請輸入桌次名稱。"
	}
	if utf8.RuneCountInString(f.Name) > maxNameRunes {
		return f, "桌次名稱不得超過 255 字。"
	}
	if f.Seats == "" {
		return f, "請輸入座位數。"
	}
	seats, err := strconv.Atoi(f.Seats)
	if err != nil || seats < 1 {
		return f, "座位數必須是 1 以上的整數。"
	}
	if seats > maxSeats {
		return f, "座位數不得超過 9999。"
	}
	f.seats = seats

	if f.Position != "" {
		pos, err := strconv.Atoi(f.Position)
		if err != nil || pos < 0 {
			return f, "順序必須是 0 以上的整數。"
		}
		f.position = &pos
	}
	return f, ""
}

// batchTableForm is one parsed batch table submission. Invalid
// submissions keep their raw field strings so the form can be re-rendered
// with the user's input.
type batchTableForm struct {
	web.TableBatchForm
	count int
	seats int
	start int
}

// parseBatchTableForm reads and validates the batch create form. It
// returns the form (always, for re-rendering) and a user-facing error
// message, empty when the submission is valid.
func parseBatchTableForm(r *http.Request) (batchTableForm, string) {
	var f batchTableForm
	f.Template = strings.TrimSpace(r.FormValue("template"))
	f.Count = strings.TrimSpace(r.FormValue("count"))
	f.Seats = strings.TrimSpace(r.FormValue("seats"))
	f.Start = strings.TrimSpace(r.FormValue("start"))

	if f.Template == "" {
		return f, "請輸入名稱範本。"
	}
	if utf8.RuneCountInString(f.Template) > maxNameRunes {
		return f, "名稱範本不得超過 255 字。"
	}
	if !strings.Contains(f.Template, numberToken) {
		return f, "名稱範本需包含 {n}（會替換為桌次編號），例如：第{n}桌。"
	}
	if f.Count == "" {
		return f, "請輸入桌數。"
	}
	count, err := strconv.Atoi(f.Count)
	if err != nil || count < 1 {
		return f, "桌數必須是 1 以上的整數。"
	}
	if count > maxBatchTables {
		return f, "單次最多建立 100 桌。"
	}
	f.count = count
	if f.Seats == "" {
		return f, "請輸入每桌座位數。"
	}
	seats, err := strconv.Atoi(f.Seats)
	if err != nil || seats < 1 {
		return f, "座位數必須是 1 以上的整數。"
	}
	if seats > maxSeats {
		return f, "座位數不得超過 9999。"
	}
	f.seats = seats
	start := 1
	if f.Start != "" {
		start, err = strconv.Atoi(f.Start)
		if err != nil || start < 1 {
			return f, "起始編號必須是 1 以上的整數。"
		}
	}
	f.start = start
	// The largest ordinal renders the longest name (its digits only
	// grow), so checking it covers the whole batch.
	if utf8.RuneCountInString(batchTableName(f.Template, start+count-1)) > maxNameRunes {
		return f, "產生的桌次名稱不得超過 255 字。"
	}
	return f, ""
}

// batchTableName renders the batch name template for one ordinal.
func batchTableName(template string, n int) string {
	return strings.ReplaceAll(template, numberToken, strconv.Itoa(n))
}

// tablesPath is the table management page of one gathering.
func tablesPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/tables"
}

// createTableView builds the view for the create form.
func createTableView(gatheringID uuid.UUID, f web.TableForm) web.TableFormView {
	return web.TableFormView{
		GatheringID: gatheringID,
		Form:        f,
		Action:      tablesPath(gatheringID),
		Title:       "新增桌次",
		SubmitLabel: "新增桌次",
	}
}

// editTableView builds the view for the edit form of one table.
func editTableView(gatheringID, tableID uuid.UUID, f web.TableForm) web.TableFormView {
	action := tablesPath(gatheringID) + "/" + tableID.String()
	return web.TableFormView{
		GatheringID:  gatheringID,
		Form:         f,
		Action:       action,
		Title:        "編輯桌次",
		SubmitLabel:  "儲存變更",
		DeleteAction: action + "/delete",
	}
}

// formFromTable prefills the edit form's raw field values.
func formFromTable(tbl *model.Table) web.TableForm {
	return web.TableForm{
		Name:     tbl.Name,
		Seats:    strconv.Itoa(tbl.Seats),
		Position: strconv.Itoa(tbl.Position),
	}
}

// renderTableFormError re-renders the form with a validation message.
func (h *Handler) renderTableFormError(w http.ResponseWriter, acc *model.Account, g *model.Gathering, view web.TableFormView, msg string) {
	view.Nav = h.navGathering(acc, g, "tables")
	view.Error = msg
	h.render.Render(w, http.StatusUnprocessableEntity, "table_form", view)
}

// batchTableView builds the view for the batch create form.
func batchTableView(gatheringID uuid.UUID, f web.TableBatchForm) web.TableBatchFormView {
	return web.TableBatchFormView{
		GatheringID: gatheringID,
		Form:        f,
		Action:      tablesPath(gatheringID) + "/batch",
	}
}

// renderTableBatchFormError re-renders the batch form with a validation
// message.
func (h *Handler) renderTableBatchFormError(w http.ResponseWriter, acc *model.Account, g *model.Gathering, view web.TableBatchFormView, msg string) {
	view.Nav = h.navGathering(acc, g, "tables")
	view.Error = msg
	h.render.Render(w, http.StatusUnprocessableEntity, "table_batch", view)
}
