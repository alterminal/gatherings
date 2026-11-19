package gatherings

// This file serves the guest (賓客) management pages nested under one of
// the account's gatherings: listing, creating, editing and deleting the
// gathering's guests and their check-in passwords, and marking guests
// checked in.

import (
	"crypto/rand"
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
}

// listGuests renders the gathering's guests in entry order, accounts and
// passwords included: reading a code back to hand it out is the point of
// storing it in plaintext.
func (h *Handler) listGuests(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	var guests []model.Guest
	err := h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("created_at ASC").
		Find(&guests).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	checkedIn := 0
	for _, guest := range guests {
		if guest.CheckinAt != nil {
			checkedIn++
		}
	}
	h.render.Render(w, http.StatusOK, "guests", web.GuestsView{
		Nav:            h.navGathering(acc, g, "guests"),
		Gathering:      *g,
		Guests:         guests,
		CheckedInCount: checkedIn,
	})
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
		h.renderGuestFormError(w, acc, g, createGuestView(g.ID, f.GuestForm), msg)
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
			http.Redirect(w, r, guestsPath(g.ID), http.StatusSeeOther)
			return
		}
		switch uniqueConstraint(err) {
		case accountUniqueIndex:
			if f.Account == "" {
				continue
			}
			h.renderGuestFormError(w, acc, g, createGuestView(g.ID, f.GuestForm), dupAccountMsg)
			return
		case passwordUniqueIndex:
			if f.Password == "" {
				continue
			}
			h.renderGuestFormError(w, acc, g, createGuestView(g.ID, f.GuestForm), dupPasswordMsg)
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
		h.renderGuestFormError(w, acc, g, editGuestView(g.ID, guest.ID, f.GuestForm), msg)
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
		http.Redirect(w, r, guestsPath(g.ID), http.StatusSeeOther)
		return
	}
	switch uniqueConstraint(err) {
	case accountUniqueIndex:
		h.renderGuestFormError(w, acc, g, editGuestView(g.ID, guest.ID, f.GuestForm), dupAccountMsg)
	case passwordUniqueIndex:
		h.renderGuestFormError(w, acc, g, editGuestView(g.ID, guest.ID, f.GuestForm), dupPasswordMsg)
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
	http.Redirect(w, r, guestsPath(g.ID), http.StatusSeeOther)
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
	http.Redirect(w, r, guestsPath(g.ID), http.StatusSeeOther)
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
	http.Redirect(w, r, guestsPath(g.ID), http.StatusSeeOther)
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

// renderGuestFormError re-renders the form with a validation message.
func (h *Handler) renderGuestFormError(w http.ResponseWriter, acc *model.Account, g *model.Gathering, view web.GuestFormView, msg string) {
	view.Nav = h.navGathering(acc, g, "guests")
	view.Error = msg
	h.render.Render(w, http.StatusUnprocessableEntity, "guest_form", view)
}
