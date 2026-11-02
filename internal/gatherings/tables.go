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

// registerTableRoutes mounts the table routes on mux. They nest under
// /gatherings/{id} and reuse the {id} segment name the gathering routes
// already registered; the table's own segment is {tid}.
func (h *Handler) registerTableRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/tables", h.listTables)
	mux.HandleFunc("GET /gatherings/{id}/tables/new", h.newTableForm)
	mux.HandleFunc("POST /gatherings/{id}/tables", h.createTable)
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
		Nav:        h.nav(acc),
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
	view.Nav = h.nav(acc)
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
		h.renderTableFormError(w, acc, createTableView(g.ID, f.TableForm), msg)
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
	view.Nav = h.nav(acc)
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
		h.renderTableFormError(w, acc, editTableView(g.ID, tbl.ID, f.TableForm), msg)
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
func (h *Handler) renderTableFormError(w http.ResponseWriter, acc *model.Account, view web.TableFormView, msg string) {
	view.Nav = h.nav(acc)
	view.Error = msg
	h.render.Render(w, http.StatusUnprocessableEntity, "table_form", view)
}
