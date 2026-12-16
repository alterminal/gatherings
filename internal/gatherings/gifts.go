package gatherings

// JSON API for the gift ledger (禮物登記) migrated to the React front end:
// listing the gifts in arrival order, creating, editing and deleting
// entries. Blank form fields mean "none" rather than "keep the stored
// value": a ledger line records what was handed over, and clearing the
// amount or description on edit switches the entry between a cash gift
// and a physical one.

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
)

func (h *Handler) registerGiftRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gatherings/{id}/gifts", h.apiListGifts)
	mux.HandleFunc("POST /api/gatherings/{id}/gifts", h.apiCreateGift)
	mux.HandleFunc("GET /api/gatherings/{id}/gifts/{giftID}", h.apiGetGift)
	mux.HandleFunc("PUT /api/gatherings/{id}/gifts/{giftID}", h.apiUpdateGift)
	mux.HandleFunc("DELETE /api/gatherings/{id}/gifts/{giftID}", h.apiDeleteGift)
}

type apiGift struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	GuestID     string `json:"guestId"`
	Amount      *int64 `json:"amount"`
	Description string `json:"description"`
}

type apiGiftsResponse struct {
	Gathering   apiPageGathering `json:"gathering"`
	Gifts       []apiGift        `json:"gifts"`
	TotalAmount int64            `json:"totalAmount"`
}

func giftPayload(gift *model.Gift) apiGift {
	guestID := ""
	if gift.GuestID != nil {
		guestID = gift.GuestID.String()
	}
	description := ""
	if gift.Description != nil {
		description = *gift.Description
	}
	return apiGift{
		ID:          gift.ID.String(),
		Name:        gift.Name,
		GuestID:     guestID,
		Amount:      gift.Amount,
		Description: description,
	}
}

func (h *Handler) loadGifts(r *http.Request, g *model.Gathering) (apiGiftsResponse, error) {
	resp := apiGiftsResponse{Gathering: pageGathering(g), Gifts: []apiGift{}}
	var gifts []model.Gift
	err := h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("created_at ASC, id ASC").
		Find(&gifts).Error
	if err != nil {
		return resp, err
	}
	var total int64
	for i := range gifts {
		gift := &gifts[i]
		if gift.Amount != nil {
			total += *gift.Amount
		}
		resp.Gifts = append(resp.Gifts, giftPayload(gift))
	}
	resp.TotalAmount = total
	return resp, nil
}

func (h *Handler) apiListGifts(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	resp, err := h.loadGifts(r, g)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) apiGetGift(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	gift, ok := h.apiOwnedGift(w, r, g)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, giftPayload(gift))
}

func (h *Handler) apiCreateGift(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	f, msg := parseGiftForm(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	guestID, ok := h.apiGiftGuestID(w, r, g, f.GuestID)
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
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusCreated, giftPayload(&gift))
}

func (h *Handler) apiUpdateGift(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	gift, ok := h.apiOwnedGift(w, r, g)
	if !ok {
		return
	}
	f, msg := parseGiftForm(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	guestID, ok := h.apiGiftGuestID(w, r, g, f.GuestID)
	if !ok {
		return
	}
	gift.GuestID = guestID
	gift.Name = f.Name
	gift.Amount = f.amount
	gift.Description = descPtr(f.Description)
	if err := h.db.WithContext(r.Context()).Save(gift).Error; err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, giftPayload(gift))
}

func (h *Handler) apiDeleteGift(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	gift, ok := h.apiOwnedGift(w, r, g)
	if !ok {
		return
	}
	if err := h.db.WithContext(r.Context()).Delete(&model.Gift{}, gift.ID).Error; err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiOwnedGift loads the gift addressed by the route, provided it belongs
// to the gathering, answering 404 JSON otherwise.
func (h *Handler) apiOwnedGift(w http.ResponseWriter, r *http.Request, g *model.Gathering) (*model.Gift, bool) {
	id, err := uuid.Parse(r.PathValue("giftID"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "找不到禮物。")
		return nil, false
	}
	var gift model.Gift
	err = h.db.WithContext(r.Context()).First(&gift, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &gift, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeAPIError(w, http.StatusNotFound, "找不到禮物。")
	default:
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
	}
	return nil, false
}

// apiGiftGuestID resolves the form's giver select value: blank stays nil
// (no roster link), anything else must be one of this gathering's guests.
func (h *Handler) apiGiftGuestID(w http.ResponseWriter, r *http.Request, g *model.Gathering, raw string) (*uuid.UUID, bool) {
	if raw == "" {
		return nil, true
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "找不到賓客。")
		return nil, false
	}
	var guest model.Guest
	err = h.db.WithContext(r.Context()).
		First(&guest, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &guest.ID, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeAPIError(w, http.StatusNotFound, "找不到賓客。")
	default:
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
	}
	return nil, false
}

// giftForm is one parsed gift submission.
type giftForm struct {
	Name        string
	GuestID     string
	Amount      string
	Description string
	amount      *int64
}

// parseGiftForm reads and validates the create/edit form. It returns the
// form and a user-facing error message, empty when the submission is valid.
// A blank amount or description is valid — blank means none, not "keep the
// stored value" — but at least one of the two must record something.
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
