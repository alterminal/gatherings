package gatherings

// JSON API for the seating chart (座位安排) migrated to the React front
// end: every table with the guests seated at it, the unseated guests
// pooled below, and the per-guest route to seat, move or unseat them.

import (
	"errors"
	"net/http"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
)

func (h *Handler) registerSeatingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gatherings/{id}/seating", h.apiSeating)
	mux.HandleFunc("PUT /api/gatherings/{id}/seating/{guestID}", h.apiSeatGuest)
}

type apiSeatingGuest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	PersonCount int    `json:"personCount"`
}

type apiSeatedTable struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Seats       int               `json:"seats"`
	Guests      []apiSeatingGuest `json:"guests"`
	PersonCount int               `json:"personCount"`
	Overfull    bool              `json:"overfull"`
}

type apiSeatingResponse struct {
	Gathering     apiPageGathering  `json:"gathering"`
	Tables        []apiSeatedTable  `json:"tables"`
	Unseated      []apiSeatingGuest `json:"unseated"`
	UnseatedCount int               `json:"unseatedCount"`
	SeatedCount   int               `json:"seatedCount"`
	GuestTotal    int               `json:"guestTotal"`
}

func seatingGuestPayload(guest *model.Guest) apiSeatingGuest {
	return apiSeatingGuest{ID: guest.ID.String(), Name: guest.Name, PersonCount: guest.PersonCount}
}

// loadSeating renders the seating chart: the gathering's tables in seating
// order, each with its guests and a seat count, plus the guests not yet
// seated. 入座人數按 PersonCount 加總，超額僅提示，不阻擋安排。
func (h *Handler) loadSeating(r *http.Request, g *model.Gathering) (apiSeatingResponse, error) {
	resp := apiSeatingResponse{
		Gathering: pageGathering(g),
		Tables:    []apiSeatedTable{},
		Unseated:  []apiSeatingGuest{},
	}
	var tables []model.Table
	if err := h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("position ASC, created_at ASC").
		Find(&tables).Error; err != nil {
		return resp, err
	}
	var guests []model.Guest
	if err := h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("created_at ASC").
		Find(&guests).Error; err != nil {
		return resp, err
	}

	// Group the guests under their table in one pass; the tables slice is
	// already in display order, so the grouped view keeps that order.
	byTable := make(map[uuid.UUID][]model.Guest, len(tables))
	var unseated []model.Guest
	var personTotal, unseatedCount int
	for _, guest := range guests {
		personTotal += guest.PersonCount
		if guest.TableID == nil {
			unseated = append(unseated, guest)
			unseatedCount += guest.PersonCount
			continue
		}
		byTable[*guest.TableID] = append(byTable[*guest.TableID], guest)
	}
	for _, tbl := range tables {
		seatedGuests := byTable[tbl.ID]
		personCount := 0
		rows := make([]apiSeatingGuest, 0, len(seatedGuests))
		for i := range seatedGuests {
			personCount += seatedGuests[i].PersonCount
			rows = append(rows, seatingGuestPayload(&seatedGuests[i]))
		}
		resp.SeatedCount += personCount
		resp.Tables = append(resp.Tables, apiSeatedTable{
			ID:          tbl.ID.String(),
			Name:        tbl.Name,
			Seats:       tbl.Seats,
			Guests:      rows,
			PersonCount: personCount,
			Overfull:    personCount > tbl.Seats,
		})
	}
	for i := range unseated {
		resp.Unseated = append(resp.Unseated, seatingGuestPayload(&unseated[i]))
	}
	resp.UnseatedCount = unseatedCount
	resp.GuestTotal = personTotal
	return resp, nil
}

func (h *Handler) apiSeating(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	resp, err := h.loadSeating(r, g)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// apiSeatGuest stores one guest's seat: a table of this gathering seats
// them, a blank table_id returns them to the unseated pool. Capacity is
// not enforced.
func (h *Handler) apiSeatGuest(w http.ResponseWriter, r *http.Request) {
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
	raw := r.FormValue("table_id")
	var tableID *uuid.UUID
	if raw != "" {
		// The form is a select of this gathering's tables, so anything
		// else is tampering; a plain 404 keeps with the other routes.
		id, err := uuid.Parse(raw)
		if err != nil {
			writeAPIError(w, http.StatusNotFound, "找不到桌次。")
			return
		}
		var tbl model.Table
		err = h.db.WithContext(r.Context()).
			First(&tbl, "id = ? AND gathering_id = ?", id, g.ID).Error
		switch {
		case err == nil:
		case errors.Is(err, gorm.ErrRecordNotFound):
			writeAPIError(w, http.StatusNotFound, "找不到桌次。")
			return
		default:
			writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
			return
		}
		tableID = &tbl.ID
	}
	// A typed-nil *uuid.UUID binds as SQL NULL, returning the guest to
	// the unseated pool.
	if err := h.db.WithContext(r.Context()).
		Model(guest).Update("table_id", tableID).Error; err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
