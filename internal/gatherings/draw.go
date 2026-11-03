package gatherings

// This file serves the draw screen (抽獎大屏) of one of the account's
// gatherings: the page the host projects during the lottery. It lists only
// the prize tiers currently being drawn, with no navigation and no controls
// — switching a tier to 正在抽獎 on the prize management page is what puts it
// on the screen.

import (
	"net/http"

	"github.com/google/uuid"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// registerDrawRoutes mounts the draw screen route on mux. It nests under
// /gatherings/{id} like the other host pages and reuses the {id} segment
// name the gathering routes already registered.
func (h *Handler) registerDrawRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/draw", h.drawScreen)
}

// drawScreen renders the projected lottery view: the gathering's name and
// the tiers whose status is 正在抽獎, in draw order. Pending and drawn tiers
// stay off the screen so the audience only sees the prize being handed out.
func (h *Handler) drawScreen(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	var prizes []model.Prize
	err := h.db.WithContext(r.Context()).
		Where("gathering_id = ? AND status = ?", g.ID, model.PrizeDrawing).
		Order("position ASC, created_at ASC").
		Find(&prizes).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.render.Render(w, http.StatusOK, "draw", web.DrawView{
		// The screen is projected, not operated: it carries no navigation
		// and no controls, only the prize being drawn.
		Nav:       web.Nav{Hidden: true},
		Gathering: *g,
		Prizes:    prizes,
	})
}

// drawPath is the draw screen of one gathering.
func drawPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/draw"
}
