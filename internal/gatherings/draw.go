package gatherings

// This file serves the draw screen (抽獎大屏) of one of the account's
// gatherings: the page the host projects during the lottery. It lists the
// prize tiers that are on stage — 等待抽獎 and 正在抽獎 — with no navigation
// and no controls; switching a tier's status on the prize management page
// is what puts it on the screen. A waiting tier is the announcement of the
// prize coming up, shown as a card that does not roll guest names; a tier
// being drawn rolls through the names of the guests who have checked in, at
// random, so the room sees that the draw is running and who is in it. The
// screen follows those switches on its own: an SSE stream (/draw/events)
// pushes the current tiers and guest names whenever they change, so nobody
// has to reload the projector.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// defaultDrawRefresh is how often an open draw screen re-reads the tiers
// being drawn. The screen is projected and unattended, so it has to pick up
// the host's switches by itself; a couple of seconds keeps the stage in
// step without hammering the database.
const defaultDrawRefresh = 2 * time.Second

// registerDrawRoutes mounts the draw screen routes on mux. They nest under
// /gatherings/{id} like the other host pages and reuse the {id} segment
// name the gathering routes already registered.
func (h *Handler) registerDrawRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/draw", h.drawScreen)
	mux.HandleFunc("GET /gatherings/{id}/draw/events", h.drawEvents)
}

// drawScreen renders the projected lottery view: the gathering's name and
// the tiers on stage — 等待抽獎 and 正在抽獎 — in draw order. Pending and
// drawn tiers stay off the screen so the audience only sees what is being
// handed out (or announced as coming up). While a tier is being drawn its
// card rolls through the checked-in guests' names, showing the audience
// that the draw is running; a waiting tier shows the prize without names.
func (h *Handler) drawScreen(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	status, err := h.drawStatus(r.Context(), g.ID)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.render.Render(w, http.StatusOK, "draw", web.DrawView{
		// The screen is projected, not operated: it carries no navigation
		// and no controls, only the prize being drawn.
		Nav:       web.Nav{Hidden: true},
		Gathering: *g,
		Prizes:    status.Prizes,
		Drawing:   status.Drawing,
		Guests:    status.Guests,
		EventsURL: drawPath(g.ID) + "/events",
	})
}

// drawEvents streams the draw screen's live part as Server-Sent Events: the
// initial state right away, then a new "draw" event whenever the tiers
// being drawn or the checked-in guest pool change. The browser page
// subscribes with EventSource, so a projected screen follows the prize
// management page and the door without a reload.
func (h *Handler) drawEvents(w http.ResponseWriter, r *http.Request) {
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
	// screen as it happens.
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 3000\n\n")
	flusher.Flush()

	ctx := r.Context()
	last := ""
	// update re-reads the tiers and the guest pool and pushes the status
	// block only when it changed. It reports false once the stream can no
	// longer continue.
	update := func() bool {
		status, err := h.drawStatus(ctx, g.ID)
		if err != nil {
			return false
		}
		html, err := h.render.Fragment("draw", "draw-status", status)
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
		payload, err := json.Marshal(struct {
			HTML string `json:"html"`
		}{HTML: html})
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "event: draw\ndata: %s\n\n", payload); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	if !update() {
		return
	}
	ticker := time.NewTicker(h.drawRefresh)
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

// stagedPrizes loads the tiers the draw screen shows: the gathering's
// prizes whose status is 等待抽獎 or 正在抽獎, in draw order. Waiting tiers
// announce the prizes coming up; drawing tiers are the ones on stage.
func (h *Handler) stagedPrizes(ctx context.Context, gatheringID uuid.UUID) ([]model.Prize, error) {
	var prizes []model.Prize
	err := h.db.WithContext(ctx).
		Where("gathering_id = ? AND status IN ?", gatheringID, []model.PrizeStatus{model.PrizeWaiting, model.PrizeDrawing}).
		Order("position ASC, created_at ASC").
		Find(&prizes).Error
	return prizes, err
}

// drawStatus assembles the live part of the draw screen: the tiers on
// stage (等待抽獎／正在抽獎) and, while a tier is actually being drawn, the
// names of the guests who have checked in — they are the pool its card
// rolls through, while waiting tiers are announced without names. The
// names are only loaded when a tier is being drawn, since waiting-only
// cards roll nothing.
func (h *Handler) drawStatus(ctx context.Context, gatheringID uuid.UUID) (web.DrawStatusView, error) {
	prizes, err := h.stagedPrizes(ctx, gatheringID)
	if err != nil {
		return web.DrawStatusView{}, err
	}
	drawing := false
	for _, prize := range prizes {
		if prize.Status == model.PrizeDrawing {
			drawing = true
			break
		}
	}
	var guests []string
	if drawing {
		guests, err = h.checkedInGuestNames(ctx, gatheringID)
		if err != nil {
			return web.DrawStatusView{}, err
		}
	}
	return web.DrawStatusView{Prizes: prizes, Guests: guests, Drawing: drawing}, nil
}

// checkedInGuestNames lists the names of the gathering's guests who have
// signed in at the door, in check-in order. The draw screen rolls through
// them at random to suggest who might be drawn next. Ties are broken by
// name so the rendered fragment is stable and the SSE stream only pushes
// when something really changed.
func (h *Handler) checkedInGuestNames(ctx context.Context, gatheringID uuid.UUID) ([]string, error) {
	var names []string
	err := h.db.WithContext(ctx).Model(&model.Guest{}).
		Where("gathering_id = ? AND checkin_at IS NOT NULL", gatheringID).
		Order("checkin_at ASC, name ASC").
		Pluck("name", &names).Error
	return names, err
}

// drawPath is the draw screen of one gathering.
func drawPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/draw"
}
