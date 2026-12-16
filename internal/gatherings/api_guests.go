package gatherings

// JSON API for the guest management pages migrated to the React front
// end: guest list (with the account/status search filter), create and
// edit forms, check-in, un-checkin, batch check-in and the Excel import.

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// registerGuestAPIRoutes mounts the guest JSON routes. The literal
// "checkin" and "import" segments outrank the {guestID} wildcard, so the
// batch action and the import take precedence for them.
func (h *Handler) registerGuestAPIRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gatherings/{id}/guests", h.apiListGuests)
	mux.HandleFunc("POST /api/gatherings/{id}/guests", h.apiCreateGuest)
	mux.HandleFunc("POST /api/gatherings/{id}/guests/checkin", h.apiBatchCheckinGuests)
	mux.HandleFunc("POST /api/gatherings/{id}/guests/import", h.apiImportGuests)
	mux.HandleFunc("GET /api/gatherings/{id}/guests/{guestID}", h.apiGetGuest)
	mux.HandleFunc("PUT /api/gatherings/{id}/guests/{guestID}", h.apiUpdateGuest)
	mux.HandleFunc("DELETE /api/gatherings/{id}/guests/{guestID}", h.apiDeleteGuest)
	mux.HandleFunc("POST /api/gatherings/{id}/guests/{guestID}/checkin", h.apiCheckinGuest)
	mux.HandleFunc("POST /api/gatherings/{id}/guests/{guestID}/uncheckin", h.apiUncheckinGuest)
}

// apiGuest is one guest row the list and forms show: credentials included
// (reading a code back to hand it out is the point of storing the password
// in plaintext), with the check-in time preformatted in the gathering's
// own timezone.
type apiGuest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Account     string `json:"account"`
	Password    string `json:"password"`
	PersonCount int    `json:"personCount"`
	CheckinTime string `json:"checkinTime"`
	CheckedIn   bool   `json:"checkedIn"`
}

func guestPayload(guest *model.Guest, zone string) apiGuest {
	return apiGuest{
		ID:          guest.ID.String(),
		Name:        guest.Name,
		Account:     guest.Account,
		Password:    guest.Password,
		PersonCount: guest.PersonCount,
		CheckinTime: web.CheckinTimeIn(guest.CheckinAt, zone),
		CheckedIn:   guest.CheckinAt != nil,
	}
}

type apiGuestsResponse struct {
	Gathering      apiPageGathering `json:"gathering"`
	Guests         []apiGuest       `json:"guests"`
	TotalCount     int              `json:"totalCount"`
	CheckedInCount int              `json:"checkedInCount"`
	Query          string           `json:"query"`
	Status         string           `json:"status"`
	Filtered       bool             `json:"filtered"`
}

// loadGuests reads the gathering's guests in entry order, narrowed by the
// filter, with the whole-list totals the header summarises.
func (h *Handler) loadGuests(r *http.Request, g *model.Gathering, filter guestFilter) (apiGuestsResponse, error) {
	resp := apiGuestsResponse{
		Gathering: pageGathering(g),
		Guests:    []apiGuest{},
		Query:     filter.Query,
		Status:    filter.Status,
		Filtered:  filter.active(),
	}
	var guests []model.Guest
	if err := filter.apply(h.db.WithContext(r.Context())).
		Where("gathering_id = ?", g.ID).
		Order("created_at ASC").
		Find(&guests).Error; err != nil {
		return resp, err
	}
	for i := range guests {
		resp.Guests = append(resp.Guests, guestPayload(&guests[i], g.TimeZone))
	}
	var total int64
	if err := h.db.WithContext(r.Context()).Model(&model.Guest{}).
		Where("gathering_id = ?", g.ID).
		Count(&total).Error; err != nil {
		return resp, err
	}
	var checkedIn int64
	if err := h.db.WithContext(r.Context()).Model(&model.Guest{}).
		Where("gathering_id = ? AND checkin_at IS NOT NULL", g.ID).
		Count(&checkedIn).Error; err != nil {
		return resp, err
	}
	resp.TotalCount = int(total)
	resp.CheckedInCount = int(checkedIn)
	return resp, nil
}

// apiListGuests returns the guest list, filtered by the optional q (account
// substring, case-insensitive) and status (checked-in / not-checked-in)
// query parameters.
func (h *Handler) apiListGuests(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	resp, err := h.loadGuests(r, g, guestFilterFrom(r))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// apiGetGuest returns one guest for the edit form.
func (h *Handler) apiGetGuest(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	guest, ok := h.apiOwnedGuest(w, r, g)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, guestPayload(guest, g.TimeZone))
}

// apiCreateGuest stores a guest from the create form. A blank account or
// password gets a generated code; a host-supplied value that collides with
// another guest of the same gathering answers 422 with a friendly message.
func (h *Handler) apiCreateGuest(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	f, msg := parseGuestForm(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	for attempt := 0; attempt < guestCreateAttempts; attempt++ {
		guest := model.Guest{GatheringID: g.ID, Name: f.Name, Account: f.Account, Password: f.Password, PersonCount: f.personCount}
		if guest.Account == "" {
			code, err := randomCode(guestCodeLength)
			if err != nil {
				writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
				return
			}
			guest.Account = code
		}
		if guest.Password == "" {
			code, err := randomCode(guestCodeLength)
			if err != nil {
				writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
				return
			}
			guest.Password = code
		}
		err := h.db.WithContext(r.Context()).Create(&guest).Error
		if err == nil {
			writeJSON(w, http.StatusCreated, guestPayload(&guest, g.TimeZone))
			return
		}
		switch uniqueConstraint(err) {
		case accountUniqueIndex:
			if f.Account == "" {
				continue
			}
			writeAPIError(w, http.StatusUnprocessableEntity, dupAccountMsg)
			return
		case passwordUniqueIndex:
			if f.Password == "" {
				continue
			}
			writeAPIError(w, http.StatusUnprocessableEntity, dupPasswordMsg)
			return
		default:
			writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
			return
		}
	}
	writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
}

// apiUpdateGuest saves the edit form over an existing guest. A blank
// account or password keeps the stored one.
func (h *Handler) apiUpdateGuest(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	guest, ok := h.apiOwnedGuest(w, r, g)
	if !ok {
		return
	}
	f, msg := parseGuestForm(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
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
	if err != nil {
		switch uniqueConstraint(err) {
		case accountUniqueIndex:
			writeAPIError(w, http.StatusUnprocessableEntity, dupAccountMsg)
		case passwordUniqueIndex:
			writeAPIError(w, http.StatusUnprocessableEntity, dupPasswordMsg)
		default:
			writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		}
		return
	}
	writeJSON(w, http.StatusOK, guestPayload(guest, g.TimeZone))
}

// apiDeleteGuest removes one of the gathering's guests.
func (h *Handler) apiDeleteGuest(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	guest, ok := h.apiOwnedGuest(w, r, g)
	if !ok {
		return
	}
	if err := h.db.WithContext(r.Context()).Delete(&model.Guest{}, guest.ID).Error; err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiCheckinGuest marks one guest as checked in, stamped with the current
// time. A guest already checked in keeps their original time.
func (h *Handler) apiCheckinGuest(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	guest, ok := h.apiOwnedGuest(w, r, g)
	if !ok {
		return
	}
	if guest.CheckinAt == nil {
		now := time.Now()
		if err := h.db.WithContext(r.Context()).
			Model(guest).Update("checkin_at", now).Error; err != nil {
			writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
			return
		}
		guest.CheckinAt = &now
	}
	writeJSON(w, http.StatusOK, guestPayload(guest, g.TimeZone))
}

// apiUncheckinGuest clears one guest's check-in time.
func (h *Handler) apiUncheckinGuest(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	guest, ok := h.apiOwnedGuest(w, r, g)
	if !ok {
		return
	}
	// A nil *time.Time binds as SQL NULL, clearing the column.
	var cleared *time.Time
	if err := h.db.WithContext(r.Context()).
		Model(guest).Update("checkin_at", cleared).Error; err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	guest.CheckinAt = nil
	writeJSON(w, http.StatusOK, guestPayload(guest, g.TimeZone))
}

// apiBatchCheckinGuests marks every guest submitted under the repeated
// guest_id field as checked in with one shared timestamp. Guests already
// checked in keep their original time, IDs not naming a guest of this
// gathering match nothing, and an empty selection is a no-op.
func (h *Handler) apiBatchCheckinGuests(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	ids, ok := apiGuestIDs(w, r)
	if !ok {
		return
	}
	var updated int64
	if len(ids) > 0 {
		now := time.Now()
		result := h.db.WithContext(r.Context()).
			Model(&model.Guest{}).
			Where("gathering_id = ? AND id IN ? AND checkin_at IS NULL", g.ID, ids).
			Update("checkin_at", now)
		if result.Error != nil {
			writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
			return
		}
		updated = result.RowsAffected
	}
	writeJSON(w, http.StatusOK, map[string]int64{"checkedIn": updated})
}

// apiGuestIDs collects the guest IDs a batch action submitted under the
// repeated guest_id field, skipping values that are not UUIDs so one
// malformed field cannot abort the batch.
func apiGuestIDs(w http.ResponseWriter, r *http.Request) ([]uuid.UUID, bool) {
	if err := r.ParseForm(); err != nil {
		writeAPIError(w, http.StatusBadRequest, "表單格式不正確。")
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

// apiOwnedGuest loads the guest addressed by the route, provided it belongs
// to the gathering, answering 404 JSON otherwise.
func (h *Handler) apiOwnedGuest(w http.ResponseWriter, r *http.Request, g *model.Gathering) (*model.Guest, bool) {
	id, err := uuid.Parse(r.PathValue("guestID"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "找不到賓客。")
		return nil, false
	}
	var guest model.Guest
	err = h.db.WithContext(r.Context()).First(&guest, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &guest, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeAPIError(w, http.StatusNotFound, "找不到賓客。")
	default:
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
	}
	return nil, false
}
