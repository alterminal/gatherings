package gatherings

// This file serves the guest (賓客) management pages nested under one of
// the account's gatherings: listing, creating, editing and deleting the
// gathering's guests and their check-in passwords, and marking guests
// checked in.
//
// The list drives those actions over the API rather than by submitting
// forms: a request sent with Accept: application/json is answered with the
// refreshed list body, which the page swaps in place, so a check-in, an undo
// or a delete never costs a full page load. A plain form post keeps the
// redirects as the no-JavaScript fallback.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/database"
	"gatherings/internal/model"
	"gatherings/internal/web"
)

const (
	// guestCodeLength is how many characters a generated account or
	// check-in code counts. Six leaves 31^6 ≈ 887 million combinations —
	// far beyond any real guest list — while staying easy to read and type.
	guestCodeLength = 6

	// guestCodeCharset is the alphabet generated accounts and codes draw
	// from: digits and uppercase letters minus the look-alike pairs 0/O,
	// 1/I and 1/L, so a code survives being read aloud or typed on a phone.
	guestCodeCharset = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

	// guestCreateAttempts bounds how often createGuest redraws a blank
	// account or password after colliding with a guest already on the
	// gathering's list.
	guestCreateAttempts = 5

	// The unique indexes a guest write can violate; matching the
	// constraint name tells a duplicate account from a duplicate password.
	accountUniqueIndex  = "uq_gathering_guests_gathering_id_account"
	passwordUniqueIndex = "uq_gathering_guests_gathering_id_password"
)

// registerGuestRoutes mounts the guest routes on mux. They nest under
// /gatherings/{id} and reuse the {id} segment name the gathering routes
// already registered; the guest's own segment is {guestID}.
func (h *Handler) registerGuestRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/guests", h.listGuests)
	mux.HandleFunc("GET /gatherings/{id}/guests/state", h.guestsState)
	mux.HandleFunc("GET /gatherings/{id}/guests/new", h.newGuestForm)
	mux.HandleFunc("POST /gatherings/{id}/guests", h.createGuest)
	// The literal "import" segments outrank the {guestID} wildcard of the
	// update route, so these take precedence for them.
	mux.HandleFunc("GET /gatherings/{id}/guests/import", h.importGuestsForm)
	mux.HandleFunc("POST /gatherings/{id}/guests/import", h.importGuests)
	mux.HandleFunc("GET /gatherings/{id}/guests/import/template", h.guestsImportTemplate)
	mux.HandleFunc("GET /gatherings/{id}/guests/{guestID}/edit", h.editGuestForm)
	mux.HandleFunc("POST /gatherings/{id}/guests/{guestID}", h.updateGuest)
	mux.HandleFunc("POST /gatherings/{id}/guests/{guestID}/delete", h.deleteGuest)
	mux.HandleFunc("POST /gatherings/{id}/guests/{guestID}/checkin", h.checkinGuest)
	mux.HandleFunc("POST /gatherings/{id}/guests/{guestID}/uncheckin", h.uncheckinGuest)
	// The literal "checkin" segment outranks the {guestID} wildcard of the
	// update route, so the batch action takes precedence for it.
	mux.HandleFunc("POST /gatherings/{id}/guests/checkin", h.checkinGuests)
}

// The two values of the guest list's 簽到狀態 search filter.
const (
	guestStatusCheckedIn    = "checked-in"
	guestStatusNotCheckedIn = "not-checked-in"
)

// guestFilter is the guest list's search: a substring of the check-in
// account and/or a check-in state, read from the page's query string.
type guestFilter struct {
	Query  string
	Status string
}

// guestFilterFrom reads the list's search from the request. An unknown
// status is ignored rather than answered with an error: it is a filter, and
// the page always shows a list.
func guestFilterFrom(r *http.Request) guestFilter {
	q := r.URL.Query()
	f := guestFilter{Query: strings.TrimSpace(q.Get("q"))}
	switch q.Get("status") {
	case guestStatusCheckedIn, guestStatusNotCheckedIn:
		f.Status = q.Get("status")
	}
	return f
}

// active reports whether the filter narrows the list at all.
func (f guestFilter) active() bool {
	return f.Query != "" || f.Status != ""
}

// apply adds the filter's conditions to a guest query. The account match is
// a case-insensitive substring so a host can type "wang" for "WANG01".
func (f guestFilter) apply(tx *gorm.DB) *gorm.DB {
	if f.Query != "" {
		tx = tx.Where(`LOWER(account) LIKE ? ESCAPE '\'`, "%"+escapeLike(strings.ToLower(f.Query))+"%")
	}
	switch f.Status {
	case guestStatusCheckedIn:
		tx = tx.Where("checkin_at IS NOT NULL")
	case guestStatusNotCheckedIn:
		tx = tx.Where("checkin_at IS NULL")
	}
	return tx
}

// escapeLike escapes the LIKE wildcards so a host searching for "50%" or
// "a_b" matches them literally.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// listGuests renders the gathering's guests in entry order, accounts and
// passwords included: reading a code back to hand it out is the point of
// storing it in plaintext. The optional q and status query parameters
// narrow the list to matching accounts and/or check-in state.
func (h *Handler) listGuests(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	view, err := h.guestsView(r.Context(), acc, g, guestFilterFrom(r))
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.render.Render(w, http.StatusOK, "guests", view)
}

// guestsState answers the list's 重新整理 button: the same body the page
// renders, as JSON, so a list left open picks up a check-in made on another
// device without a reload. The request's filter rides along in its query
// string, so a filtered list stays filtered.
func (h *Handler) guestsState(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	h.guestsResult(w, r, acc, g)
}

// guestsView loads the gathering's guests, accounts and passwords included,
// narrowed by filter, with the whole-list totals the header summarises.
func (h *Handler) guestsView(ctx context.Context, acc *model.Account, g *model.Gathering, filter guestFilter) (web.GuestsView, error) {
	var guests []model.Guest
	err := filter.apply(h.db.WithContext(ctx)).
		Where("gathering_id = ?", g.ID).
		Order("created_at ASC").
		Find(&guests).Error
	if err != nil {
		return web.GuestsView{}, err
	}
	var total int64
	if err := h.db.WithContext(ctx).Model(&model.Guest{}).
		Where("gathering_id = ?", g.ID).
		Count(&total).Error; err != nil {
		return web.GuestsView{}, err
	}
	var checkedIn int64
	if err := h.db.WithContext(ctx).Model(&model.Guest{}).
		Where("gathering_id = ? AND checkin_at IS NOT NULL", g.ID).
		Count(&checkedIn).Error; err != nil {
		return web.GuestsView{}, err
	}
	return web.GuestsView{
		Nav:            h.navGathering(acc, g, "guests"),
		Gathering:      *g,
		Guests:         guests,
		TotalCount:     int(total),
		CheckedInCount: int(checkedIn),
		Query:          filter.Query,
		Status:         filter.Status,
		Filtered:       filter.active(),
	}, nil
}

// renderGuests writes the list's body as JSON, wrapped in an html field the
// page swaps in place. The fragment arrives escaped from html/template, so it
// is safe to inject.
func (h *Handler) renderGuests(w http.ResponseWriter, r *http.Request, acc *model.Account, view web.GuestsView) {
	html, err := h.render.Fragment("guests", "guests-body", view)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(struct {
		HTML string `json:"html"`
	}{HTML: html}); err != nil {
		return
	}
}

// guestsResult answers one of the list's actions: the refreshed list as JSON
// for the page's fetch calls, or the redirect back to the list for a plain
// form post — the no-JavaScript fallback.
func (h *Handler) guestsResult(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering) {
	if !wantsJSON(r) {
		target := guestsPath(g.ID)
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	view, err := h.guestsView(r.Context(), acc, g, guestFilterFrom(r))
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.renderGuests(w, r, acc, view)
}

// newGuestForm renders the blank create form.
func (h *Handler) newGuestForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	view := createGuestView(g.ID, web.GuestForm{PersonCount: "1"})
	view.Nav = h.navGathering(acc, g, "guests")
	h.render.Render(w, http.StatusOK, "guest_form", view)
}

// createGuest stores a guest submitted from the create form. A blank
// account or password gets a generated code; a host-supplied value that
// collides with another guest of the same gathering re-renders the form.
func (h *Handler) createGuest(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	f, msg := parseGuestForm(r)
	if msg != "" {
		h.guestFormError(w, r, acc, g, createGuestView(g.ID, f.GuestForm), msg)
		return
	}

	// A blank account or password is redrawn past the rare collision with
	// a guest already on this gathering's list; a host-supplied value that
	// collides re-renders the form instead, because redrawing it would
	// silently discard what the host chose.
	for attempt := 0; attempt < guestCreateAttempts; attempt++ {
		guest := model.Guest{GatheringID: g.ID, Name: f.Name, Account: f.Account, Password: f.Password, PersonCount: f.personCount}
		if guest.Account == "" {
			code, err := randomCode(guestCodeLength)
			if err != nil {
				h.serverError(w, r, acc)
				return
			}
			guest.Account = code
		}
		if guest.Password == "" {
			code, err := randomCode(guestCodeLength)
			if err != nil {
				h.serverError(w, r, acc)
				return
			}
			guest.Password = code
		}
		err := h.db.WithContext(r.Context()).Create(&guest).Error
		if err == nil {
			h.guestsResult(w, r, acc, g)
			return
		}
		switch uniqueConstraint(err) {
		case accountUniqueIndex:
			if f.Account == "" {
				continue
			}
			h.guestFormError(w, r, acc, g, createGuestView(g.ID, f.GuestForm), dupAccountMsg)
			return
		case passwordUniqueIndex:
			if f.Password == "" {
				continue
			}
			h.guestFormError(w, r, acc, g, createGuestView(g.ID, f.GuestForm), dupPasswordMsg)
			return
		default:
			h.serverError(w, r, acc)
			return
		}
	}
	h.serverError(w, r, acc)
}

// editGuestForm renders the edit form pre-filled with the guest.
func (h *Handler) editGuestForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	guest, ok := h.ownedGuest(w, r, acc, g)
	if !ok {
		return
	}
	view := editGuestView(g.ID, guest.ID, formFromGuest(guest))
	view.Nav = h.navGathering(acc, g, "guests")
	h.render.Render(w, http.StatusOK, "guest_form", view)
}

// updateGuest saves the edit form over an existing guest. A blank
// account or password keeps the stored one.
func (h *Handler) updateGuest(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	guest, ok := h.ownedGuest(w, r, acc, g)
	if !ok {
		return
	}
	f, msg := parseGuestForm(r)
	if msg != "" {
		h.guestFormError(w, r, acc, g, editGuestView(g.ID, guest.ID, f.GuestForm), msg)
		return
	}
	guest.Name = f.Name
	guest.PersonCount = f.personCount
	if f.Account != "" {
		guest.Account = f.Account
	}
	if f.Password != "" {
		guest.Password = f.Password
	}
	err := h.db.WithContext(r.Context()).Save(guest).Error
	if err == nil {
		h.guestsResult(w, r, acc, g)
		return
	}
	switch uniqueConstraint(err) {
	case accountUniqueIndex:
		h.guestFormError(w, r, acc, g, editGuestView(g.ID, guest.ID, f.GuestForm), dupAccountMsg)
	case passwordUniqueIndex:
		h.guestFormError(w, r, acc, g, editGuestView(g.ID, guest.ID, f.GuestForm), dupPasswordMsg)
	default:
		h.serverError(w, r, acc)
	}
}

// deleteGuest removes one of the gathering's guests.
func (h *Handler) deleteGuest(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	guest, ok := h.ownedGuest(w, r, acc, g)
	if !ok {
		return
	}
	if err := h.db.WithContext(r.Context()).Delete(&model.Guest{}, guest.ID).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.guestsResult(w, r, acc, g)
}

// checkinGuest marks one of the gathering's guests as checked in, stamped
// with the current time. A guest who is already checked in keeps their
// original time — the first arrival is the fact worth recording.
func (h *Handler) checkinGuest(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	guest, ok := h.ownedGuest(w, r, acc, g)
	if !ok {
		return
	}
	if guest.CheckinAt == nil {
		now := time.Now()
		if err := h.db.WithContext(r.Context()).
			Model(guest).Update("checkin_at", now).Error; err != nil {
			h.serverError(w, r, acc)
			return
		}
	}
	h.guestsResult(w, r, acc, g)
}

// checkinGuests marks every guest the list's batch form ticked as
// checked in, stamped with the same current time. Guests already checked
// in keep their original time — the first arrival is the fact worth
// recording — and IDs that do not name a guest of this gathering match
// nothing, so a forged form checks in nobody it does not own. An empty
// selection is a no-op that still answers with the refreshed list.
func (h *Handler) checkinGuests(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	ids, ok := h.guestIDs(w, r, acc)
	if !ok {
		return
	}
	if len(ids) > 0 {
		now := time.Now()
		err := h.db.WithContext(r.Context()).
			Model(&model.Guest{}).
			Where("gathering_id = ? AND id IN ? AND checkin_at IS NULL", g.ID, ids).
			Update("checkin_at", now).Error
		if err != nil {
			h.serverError(w, r, acc)
			return
		}
	}
	h.guestsResult(w, r, acc, g)
}

// uncheckinGuest clears one of the gathering's guests' check-in time,
// returning them to the unchecked list.
func (h *Handler) uncheckinGuest(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	guest, ok := h.ownedGuest(w, r, acc, g)
	if !ok {
		return
	}
	// A nil *time.Time binds as SQL NULL, clearing the column.
	var cleared *time.Time
	if err := h.db.WithContext(r.Context()).
		Model(guest).Update("checkin_at", cleared).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.guestsResult(w, r, acc, g)
}

// guestIDs collects the guest IDs a batch form submitted under the
// repeated guest_id field. Values that are not UUIDs are skipped so one
// malformed field cannot abort the batch; ok false means the error page
// is already rendered.
func (h *Handler) guestIDs(w http.ResponseWriter, r *http.Request, acc *model.Account) ([]uuid.UUID, bool) {
	if err := r.ParseForm(); err != nil {
		h.serverError(w, r, acc)
		return nil, false
	}
	var ids []uuid.UUID
	for _, raw := range r.PostForm["guest_id"] {
		if id, err := uuid.Parse(strings.TrimSpace(raw)); err == nil {
			ids = append(ids, id)
		}
	}
	return ids, true
}

// ownedGuest loads the guest addressed by the route, provided it belongs
// to the given gathering. A missing or foreign ID is a plain 404 so the
// response does not reveal whether the guest exists.
func (h *Handler) ownedGuest(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering) (*model.Guest, bool) {
	id, err := uuid.Parse(r.PathValue("guestID"))
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	var guest model.Guest
	err = h.db.WithContext(r.Context()).First(&guest, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &guest, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		http.NotFound(w, r)
		return nil, false
	default:
		h.serverError(w, r, acc)
		return nil, false
	}
}

// dupAccountMsg and dupPasswordMsg are the messages for an account or
// password already claimed by another guest of the same gathering.
const (
	dupAccountMsg  = "此帳號已經被這場活動的其他賓客使用，請換一組。"
	dupPasswordMsg = "此密碼已經被這場活動的其他賓客使用，請換一組。"
)

// uniqueConstraint returns the name of the unique constraint err
// violated, or "" when err is nil or not a unique violation. Guest writes
// can hit the (gathering_id, account) and (gathering_id, password)
// indexes.
func uniqueConstraint(err error) string {
	return database.UniqueConstraint(err)
}

// isForeignKeyViolation reports whether err is a foreign-key violation. A
// guest import hits it when a table it resolved is deleted between
// validation and the batch insert.
func isForeignKeyViolation(err error) bool {
	return database.IsForeignKeyViolation(err)
}

// guestForm 同時保留表單原值與驗證後的座位人數。
type guestForm struct {
	web.GuestForm
	personCount int
}

// parseGuestForm reads and validates the create/edit form. It returns
// the form (always, for re-rendering) and a user-facing error message,
// empty when the submission is valid. A blank account or password is
// valid: create generates codes, edit keeps the stored ones.
func parseGuestForm(r *http.Request) (guestForm, string) {
	var f guestForm
	f.Name = strings.TrimSpace(r.FormValue("name"))
	f.Account = strings.TrimSpace(r.FormValue("account"))
	f.Password = strings.TrimSpace(r.FormValue("password"))
	f.PersonCount = strings.TrimSpace(r.FormValue("person_count"))
	if f.PersonCount == "" {
		f.PersonCount = "1"
	}

	if f.Name == "" {
		return f, "請輸入賓客姓名。"
	}
	if utf8.RuneCountInString(f.Name) > maxNameRunes {
		return f, "賓客姓名不得超過 255 字。"
	}
	if utf8.RuneCountInString(f.Account) > maxNameRunes {
		return f, "簽到帳號不得超過 255 字。"
	}
	if utf8.RuneCountInString(f.Password) > maxNameRunes {
		return f, "簽到密碼不得超過 255 字。"
	}
	var msg string
	f.personCount, msg = parseGuestPersonCount(f.PersonCount)
	return f, msg
}

// parseGuestPersonCount 供表單與匯入共用；留空為 1，其餘須為正整數。
func parseGuestPersonCount(raw string) (int, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 1, ""
	}
	count, err := strconv.Atoi(raw)
	if err != nil || count < 1 {
		return 0, "人數須為大於或等於 1 的整數。"
	}
	return count, ""
}

// randomCode draws one generated account, check-in code or check-in
// key of the given length. Bytes at or above the largest multiple of the
// charset size are rejected so the modulo mapping stays uniform.
func randomCode(length int) (string, error) {
	limit := 256 - 256%len(guestCodeCharset)
	code := make([]byte, length)
	buf := make([]byte, length)
	for {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		uniform := true
		for i, b := range buf {
			if int(b) >= limit {
				uniform = false
				break
			}
			code[i] = guestCodeCharset[int(b)%len(guestCodeCharset)]
		}
		if uniform {
			return string(code), nil
		}
	}
}

// guestsPath is the guest management page of one gathering.
func guestsPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/guests"
}

// createGuestView builds the view for the create form.
func createGuestView(gatheringID uuid.UUID, f web.GuestForm) web.GuestFormView {
	return web.GuestFormView{
		GatheringID: gatheringID,
		Form:        f,
		Action:      guestsPath(gatheringID),
		Title:       "新增賓客",
		SubmitLabel: "新增賓客",
	}
}

// editGuestView builds the view for the edit form of one guest.
func editGuestView(gatheringID, guestID uuid.UUID, f web.GuestForm) web.GuestFormView {
	action := guestsPath(gatheringID) + "/" + guestID.String()
	return web.GuestFormView{
		GatheringID:  gatheringID,
		Form:         f,
		Action:       action,
		Title:        "編輯賓客",
		SubmitLabel:  "儲存變更",
		DeleteAction: action + "/delete",
	}
}

// formFromGuest prefills the edit form's raw field values.
func formFromGuest(guest *model.Guest) web.GuestForm {
	return web.GuestForm{
		Name:        guest.Name,
		Account:     guest.Account,
		Password:    guest.Password,
		PersonCount: strconv.Itoa(guest.PersonCount),
	}
}

// guestFormError answers a rejected form: the message as JSON for the page's
// fetch calls (the random generator takes this path when a generated code collides), or
// the re-rendered form for a plain post — the no-JavaScript fallback.
func (h *Handler) guestFormError(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering, view web.GuestFormView, msg string) {
	if wantsJSON(r) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnprocessableEntity)
		if err := json.NewEncoder(w).Encode(struct {
			Error string `json:"error"`
		}{Error: msg}); err != nil {
			return
		}
		return
	}
	h.renderGuestFormError(w, acc, g, view, msg)
}

// renderGuestFormError re-renders the form with a validation message.
func (h *Handler) renderGuestFormError(w http.ResponseWriter, acc *model.Account, g *model.Gathering, view web.GuestFormView, msg string) {
	view.Nav = h.navGathering(acc, g, "guests")
	view.Error = msg
	h.render.Render(w, http.StatusUnprocessableEntity, "guest_form", view)
}
