package gatherings

// This file serves the seating (座位安排) page of one of the account's
// gatherings: every table with the guests seated at it, the unseated
// guests pooled below, and a form per guest to seat, move or unseat them.

import (
	"errors"
	"net/http"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// registerSeatingRoutes mounts the seating routes on mux. They nest under
// /gatherings/{id} and reuse the {id} segment name the gathering routes
// already registered; the seating page's own segment is {guestID}.
func (h *Handler) registerSeatingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/seating", h.seating)
	mux.HandleFunc("POST /gatherings/{id}/seating/{guestID}", h.seatGuest)
}

// seating renders the seating chart: the gathering's tables in seating
// order, each with its guests and a seat count, plus the guests not yet
// seated. 入座人數按 PersonCount 加總，超額僅提示，不阻擋安排。
func (h *Handler) seating(w http.ResponseWriter, r *http.Request) {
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
	var guests []model.Guest
	err = h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("created_at ASC").
		Find(&guests).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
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
	view := web.SeatingView{
		Nav:           h.navGathering(acc, g, "seating"),
		Gathering:     *g,
		Unseated:      unseated,
		UnseatedCount: unseatedCount,
		GuestTotal:    personTotal,
	}
	for _, tbl := range tables {
		seatedGuests := byTable[tbl.ID]
		personCount := 0
		for _, guest := range seatedGuests {
			personCount += guest.PersonCount
		}
		view.SeatedCount += personCount
		view.Tables = append(view.Tables, web.SeatedTable{
			Table:       tbl,
			Guests:      seatedGuests,
			PersonCount: personCount,
			Overfull:    personCount > tbl.Seats,
		})
	}
	h.render.Render(w, http.StatusOK, "seating", view)
}

// seatGuest stores one guest's seat from the seating page's per-guest
// form: a table of this gathering seats them, a blank table_id returns
// them to the unseated pool. Capacity is not enforced.
func (h *Handler) seatGuest(w http.ResponseWriter, r *http.Request) {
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
	raw := r.FormValue("table_id")
	var tableID *uuid.UUID
	if raw != "" {
		// The form is a select of this gathering's tables, so anything
		// else is tampering; a plain 404 keeps with the other routes.
		id, err := uuid.Parse(raw)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		var tbl model.Table
		err = h.db.WithContext(r.Context()).
			First(&tbl, "id = ? AND gathering_id = ?", id, g.ID).Error
		switch {
		case err == nil:
		case errors.Is(err, gorm.ErrRecordNotFound):
			http.NotFound(w, r)
			return
		default:
			h.serverError(w, r, acc)
			return
		}
		tableID = &tbl.ID
	}
	// A typed-nil *uuid.UUID binds as SQL NULL, returning the guest to
	// the unseated pool.
	if err := h.db.WithContext(r.Context()).
		Model(guest).Update("table_id", tableID).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, seatingPath(g.ID), http.StatusSeeOther)
}

// seatingPath is the seating page of one gathering.
func seatingPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/seating"
}
