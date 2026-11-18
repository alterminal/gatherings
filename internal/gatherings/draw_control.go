package gatherings

// This file serves the draw control page (抽獎控制) of one of the account's
// gatherings: the page the host holds in their hand — usually a phone —
// while the big screen (大屏) runs the draw. It carries no sidebar, only a
// way back to the dashboard, the tier being drawn (正在抽獎) and one large
// 抽出一位 button. The button posts to the same draw action as the prize
// list, which sends the host back here instead of to the list.

import (
	"net/http"

	"github.com/google/uuid"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// drawBackControl is the value of the draw form's "back" field that sends
// the host back to the draw control page after a draw; any other value
// keeps the prize list as the landing page.
const drawBackControl = "control"

// registerDrawControlRoutes mounts the draw control route on mux. It nests
// under /gatherings/{id} and reuses the {id} segment name the gathering
// routes already registered.
func (h *Handler) registerDrawControlRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/draw", h.drawControl)
}

// drawControl renders the hand-held draw page: the tiers being drawn with
// the winners drawn so far, how many guests are left in the pool, and a
// 抽出一位 button per tier with open slots. A ?draw= parameter from a
// refused draw shows as a banner, like on the prize list.
func (h *Handler) drawControl(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	ctx := r.Context()
	prizeRows, err := h.drawingPrizes(ctx, g.ID)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	staged := make([]web.StagedPrize, len(prizeRows))
	for i, prize := range prizeRows {
		staged[i] = web.StagedPrize{Prize: prize}
	}
	if len(staged) > 0 {
		ids := make([]uuid.UUID, len(staged))
		for i, sp := range staged {
			ids[i] = sp.Prize.ID
		}
		var winners []model.Winner
		err = h.db.WithContext(ctx).
			Where("prize_id IN ?", ids).
			Order("created_at ASC, id ASC").
			Find(&winners).Error
		if err != nil {
			h.serverError(w, r, acc)
			return
		}
		byPrize := make(map[uuid.UUID][]string)
		for _, winner := range winners {
			byPrize[winner.PrizeID] = append(byPrize[winner.PrizeID], winner.GuestName)
		}
		for i := range staged {
			staged[i].Winners = byPrize[staged[i].Prize.ID]
		}
	}
	pool, err := drawPool(h.db.WithContext(ctx), g.ID)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.render.Render(w, http.StatusOK, "draw", web.DrawControlView{
		// The page is held in hand during the draw: no sidebar, only the
		// back link to the dashboard the template carries itself.
		Nav:       web.Nav{Hidden: true},
		Gathering: *g,
		Prizes:    staged,
		PoolSize:  len(pool),
		Back:      drawBackControl,
		Error:     drawRefusal(r.URL.Query().Get("draw")).Error(),
	})
}

// drawControlPath is the draw control page of one gathering.
func drawControlPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/draw"
}

// drawReturnPath is where a draw sends the host afterwards: the draw
// control page when the form came from there, the prize list otherwise.
func drawReturnPath(r *http.Request, gatheringID uuid.UUID) string {
	if r.FormValue("back") == drawBackControl {
		return drawControlPath(gatheringID)
	}
	return prizesPath(gatheringID)
}
