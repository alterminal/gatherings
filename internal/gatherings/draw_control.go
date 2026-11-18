package gatherings

// This file serves the draw control page (抽獎控制) of one of the account's
// gatherings: the page the host holds in their hand — usually a phone —
// while the big screen (大屏) runs the draw. It carries no sidebar, only a
// way back to the dashboard, the tier being drawn (正在抽獎) and one large
// 抽出一位 button. The button posts to the same draw action as the prize
// list, which sends the host back here instead of to the list. A 群組 tier
// also shows the gathering's guest groups as buttons; a tap sets the tier's
// group, and its 抽出一位 button stays disabled until one is picked.

import (
	"errors"
	"net/http"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// drawBackControl is the value of the draw form's "back" field that sends
// the host back to the draw control page after a draw; any other value
// keeps the prize list as the landing page.
const drawBackControl = "control"

// registerDrawControlRoutes mounts the draw control routes on mux. They
// nest under /gatherings/{id} and reuse the {id} and {prizeID} segment
// names the gathering and prize routes already registered.
func (h *Handler) registerDrawControlRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/draw", h.drawControl)
	mux.HandleFunc("POST /gatherings/{id}/prizes/{prizeID}/group", h.setPrizeGroup)
}

// drawControl renders the hand-held draw page: the tiers being drawn with
// the winners drawn so far, how many guests are left in the pool, a
// 抽出一位 button per tier with open slots and, for a 群組 tier, the
// gathering's guest groups to pick from. A ?draw= parameter from a
// refused action shows as a banner, like on the prize list.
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
	// Each tier carries its own pool: a tier with a 限定群組 only counts
	// that group's members.
	staged, err := h.stagePrizes(ctx, g.ID, prizeRows)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	pool, err := drawPool(h.db.WithContext(ctx), g.ID, nil)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	// The group buttons are only needed when a 群組 tier is on stage.
	var groups []model.GuestGroup
	for _, prize := range prizeRows {
		if prize.DrawMethod != model.PrizeDrawGroup {
			continue
		}
		err := h.db.WithContext(ctx).
			Where("gathering_id = ?", g.ID).
			Order("created_at ASC, id ASC").
			Find(&groups).Error
		if err != nil {
			h.serverError(w, r, acc)
			return
		}
		break
	}
	h.render.Render(w, http.StatusOK, "draw", web.DrawControlView{
		// The page is held in hand during the draw: no sidebar, only the
		// back link to the dashboard the template carries itself.
		Nav:       web.Nav{Hidden: true},
		Gathering: *g,
		Prizes:    staged,
		Groups:    groups,
		PoolSize:  len(pool),
		Back:      drawBackControl,
		Error:     drawRefusal(r.URL.Query().Get("draw")).Error(),
	})
}

// setPrizeGroup sets the guest group of a 群組 tier from one of the draw
// control page's group buttons, then sends the host back there. Only a
// 群組 tier offers the buttons, so a post for any other tier, or one
// without a valid group ID, is tampering and gets a plain 404. A group
// deleted meanwhile comes back as a banner instead.
func (h *Handler) setPrizeGroup(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	prize, ok := h.ownedPrize(w, r, acc, g)
	if !ok {
		return
	}
	if prize.DrawMethod != model.PrizeDrawGroup {
		http.NotFound(w, r)
		return
	}
	groupID, err := uuid.Parse(r.FormValue("group_id"))
	if err != nil || groupID == uuid.Nil {
		http.NotFound(w, r)
		return
	}
	// Like writePrize, the write comes first so SQLite takes its write
	// lock up front, and the share-locked group check then keeps a group
	// deleted at the same moment from leaving the tier pointing at it.
	err = h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(prize).Update("group_id", groupID).Error; err != nil {
			return err
		}
		var found []model.GuestGroup
		err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").
			Where("id = ? AND gathering_id = ?", groupID, g.ID).
			Limit(1).Find(&found).Error
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return errPrizeGroupMissing
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errPrizeGroupMissing) {
			http.Redirect(w, r, drawControlPath(g.ID)+"?draw="+string(drawGroupMissing), http.StatusSeeOther)
			return
		}
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, drawControlPath(g.ID), http.StatusSeeOther)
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
