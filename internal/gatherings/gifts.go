package gatherings

// This file serves the gift ledger (禮物登記) pages nested under one of
// the account's gatherings: listing the gifts in arrival order, creating,
// editing and deleting entries. Blank form fields mean "none" rather than
// "keep the stored value": a ledger line records what was handed over,
// and clearing the amount or description on edit switches the entry
// between a cash gift and a physical one.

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

// registerGiftRoutes mounts the gift routes on mux. They nest under
// /gatherings/{id} and reuse the {id} segment name the gathering routes
// already registered; the gift's own segment is {giftID}.
func (h *Handler) registerGiftRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/gifts", h.listGifts)
	mux.HandleFunc("GET /gatherings/{id}/gifts/new", h.newGiftForm)
	mux.HandleFunc("POST /gatherings/{id}/gifts", h.createGift)
	mux.HandleFunc("GET /gatherings/{id}/gifts/{giftID}/edit", h.editGiftForm)
	mux.HandleFunc("POST /gatherings/{id}/gifts/{giftID}", h.updateGift)
	mux.HandleFunc("POST /gatherings/{id}/gifts/{giftID}/delete", h.deleteGift)
}

// listGifts renders the gathering's ledger in arrival order, cash gifts
// summed up in the header.
func (h *Handler) listGifts(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	var gifts []model.Gift
	err := h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("created_at ASC, id ASC").
		Find(&gifts).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	var total int64
	for _, gift := range gifts {
		if gift.Amount != nil {
			total += *gift.Amount
		}
	}
	h.render.Render(w, http.StatusOK, "gifts", web.GiftsView{
		Nav:         h.navGathering(acc, g, "gifts"),
		Gathering:   *g,
		Gifts:       gifts,
		TotalAmount: total,
	})
}

// newGiftForm renders the blank create form, the giver select filled
// with the gathering's guests.
func (h *Handler) newGiftForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	guests, ok := h.loadGuestOptions(w, r, acc, g)
	if !ok {
		return
	}
	view := createGiftView(g.ID, guests, web.GiftForm{})
	view.Nav = h.navGathering(acc, g, "gifts")
	h.render.Render(w, http.StatusOK, "gift_form", view)
}

// createGift stores a ledger entry submitted from the create form.
func (h *Handler) createGift(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	f, msg := parseGiftForm(r)
	if msg != "" {
		h.renderGiftFormError(w, r, acc, g, createGiftView(g.ID, nil, f.GiftForm), msg)
		return
	}
	guestID, ok := h.giftGuestID(w, r, acc, g, f.GuestID)
	if !ok {
		return
	}
	gift := model.Gift{
		GatheringID: g.ID,
		GuestID:     guestID,
		Name:        f.Name,
		Amount:      f.amount,
		Description: descPtr(f.Description),
	}
	if err := h.db.WithContext(r.Context()).Create(&gift).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, giftsPath(g.ID), http.StatusSeeOther)
}

// editGiftForm renders the edit form pre-filled with the entry, the
// giver select filled with the gathering's guests.
func (h *Handler) editGiftForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	gift, ok := h.ownedGift(w, r, acc, g)
	if !ok {
		return
	}
	guests, ok := h.loadGuestOptions(w, r, acc, g)
	if !ok {
		return
	}
	view := editGiftView(g.ID, gift.ID, guests, formFromGift(gift))
	view.Nav = h.navGathering(acc, g, "gifts")
	h.render.Render(w, http.StatusOK, "gift_form", view)
}

// updateGift saves the edit form over an existing entry. Blank amount,
// description or guest clears that part of the entry — the opposite of
// the table and guest forms, where blank keeps the stored value.
func (h *Handler) updateGift(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	gift, ok := h.ownedGift(w, r, acc, g)
	if !ok {
		return
	}
	f, msg := parseGiftForm(r)
	if msg != "" {
		h.renderGiftFormError(w, r, acc, g, editGiftView(g.ID, gift.ID, nil, f.GiftForm), msg)
		return
	}
	guestID, ok := h.giftGuestID(w, r, acc, g, f.GuestID)
	if !ok {
		return
	}
	gift.GuestID = guestID
	gift.Name = f.Name
	gift.Amount = f.amount
	gift.Description = descPtr(f.Description)
	if err := h.db.WithContext(r.Context()).Save(gift).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, giftsPath(g.ID), http.StatusSeeOther)
}

// deleteGift removes one of the gathering's ledger entries.
func (h *Handler) deleteGift(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	gift, ok := h.ownedGift(w, r, acc, g)
	if !ok {
		return
	}
	if err := h.db.WithContext(r.Context()).Delete(&model.Gift{}, gift.ID).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, giftsPath(g.ID), http.StatusSeeOther)
}

// ownedGift loads the gift addressed by the route, provided it belongs
// to the given gathering. A missing or foreign ID is a plain 404 so the
// response does not reveal whether the gift exists.
func (h *Handler) ownedGift(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering) (*model.Gift, bool) {
	id, err := uuid.Parse(r.PathValue("giftID"))
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	var gift model.Gift
	err = h.db.WithContext(r.Context()).First(&gift, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &gift, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		http.NotFound(w, r)
		return nil, false
	default:
		h.serverError(w, r, acc)
		return nil, false
	}
}

// giftGuestID resolves the form's giver select value: blank stays nil
// (no roster link), anything else must be one of this gathering's
// guests — the form is that select, so anything else is tampering or a
// guest deleted since the form was rendered; a plain 404 keeps with the
// seating route. This is the cross-gathering guard a database constraint
// cannot express (see model.Gift.GuestID).
func (h *Handler) giftGuestID(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering, raw string) (*uuid.UUID, bool) {
	if raw == "" {
		return nil, true
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	var guest model.Guest
	err = h.db.WithContext(r.Context()).
		First(&guest, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &guest.ID, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		http.NotFound(w, r)
		return nil, false
	default:
		h.serverError(w, r, acc)
		return nil, false
	}
}

// loadGuestOptions loads the gathering's guest list for the form's
// giver select, in entry order like the guest management page.
func (h *Handler) loadGuestOptions(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering) ([]model.Guest, bool) {
	var guests []model.Guest
	err := h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("created_at ASC").
		Find(&guests).Error
	if err != nil {
		h.serverError(w, r, acc)
		return nil, false
	}
	return guests, true
}

// giftForm is one parsed gift submission. Invalid submissions keep their
// raw field strings so the form can be re-rendered with the user's
// input.
type giftForm struct {
	web.GiftForm
	amount *int64
}

// parseGiftForm reads and validates the create/edit form. It returns the
// form (always, for re-rendering) and a user-facing error message, empty
// when the submission is valid. A blank amount or description is valid —
// blank means none, not "keep the stored value" — but at least one of
// the two must record something. Amount needs no upper cap: it parses as
// int64 or is rejected, and int64 is exactly the column's range.
func parseGiftForm(r *http.Request) (giftForm, string) {
	var f giftForm
	f.Name = strings.TrimSpace(r.FormValue("name"))
	f.GuestID = strings.TrimSpace(r.FormValue("guest_id"))
	f.Amount = strings.TrimSpace(r.FormValue("amount"))
	f.Description = strings.TrimSpace(r.FormValue("description"))

	if f.Name == "" {
		return f, "請輸入送禮人姓名。"
	}
	if utf8.RuneCountInString(f.Name) > maxNameRunes {
		return f, "送禮人姓名不得超過 255 字。"
	}
	if utf8.RuneCountInString(f.Description) > maxDescRunes {
		return f, "禮物描述不得超過 1024 字。"
	}
	if f.Amount != "" {
		amount, err := strconv.ParseInt(f.Amount, 10, 64)
		if err != nil || amount < 1 {
			return f, "禮金金額必須是 1 以上的整數。"
		}
		f.amount = &amount
	}
	if f.amount == nil && f.Description == "" {
		return f, "請輸入禮金金額或禮物描述。"
	}
	return f, ""
}

// giftsPath is the gift ledger page of one gathering.
func giftsPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/gifts"
}

// createGiftView builds the view for the create form.
func createGiftView(gatheringID uuid.UUID, guests []model.Guest, f web.GiftForm) web.GiftFormView {
	return web.GiftFormView{
		GatheringID: gatheringID,
		Guests:      guests,
		Form:        f,
		Action:      giftsPath(gatheringID),
		Title:       "新增禮物",
		SubmitLabel: "新增禮物",
	}
}

// editGiftView builds the view for the edit form of one gift.
func editGiftView(gatheringID, giftID uuid.UUID, guests []model.Guest, f web.GiftForm) web.GiftFormView {
	action := giftsPath(gatheringID) + "/" + giftID.String()
	return web.GiftFormView{
		GatheringID:  gatheringID,
		Guests:       guests,
		Form:         f,
		Action:       action,
		Title:        "編輯禮物",
		SubmitLabel:  "儲存變更",
		DeleteAction: action + "/delete",
	}
}

// formFromGift prefills the edit form's raw field values; nil pointers
// prefill as blank, which the select and inputs show as "none".
func formFromGift(gift *model.Gift) web.GiftForm {
	amount := ""
	if gift.Amount != nil {
		amount = strconv.FormatInt(*gift.Amount, 10)
	}
	guestID := ""
	if gift.GuestID != nil {
		guestID = gift.GuestID.String()
	}
	description := ""
	if gift.Description != nil {
		description = *gift.Description
	}
	return web.GiftForm{
		Name:        gift.Name,
		GuestID:     guestID,
		Amount:      amount,
		Description: description,
	}
}

// renderGiftFormError re-renders the form with a validation message,
// reloading the giver select the form re-render needs.
func (h *Handler) renderGiftFormError(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering, view web.GiftFormView, msg string) {
	guests, ok := h.loadGuestOptions(w, r, acc, g)
	if !ok {
		return
	}
	view.Guests = guests
	view.Nav = h.navGathering(acc, g, "gifts")
	view.Error = msg
	h.render.Render(w, http.StatusUnprocessableEntity, "gift_form", view)
}
