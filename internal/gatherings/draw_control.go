package gatherings

// This file serves the draw control page (抽獎控制) of one of the account's
// gatherings: the page the host holds in their hand — usually a phone —
// while the big screen (大屏) runs the draw. It carries no sidebar, only a
// way back to the dashboard, the tier being drawn (正在抽獎) and one large
// 抽出一位 button. The button posts to the same draw action as the prize
// list, which sends the host back here instead of to the list. A 群組 tier
// also shows the gathering's guest groups as buttons; a tap sets the tier's
// group, and its 抽出一位 button stays disabled until one is picked. The
// pick covers one draw only: drawing a winner clears it again, so the next
// round starts with no group and the host picks whom it goes to.
//
// The page drives those actions over the API rather than by submitting
// forms: a control request sent with Accept: application/json is answered
// with the refreshed page body — the tiers, the winners and the pool count
// after the change — which the page swaps in place, so a tap never costs a
// full page load. A plain form post keeps the redirects as the
// no-JavaScript fallback.
//
// It also follows the stage by itself: an SSE stream (/draw/events) pushes
// the body whenever the tier being drawn, its group, the winners or the
// pool change, so a tier a co-host switches on the prize page — or a group
// picked on another phone — lands here without pressing 重新整理.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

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

// drawControlUpdate is one push of the control page's body: the fragment
// and the version of the state it renders, so the page can tell a body it
// already shows from a fresh one.
type drawControlUpdate struct {
	HTML    string `json:"html"`
	Version string `json:"version"`
}

// registerDrawControlRoutes mounts the draw control routes on mux. They
// nest under /gatherings/{id} and reuse the {id} and {prizeID} segment
// names the gathering and prize routes already registered.
func (h *Handler) registerDrawControlRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/draw", h.drawControl)
	mux.HandleFunc("GET /gatherings/{id}/draw/state", h.drawControlState)
	mux.HandleFunc("GET /gatherings/{id}/draw/events", h.drawControlEvents)
	mux.HandleFunc("POST /gatherings/{id}/draw/next", h.stageNextPrize)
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
	view, err := h.drawControlView(r.Context(), g, drawRefusal(r.URL.Query().Get("draw")))
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.render.Render(w, http.StatusOK, "draw", view)
}

// drawControlState answers the page's 重新整理 button: the same body the
// page renders, as JSON, so the hand-held page picks up a tier the host
// switched on stage elsewhere without a reload.
func (h *Handler) drawControlState(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	view, err := h.drawControlView(r.Context(), g, "")
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.renderDrawControl(w, r, acc, view)
}

// drawControlEvents streams the control page's body as Server-Sent Events:
// the current body right away, then a fresh one whenever the tier being
// drawn, its group, the winners or the pool change. The phone in the
// host's hand therefore follows a tier a co-host switches on the prize
// page — or a group picked on another device — without pressing 重新整理.
// Each push carries the version of the state behind it, so the page can
// drop a push it already shows.
func (h *Handler) drawControlEvents(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		h.serverError(w, r, acc)
		return
	}

	// An event stream must not be buffered: each write has to reach the
	// phone as it happens.
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 3000\n\n")
	flusher.Flush()

	ctx := r.Context()
	last := ""
	// update re-reads the page body and pushes it when it changed; it
	// reports false once the stream can no longer continue.
	update := func() bool {
		// The gathering is re-read on every tick: the body also carries
		// the event's own phase, so switching it to or from 抽獎中 has to
		// reach the page like any other change.
		var current model.Gathering
		if err := h.db.WithContext(ctx).First(&current, "id = ?", g.ID).Error; err != nil {
			return false
		}
		view, err := h.drawControlView(ctx, &current, "")
		if err != nil {
			return false
		}
		html, err := h.render.Fragment("draw", "draw-ctl-body", view)
		if err != nil {
			return false
		}
		if html == last {
			// An idle comment keeps intermediaries from closing a stream
			// that has nothing new to say.
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return false
			}
			flusher.Flush()
			return true
		}
		last = html
		payload, err := json.Marshal(drawControlUpdate{HTML: html, Version: view.Version})
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "event: state\ndata: %s\n\n", payload); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !update() {
		return
	}
	ticker := time.NewTicker(h.screenRefresh)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !update() {
				return
			}
		}
	}
}

// drawControlView assembles the control page's body: the tiers being drawn
// with the winners drawn so far, how many guests are left in the pool, a
// 抽出一位 button per tier with open slots and, for a 群組 tier, the
// gathering's guest groups to pick from. A non-empty refusal renders as
// the banner above the tiers.
func (h *Handler) drawControlView(ctx context.Context, g *model.Gathering, refusal drawRefusal) (web.DrawControlView, error) {
	prizeRows, err := h.drawingPrizes(ctx, g.ID)
	if err != nil {
		return web.DrawControlView{}, err
	}
	// Each tier carries its own pool: a tier with a 限定群組 only counts
	// that group's members.
	staged, err := h.stagePrizes(ctx, g.ID, prizeRows)
	if err != nil {
		return web.DrawControlView{}, err
	}
	pool, err := drawPool(h.db.WithContext(ctx), g.ID, nil)
	if err != nil {
		return web.DrawControlView{}, err
	}
	// The group buttons are only needed when a 群組 tier is on stage.
	var groups []model.GuestGroup
	for _, prize := range prizeRows {
		if prize.DrawMethod != model.PrizeDrawGroup {
			continue
		}
		err := h.db.WithContext(ctx).
			Where("gathering_id = ?", g.ID).
			Order(guestGroupOrder).
			Find(&groups).Error
		if err != nil {
			return web.DrawControlView{}, err
		}
		break
	}
	view := web.DrawControlView{
		// The page is held in hand during the draw: no sidebar, only the
		// back link to the dashboard the template carries itself.
		Nav:       web.Nav{Hidden: true},
		Gathering: *g,
		Prizes:    staged,
		Groups:    groups,
		PoolSize:  len(pool),
		Back:      drawBackControl,
		Error:     refusal.Error(),
	}
	version, err := drawControlVersion(view)
	if err != nil {
		return web.DrawControlView{}, err
	}
	view.Version = version
	return view, nil
}

// drawControlVersion fingerprints the page body's state. The body a page
// action answers with and the body the live stream pushes are rendered
// from the same state, so they carry the same version, and the page can
// skip a push it already shows instead of swapping it in again — which
// would restart the cards' rolls right after a draw.
func drawControlVersion(view web.DrawControlView) (string, error) {
	// Version itself is still empty here: it is what this hash becomes.
	payload, err := json.Marshal(view)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:8]), nil
}

// drawControlResult answers a draw or group action: the refreshed body as
// JSON for the page's fetch calls, or the usual redirects for a plain
// form post. The body is the one the action came from — the control page
// for its own buttons, the prize list for its 抽出一位 button. A
// non-empty refusal travels as the body's banner, or as the ?draw=
// redirect parameter.
func (h *Handler) drawControlResult(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering, refusal drawRefusal) {
	if !wantsJSON(r) {
		if refusal != "" {
			h.redirectDrawRefused(w, r, g.ID, refusal)
			return
		}
		http.Redirect(w, r, drawReturnPath(r, g.ID), http.StatusSeeOther)
		return
	}
	if r.FormValue("back") != drawBackControl {
		h.prizesResult(w, r, acc, g, refusal.Error())
		return
	}
	view, err := h.drawControlView(r.Context(), g, refusal)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.renderDrawControl(w, r, acc, view)
}

// renderDrawControl writes the control page's body as JSON, wrapped in an
// html field the page swaps in place, with the version of the state it
// rendered so the page can tell later pushes apart. The fragment arrives
// escaped from html/template, so it is safe to inject.
func (h *Handler) renderDrawControl(w http.ResponseWriter, r *http.Request, acc *model.Account, view web.DrawControlView) {
	html, err := h.render.Fragment("draw", "draw-ctl-body", view)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(drawControlUpdate{HTML: html, Version: view.Version}); err != nil {
		return
	}
}

// setPrizeGroup sets the guest group of a 群組 tier from one of the draw
// control page's group buttons, then answers with the refreshed page.
// Only a 群組 tier offers the buttons, so a post for any other tier, or
// one without a valid group ID, is tampering and gets a plain 404. A
// group deleted meanwhile comes back as a banner instead.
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
	// The buttons only exist on the control page, so a plain form post
	// always lands back there; only a missing group gets a banner.
	refusal := drawRefusal("")
	err = h.assignPrizeGroup(r.Context(), g, prize, groupID)
	if err != nil {
		if !errors.Is(err, errPrizeGroupMissing) {
			h.serverError(w, r, acc)
			return
		}
		refusal = drawGroupMissing
	}
	if !wantsJSON(r) {
		target := drawControlPath(g.ID)
		if refusal != "" {
			target += "?draw=" + string(refusal)
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	view, err := h.drawControlView(r.Context(), g, refusal)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.renderDrawControl(w, r, acc, view)
}

// assignPrizeGroup writes the tier's group in one transaction. Like
// writePrize, the write comes first so SQLite takes its write lock up
// front, and the share-locked group check then keeps a group deleted at
// the same moment from leaving the tier pointing at it.
func (h *Handler) assignPrizeGroup(ctx context.Context, g *model.Gathering, prize *model.Prize, groupID uuid.UUID) error {
	return h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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
