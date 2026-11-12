package gatherings

// This file serves the dashboard (現場總覽) of one of the account's
// gatherings: the numbers the host watches while the event runs. It only
// reports statistics for now; the on-site controls (opening check-in,
// running the draw) will grow here.

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// registerDashboardRoutes mounts the dashboard route on mux. It nests
// under /gatherings/{id} and reuses the {id} segment name the gathering
// routes already registered.
func (h *Handler) registerDashboardRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/dashboard", h.dashboard)
	mux.HandleFunc("POST /gatherings/{id}/status", h.updateStatus)
}

// dashboard guest totals are computed in one pass over the guest list:
// every guest counts as invited, those with a check-in time have arrived,
// and those with a table are seated.
type dashboardGuests struct {
	GuestTotal int64
	CheckedIn  int64
	Seated     int64
}

type dashboardTables struct {
	TableCount int64
	TotalSeats int64
}

type dashboardGifts struct {
	GiftCount     int64
	CashGiftCount int64
	GiftTotal     int64
}

type dashboardPrizes struct {
	PrizeCount    int64
	PrizeQuantity int64
	// WinnerCount is how many of the quotas have been drawn already.
	WinnerCount int64
}

// dashboard renders the gathering's live statistics: check-in progress,
// seating, the gift ledger and the prize quota, plus the latest
// arrivals.
func (h *Handler) dashboard(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	ctx := r.Context()

	var guests dashboardGuests
	err := h.db.WithContext(ctx).Model(&model.Guest{}).
		Where("gathering_id = ?", g.ID).
		Select("COUNT(*) AS guest_total, COUNT(checkin_at) AS checked_in, COUNT(table_id) AS seated").
		Scan(&guests).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}

	var tables dashboardTables
	err = h.db.WithContext(ctx).Model(&model.Table{}).
		Where("gathering_id = ?", g.ID).
		Select("COUNT(*) AS table_count, COALESCE(SUM(seats), 0) AS total_seats").
		Scan(&tables).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}

	var gifts dashboardGifts
	err = h.db.WithContext(ctx).Model(&model.Gift{}).
		Where("gathering_id = ?", g.ID).
		Select("COUNT(*) AS gift_count, COUNT(amount) AS cash_gift_count, COALESCE(SUM(amount), 0) AS gift_total").
		Scan(&gifts).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}

	var prizes dashboardPrizes
	err = h.db.WithContext(ctx).Model(&model.Prize{}).
		Where("gathering_id = ?", g.ID).
		Select("COUNT(*) AS prize_count, COALESCE(SUM(quantity), 0) AS prize_quantity").
		Scan(&prizes).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	err = h.db.WithContext(ctx).Model(&model.Winner{}).
		Where("gathering_id = ?", g.ID).
		Count(&prizes.WinnerCount).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}

	// A table is overfull when it seats more guests than it has seats.
	// Seat counts are advisory (see the seating page), so this is a
	// warning on the dashboard, not an invalid state.
	var overfull int64
	err = h.db.WithContext(ctx).Raw(`
		SELECT COUNT(*) FROM (
			SELECT t.id
			FROM gathering_tables AS t
			LEFT JOIN gathering_guests AS gu ON gu.table_id = t.id
			WHERE t.gathering_id = ?
			GROUP BY t.id, t.seats
			HAVING COUNT(gu.id) > t.seats
		) AS overfull`, g.ID).Scan(&overfull).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}

	var recent []model.Guest
	err = h.db.WithContext(ctx).
		Where("gathering_id = ? AND checkin_at IS NOT NULL", g.ID).
		Order("checkin_at DESC").
		Limit(6).
		Find(&recent).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}

	view := web.DashboardView{
		Nav:            h.navGathering(acc, g, "dashboard"),
		Gathering:      *g,
		GuestTotal:     guests.GuestTotal,
		CheckedIn:      guests.CheckedIn,
		NotCheckedIn:   guests.GuestTotal - guests.CheckedIn,
		Seated:         guests.Seated,
		Unseated:       guests.GuestTotal - guests.Seated,
		TableCount:     tables.TableCount,
		TotalSeats:     tables.TotalSeats,
		OverfullTables: overfull,
		GiftCount:      gifts.GiftCount,
		CashGiftCount:  gifts.CashGiftCount,
		GiftTotal:      gifts.GiftTotal,
		PrizeCount:     prizes.PrizeCount,
		PrizeQuantity:  prizes.PrizeQuantity,
		WinnerCount:    prizes.WinnerCount,
		RecentCheckins: recent,
		UpdatedAt:      time.Now(),
	}
	if guests.GuestTotal > 0 {
		view.CheckinPercent = guests.CheckedIn * 100 / guests.GuestTotal
	}
	h.render.Render(w, http.StatusOK, "dashboard", view)
}

// dashboardPath is the dashboard page of one gathering.
func dashboardPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/dashboard"
}

// updateStatus switches the gathering's lifecycle status from the
// dashboard's status controls. The posted value must be one of the
// model's statuses; anything else is tampering and gets a plain 404,
// like the other select-driven routes. Transitions are unrestricted so
// the host can correct a mistaken start or end.
func (h *Handler) updateStatus(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	status := model.GatheringStatus(r.FormValue("status"))
	switch status {
	case model.GatheringNotStarted, model.GatheringStarted, model.GatheringDrawing, model.GatheringEnded:
	default:
		http.NotFound(w, r)
		return
	}
	if g.Status != status {
		if err := h.db.WithContext(r.Context()).Model(g).Update("status", status).Error; err != nil {
			h.serverError(w, r, acc)
			return
		}
	}
	http.Redirect(w, r, dashboardPath(g.ID), http.StatusSeeOther)
}
