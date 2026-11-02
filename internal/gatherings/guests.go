package gatherings

// This file serves the guest (賓客) management pages nested under one of
// the account's gatherings: listing, creating, editing and deleting the
// gathering's guests and their check-in passwords.

import (
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

const (
	// guestPasswordLength is how many characters a generated check-in
	// code counts. Six leaves 31^6 ≈ 887 million combinations — far
	// beyond any real guest list — while staying easy to read and type.
	guestPasswordLength = 6

	// guestPasswordCharset is the alphabet generated codes draw from:
	// digits and uppercase letters minus the look-alike pairs 0/O, 1/I
	// and 1/L, so a code survives being read aloud or typed on a phone.
	guestPasswordCharset = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
)

// registerGuestRoutes mounts the guest routes on mux. They nest under
// /gatherings/{id} and reuse the {id} segment name the gathering routes
// already registered; the guest's own segment is {guestID}.
func (h *Handler) registerGuestRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/guests", h.listGuests)
	mux.HandleFunc("GET /gatherings/{id}/guests/new", h.newGuestForm)
	mux.HandleFunc("POST /gatherings/{id}/guests", h.createGuest)
	mux.HandleFunc("GET /gatherings/{id}/guests/{guestID}/edit", h.editGuestForm)
	mux.HandleFunc("POST /gatherings/{id}/guests/{guestID}", h.updateGuest)
	mux.HandleFunc("POST /gatherings/{id}/guests/{guestID}/delete", h.deleteGuest)
}

// listGuests renders the gathering's guests in entry order, passwords
// included: reading a code back to hand it out is the point of storing
// it in plaintext.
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
	h.render.Render(w, http.StatusOK, "guests", web.GuestsView{
		Nav:       h.nav(acc),
		Gathering: *g,
		Guests:    guests,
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
	view := createGuestView(g.ID, web.GuestForm{})
	view.Nav = h.nav(acc)
	h.render.Render(w, http.StatusOK, "guest_form", view)
}

// createGuest stores a guest submitted from the create form. A blank
// password gets a generated code; a host-supplied one that collides with
// another guest of the same gathering re-renders the form.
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
		h.renderGuestFormError(w, acc, createGuestView(g.ID, f), msg)
		return
	}

	if f.Password != "" {
		guest := model.Guest{GatheringID: g.ID, Name: f.Name, Password: f.Password}
		err := h.db.WithContext(r.Context()).Create(&guest).Error
		switch {
		case err == nil:
		case isUniqueViolation(err):
			h.renderGuestFormError(w, acc, createGuestView(g.ID, f), dupPasswordMsg)
			return
		default:
			h.serverError(w, r, acc)
			return
		}
		http.Redirect(w, r, guestsPath(g.ID), http.StatusSeeOther)
		return
	}

	// Blank password: draw a code, retrying past the rare collision with
	// a guest already on this gathering's list.
	for attempt := 0; attempt < 5; attempt++ {
		code, err := randomPassword()
		if err != nil {
			h.serverError(w, r, acc)
			return
		}
		guest := model.Guest{GatheringID: g.ID, Name: f.Name, Password: code}
		err = h.db.WithContext(r.Context()).Create(&guest).Error
		switch {
		case err == nil:
			http.Redirect(w, r, guestsPath(g.ID), http.StatusSeeOther)
			return
		case isUniqueViolation(err):
			continue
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
	view.Nav = h.nav(acc)
	h.render.Render(w, http.StatusOK, "guest_form", view)
}

// updateGuest saves the edit form over an existing guest. A blank
// password keeps the stored one.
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
		h.renderGuestFormError(w, acc, editGuestView(g.ID, guest.ID, f), msg)
		return
	}
	guest.Name = f.Name
	if f.Password != "" {
		guest.Password = f.Password
	}
	err := h.db.WithContext(r.Context()).Save(guest).Error
	switch {
	case err == nil:
	case isUniqueViolation(err):
		h.renderGuestFormError(w, acc, editGuestView(g.ID, guest.ID, f), dupPasswordMsg)
		return
	default:
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, guestsPath(g.ID), http.StatusSeeOther)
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

// dupPasswordMsg is the message for a password already claimed by
// another guest of the same gathering.
const dupPasswordMsg = "此密碼已經被這場活動的其他賓客使用，請換一組。"

// isUniqueViolation reports whether err is PostgreSQL's unique-violation
// error (23505). The guests' (gathering_id, password) index is the only
// unique constraint guest writes can hit.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// parseGuestForm reads and validates the create/edit form. It returns
// the form (always, for re-rendering) and a user-facing error message,
// empty when the submission is valid. A blank password is valid: create
// generates a code, edit keeps the stored one.
func parseGuestForm(r *http.Request) (web.GuestForm, string) {
	var f web.GuestForm
	f.Name = strings.TrimSpace(r.FormValue("name"))
	f.Password = strings.TrimSpace(r.FormValue("password"))

	if f.Name == "" {
		return f, "請輸入賓客姓名。"
	}
	if utf8.RuneCountInString(f.Name) > maxNameRunes {
		return f, "賓客姓名不得超過 255 字。"
	}
	if utf8.RuneCountInString(f.Password) > maxNameRunes {
		return f, "簽到密碼不得超過 255 字。"
	}
	return f, ""
}

// randomPassword draws one generated check-in code. Bytes at or above
// the largest multiple of the charset size are rejected so the modulo
// mapping stays uniform.
func randomPassword() (string, error) {
	limit := 256 - 256%len(guestPasswordCharset)
	code := make([]byte, guestPasswordLength)
	buf := make([]byte, guestPasswordLength)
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
			code[i] = guestPasswordCharset[int(b)%len(guestPasswordCharset)]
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
		Name:     guest.Name,
		Password: guest.Password,
	}
}

// renderGuestFormError re-renders the form with a validation message.
func (h *Handler) renderGuestFormError(w http.ResponseWriter, acc *model.Account, view web.GuestFormView, msg string) {
	view.Nav = h.nav(acc)
	view.Error = msg
	h.render.Render(w, http.StatusUnprocessableEntity, "guest_form", view)
}
